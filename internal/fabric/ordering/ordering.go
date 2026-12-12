/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ordering

import (
	"context"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/deferred"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

// ComponentOrderer is the component label of the connection-state metrics for orderer connections.
const ComponentOrderer = "orderer"

type ConsensusType = string

const (
	BFT  ConsensusType = "BFT"
	Raft ConsensusType = "etcdraft"
	Solo ConsensusType = "solo"
)

var logger = logging.MustGetLogger()

type Transaction interface {
	Channel() string
	ID() string
	Creator() view.Identity
	Proposal() driver.Proposal
	ProposalResponses() ([]driver.ProposalResponse, error)
	Bytes() ([]byte, error)
	Envelope() (driver.Envelope, error)
}

type TransactionWithEnvelope interface {
	Envelope() *cb.Envelope
}

type BroadcastFnc = func(ctx context.Context, env *cb.Envelope) error

type GetEndorserTransactionServiceFunc = func(channelID string) (driver.EndorserTransactionService, error)

// Service broadcasts envelopes to the ordering service of a network using the
// broadcaster for the consensus type in force.
//
// Which consensus type that is comes from the channel configuration, which is
// loaded asynchronously after the service is built: the committer feeds it to
// MembershipService.Update, reads it back with OrdererConfig, and passes it here
// via Configure.
//
// A service with no broadcaster cannot broadcast, and Broadcast says which of
// the two reasons applies: driver.ErrNotInitialized while the channel
// configuration is still on its way, and driver.ErrConfigRejected once it has
// arrived naming a consensus type this service cannot serve. Only the first is
// worth retrying; the second clears when the channel configuration next names a
// consensus type we have a broadcaster for.
type Service struct {
	GetEndorserTransactionService GetEndorserTransactionServiceFunc
	SigService                    vdriver.SigService
	ConfigService                 config.Network
	Metrics                       *metrics.Metrics

	// Broadcasters holds one broadcaster per supported consensus type. It is
	// populated by NewService and not written afterwards.
	Broadcasters map[ConsensusType]BroadcastFnc

	// broadcaster holds the broadcaster selected by SetConsensusType. It is
	// unexported and reached only through deferred.Holder so that the
	// "always read under the lock" rule cannot be sidestepped, so that the
	// not-yet-selected case reaches the caller as an error rather than as a nil
	// function value, and so that a consensus type we rejected is not reported
	// as one we have not been told about.
	broadcaster *deferred.Holder[BroadcastFnc]
}

func NewService(
	getEndorserTransactionService GetEndorserTransactionServiceFunc,
	sigService vdriver.SigService,
	configService config.Network,
	fabricMetrics *metrics.Metrics,
	services Services,
) *Service {
	s := &Service{
		GetEndorserTransactionService: getEndorserTransactionService,
		SigService:                    sigService,
		Metrics:                       fabricMetrics,
		Broadcasters:                  map[ConsensusType]BroadcastFnc{},
		broadcaster:                   deferred.NewHolder[BroadcastFnc]("network [" + configService.NetworkName() + "] ordering configuration"),
		ConfigService:                 configService,
	}
	s.Broadcasters[BFT] = NewBFTBroadcaster(configService, services, fabricMetrics).Broadcast
	cft := NewCFTBroadcaster(configService, services, fabricMetrics)
	s.Broadcasters[Raft] = cft.Broadcast
	s.Broadcasters[Solo] = cft.Broadcast

	return s
}

func (s *Service) Broadcast(ctx context.Context, blob any) error {
	defer logger.DebugfContext(ctx, "Done broadcasting")
	var env *cb.Envelope
	var err error
	switch b := blob.(type) {
	case Transaction:
		logger.DebugfContext(ctx, "new transaction to broadcast...")
		env, err = s.createFabricEndorseTransactionEnvelope(b)
		if err != nil {
			return err
		}
	case TransactionWithEnvelope:
		logger.DebugfContext(ctx, "new envelope to broadcast (boxed)...")
		env = b.Envelope()
	case *cb.Envelope:
		logger.DebugfContext(ctx, "new envelope to broadcast...")
		env = b
	default:
		return errors.Errorf("invalid blob's type, got [%T]", blob)
	}

	logger.DebugfContext(ctx, "Acquire broadcaster")
	// Deliberately not "cannot broadcast yet": the holder distinguishes waiting
	// for the channel configuration from having rejected the one that arrived,
	// and only the first is a "yet".
	broadcaster, err := s.broadcaster.Get()
	if err != nil {
		return errors.WithMessage(err, "cannot broadcast")
	}

	logger.DebugfContext(ctx, "Broadcast")
	return broadcaster(ctx, env)
}

// SetConsensusType selects the broadcaster for consensusType, and fails if there
// is none for it.
//
// A service already able to broadcast keeps the broadcaster it has, so a channel
// configuration naming a consensus type we cannot serve does not take a working
// service down; the caller learns of the rejection from the error returned here.
// A service not yet able to broadcast records the rejection instead, so that
// Broadcast can report driver.ErrConfigRejected rather than presenting a
// configuration we refused as one we are still waiting for.
func (s *Service) SetConsensusType(consensusType ConsensusType) error {
	logger.Debugf("ordering, setting consensus type to [%s]", consensusType)

	return s.broadcaster.Update(func(BroadcastFnc, bool) (BroadcastFnc, error) {
		broadcaster, ok := s.Broadcasters[consensusType]
		if !ok {
			return nil, errors.Errorf("no broadcaster found for consensus [%s]", consensusType)
		}
		return broadcaster, nil
	})
}

func (s *Service) Configure(consensusType string, orderers []*grpcconn.ConnectionConfig) error {
	if err := s.SetConsensusType(consensusType); err != nil {
		return errors.WithMessage(err, "failed to set consensus type from channel config")
	}
	if err := s.ConfigService.SetConfigOrderers(orderers); err != nil {
		return errors.WithMessage(err, "failed to set orderers")
	}
	return nil
}

func (*Service) createFabricEndorseTransactionEnvelope(tx Transaction) (*cb.Envelope, error) {
	env, err := tx.Envelope()
	if err != nil {
		return nil, errors.Wrapf(err, "failed creating envelope for transaction [%s]", tx.ID())
	}
	raw, err := env.Bytes()
	if err != nil {
		return nil, errors.Wrapf(err, "failed marshalling envelope for transaction [%s]", tx.ID())
	}
	commonEnv := &cb.Envelope{}
	if err := proto.Unmarshal(raw, commonEnv); err != nil {
		return nil, errors.Wrapf(err, "failed unmarshalling envelope for transaction [%s]", tx.ID())
	}
	return commonEnv, nil
}

// defaultConnectionPoolSize is the pool size used when the configuration service reports one
// that is not positive; it matches the default of ordering.connectionPoolSize.
const defaultConnectionPoolSize = 10

// connectionPoolSize returns configService.OrdererConnectionPoolSize, or
// defaultConnectionPoolSize, with a warning, when that is not positive. The configuration
// service of the generic driver rejects such a value when it loads.
func connectionPoolSize(configService config.Network) int {
	n := configService.OrdererConnectionPoolSize()
	if n > 0 {
		return n
	}
	logger.Warnf("invalid ordering.connectionPoolSize [%d], using %d", n, defaultConnectionPoolSize)
	return defaultConnectionPoolSize
}
