/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package config

import (
	"context"
	"slices"
	"sync"
	"time"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/queryservice"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

var logger = logging.MustGetLogger()

// QueryService defines the interface for querying configuration transactions.
//
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/query_service.go -fake-name QueryService . QueryService
type QueryService interface {
	// GetConfigTransaction retrieves the latest configuration transaction for the channel
	GetConfigTransaction(ctx context.Context) (*queryservice.ConfigTransactionInfo, error)
}

// MembershipService defines the interface for updating channel membership.
//
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/membership_service.go -fake-name MembershipService . MembershipService
type MembershipService interface {
	// UpdateWith validates the configuration envelope env, passes its orderer
	// configuration to configure, and installs it only if configure succeeds.
	UpdateWith(env *cb.Envelope, cs config.Network, configure func(consensusType string, orderers []*grpcconn.ConnectionConfig) error) error
}

// OrderingService defines the interface for updating ordering service configuration.
//
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/ordering_service.go -fake-name OrderingService . OrderingService
type OrderingService interface {
	// Configure updates the ordering service with new consensus type and orderer endpoints
	Configure(consensusType string, orderers []*grpcconn.ConnectionConfig) error
}

// Ledger reads the channel's blocks from the committer.
//
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/ledger.go -fake-name Ledger . Ledger
type Ledger interface {
	// Height returns the number of blocks in the ledger.
	Height(ctx context.Context) (uint64, error)

	// GetBlockByNumber returns the block at the given number.
	GetBlockByNumber(ctx context.Context, number uint64) (*cb.Block, error)
}

// ChannelConfigMonitor implements the monitor
type ChannelConfigMonitor struct {
	config            *Config
	queryService      QueryService
	membershipService MembershipService
	orderingService   OrderingService
	ledger            Ledger
	configService     config.Network
	network           string
	channel           string

	// State management
	mu           sync.RWMutex
	running      bool
	ctx          context.Context
	cancel       context.CancelFunc
	wg           sync.WaitGroup
	lastVersion  int64
	lastSequence int64
}

// NewChannelConfigMonitor creates a new ChannelConfigMonitor service instance
func NewChannelConfigMonitor(
	config *Config,
	queryService QueryService,
	membershipService MembershipService,
	orderingService OrderingService,
	ledger Ledger,
	configService config.Network,
	network string,
	channel string,
) (*ChannelConfigMonitor, error) {
	if config == nil {
		return nil, errors.New("config cannot be nil")
	}
	if queryService == nil {
		return nil, errors.New("queryService cannot be nil")
	}
	if membershipService == nil {
		return nil, errors.New("membershipService cannot be nil")
	}
	if orderingService == nil {
		return nil, errors.New("orderingService cannot be nil")
	}
	if ledger == nil {
		return nil, errors.New("ledger cannot be nil")
	}
	if configService == nil {
		return nil, errors.New("configService cannot be nil")
	}
	if len(channel) == 0 {
		return nil, errors.New("channel name cannot be empty")
	}

	return &ChannelConfigMonitor{
		config:            config,
		queryService:      queryService,
		membershipService: membershipService,
		orderingService:   orderingService,
		ledger:            ledger,
		configService:     configService,
		network:           network,
		channel:           channel,
		running:           false,
		lastVersion:       -1,
		lastSequence:      -1,
	}, nil
}

// Start begins monitoring for configuration changes
func (m *ChannelConfigMonitor) Start(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.running {
		return errors.New("monitor is already running")
	}

	m.ctx, m.cancel = context.WithCancel(ctx)
	m.running = true

	m.wg.Add(1)
	go m.monitorLoop()

	logger.Debugf("Channel config monitor started for [%s:%s]", m.network, m.channel)
	return nil
}

// Stop halts the monitoring process
func (m *ChannelConfigMonitor) Stop() error {
	m.mu.Lock()
	if !m.running {
		m.mu.Unlock()
		return errors.New("monitor is not running")
	}

	m.cancel()
	m.running = false
	m.mu.Unlock()

	// Wait for the monitoring goroutine to finish
	m.wg.Wait()

	logger.Debugf("Channel config monitor stopped for [%s:%s]", m.network, m.channel)
	return nil
}

// IsRunning returns true if the monitor is currently running
func (m *ChannelConfigMonitor) IsRunning() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.running
}

// monitorLoop is the main monitoring loop that runs in a goroutine
func (m *ChannelConfigMonitor) monitorLoop() {
	defer m.wg.Done()

	ticker := time.NewTicker(m.config.PollInterval)
	defer ticker.Stop()

	logger.Debugf("Monitor loop started for [%s:%s], poll interval: %v",
		m.network, m.channel, m.config.PollInterval)

	// Perform initial check immediately. A check that fails because Stop cancelled it is not
	// an error.
	if err := m.checkAndUpdate(); err != nil && m.ctx.Err() == nil {
		logger.Errorf("Initial config check failed for [%s:%s]: %v", m.network, m.channel, err)
	}

	for {
		select {
		case <-m.ctx.Done():
			logger.Debugf("Monitor loop stopping for [%s:%s]: context cancelled", m.network, m.channel)
			return
		case <-ticker.C:
			if err := m.checkAndUpdate(); err != nil && m.ctx.Err() == nil {
				logger.Errorf("Config check failed for [%s:%s]: %v", m.network, m.channel, err)
			}
		}
	}
}

