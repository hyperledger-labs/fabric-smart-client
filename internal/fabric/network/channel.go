/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package network

import (
	"bytes"
	"context"
	"sync"
	"time"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

type CommitterService interface {
	driver.Finality
	driver.Committer
	ReloadConfigTransactions(ctx context.Context) error
	Commit(ctx context.Context, block *cb.Block) error
}

type DeliveryService interface {
	driver.Delivery
	StoppableService
}

type StoppableService interface {
	Stop()
}

type Channel struct {
	ChannelName              string
	FinalityService          driver.Finality
	VaultService             driver.Vault
	ES                       driver.EnvelopeService
	TS                       driver.EndorserTransactionService
	MS                       driver.MetadataService
	DeliveryService          DeliveryService
	RWSetLoaderService       driver.RWSetLoader
	LedgerService            driver.Ledger
	ChannelMembershipService driver.ChannelMembership
	ChaincodeManagerService  driver.ChaincodeManager
	CommitterService         CommitterService
	// Platform is the driver name of the network the channel belongs to; it is
	// the platform of ChannelKey.
	Platform string

	// cancel tears down the context that bounds the lifetime of resources owned by
	// the channel's dependencies (e.g. the ChaincodeManagerService's per-chaincode
	// discovery caches). It is invoked in Close.
	//
	// There is no channel-scoped context flowing from above the
	// NewChannel/ChannelProvider construction path today, so that context is rooted
	// at context.Background() in the provider; if that ever changes, it should
	// derive from the higher-level context instead.
	cancel context.CancelFunc

	keyMu      sync.Mutex
	key        *driver.ChannelKey
	keyErr     error
	keyRetryAt time.Time
	// keyFetch is closed when the read in flight ends; keyCancel cancels it, and
	// keyWaiters counts the callers waiting for it.
	keyFetch   chan struct{}
	keyCancel  context.CancelFunc
	keyWaiters int
}

// Init replays the channel's configuration transactions under ctx.
func (c *Channel) Init(ctx context.Context) error {
	if err := c.CommitterService.ReloadConfigTransactions(ctx); err != nil {
		return errors.WithMessage(err, "failed reloading config transactions")
	}
	return nil
}

func (c *Channel) Name() string {
	return c.ChannelName
}

// channelKeyRetry is how long ChannelKey reports a failed read before reading
// block 0 again, so repeated requests for an unreadable channel do not each query
// the ledger.
const channelKeyRetry = 5 * time.Second

// ChannelKey returns a copy of the key of the channel, reading block 0 from
// LedgerService on first use. Concurrent callers share one read, which carries the
// values of the ctx of the caller that starts it; each caller waits until the read
// ends or its own ctx does. The read is cancelled once every caller waiting for it
// has given up, and the next caller reads again. A failed read is reported to
// callers for channelKeyRetry before block 0 is read again.
func (c *Channel) ChannelKey(ctx context.Context) (*driver.ChannelKey, error) {
	for {
		c.keyMu.Lock()
		switch {
		case c.key != nil:
			key := c.key
			c.keyMu.Unlock()
			return cloneKey(key), nil
		case c.keyErr != nil && time.Now().Before(c.keyRetryAt):
			err := c.keyErr
			c.keyMu.Unlock()
			return nil, err
		}
		if c.keyFetch == nil {
			readCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
			c.keyFetch, c.keyCancel, c.keyWaiters = make(chan struct{}), cancel, 0
			go c.fetchKey(readCtx, c.keyFetch)
		}
		done := c.keyFetch
		c.keyWaiters++
		c.keyMu.Unlock()

		select {
		case <-done:
			// Check the outcome again: a read cancelled because its callers gave up
			// is not recorded, and this caller then starts another.
		case <-ctx.Done():
			c.keyMu.Lock()
			if c.keyFetch == done {
				if c.keyWaiters--; c.keyWaiters == 0 {
					c.keyCancel()
				}
			}
			c.keyMu.Unlock()
			return nil, errors.Wrapf(ctx.Err(), "stopped waiting for block 0 of channel [%s]", c.ChannelName)
		}
	}
}

// fetchKey reads block 0 under ctx, records the key or the failure, and closes done.
// A failure of a read whose ctx was cancelled is not recorded.
func (c *Channel) fetchKey(ctx context.Context, done chan struct{}) {
	key, err := c.readKey(ctx)
	c.keyMu.Lock()
	defer c.keyMu.Unlock()
	switch {
	case err == nil:
		c.key, c.keyErr = key, nil
	case ctx.Err() == nil:
		c.keyErr, c.keyRetryAt = err, time.Now().Add(channelKeyRetry)
	}
	c.keyCancel()
	c.keyFetch, c.keyCancel = nil, nil
	close(done)
}

func (c *Channel) readKey(ctx context.Context) (*driver.ChannelKey, error) {
	b, err := c.LedgerService.GetBlockByNumber(ctx, 0)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed reading block 0 of channel [%s]", c.ChannelName)
	}
	hdr, ok := b.(interface{ GetHeader() *cb.BlockHeader })
	if !ok || hdr.GetHeader() == nil {
		return nil, errors.Errorf("block 0 of channel [%s] has no header", c.ChannelName)
	}
	hash, err := protoutil.BlockHeaderHash(hdr.GetHeader())
	if err != nil {
		return nil, errors.WithMessagef(err, "failed hashing block 0 of channel [%s]", c.ChannelName)
	}
	return &driver.ChannelKey{
		Platform:    c.Platform,
		Channel:     c.ChannelName,
		GenesisHash: hash,
	}, nil
}

func cloneKey(k *driver.ChannelKey) *driver.ChannelKey {
	c := *k
	c.GenesisHash = bytes.Clone(k.GenesisHash)
	return &c
}

func (c *Channel) Close() error {
	c.DeliveryService.Stop()
	// Cancelling is enough to stop the ChaincodeManagerService: its context, and in
	// turn every per-chaincode discovery cache, derives from the one cancel closes.
	if c.cancel != nil {
		c.cancel()
	}
	return c.Vault().Close()
}

func (c *Channel) Vault() driver.Vault {
	return c.VaultService
}

func (c *Channel) Finality() driver.Finality {
	return c.FinalityService
}

func (c *Channel) Ledger() driver.Ledger {
	return c.LedgerService
}

func (c *Channel) Delivery() driver.Delivery {
	return c.DeliveryService
}

func (c *Channel) ChaincodeManager() driver.ChaincodeManager {
	return c.ChaincodeManagerService
}

func (c *Channel) ChannelMembership() driver.ChannelMembership {
	return c.ChannelMembershipService
}

func (c *Channel) RWSetLoader() driver.RWSetLoader {
	return c.RWSetLoaderService
}

func (c *Channel) Committer() driver.Committer {
	return c.CommitterService
}

func (c *Channel) EnvelopeService() driver.EnvelopeService {
	return c.ES
}

func (c *Channel) TransactionService() driver.EndorserTransactionService {
	return c.TS
}

func (c *Channel) MetadataService() driver.MetadataService {
	return c.MS
}
