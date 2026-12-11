/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/internal/nonce"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

type Factory struct {
	fns driver.FabricNetworkService
}

func NewFactory(fns driver.FabricNetworkService) *Factory {
	return &Factory{fns: fns}
}

// NewTransaction returns a Chaguar transaction on spec.Channel with spec.Nonce (a random one
// if empty) and spec.Creator. An empty spec.TxID is derived from the nonce and creator as
// Manager.ComputeTxID does, unless the creator is empty too, as for a transaction that then
// takes its txID from the bytes it is decoded from.
func (f *Factory) NewTransaction(_ context.Context, spec driver.TransactionSpec) (driver.Transaction, error) {
	ch, err := f.fns.Channel(spec.Channel)
	if err != nil {
		return nil, err
	}

	txNonce, creator, txID, channelName := spec.Nonce, spec.Creator, spec.TxID, spec.Channel

	if len(txNonce) == 0 {
		txNonce, err = nonce.Random()
		if err != nil {
			return nil, err
		}
	}
	if len(txID) == 0 && len(creator) != 0 {
		txID, err = computeTxID(ch, txNonce, creator)
		if err != nil {
			return nil, errors.Wrap(err, "compute txID")
		}
	}

	return &Transaction{
		fns:        f.fns,
		channel:    ch,
		TCreator:   creator,
		TNonce:     txNonce,
		TTxID:      txID,
		TNetwork:   f.fns.Name(),
		TChannel:   channelName,
		TTransient: map[string][]byte{},
		// TODO: we need the correct values here
		// TODO: we need a mapper that link between classic strings to new sc namespace
		// TODO: fix the relevant unit test
		TChaincodeVersion: "1",
		TChaincode:        "iou",
	}, nil
}