// checkAndUpdate checks for configuration changes and applies updates if needed
func (m *ChannelConfigMonitor) checkAndUpdate() error {
	logger.Debugf("Checking for config updates on [%s:%s]", m.network, m.channel)

	// Wrap the operation with retry logic
	return m.retryWithBackoff(func() error {
		// Query for the latest configuration transaction
		configInfo, err := m.queryService.GetConfigTransaction(m.ctx)
		if err != nil {
			return errors.Wrap(err, "failed to get config transaction")
		}

		if configInfo == nil || configInfo.Envelope == nil {
			return errors.New("received nil config transaction info")
		}

		// configInfo.Version is a plain, out-of-band counter set unilaterally
		// by the remote committer -- it is not derived from, or bound to, the
		// envelope content served alongside it. Trusting it in isolation lets
		// a malicious/compromised committer suppress a genuinely new config
		// indefinitely simply by reporting a stale Version. Cross-validate it
		// against the config sequence number embedded in the envelope's own
		// content: an attacker cannot suppress detection by lying about
		// Version alone while still serving an envelope whose real,
		// signed-content sequence has actually advanced.
		sequence, seqErr := extractConfigSequence(configInfo.Envelope)
		if seqErr != nil {
			logger.Warnf("Failed to extract config sequence from envelope for [%s:%s]: %v", m.network, m.channel, seqErr)
		}

		isNewVersion := int64(configInfo.Version) > m.lastVersion
		isNewSequence := seqErr == nil && int64(sequence) > m.lastSequence

		// Check if this is a new configuration
		if !isNewVersion && !isNewSequence {
			logger.Debugf("No new config for [%s:%s], current version: %d, sequence: %d", m.network, m.channel, m.lastVersion, m.lastSequence)
			return nil
		}

		logger.Debugf("New config detected for [%s:%s], version: %d -> %d, sequence: %d -> %d",
			m.network, m.channel, m.lastVersion, configInfo.Version, m.lastSequence, sequence)

		// Membership validates a configuration against its predecessor only, so
		// configurations committed between two polls are applied one by one.
		if seqErr == nil && m.lastSequence >= 0 && int64(sequence) > m.lastSequence+1 {
			if err := m.catchUp(sequence); err != nil {
				return errors.Wrap(err, "failed to catch up on skipped config updates")
			}
		} else {
			if err := m.applyConfigUpdate(configInfo.Envelope); err != nil {
				return errors.Wrap(err, "failed to apply config update")
			}
			if seqErr == nil {
				m.lastSequence = int64(sequence)
			}
		}
		m.lastVersion = int64(configInfo.Version)
		logger.Debugf("Config update applied successfully for [%s:%s], new version: %d",
			m.network, m.channel, configInfo.Version)

		return nil
	})
}

// extractConfigSequence extracts the config sequence number embedded in the
// envelope's own content (Config.Sequence). Unlike the Version field reported
// alongside a ConfigTransactionInfo, this value is derived from the envelope
// itself, so it can be used to cross-validate that out-of-band report -- see
// checkAndUpdate.
func extractConfigSequence(env *cb.Envelope) (uint64, error) {
	payload, err := protoutil.UnmarshalPayload(env.Payload)
	if err != nil {
		return 0, errors.Wrap(err, "failed to unmarshal payload")
	}

	configEnvelope, err := protoutil.UnmarshalConfigEnvelope(payload.Data)
	if err != nil {
		return 0, errors.Wrap(err, "failed to unmarshal config envelope")
	}

	return configEnvelope.GetConfig().GetSequence(), nil
}

// maxCatchUp is the number of configurations one catch-up may walk through.
// The ledger height and the reported sequence both come from the committer, so
// neither bounds the walk. A running node misses only the few updates committed
// between two polls; one further behind loads the latest configuration when it
// restarts.
const maxCatchUp = 100

