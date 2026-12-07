/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"context"

	ftransaction "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/transaction"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type Factory struct {
	fns driver.FabricNetworkService
}

func NewFactory(fns driver.FabricNetworkService) *Factory {
	return &Factory{fns: fns}
}

// NewTransaction returns a Chaguar transaction on channelName with nonce (a random one if
// empty) and creator. An empty txID is derived from nonce and creator as Manager.ComputeTxID
// does, unless creator is empty too, as for a transaction that then takes its txID from
// the bytes it is decoded from.
func (e *Factory) NewTransaction(ctx context.Context, channelName string, nonce, creator []byte, txID dbdriver.TxID, _ []byte) (driver.Transaction, error) {
	ch, err := e.fns.Channel(channelName)
	if err != nil {
		return nil, err
	}

	if len(nonce) == 0 {
		nonce, err = ftransaction.GetRandomNonce()
		if err != nil {
			return nil, err
		}
	}
	if len(txID) == 0 && len(creator) != 0 {
		txID, err = computeTxID(ch, nonce, creator)
		if err != nil {
			return nil, errors.Wrap(err, "compute txID")
		}
	}

	return &Transaction{
		ctx:        ctx,
		fns:        e.fns,
		channel:    ch,
		TCreator:   creator,
		TNonce:     nonce,
		TTxID:      txID,
		TNetwork:   e.fns.Name(),
		TChannel:   channelName,
		TTransient: map[string][]byte{},
		// TODO: we need the correct values here
		// TODO: we need a mapper that link between classic strings to new sc namespace
		// TODO: fix the relevant unit test
		TChaincodeVersion: "1",
		TChaincode:        "iou",
	}, nil
}
