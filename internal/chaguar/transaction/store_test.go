/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fabricpb"
	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/memory"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/transaction"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/storagetest"
)

// ecdsaSerializableSigner signs with a P-256 key. ECDSA signatures are
// randomized, so two signatures over the same message differ.
type ecdsaSerializableSigner struct {
	key     *ecdsa.PrivateKey
	creator []byte
}

func (s *ecdsaSerializableSigner) Sign(message []byte) ([]byte, error) {
	digest := sha256.Sum256(message)
	return ecdsa.SignASN1(rand.Reader, s.key, digest[:])
}

func (s *ecdsaSerializableSigner) Serialize() ([]byte, error) { return s.creator, nil }

// TestEndorseTransactionServiceStoresChaguarTransactions stores Chaguar
// transactions, which are serialized without a SerializedTransaction wrapper,
// endorsed with a real ECDSA key under one txID. Two endorsements of the same
// signed proposal and read-write set differ in their signatures and are the
// same record; a different read-write set conflicts.
func TestEndorseTransactionServiceStoresChaguarTransactions(t *testing.T) {
	t.Parallel()

	_, creator := mustSerializedIdentityWithRealCert(t, "Org1MSP")
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	signer := &ecdsaSerializableSigner{key: key, creator: creator}

	// The signed proposal is generated once and shared by every record.
	base := &Transaction{
		TTxID: "tx1", TNonce: []byte("nonce"), TCreator: creator,
		TChannel: "channel1", TChaincode: "cc", TFunction: "invoke", channel: endorsingChannel(),
	}
	require.NoError(t, base.EndorseWithSigner(t.Context(), creator, signer))
	endorse := func(value string) []byte {
		t.Helper()
		rws := &fdrivermock.RWSet{}
		rws.BytesReturns(mustRawTx(t, sampleTx("ns1", "key1", value)), nil)
		tx := &Transaction{
			TTxID: base.TTxID, TNonce: base.TNonce, TCreator: base.TCreator,
			TChannel: base.TChannel, TChaincode: base.TChaincode, TFunction: base.TFunction,
			TSignedProposal: base.TSignedProposal, signedProposal: base.signedProposal,
			channel: endorsingChannel(), rwSetHandle: rws,
		}
		require.NoError(t, tx.EndorseWithSigner(t.Context(), creator, signer))
		require.Len(t, tx.TProposalResponses, 1)
		raw, err := tx.Bytes()
		require.NoError(t, err)
		return raw
	}

	first, retry := endorse("v1"), endorse("v1")
	require.NotEqual(t, first, retry, "the two endorsements carry different signatures")

	cp := storagetest.MockTypeConfig(memory.Persistence, struct{}{})
	store, err := storage.NewEndorseTxStore(t.Context(), cp, multiplexed.NewDriver(cp, memory.NewNamedDriver(sqlite.NewDBProvider())), strings.ReplaceAll(t.Name(), "_", "-"))
	require.NoError(t, err)
	ets := transaction.NewEndorseTransactionService(store, "network", "channel")
	ctx := t.Context()
	// The in-memory database is shared by every test in the process and by
	// repeated runs (-count), so the key is unique to this run.
	txID := "tx1-" + rand.Text()

	require.NoError(t, ets.StoreTransaction(ctx, txID, first))
	require.NoError(t, ets.StoreTransaction(ctx, txID, retry), "a re-signed endorsement of the same read-write set is not a conflict")
	require.ErrorIs(t, ets.StoreTransaction(ctx, txID, endorse("v2")), driver.ErrConflict)

	// The memory driver opens a new store, which runs the contract step that stores envelopes.
	// The transaction carries no channel key, so the store cannot tell its platform and keeps
	// its JSON.
	_, err = fabricpb.EnvelopeFromJSON(first)
	require.ErrorIs(t, err, fabricpb.ErrNoChannelKey)
	stored, err := ets.LoadTransaction(ctx, txID)
	require.NoError(t, err)
	require.Equal(t, first, stored, "the first record is kept")
}
