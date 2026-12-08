/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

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

func (m TransientMap) GetState(key fdriver.PKey, state any) error {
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
	fdriver.RWSet
}

func NewRWSet(rws fdriver.RWSet) *RWSet {
	return &RWSet{RWSet: rws}
}

// KeyExist returns true if a key exist in the rwset otherwise false. It reads the values of
// the rwset's reads in ns under ctx.
func (r *RWSet) KeyExist(ctx context.Context, key, ns string) (bool, error) {
	for i := 0; i < r.NumReads(ns); i++ {
		keyRead, _, err := r.GetReadAt(ctx, ns, i)
		if err != nil {
			return false, errors.WithMessagef(err, "Error reading key at [%d]", i)
		}
		if strings.Contains(keyRead, key) {
			return true, nil
		}
	}
	return false, nil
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
	vault              fdriver.Vault
	transactionService fdriver.EndorserTransactionService
	envelopeService    fdriver.EnvelopeService
	metadataService    fdriver.MetadataService
}

func newVault(ch fdriver.Channel) *Vault {
	return &Vault{
		vault:              ch.Vault(),
		transactionService: ch.TransactionService(),
		envelopeService:    ch.EnvelopeService(),
		metadataService:    ch.MetadataService(),
	}
}

func (c *Vault) NewQueryExecutor(ctx context.Context) (fdriver.QueryExecutor, error) {
	return c.vault.NewQueryExecutor(ctx)
}

func (c *Vault) Status(ctx context.Context, id fdriver.TxID) (fdriver.ValidationCode, string, error) {
	return c.vault.Status(ctx, id)
}

// NewRWSet returns a RWSet for this ledger.
// A client may obtain more than one such simulator; they are made unique
// by way of the supplied txid
func (c *Vault) NewRWSet(ctx context.Context, txID fdriver.TxID) (*RWSet, error) {
	rws, err := c.vault.NewRWSet(ctx, txID)
	if err != nil {
		return nil, err
	}
	return &RWSet{RWSet: rws}, nil
}

// NewRWSetFromBytes returns a RWSet for this ledger whose content is unmarshalled
// from the passed bytes.
// A client may obtain more than one such simulator; they are made unique
// by way of the supplied txid
func (c *Vault) NewRWSetFromBytes(ctx context.Context, txid fdriver.TxID, rwset []byte) (*RWSet, error) {
	rws, err := c.vault.NewRWSetFromBytes(ctx, txid, rwset)
	if err != nil {
		return nil, err
	}
	return &RWSet{RWSet: rws}, nil
}

// InspectRWSet returns an ephemeral RWSet for this ledger whose content is unmarshalled
// from the passed bytes.
// If namespaces is not empty, the returned RWSet will be filtered by the passed namespaces
func (c *Vault) InspectRWSet(ctx context.Context, rwset []byte, namespaces ...fdriver.Namespace) (*RWSet, error) {
	rws, err := c.vault.InspectRWSet(ctx, rwset, namespaces...)
	if err != nil {
		return nil, err
	}
	return &RWSet{RWSet: rws}, nil
}

func (c *Vault) StoreEnvelope(ctx context.Context, id fdriver.TxID, env []byte) error {
	return c.envelopeService.StoreEnvelope(ctx, id, env)
}

func (c *Vault) StoreTransaction(ctx context.Context, id fdriver.TxID, raw []byte) error {
	return c.transactionService.StoreTransaction(ctx, id, raw)
}

func (c *Vault) StoreTransient(ctx context.Context, id fdriver.TxID, tm TransientMap) error {
	return c.metadataService.StoreTransient(ctx, id, fdriver.TransientMap(tm))
}
