/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

type contractMetaHandler struct{}

func (*contractMetaHandler) StoreMeta(ctx context.Context, ns *Namespace, _ any, namespace, key string, options *addOutputOptions) error {
	if len(options.contract) == 0 {
		return nil
	}

	// update meta
	rws, err := ns.RWSet(ctx)
	if err != nil {
		return errors.Wrap(err, "failed getting rw set")
	}

	meta, err := rws.GetStateMetadata(ctx, namespace, key, driver.FromIntermediate)
	if err != nil {
		return errors.Wrap(err, "failed getting metadata")
	}
	if len(meta) == 0 {
		meta = map[string][]byte{}
	}
	meta["contract"] = []byte(options.contract)
	err = rws.SetStateMetadata(ctx, namespace, key, meta)
	if err != nil {
		return errors.Wrap(err, "failed setting contract")
	}
	return nil
}
