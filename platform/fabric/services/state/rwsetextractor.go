/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// Network gives the RWSetProcessor the channels of a Fabric network.
//
// Implemented by FSC only; methods may be added in minor releases.
type Network interface {
	Channel(name string) (*fabric.Channel, error)
}

// RWSetProcessor is the read-write set processor that, for a transaction whose
// transient data this node stores, copies each write's field mapping from that
// transient data into the write's state metadata; see [RWSetProcessor.Process].
type RWSetProcessor struct {
	network Network
}

// NewRWSetProcessor returns an [RWSetProcessor] that looks up channels in
// network.
func NewRWSetProcessor(network Network) *RWSetProcessor {
	return &RWSetProcessor{network: network}
}

// Process copies, for each write of namespace ns in rws, the field mapping the channel's
// metadata service holds in the transient data of tx into the write's state metadata. It
// does nothing for a transaction the metadata service does not know.
func (r *RWSetProcessor) Process(ctx context.Context, _ driver.Request, tx driver.ProcessTransaction, rws *fabric.RWSet, ns string) error {
	txID := tx.ID()

	ch, err := r.network.Channel(tx.Channel())
	if err != nil {
		return errors.Wrapf(err, "failed getting channel [%s]", tx.Channel())
	}

	if !ch.MetadataService().Exists(ctx, txID) {
		logger.Debugf("transaction [%s] is not known to this node, no need to extract state information", txID)
		return nil
	}

	logger.Debugf("transaction [%s] is known, extract state information", txID)

	logger.Debugf("transaction [%s], parsing writes [%d]", txID, rws.NumWrites(ns))
	for i := 0; i < rws.NumWrites(ns); i++ {
		key, _, err := rws.GetWriteAt(ns, i)
		if err != nil {
			return err
		}
		logger.Debugf("Parsing write key [%s]", key)

		meta, err := rws.GetStateMetadata(ctx, ns, key, driver.FromIntermediate)
		if err != nil {
			return errors.Wrap(err, "failed getting metadata")
		}
		if len(meta) == 0 {
			meta = map[string][]byte{}
		}

		// extract state info from metadata service
		transientMap, err := ch.MetadataService().LoadTransient(ctx, txID)
		if err != nil {
			return err
		}
		k, err := fieldMappingKey(ns, key)
		if err != nil {
			return errors.Wrapf(err, "failed creating mapping key for [%s:%s]", ns, key)
		}
		if len(transientMap[k]) == 0 {
			continue
		}
		meta[k] = transientMap[k]

		logger.Debugf("Set metadata for key [%s][%s]", key, logging.SHA256Base64(meta[k]))
		err = rws.SetStateMetadata(ctx, ns, key, meta)
		if err != nil {
			return err
		}
	}
	logger.Debugf("transaction [%s], parsing writes [%d] done", txID, rws.NumWrites(ns))

	return nil
}
