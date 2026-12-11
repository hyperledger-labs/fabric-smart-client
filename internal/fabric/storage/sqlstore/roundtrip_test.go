/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fabricpb"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore/sqlstoretest"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/transaction"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// The store cannot tell the platform of a flat transaction without a channel key, so such a
// transaction stays JSON and the step counts it apart.
func TestToEnvelopeKeylessFlat(t *testing.T) {
	t.Parallel()
	_, err := sqlstore.ToEnvelope(sqlstoretest.KeylessFlatTxJSON)
	require.ErrorIs(t, err, fabricpb.ErrNoChannelKey)
	_, err = sqlstore.ToEnvelope(sqlstoretest.EndorseTxJSON(t, 0))
	require.NoError(t, err, "a keyless Fabric transaction is wrapped, so it converts")
}

// A transaction of a platform without a registered format stays JSON; the step counts it apart.
func TestToEnvelopeUnregisteredPlatform(t *testing.T) {
	t.Parallel()
	_, err := sqlstore.ToEnvelope(sqlstoretest.UnregisteredTxJSON)
	require.ErrorIs(t, err, fabricpb.ErrNoFormat)
	require.ErrorContains(t, err, "[unregistered]")
}

// toEnvelope converts JSON only if its envelope reads back as the same transaction: the
// differences a round trip makes by design do not count, any other difference does.
func TestToEnvelopeComparesRoundTrip(t *testing.T) {
	t.Parallel()
	for i := range 2 {
		raw := sqlstoretest.BytesTxJSON(t, sqlstoretest.UnsignedBytesTx(i))
		env, err := sqlstore.ToEnvelope(raw)
		require.NoError(t, err, "Bytes row %d", i)
		back, err := fabricpb.JSONFromEnvelope(env)
		require.NoError(t, err)
		require.NotEqual(t, raw, back, "row %d differs in the ignored fields only", i)
	}

	_, err := sqlstore.ToEnvelope(sqlstoretest.LossyTxJSON(t))
	require.ErrorIs(t, err, sqlstore.ErrRoundTrip)
}

// sqlstoretest.BytesTxJSON gives the bytes the Fabric transaction core gives for the same transaction.
func TestBytesTxJSONMatchesTransactionBytes(t *testing.T) {
	t.Parallel()
	for i := range 2 {
		want := sqlstoretest.UnsignedBytesTx(i)
		tx := &transaction.Transaction{
			TCreator: want.TCreator, TNonce: want.TNonce, TTxID: want.TTxID, TNetwork: want.TNetwork,
			TChannel: want.TChannel, TChaincode: want.TChaincode, TFunction: want.TFunction,
			RWSet: want.RWSet, TTransient: want.TTransient,
		}
		raw, err := (&transaction.WrappedTransaction{Transaction: tx, TransactionType: driver.EndorserTransaction}).Bytes()
		require.NoError(t, err)
		require.Equal(t, string(raw), string(sqlstoretest.BytesTxJSON(t, want)), "row %d", i)
	}
}
