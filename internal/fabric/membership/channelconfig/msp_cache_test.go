/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package channelconfig

import (
	"sync"
	"testing"

	msppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/msp"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/msp/fake"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

func TestNewCachedMSP(t *testing.T) {
	t.Parallel()
	i, err := newCachedMSP(nil)
	require.Error(t, err)
	require.Nil(t, i)
	require.Contains(t, err.Error(), "invalid passed MSP. It must be different from nil")

	i, err = newCachedMSP(&fake.MSP{})
	require.NoError(t, err)
	require.NotNil(t, i)
}

func TestCachedMSP_Setup(t *testing.T) {
	t.Parallel()
	mockMSP := &fake.MSP{}
	i, err := newCachedMSP(mockMSP)
	require.NoError(t, err)

	mockMSP.On("Setup", (*msppb.MSPConfig)(nil)).Return(nil)
	err = i.Setup(nil)
	require.NoError(t, err)
	mockMSP.AssertExpectations(t)
}

func TestCachedMSP_GetType(t *testing.T) {
	t.Parallel()
	mockMSP := &fake.MSP{}
	i, err := newCachedMSP(mockMSP)
	require.NoError(t, err)

	mockMSP.On("GetType").Return(msp.FABRIC)
	require.Equal(t, msp.FABRIC, i.GetType())
	mockMSP.AssertExpectations(t)
}

func TestCachedMSP_GetIdentifier(t *testing.T) {
	t.Parallel()
	mockMSP := &fake.MSP{}
	i, err := newCachedMSP(mockMSP)
	require.NoError(t, err)

	mockMSP.On("GetIdentifier").Return("MSP", nil)
	id, err := i.GetIdentifier()
	require.NoError(t, err)
	require.Equal(t, "MSP", id)
	mockMSP.AssertExpectations(t)
}

func TestCachedMSP_GetDefaultSigningIdentity(t *testing.T) {
	t.Parallel()
	mockMSP := &fake.MSP{}
	i, err := newCachedMSP(mockMSP)
	require.NoError(t, err)

	mockIdentity := &fake.MockSigningIdentity{Mock: mock.Mock{}, Identity: &fake.Identity{ID: "Alice"}}
	mockMSP.On("GetDefaultSigningIdentity").Return(mockIdentity, nil)
	id, err := i.GetDefaultSigningIdentity()
	require.NoError(t, err)
	require.Equal(t, mockIdentity, id)
	mockMSP.AssertExpectations(t)
}

func TestCachedMSP_GetTLSRootCerts(t *testing.T) {
	t.Parallel()
	mockMSP := &fake.MSP{}
	i, err := newCachedMSP(mockMSP)
	require.NoError(t, err)

	expected := [][]byte{{1}, {2}}
	mockMSP.On("GetTLSRootCerts").Return(expected)
	certs := i.GetTLSRootCerts()
	require.Equal(t, expected, certs)
}

func TestCachedMSP_GetTLSIntermediateCerts(t *testing.T) {
	t.Parallel()
	mockMSP := &fake.MSP{}
	i, err := newCachedMSP(mockMSP)
	require.NoError(t, err)

	expected := [][]byte{{1}, {2}}
	mockMSP.On("GetTLSIntermediateCerts").Return(expected)
	certs := i.GetTLSIntermediateCerts()
	require.Equal(t, expected, certs)
}

func TestCachedMSP_DeserializeIdentity(t *testing.T) {
	t.Parallel()
	mockMSP := &fake.MSP{}
	wrappedMSP, err := newCachedMSP(mockMSP)
	require.NoError(t, err)

	// Check id is cached
	mockIdentity := &fake.Identity{ID: "Alice"}
	mockIdentity2 := &fake.Identity{ID: "Bob"}
	serializedIdentity := []byte{1, 2, 3}
	serializedIdentity2 := []byte{4, 5, 6}
	mockMSP.On("DeserializeIdentity", serializedIdentity).Return(mockIdentity, nil)
	mockMSP.On("DeserializeIdentity", serializedIdentity2).Return(mockIdentity2, nil)
	// Prime the cache
	_, err = wrappedMSP.DeserializeIdentity(serializedIdentity)
	require.NoError(t, err)
	_, err = wrappedMSP.DeserializeIdentity(serializedIdentity2)
	require.NoError(t, err)

	// Stress the cache and ensure concurrent operations
	// do not result in a failure
	var wg sync.WaitGroup
	wg.Add(100)
	for i := range 100 {
		go func(_ msp.MSP, i int) {
			sIdentity := serializedIdentity
			expectedIdentity := mockIdentity
			defer wg.Done()
			if i%2 == 0 {
				sIdentity = serializedIdentity2
				expectedIdentity = mockIdentity2
			}
			id, err := wrappedMSP.DeserializeIdentity(sIdentity)
			assert.NoError(t, err)
			assert.Equal(t, expectedIdentity, id.(*cachedIdentity).Identity)
		}(wrappedMSP, i)
	}
	wg.Wait()

	mockMSP.AssertExpectations(t)
	// Check the cache
	_, ok := wrappedMSP.(*cachedMSP).deserializeIdentityCache.Get(string(serializedIdentity))
	require.True(t, ok)

	// Check the same object is returned
	id, err := wrappedMSP.DeserializeIdentity(serializedIdentity)
	require.NoError(t, err)
	require.Equal(t, mockIdentity, id.(*cachedIdentity).Identity)
	mockMSP.AssertExpectations(t)

	// Check id is not cached
	mockIdentity = &fake.Identity{ID: "Bob"}
	serializedIdentity = []byte{1, 2, 3, 4}
	mockMSP.On("DeserializeIdentity", serializedIdentity).Return(mockIdentity, errors.New("Invalid identity"))
	_, err = wrappedMSP.DeserializeIdentity(serializedIdentity)
	require.Error(t, err)
	require.Contains(t, err.Error(), "Invalid identity")
	mockMSP.AssertExpectations(t)

	_, ok = wrappedMSP.(*cachedMSP).deserializeIdentityCache.Get(string(serializedIdentity))
	require.False(t, ok)
}

func TestCachedMSP_Validate(t *testing.T) {
	t.Parallel()
	mockMSP := &fake.MSP{}
	i, err := newCachedMSP(mockMSP)
	require.NoError(t, err)

	// Check validation is cached
	mockIdentity := &fake.Identity{ID: "Alice"}
	mockIdentity.On("GetIdentifier").Return(&msp.IdentityIdentifier{Mspid: "MSP", Id: "Alice"})
	mockMSP.On("Validate", mockIdentity).Return(nil)
	err = i.Validate(mockIdentity)
	require.NoError(t, err)
	mockIdentity.AssertExpectations(t)
	mockMSP.AssertExpectations(t)
	// Check the cache
	identifier := mockIdentity.GetIdentifier()
	key := identifier.Mspid + ":" + identifier.Id
	v, ok := i.(*cachedMSP).validateIdentityCache.Get(key)
	require.True(t, ok)
	require.True(t, v)

	// Recheck
	err = i.Validate(mockIdentity)
	require.NoError(t, err)

	// Check validation is not cached
	mockIdentity = &fake.Identity{ID: "Bob"}
	mockIdentity.On("GetIdentifier").Return(&msp.IdentityIdentifier{Mspid: "MSP", Id: "Bob"})
	mockMSP.On("Validate", mockIdentity).Return(errors.New("Invalid identity"))
	err = i.Validate(mockIdentity)
	require.Error(t, err)
	mockIdentity.AssertExpectations(t)
	mockMSP.AssertExpectations(t)
	// Check the cache
	identifier = mockIdentity.GetIdentifier()
	key = identifier.Mspid + ":" + identifier.Id
	_, ok = i.(*cachedMSP).validateIdentityCache.Get(key)
	require.False(t, ok)
}

func TestCachedMSP_SatisfiesValidateIndirectCall(t *testing.T) {
	t.Parallel()
	mockMSP := &fake.MSP{}

	mockIdentity := &fake.Identity{ID: "Alice"}
	mockIdentity.On("Validate").Run(func(_ mock.Arguments) {
		panic("shouldn't have invoked the identity method")
	})
	mockMSP.On("DeserializeIdentity", mock.Anything).Return(mockIdentity, nil).Once()
	mockIdentity.On("GetIdentifier").Return(&msp.IdentityIdentifier{Mspid: "MSP", Id: "Alice"})

	cache, err := newCachedMSP(mockMSP)
	require.NoError(t, err)

	mockMSP.On("Validate", mockIdentity).Return(nil)

	// Test that cache returns the correct value, and also use this to prime the cache
	err = cache.Validate(mockIdentity)
	mockMSP.AssertNumberOfCalls(t, "Validate", 1)
	require.NoError(t, err)
	// Get the identity we test the caching on
	identity, err := cache.DeserializeIdentity([]byte{1, 2, 3})
	require.NoError(t, err)
	// Ensure the identity returned answers what the cached MSP answers.
	err = identity.Validate()
	require.NoError(t, err)
	// Ensure that although a call to Validate was called, the calls weren't passed on to the backing MSP
	mockMSP.AssertNumberOfCalls(t, "Validate", 1)
}

func TestCachedMSP_SatisfiesPrincipalIndirectCall(t *testing.T) {
	t.Parallel()
	mockMSP := &fake.MSP{}
	mockMSPPrincipal := &msppb.MSPPrincipal{PrincipalClassification: msppb.MSPPrincipal_IDENTITY, Principal: []byte{1, 2, 3}}

	mockIdentity := &fake.Identity{ID: "Alice"}
	mockIdentity.On("SatisfiesPrincipal", mockMSPPrincipal).Run(func(_ mock.Arguments) {
		panic("shouldn't have invoked the identity method")
	})
	mockMSP.On("DeserializeIdentity", mock.Anything).Return(mockIdentity, nil).Once()
	mockIdentity.On("GetIdentifier").Return(&msp.IdentityIdentifier{Mspid: "MSP", Id: "Alice"})

	cache, err := newCachedMSP(mockMSP)
	require.NoError(t, err)

	// First invocation of the SatisfiesPrincipal returns an error
	mockMSP.On("SatisfiesPrincipal", mockIdentity, mockMSPPrincipal).Return(errors.New("error: foo")).Once()
	// Second invocation returns nil
	mockMSP.On("SatisfiesPrincipal", mockIdentity, mockMSPPrincipal).Return(nil).Once()

	// Test that cache returns the correct value
	err = cache.SatisfiesPrincipal(mockIdentity, mockMSPPrincipal)
	require.Equal(t, "error: foo", err.Error())
	// Get the identity we test the caching on
	identity, err := cache.DeserializeIdentity([]byte{1, 2, 3})
	require.NoError(t, err)
	// Ensure the identity returned answers what the cached MSP answers.
	// If the invocation doesn't hit the cache, it will return nil instead of an error.
	err = identity.SatisfiesPrincipal(mockMSPPrincipal)
	require.Equal(t, "error: foo", err.Error())
}

func TestCachedMSP_SatisfiesPrincipal(t *testing.T) {
	t.Parallel()
	mockMSP := &fake.MSP{}
	i, err := newCachedMSP(mockMSP)
	require.NoError(t, err)

	// Check validation is cached
	mockIdentity := &fake.Identity{ID: "Alice"}
	mockIdentity.On("GetIdentifier").Return(&msp.IdentityIdentifier{Mspid: "MSP", Id: "Alice"})
	mockMSPPrincipal := &msppb.MSPPrincipal{PrincipalClassification: msppb.MSPPrincipal_IDENTITY, Principal: []byte{1, 2, 3}}
	mockMSP.On("SatisfiesPrincipal", mockIdentity, mockMSPPrincipal).Return(nil)
	err = mockMSP.SatisfiesPrincipal(mockIdentity, mockMSPPrincipal)
	require.NoError(t, err)
	err = i.SatisfiesPrincipal(mockIdentity, mockMSPPrincipal)
	require.NoError(t, err)
	mockIdentity.AssertExpectations(t)
	mockMSP.AssertExpectations(t)
	// Check the cache
	identifier := mockIdentity.GetIdentifier()
	identityKey := identifier.Mspid + ":" + identifier.Id
	principalKey := string(mockMSPPrincipal.PrincipalClassification) + string(mockMSPPrincipal.Principal)
	key := identityKey + principalKey
	v, ok := i.(*cachedMSP).satisfiesPrincipalCache.Get(key)
	require.True(t, ok)
	require.NoError(t, v)

	// Recheck
	err = i.SatisfiesPrincipal(mockIdentity, mockMSPPrincipal)
	require.NoError(t, err)

	// Check validation is not cached
	mockIdentity = &fake.Identity{ID: "Bob"}
	mockIdentity.On("GetIdentifier").Return(&msp.IdentityIdentifier{Mspid: "MSP", Id: "Bob"})
	mockMSPPrincipal = &msppb.MSPPrincipal{PrincipalClassification: msppb.MSPPrincipal_IDENTITY, Principal: []byte{1, 2, 3, 4}}
	mockMSP.On("SatisfiesPrincipal", mockIdentity, mockMSPPrincipal).Return(errors.New("Invalid"))
	err = mockMSP.SatisfiesPrincipal(mockIdentity, mockMSPPrincipal)
	require.Error(t, err)
	err = i.SatisfiesPrincipal(mockIdentity, mockMSPPrincipal)
	require.Error(t, err)
	mockIdentity.AssertExpectations(t)
	mockMSP.AssertExpectations(t)
	// Check the cache
	identifier = mockIdentity.GetIdentifier()
	identityKey = identifier.Mspid + ":" + identifier.Id
	principalKey = string(mockMSPPrincipal.PrincipalClassification) + string(mockMSPPrincipal.Principal)
	key = identityKey + principalKey
	v, ok = i.(*cachedMSP).satisfiesPrincipalCache.Get(key)
	require.True(t, ok)
	require.ErrorContains(t, v, "Invalid")
}

func TestCachedMSP_DeserializeSigningIdentity(t *testing.T) {
	t.Parallel()
	mockMSP := &fake.MSP{}
	wrappedMSP, err := newCachedMSP(mockMSP)
	require.NoError(t, err)

	// Mock a signing identity
	mockIdentity := &fake.MockSigningIdentity{}
	serializedIdentity := []byte{1, 2, 3}
	mockMSP.On("DeserializeIdentity", serializedIdentity).Return(mockIdentity, nil)

	// Deserialize identity
	id, err := wrappedMSP.DeserializeIdentity(serializedIdentity)
	require.NoError(t, err)

	// Verify that the cached identity still implements msp.SigningIdentity
	_, ok := id.(msp.SigningIdentity)
	require.True(t, ok, "cached identity should implement msp.SigningIdentity")
}

func TestCachedSigningIdentity_GetPublicVersion(t *testing.T) {
	t.Parallel()
	mockMSP := &fake.MSP{}
	wrappedMSP, err := newCachedMSP(mockMSP)
	require.NoError(t, err)

	mockPublicIdentity := &fake.Identity{ID: "Alice-Public"}
	mockSigningIdentity := &fake.MockSigningIdentity{Identity: &fake.Identity{ID: "Alice"}}
	mockSigningIdentity.On("GetPublicVersion").Return(mockPublicIdentity)

	serializedIdentity := []byte("Alice-Serialized")
	mockMSP.On("DeserializeIdentity", serializedIdentity).Return(mockSigningIdentity, nil)

	id, err := wrappedMSP.DeserializeIdentity(serializedIdentity)
	require.NoError(t, err)

	signingID, ok := id.(msp.SigningIdentity)
	require.True(t, ok)

	publicID := signingID.GetPublicVersion()
	require.NotNil(t, publicID)

	// Verify it's a cached identity
	_, ok = publicID.(*cachedIdentity)
	require.True(t, ok)
	require.Equal(t, mockPublicIdentity, publicID.(*cachedIdentity).Identity)

	mockSigningIdentity.AssertExpectations(t)
}

func TestCachedSigningIdentity_Sign(t *testing.T) {
	t.Parallel()
	mockMSP := &fake.MSP{}
	wrappedMSP, err := newCachedMSP(mockMSP)
	require.NoError(t, err)

	mockSigningIdentity := &fake.MockSigningIdentity{Identity: &fake.Identity{ID: "Alice"}}
	msg := []byte("hello")
	sig := []byte("signature")
	mockSigningIdentity.On("Sign", msg).Return(sig, nil)

	serializedIdentity := []byte("Alice-Serialized")
	mockMSP.On("DeserializeIdentity", serializedIdentity).Return(mockSigningIdentity, nil)

	id, err := wrappedMSP.DeserializeIdentity(serializedIdentity)
	require.NoError(t, err)

	signingID, ok := id.(msp.SigningIdentity)
	require.True(t, ok)

	res, err := signingID.Sign(msg)
	require.NoError(t, err)
	require.Equal(t, sig, res)

	mockSigningIdentity.AssertExpectations(t)
}

func TestCachedIdentity_DirectCalls(t *testing.T) {
	t.Parallel()
	mockMSP := &fake.MSP{}
	wrappedMSP, err := newCachedMSP(mockMSP)
	require.NoError(t, err)

	mockIdentity := &fake.Identity{ID: "Alice"}
	mockIdentity.On("GetIdentifier").Return(&msp.IdentityIdentifier{Mspid: "MSP", Id: "Alice"})

	serializedIdentity := []byte("Alice-Serialized")
	mockMSP.On("DeserializeIdentity", serializedIdentity).Return(mockIdentity, nil)

	id, err := wrappedMSP.DeserializeIdentity(serializedIdentity)
	require.NoError(t, err)

	// Test Validate
	mockMSP.On("Validate", mockIdentity).Return(nil).Once()
	err = id.Validate()
	require.NoError(t, err)

	// Second call should be cached
	err = id.Validate()
	require.NoError(t, err)

	// Test SatisfiesPrincipal
	principal := &msppb.MSPPrincipal{PrincipalClassification: msppb.MSPPrincipal_IDENTITY, Principal: []byte("Alice")}
	mockMSP.On("SatisfiesPrincipal", mockIdentity, principal).Return(nil).Once()
	err = id.SatisfiesPrincipal(principal)
	require.NoError(t, err)

	// Second call should be cached
	err = id.SatisfiesPrincipal(principal)
	require.NoError(t, err)

	mockMSP.AssertExpectations(t)
}
