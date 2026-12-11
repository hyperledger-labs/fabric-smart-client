/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package rwset

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset/fake"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/transaction"
	transactionmock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/transaction/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdrivermock "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver/mock"
)

// TestGetRWSetFromETx_DoesNotValidate checks that the loader reads back a
// transaction this node stored, even when the channel no longer accepts its
// creator: validation applies to transactions received from peers, not to
// the node's own store.
func TestGetRWSetFromETx_DoesNotValidate(t *testing.T) {
	t.Parallel()
	cm := &fdrivermock.ChannelMembership{}
	cm.IsValidReturns(errors.New("creator revoked"))
	vault := &fdrivermock.Vault{}
	vault.NewRWSetReturns(&fdrivermock.RWSet{}, nil)
	ch := &fdrivermock.Channel{}
	ch.ChannelMembershipReturns(cm)
	ch.VaultReturns(vault)
	channels := &transactionmock.ChannelProvider{}
	channels.ChannelReturns(ch, nil)

	tm := transaction.NewManager()
	tm.AddTransactionFactory(driver.EndorserTransaction, transaction.NewEndorserTransactionFactory("network", channels, &vdrivermock.SigService{}))
	stored, err := tm.NewTransaction(t.Context(), driver.TransactionSpec{TransactionType: driver.EndorserTransaction, Creator: []byte("creator"), Nonce: []byte("nonce"), TxID: "tx1", Channel: "channel"})
	require.NoError(t, err)
	raw, err := stored.Bytes()
	require.NoError(t, err)

	loader := NewLoader("network", "channel", nil,
		&fake.EndorserTransactionService{ExistsValue: true, Transaction: raw}, tm, nil)
	rws, tx, err := loader.GetRWSetFromETx(t.Context(), "tx1")
	require.NoError(t, err)
	require.NotNil(t, rws)
	require.Equal(t, "tx1", tx.ID())
	require.Zero(t, cm.IsValidCallCount())
}
