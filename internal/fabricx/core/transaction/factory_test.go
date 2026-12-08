/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabricx/core/transaction/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

func TestNewFactory(t *testing.T) {
	t.Parallel()

	fns := &mock.FabricNetworkService{}
	factory := NewFactory(fns)

	require.NotNil(t, factory)
	require.Same(t, fns, factory.fns)
}

func TestFactoryNewTransaction(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	_, creator := mustSerializedIdentityWithRealCert(t, "Org1MSP")

	tests := []struct {
		name                 string
		channelName          string
		nonce                []byte
		txID                 driver.TxID
		networkName          string
		channelErr           error
		expectedErr          string
		expectGeneratedNonce bool
		expectGeneratedTxID  bool
		expectedChannelCalls int
		expectedNameCalls    int
	}{
		{
			name:                 "channel lookup fails",
			channelName:          "test-channel",
			channelErr:           errors.New("channel lookup failed"),
			expectedErr:          "channel lookup failed",
			expectedChannelCalls: 1,
			expectedNameCalls:    0,
		},
		{
			name:                 "generates nonce and txid when missing",
			channelName:          "test-channel",
			networkName:          "test-network",
			expectGeneratedNonce: true,
			expectGeneratedTxID:  true,
			expectedChannelCalls: 1,
			expectedNameCalls:    1,
		},
		{
			name:                 "uses provided nonce and txid",
			channelName:          "explicit-channel",
			nonce:                []byte("explicit-nonce"),
			txID:                 driver.TxID("tx-id-123"),
			networkName:          "explicit-network",
			expectedChannelCalls: 1,
			expectedNameCalls:    1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fns := &mock.FabricNetworkService{}
			fns.NameReturns(tc.networkName)
			ch := &mock.Channel{}
			ch.ChannelMembershipReturns(&mock.ChannelMembership{})
			fns.ChannelReturns(ch, tc.channelErr)
			factory := NewFactory(fns)

			rawTx, err := factory.NewTransaction(ctx, tc.channelName, tc.nonce, creator, tc.txID, []byte("ignored request"))

			if tc.expectedErr != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.expectedErr)
				require.Nil(t, rawTx)
				require.Equal(t, tc.expectedChannelCalls, fns.ChannelCallCount())
				require.Equal(t, tc.channelName, fns.ChannelArgsForCall(0))
				require.Equal(t, tc.expectedNameCalls, fns.NameCallCount())
				return
			}

			require.NoError(t, err)
			tx, ok := rawTx.(*Transaction)
			require.True(t, ok)
			require.Equal(t, ctx, tx.ctx)
			require.Same(t, fns, tx.fns)
			require.Equal(t, creator, []byte(tx.TCreator))
			require.Equal(t, tc.networkName, tx.TNetwork)
			require.Equal(t, tc.channelName, tx.TChannel)
			require.NotNil(t, tx.TTransient)
			require.Empty(t, tx.TTransient)
			// TODO: the following 2 values should be fixed with the TODOs changed from factory.go
			require.Equal(t, "1", tx.TChaincodeVersion)
			require.Equal(t, "iou", tx.TChaincode)
			require.Equal(t, tc.expectedChannelCalls, fns.ChannelCallCount())
			require.Equal(t, tc.channelName, fns.ChannelArgsForCall(0))
			require.Equal(t, tc.expectedNameCalls, fns.NameCallCount())

			if tc.expectGeneratedNonce {
				require.NotEmpty(t, tx.TNonce)
			} else {
				require.Equal(t, tc.nonce, tx.TNonce)
			}

			if tc.expectGeneratedTxID {
				require.NotEmpty(t, tx.TTxID)
			} else {
				require.Equal(t, tc.txID, tx.TTxID)
			}
		})
	}
}

// Without a txID, the factory derives one only for a creator, and fails if it cannot.
func TestFactoryNewTransactionDerivesTxID(t *testing.T) {
	t.Parallel()

	membership := &mock.ChannelMembership{}
	ch := &mock.Channel{}
	ch.ChannelMembershipReturns(membership)
	fns := &mock.FabricNetworkService{}
	fns.ChannelReturns(ch, nil)
	factory := NewFactory(fns)

	tx, err := factory.NewTransaction(t.Context(), "ch", nil, nil, "", nil)
	require.NoError(t, err)
	require.Empty(t, tx.ID())

	membership.IsIdemixMSPReturns(false, errors.New("no config"))
	_, creator := mustSerializedIdentityWithRealCert(t, "Org1MSP")
	_, err = factory.NewTransaction(t.Context(), "ch", nil, creator, "", nil)
	require.ErrorContains(t, err, "compute txID")
}
