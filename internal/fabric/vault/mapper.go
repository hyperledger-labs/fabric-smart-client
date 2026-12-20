/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset"
	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type VersionBuilder interface {
	VersionedValues(rws *rwset.ReadWriteSet, ns vstore.Namespace, writes rwset.NamespaceWrites, block driver.BlockNum, indexInBloc driver.TxNum) (map[vstore.PKey]driver.VaultValue, error)
	VersionedMetaValues(rws *rwset.ReadWriteSet, ns vstore.Namespace, writes rwset.KeyedMetaWrites, block driver.BlockNum, indexInBloc driver.TxNum) (map[vstore.PKey]fstore.VaultMetadataValue, error)
}

type rwSetMapper struct {
	logger logging.Logger
	vb     VersionBuilder
}

// mapTxWrites returns the versioned writes and metadata writes of each input,
// one entry per transaction, in the order of inputs.
func (m *rwSetMapper) mapTxWrites(inputs []commitInput) ([]fstore.TxWrites, error) {
	txs := make([]fstore.TxWrites, len(inputs))
	for i, input := range inputs {
		m.logger.Debugf("input [%d] has [%d] writes", i, len(input.rws.Writes))
		txs[i] = fstore.TxWrites{
			TxID:       input.txID,
			Writes:     make(fstore.VaultWrites, len(input.rws.Writes)),
			MetaWrites: make(fstore.VaultMetaWrites, len(input.rws.MetaWrites)),
		}
		for ns, ws := range input.rws.Writes {
			vals, err := m.vb.VersionedValues(input.rws, ns, ws, input.block, input.indexInBloc)
			if err != nil {
				return nil, errors.Wrapf(err, "failed to parse writes for txid %s", input.txID)
			}
			txs[i].Writes[ns] = vals
		}
		for ns, ws := range input.rws.MetaWrites {
			vals, err := m.vb.VersionedMetaValues(input.rws, ns, ws, input.block, input.indexInBloc)
			if err != nil {
				return nil, errors.Wrapf(err, "failed to parse metadata writes for txid %s", input.txID)
			}
			txs[i].MetaWrites[ns] = vals
		}
	}
	return txs, nil
}
