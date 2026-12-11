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
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

type mockSigningIdentity struct{}

func (*mockSigningIdentity) Serialize() ([]byte, error) {
	return []byte("serialized"), nil
}

func (*mockSigningIdentity) Sign(_ []byte) ([]byte, error) {
	return []byte("sig"), nil
}

func TestLocalMembership(t *testing.T) {
	t.Parallel()

	mockFNS := &fdrivermock.FabricNetworkService{}
	mockLM := &fdrivermock.LocalMembership{}
	mockFNS.LocalMembershipReturns(mockLM)

	lm := &LocalMembership{network: mockFNS}

	// DefaultSigningIdentity
	msi := &mockSigningIdentity{}
	mockLM.DefaultSigningIdentityReturns(msi)
	require.Equal(t, msi, lm.DefaultSigningIdentity())
	require.Equal(t, 1, mockLM.DefaultSigningIdentityCallCount())

	// DefaultIdentity
	mockLM.DefaultIdentityReturns([]byte("def"))
	require.Equal(t, view.Identity("def"), lm.DefaultIdentity())
	require.Equal(t, 1, mockLM.DefaultIdentityCallCount())

	// IsMe
	ctx := t.Context()
	mockLM.IsMeReturns(true)
	require.True(t, lm.IsMe(ctx, []byte("me")))
	require.Equal(t, 1, mockLM.IsMeCallCount())

	// AnonymousIdentity
	mockLM.AnonymousIdentityReturns([]byte("anon"), nil)
	anon, err := lm.AnonymousIdentity(t.Context())
	require.NoError(t, err)
	require.Equal(t, view.Identity("anon"), anon)

	// GetIdentityByID
	mockLM.GetIdentityByIDReturns([]byte("id3"), nil)
	id3, err := lm.GetIdentityByID(t.Context(), "id3")
	require.NoError(t, err)
	require.Equal(t, view.Identity("id3"), id3)
}

type mockMSPManagerInner struct {
	driver.MSPManager
	deserializeErr      error
	deserializeIdentity driver.MSPIdentity
}

func (m *mockMSPManagerInner) DeserializeIdentity(_ []byte) (driver.MSPIdentity, error) {
	return m.deserializeIdentity, m.deserializeErr
}

type mockMSPIdentity struct {
	driver.MSPIdentity
	mspid string
}

func (m *mockMSPIdentity) GetMSPIdentifier() string {
	return m.mspid
}

func TestMSPManager(t *testing.T) {
	t.Parallel()

	mockCM := &fdrivermock.ChannelMembership{}
	mgr := &MSPManager{ch: mockCM}

	// IsValid
	mockCM.IsValidReturns(nil)
	require.NoError(t, mgr.IsValid([]byte("valid-id")))

	// GetMSPIdentifier
	mockMI := &mockMSPIdentity{mspid: "MyMSP"}
	mockMMI := &mockMSPManagerInner{deserializeIdentity: mockMI}
	mockCM.MSPManagerReturns(mockMMI)
	idstr, err := mgr.GetMSPIdentifier([]byte("some-id"))
	require.NoError(t, err)
	require.Equal(t, "MyMSP", idstr)

	// GetMSPIdentifier error
	mockMMI.deserializeErr = errors.New("deser err")
	_, err = mgr.GetMSPIdentifier([]byte("some-id"))
	require.ErrorContains(t, err, "deser err")

	// GetVerifier
	// Just test it doesn't panic and returns what it gets
	mockCM.GetVerifierReturns(nil, errors.New("no verifier"))
	_, err = mgr.GetVerifier([]byte("vid"))
	require.ErrorContains(t, err, "no verifier")
}
