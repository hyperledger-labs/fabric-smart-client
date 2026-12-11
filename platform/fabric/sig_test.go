/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
)

type fakeSignerService struct {
	GetSignerCount int
	LastError      error
	LastSigner     view.Signer
	LastVerifier   view.Verifier
	LastID         view.Identity
}

func (s *fakeSignerService) GetSigner(id view.Identity) (view.Signer, error) {
	s.GetSignerCount++
	s.LastID = id
	return s.LastSigner, s.LastError
}

func (*fakeSignerService) AreMe(_ context.Context, _ ...view.Identity) []string {
	return nil
}

func (*fakeSignerService) IsMe(_ context.Context, _ view.Identity) bool {
	return false
}

func (*fakeSignerService) GetSigningIdentity(_ view.Identity) (view.SigningIdentity, error) {
	return nil, nil
}

func (s *fakeSignerService) GetVerifier(id view.Identity) (view.Verifier, error) {
	s.LastID = id
	return s.LastVerifier, s.LastError
}

type dummySigner struct{}

func (*dummySigner) Sign(_ []byte) ([]byte, error) {
	return nil, nil
}

func TestSignerService(t *testing.T) {
	t.Parallel()

	mss := &fakeSignerService{}
	ss := &SignerService{sigService: mss}

	mss.LastSigner = &dummySigner{}
	signer, err := ss.GetSigner([]byte("id1"))
	require.NoError(t, err)
	require.NotNil(t, signer)
	require.Equal(t, 1, mss.GetSignerCount)
	require.Equal(t, view.Identity("id1"), mss.LastID)

	mss.LastError = errors.New("sig err")
	_, err = ss.GetSigner([]byte("id2"))
	require.ErrorContains(t, err, "sig err")
}

type dummyVerifier struct{}

func (*dummyVerifier) Verify(_, _ []byte) error { return nil }

func TestSignerServiceGetVerifier(t *testing.T) {
	t.Parallel()

	mss := &fakeSignerService{LastVerifier: &dummyVerifier{}}
	ss := &SignerService{sigService: mss}

	v, err := ss.GetVerifier([]byte("id1"))
	require.NoError(t, err)
	require.Same(t, mss.LastVerifier, v)
	require.Equal(t, view.Identity("id1"), mss.LastID)

	mss.LastError = errors.New("verifier err")
	_, err = ss.GetVerifier([]byte("id2"))
	require.ErrorContains(t, err, "verifier err")
}

// *sig.Service is the signature service of every network; LookupVerifier relies
// on it implementing verifierLookup.
var _ verifierLookup = (*sig.Service)(nil)

type lookupSignerService struct {
	fakeSignerService
	looked view.Identity
}

func (s *lookupSignerService) LookupVerifier(id view.Identity) (view.Verifier, error) {
	s.looked = id
	return s.LastVerifier, s.LastError
}

func TestSignerServiceLookupVerifier(t *testing.T) {
	t.Parallel()

	lss := &lookupSignerService{LastVerifier: &dummyVerifier{}}
	v, err := (&SignerService{sigService: lss}).LookupVerifier([]byte("id1"))
	require.NoError(t, err)
	require.Same(t, lss.LastVerifier, v)
	require.Equal(t, view.Identity("id1"), lss.looked)
	require.Nil(t, lss.LastID, "GetVerifier is not called")

	mss := &fakeSignerService{LastVerifier: &dummyVerifier{}}
	v, err = (&SignerService{sigService: mss}).LookupVerifier([]byte("id2"))
	require.NoError(t, err)
	require.Same(t, mss.LastVerifier, v)
	require.Equal(t, view.Identity("id2"), mss.LastID, "falls back to GetVerifier")
}
