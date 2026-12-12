/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"
	"encoding/json"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// TransientMap holds the transient data of a transaction. It has the same
// underlying type as driver.TransientMap and adds the helpers below, which the
// driver contract does not need; convert between the two directly.
type TransientMap map[string][]byte

func (m TransientMap) Set(key string, raw []byte) error {
	m[key] = raw

	return nil
}

func (m TransientMap) Get(id string) []byte {
	return m[id]
}

func (m TransientMap) IsEmpty() bool {
	return len(m) == 0
}

func (m TransientMap) Exists(key string) bool {
	_, ok := m[key]
	return ok
}

func (m TransientMap) SetState(key string, state any) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	m[key] = raw

	return nil
}

func (m TransientMap) GetState(key string, state any) error {
	value, ok := m[key]
	if !ok {
		return errors.Errorf("transient map key [%s] does not exists", key)
	}
	if len(value) == 0 {
		return errors.Errorf("transient map key [%s] is empty", key)
	}

	return json.Unmarshal(value, state)
}

type RWSet struct {
	driver.RWSet
}

// NewRWSet wraps rws, a read-write set of the driver, for SDKs and tests built on
// FSC.
func NewRWSet(rws driver.RWSet) *RWSet {
	return &RWSet{RWSet: rws}
}

// Equals returns nil if rws, a [*RWSet], holds the same reads, writes and
// metadata writes as r, restricted to the namespaces nss when given. Otherwise
// the error names the first namespace or key that differs, never a value.
func (r *RWSet) Equals(rws any, nss ...string) error {
	rw, ok := rws.(*RWSet)
	if !ok {
		return errors.Errorf("expected instance of *RWSet, got [%T]", rws)
	}
	return r.RWSet.Equals(rw.RWSet, nss...)
}

// Vault models a key-value store that can be updated by committing rwsets
type Vault struct {
	vault              driver.Vault
	transactionService driver.EndorserTransactionService
	envelopeService    driver.EnvelopeService
	metadataService    driver.MetadataService
}

func newVault(ch driver.Channel) *Vault {
	return &Vault{
		vault:              ch.Vault(),
		transactionService: ch.TransactionService(),
		envelopeService:    ch.EnvelopeService(),
		metadataService:    ch.MetadataService(),
	}
}

// NewQueryExecutor returns a [driver.QueryExecutor] that reads the committed state of
// the vault. Call its Done method when finished. On Fabric the executor holds the
// vault's lock from its first read until Done, so commits wait for it: call Done
// promptly, and do not wait for finality while holding one. On Chaguar it reads the
// committer's state by key only.
func (v *Vault) NewQueryExecutor(ctx context.Context) (driver.QueryExecutor, error) {
	return v.vault.NewQueryExecutor(ctx)
}

// Status returns the validation code of the transaction id and its message, and
// [driver.Unknown] for a transaction the vault does not know.
func (v *Vault) Status(ctx context.Context, id string) (driver.ValidationCode, string, error) {
	return v.vault.Status(ctx, id)
}

// NewRWSet returns a RWSet for this ledger.
// A client may obtain more than one such simulator; they are made unique
// by way of the supplied txid
func (v *Vault) NewRWSet(ctx context.Context, txID string) (*RWSet, error) {
	rws, err := v.vault.NewRWSet(ctx, txID)
	if err != nil {
		return nil, err
	}
	return &RWSet{RWSet: rws}, nil
}

// NewRWSetFromBytes returns a RWSet for this ledger whose content is unmarshalled
// from the passed bytes.
// A client may obtain more than one such simulator; they are made unique
// by way of the supplied txid
func (v *Vault) NewRWSetFromBytes(ctx context.Context, txid string, rwset []byte) (*RWSet, error) {
	rws, err := v.vault.NewRWSetFromBytes(ctx, txid, rwset)
	if err != nil {
		return nil, err
	}
	return &RWSet{RWSet: rws}, nil
}

// InspectRWSet returns an ephemeral RWSet for this ledger whose content is unmarshalled
// from the passed bytes.
// If namespaces is not empty, the returned RWSet will be filtered by the passed namespaces
func (v *Vault) InspectRWSet(ctx context.Context, rwset []byte, namespaces ...string) (*RWSet, error) {
	rws, err := v.vault.InspectRWSet(ctx, rwset, namespaces...)
	if err != nil {
		return nil, err
	}
	return &RWSet{RWSet: rws}, nil
}

func (v *Vault) StoreEnvelope(ctx context.Context, id string, env []byte) error {
	return v.envelopeService.StoreEnvelope(ctx, id, env)
}

func (v *Vault) StoreTransaction(ctx context.Context, id string, raw []byte) error {
	return v.transactionService.StoreTransaction(ctx, id, raw)
}

func (v *Vault) StoreTransient(ctx context.Context, id string, tm TransientMap) error {
	return v.metadataService.StoreTransient(ctx, id, driver.TransientMap(tm))
}
