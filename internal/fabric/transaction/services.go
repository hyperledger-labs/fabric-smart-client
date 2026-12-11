/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fabricpb"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

var logger = logging.MustGetLogger()

type mds struct {
	metadataKVS storage.MetadataStore
	key         func(driver.TxID) storage.Key
}

func NewMetadataService(metadataKVS storage.MetadataStore, network, channel string) *mds {
	return &mds{metadataKVS: metadataKVS, key: keyMapper(network, channel)}
}

func (m *mds) Exists(ctx context.Context, txid string) bool {
	ok, _ := m.metadataKVS.ExistMetadata(ctx, m.key(txid))
	return ok
}

func (m *mds) StoreTransient(ctx context.Context, txid string, transientMap driver.TransientMap) error {
	return m.metadataKVS.PutMetadata(ctx, m.key(txid), transientMap)
}

func (m *mds) LoadTransient(ctx context.Context, txid string) (driver.TransientMap, error) {
	return m.metadataKVS.GetMetadata(ctx, m.key(txid))
}

// fieldMappingStoreKey encodes (ns, key, valueDigest) into the TxID slot of storage.Key
// so field-mapping entries share the metadata KVS without colliding with real txids.
// The leading NUL-delimited "fieldmap" prefix keeps them disjoint from txid-shaped keys.
func fieldMappingStoreKey(ns, key string, valueDigest []byte) string {
	return "\x00fieldmap\x00" + ns + "\x00" + key + "\x00" + hex.EncodeToString(valueDigest)
}

func (m *mds) PutFieldMapping(ctx context.Context, ns, key string, valueDigest []byte, mapping driver.TransientMap) error {
	return m.metadataKVS.PutMetadata(ctx, m.key(fieldMappingStoreKey(ns, key, valueDigest)), mapping)
}

func (m *mds) GetFieldMapping(ctx context.Context, ns, key string, valueDigest []byte) (driver.TransientMap, error) {
	// A miss is not silent: the store reads no row, gets back nil bytes, and fails
	// unmarshalling them ("unexpected end of JSON input"). Callers must treat an
	// error here as "no mapping" rather than a hard failure. LoadTransient behaves
	// identically on a miss.
	return m.metadataKVS.GetMetadata(ctx, m.key(fieldMappingStoreKey(ns, key, valueDigest)))
}

type envs struct {
	envelopeKVS storage.EnvelopeStore
	key         func(driver.TxID) storage.Key
}

func NewEnvelopeService(envelopeKVS storage.EnvelopeStore, network, channel string) *envs {
	return &envs{envelopeKVS: envelopeKVS, key: keyMapper(network, channel)}
}

func (e *envs) Exists(ctx context.Context, txid string) (bool, error) {
	return e.envelopeKVS.ExistsEnvelope(ctx, e.key(txid))
}

func (e *envs) StoreEnvelope(ctx context.Context, txID string, env []byte) error {
	return e.envelopeKVS.PutEnvelope(ctx, e.key(txID), env)
}

func (e *envs) LoadEnvelope(ctx context.Context, txid string) ([]byte, error) {
	return e.envelopeKVS.GetEnvelope(ctx, e.key(txid))
}

type ets struct {
	endorseTxKVS storage.EndorseTxStore
	key          func(driver.TxID) storage.Key
}

func NewEndorseTransactionService(endorseTxKVS storage.EndorseTxStore, network, channel string) *ets {
	return &ets{endorseTxKVS: endorseTxKVS, key: keyMapper(network, channel)}
}

func (e *ets) Exists(ctx context.Context, txid string) bool {
	ok, _ := e.endorseTxKVS.ExistsEndorseTx(ctx, e.key(txid))
	return ok
}

// StoreTransaction stores raw, a serialized endorsed transaction, under txid.
// If txid already holds a record, it keeps the stored one and returns nil when
// both are endorsements of the same proposal with the same results (see
// [sameEndorsement]), and an error wrapping [vstore.ErrConflict] otherwise.
func (e *ets) StoreTransaction(ctx context.Context, txid string, raw []byte) error {
	err := e.endorseTxKVS.PutEndorseTx(ctx, e.key(txid), raw)
	if !errors.Is(err, vstore.ErrConflict) {
		return err
	}
	stored, getErr := e.endorseTxKVS.GetEndorseTx(ctx, e.key(txid))
	if getErr != nil {
		return errors.WithMessagef(getErr, "failed reading stored transaction [%s]", txid)
	}
	if sameEndorsement(stored, raw) {
		return nil
	}
	return err
}

// endorsement holds the fields of a serialized transaction that identify what
// was endorsed. Fabric and Chaguar transactions both serialize them as JSON
// under these names; Fabric wraps the transaction in a [SerializedTransaction],
// whose Raw holds it. A record stored as a TransactionEnvelope is converted to
// this JSON first, so JSON and envelope records of one endorsement compare equal.
type endorsement struct {
	Raw             []byte
	TSignedProposal *struct {
		ProposalBytes []byte `json:"proposal_bytes"`
		Signature     []byte `json:"signature"`
	}
	TProposalResponses []struct{ Payload []byte }
}

// sameEndorsement reports whether a and b, two serialized transactions, carry
// the same signed proposal and responses that all endorse the same payload.
// The payload holds the proposal hash and the results, while the endorser
// signatures, which differ on every signing, sit outside it. The records may
// hold different numbers of responses, as when a node endorses the same
// transaction with a second identity. A record that does not decode, has no
// signed proposal or no response is never the same as another.
func sameEndorsement(a, b []byte) bool {
	ea, ok := decodeEndorsement(a)
	if !ok {
		return false
	}
	eb, ok := decodeEndorsement(b)
	if !ok ||
		!bytes.Equal(ea.TSignedProposal.ProposalBytes, eb.TSignedProposal.ProposalBytes) ||
		!bytes.Equal(ea.TSignedProposal.Signature, eb.TSignedProposal.Signature) {
		return false
	}
	payload := ea.TProposalResponses[0].Payload
	for _, r := range append(ea.TProposalResponses, eb.TProposalResponses...) {
		if !bytes.Equal(r.Payload, payload) {
			return false
		}
	}
	return true
}

func decodeEndorsement(raw []byte) (endorsement, bool) {
	var e endorsement
	raw, err := fabricpb.JSONFor(raw, "")
	if err != nil {
		return e, false
	}
	if err := json.Unmarshal(raw, &e); err != nil {
		return e, false
	}
	if e.Raw != nil {
		inner := e.Raw
		e = endorsement{}
		if err := json.Unmarshal(inner, &e); err != nil {
			return e, false
		}
	}
	return e, e.TSignedProposal != nil && len(e.TSignedProposal.ProposalBytes) > 0 && len(e.TProposalResponses) > 0
}

func (e *ets) LoadTransaction(ctx context.Context, txid string) ([]byte, error) {
	return e.endorseTxKVS.GetEndorseTx(ctx, e.key(txid))
}

func keyMapper(network, channel string) func(txID driver.TxID) storage.Key {
	return func(txID driver.TxID) storage.Key {
		return storage.Key{Network: network, Channel: channel, TxID: txID}
	}
}
