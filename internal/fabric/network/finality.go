/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package network

import (
	"context"
	"time"

	ab "github.com/hyperledger/fabric-protos-go-apiv2/orderer"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/delivery"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/peerclient"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

type peerClientProvider interface {
	PeerClient(cc grpcconn.ConnectionConfig) (peerclient.PeerClient, error)
}

type deliveryFinality struct {
	Logger                 logging.Logger
	Channel                string
	ConfigService          driver.ConfigService
	PeerClients            peerClientProvider
	DefaultSigningIdentity view.SerializableSigner
	WaitForEventTimeout    time.Duration
	useFiltered            bool
}

func newDeliveryFinality(
	logger logging.Logger,
	channel string,
	configService driver.ConfigService,
	peerClients peerClientProvider,
	defaultSigningIdentity view.SerializableSigner,
	waitForEventTimeout time.Duration,
	useFiltered bool,
) (*deliveryFinality, error) {
	if len(channel) == 0 {
		return nil, errors.New("expected a channel, got empty string")
	}

	d := &deliveryFinality{
		Logger:                 logger,
		Channel:                channel,
		ConfigService:          configService,
		PeerClients:            peerClients,
		DefaultSigningIdentity: defaultSigningIdentity,
		WaitForEventTimeout:    waitForEventTimeout,
		useFiltered:            useFiltered,
	}

	return d, nil
}

// IsFinal probes a peer configured for finality for the given transaction,
// returning an error if no peer is configured for that role.
//
// ctx bounds the whole probe: WaitForEventTimeout applies as a ceiling on top of
// it, so an earlier caller deadline wins.
func (f *deliveryFinality) IsFinal(ctx context.Context, txID string) error {
	f.Logger.Debugf("remote checking if transaction [%s] is final in channel [%s]", txID, f.Channel)
	var eventCh chan delivery.TxEvent
	var cancelFunc context.CancelFunc

	peerConnConf := f.ConfigService.PickPeer(driver.PeerForFinality)
	if peerConnConf == nil {
		return errors.New("no peer configured for finality")
	}
	address := peerConnConf.Address

	client, err := f.PeerClients.PeerClient(*peerConnConf)
	if err != nil {
		return errors.WithMessagef(err, "failed creating peer client for address [%s]", address)
	}
	defer client.Close()

	deliverClient, err := delivery.NewDeliverClient(client)
	if err != nil {
		return errors.WithMessagef(err, "failed creating deliver client for address [%s]", address)
	}

	ctx, cancelFunc = context.WithTimeout(ctx, f.WaitForEventTimeout)
	defer cancelFunc()
	var deliverStream delivery.DeliverFiltered
	if f.useFiltered {
		deliverStream, err = deliverClient.NewDeliverFiltered(ctx)
	} else {
		deliverStream, err = deliverClient.NewDeliver(ctx)
	}
	if err != nil {
		return err
	}

	blockEnvelope, err := delivery.CreateDeliverEnvelope(
		f.Channel,
		f.DefaultSigningIdentity,
		deliverClient.Certificate(),
		&ab.SeekPosition{
			Type: &ab.SeekPosition_Newest{
				Newest: &ab.SeekNewest{},
			},
		},
	)
	if err != nil {
		return err
	}
	err = delivery.DeliverSend(deliverStream, blockEnvelope)
	if err != nil {
		return err
	}
	eventCh = make(chan delivery.TxEvent, 1)
	go func() {
		_ = delivery.DeliverReceive(deliverStream, address, txID, eventCh)
	}()
	committed, _, _, err := delivery.DeliverWaitForResponse(ctx, eventCh, txID)
	if err != nil {
		return err
	}
	if !committed {
		return errors.New("not committed")
	}
	return nil
}
