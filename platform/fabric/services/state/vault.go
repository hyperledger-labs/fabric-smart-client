/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// ErrNotFound is returned by Vault.GetState when the key has no value. A failed
// read returns a different error; use errors.Is to tell them apart.
var ErrNotFound = errors.New("state not found")

// Vault models a container of states
//
// Implemented by FSC only; methods may be added in minor releases.
type Vault interface {
	// GetState loads the state stored under key in namespace into the passed state reference,
	// with SetFromBytes if it is a [State] and as JSON otherwise. It decodes the value as the
	// ledger stores it and restores no preimage: a state written with [WithHashHiding] is
	// stored as its digest, and fields tagged state:"hash" hold their hashes. It returns
	// ErrNotFound when the key has no value.
	GetState(ctx context.Context, namespace driver.Namespace, key driver.PKey, state any) error

	// GetStateCertification returns a serialized transaction that reads and rewrites the value stored
	// at [namespace, key], endorsed with this node's default identity to attest that value.
	GetStateCertification(ctx context.Context, namespace driver.Namespace, key driver.PKey) ([]byte, error)
}

// VaultProvider hands out the vault of a network and channel, built on the first call and shared
// afterwards.
//
// Implemented by FSC only; methods may be added in minor releases.
type VaultProvider interface {
	// Vault returns the world state of the passed network and channel.
	Vault(network, channel string) (Vault, error)
}
