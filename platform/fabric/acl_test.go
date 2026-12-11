/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
)

func TestACLProvider(t *testing.T) {
	t.Parallel()

	t.Run("CheckACL success", func(t *testing.T) {
		t.Parallel()

		mockChannelMembership := &fdrivermock.ChannelMembership{}
		mockChannelMembership.CheckACLReturns(nil)

		aclChecker := newACLChecker(mockChannelMembership)

		mockSignedProp := &fdrivermock.SignedProposal{}
		signedProp := &SignedProposal{s: mockSignedProp}

		err := aclChecker.CheckACL(signedProp)
		require.NoError(t, err)

		require.Equal(t, 1, mockChannelMembership.CheckACLCallCount())
		require.Equal(t, mockSignedProp, mockChannelMembership.CheckACLArgsForCall(0))
	})

	t.Run("CheckACL error", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("acl check failed")
		mockChannelMembership := &fdrivermock.ChannelMembership{}
		mockChannelMembership.CheckACLReturns(expectedErr)

		aclChecker := newACLChecker(mockChannelMembership)

		mockSignedProp := &fdrivermock.SignedProposal{}
		signedProp := &SignedProposal{s: mockSignedProp}

		err := aclChecker.CheckACL(signedProp)
		require.ErrorContains(t, err, "acl check failed")
	})
}