// catchUp applies, oldest first, the configurations committed after
// lastSequence up to sequence target, reading them from the ledger: every
// block's last config index names the block holding the configuration in force
// at it. It fails if the ledger does not yet hold the configuration at sequence
// target, after applying those it does hold. Each call reads the height and the
// blocks from whichever committer is healthy, so committers at different
// heights can make a read fail; the retry of the check covers that.
func (m *ChannelConfigMonitor) catchUp(target uint64) error {
	next, err := m.ledger.Height(m.ctx)
	if err != nil {
		return errors.Wrap(err, "failed to get ledger height")
	}

	var envs []*cb.Envelope
	var seqs []int64
	var prev uint64 // sequence of the config visited before, 0 before the first
	for steps := 0; next > 0; steps++ {
		if steps == maxCatchUp+1 {
			return errors.Errorf("more than [%d] config updates to catch up on; restart the node to load the latest configuration", maxCatchUp)
		}
		blk, err := m.ledger.GetBlockByNumber(m.ctx, next-1)
		if err != nil {
			return err
		}
		idx, err := lastConfigIndex(blk)
		if err != nil {
			return errors.Wrapf(err, "failed to get last config index of block [%d]", next-1)
		}
		// idx < next ends the walk at block 0 at the latest.
		if idx >= next {
			return errors.Errorf("block [%d] names config block [%d], which is not before it", next-1, idx)
		}
		if idx != next-1 {
			if blk, err = m.ledger.GetBlockByNumber(m.ctx, idx); err != nil {
				return err
			}
		}
		env, err := protoutil.ExtractEnvelope(blk, 0)
		if err != nil {
			return errors.Wrapf(err, "failed to get config transaction of block [%d]", idx)
		}
		seq, err := extractConfigSequence(env)
		if err != nil {
			return errors.Wrapf(err, "failed to get config sequence of block [%d]", idx)
		}
		// A real chain drops by exactly one per config.
		if prev != 0 && seq+1 != prev {
			return errors.Errorf("config block [%d] has sequence [%d], expected [%d]", idx, seq, prev-1)
		}
		prev = seq
		if int64(seq) <= m.lastSequence {
			break
		}
		// A config the query service does not report yet is left for the poll
		// that does, so the version recorded below matches the sequence.
		if seq <= target {
			envs = append(envs, env)
			seqs = append(seqs, int64(seq))
		}
		next = idx
	}

	for i, env := range slices.Backward(envs) {
		if err := m.applyConfigUpdate(env); err != nil {
			return errors.Wrapf(err, "failed to apply config update at sequence [%d]", seqs[i])
		}
		m.lastSequence = seqs[i]
	}
	if m.lastSequence < int64(target) {
		return errors.Errorf("ledger holds config up to sequence [%d], query service reports [%d]", m.lastSequence, target)
	}
	return nil
}

// lastConfigIndex returns the number of the block holding the configuration in
// force at blk, read from its signatures metadata.
func lastConfigIndex(blk *cb.Block) (uint64, error) {
	md := blk.GetMetadata().GetMetadata()
	if len(md) <= int(cb.BlockMetadataIndex_SIGNATURES) {
		return 0, errors.New("block has no signatures metadata")
	}
	m := &cb.Metadata{}
	if err := proto.Unmarshal(md[cb.BlockMetadataIndex_SIGNATURES], m); err != nil {
		return 0, errors.Wrap(err, "failed to unmarshal signatures metadata")
	}
	obm := &cb.OrdererBlockMetadata{}
	if err := proto.Unmarshal(m.GetValue(), obm); err != nil {
		return 0, errors.Wrap(err, "failed to unmarshal orderer block metadata")
	}
	if obm.GetLastConfig() == nil {
		return 0, errors.New("block metadata names no last config block")
	}
	return obm.GetLastConfig().GetIndex(), nil
}

// applyConfigUpdate applies the configuration update to membership and ordering services
// applyConfigUpdate validates envelope, configures the ordering service with its
// orderer configuration, and installs it in the membership service only if both
// succeed, so a refused update leaves both on the configuration in force and the
// next poll tries it again.
func (m *ChannelConfigMonitor) applyConfigUpdate(envelope *cb.Envelope) error {
	err := m.membershipService.UpdateWith(envelope, m.configService, func(consensusType string, orderers []*grpcconn.ConnectionConfig) error {
		if err := m.orderingService.Configure(consensusType, orderers); err != nil {
			return err
		}
		logger.Debugf("Ordering service updated for [%s:%s], consensus: %s, orderers: %d",
			m.network, m.channel, consensusType, len(orderers))
		return nil
	})
	if err != nil {
		return errors.Wrap(err, "failed to apply config update")
	}
	logger.Debugf("Membership service updated for [%s:%s]", m.network, m.channel)
	return nil
}

// retryWithBackoff executes the given operation with exponential backoff retry logic
func (m *ChannelConfigMonitor) retryWithBackoff(operation func() error) error {
	var lastErr error
	delay := m.config.InitialRetryDelay

	for attempt := 0; attempt <= m.config.MaxRetries; attempt++ {
		// Check if context is cancelled before attempting
		select {
		case <-m.ctx.Done():
			return errors.New("operation cancelled")
		default:
		}

		// Execute the operation
		err := operation()
		if err == nil {
			return nil
		}

		lastErr = err

		// If this was the last attempt, or Stop cancelled it, return the error
		if attempt == m.config.MaxRetries || m.ctx.Err() != nil {
			break
		}

		// Log the retry attempt
		logger.Warnf("Operation failed for [%s:%s] (attempt %d/%d): %v, retrying in %v",
			m.network, m.channel, attempt+1, m.config.MaxRetries+1, err, delay)

		// Wait before retrying, respecting context cancellation
		select {
		case <-m.ctx.Done():
			return errors.New("operation cancelled during retry")
		case <-time.After(delay):
		}

		// Calculate next delay with exponential backoff
		delay *= 2
		if delay > m.config.MaxRetryDelay {
			delay = m.config.MaxRetryDelay
		}
	}

	return errors.Wrapf(lastErr, "operation failed after %d attempts", m.config.MaxRetries+1)
}
