/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sig

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	vmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

func TestNewService(t *testing.T) {
	t.Parallel()

	deserializer := &vmock.SigDeserializer{}
	auditStore := &vmock.AuditInfoStore{}
	signerStore := &vmock.SignerInfoStore{}

	service := NewService(deserializer, auditStore, signerStore)

	require.NotNil(t, service)
	require.Equal(t, deserializer, service.deserializer)
	require.Equal(t, auditStore, service.auditInfoKVS)
	require.Equal(t, signerStore, service.signerKVS)
	require.NotNil(t, service.signers)
	require.NotNil(t, service.verifiers)
	require.Empty(t, service.signers)
	require.Empty(t, service.verifiers)
}

func TestService_RegisterSigner(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	identity := view.Identity("test-identity")

	tests := []struct {
		name           string
		signer         view.Signer
		verifier       view.Verifier
		setupStore     func(*vmock.SignerInfoStore)
		preRegister    func(*Service)
		expectedErr    string
		expectInCache  bool
		storeCallCount int
	}{
		{
			name:   "nil signer returns error",
			signer: nil,
			setupStore: func(_ *vmock.SignerInfoStore) {
				// no setup needed
			},
			expectedErr:    "invalid signer",
			storeCallCount: 0,
		},
		{
			name:     "successful registration with verifier",
			signer:   &vmock.Signer{},
			verifier: &vmock.Verifier{},
			setupStore: func(store *vmock.SignerInfoStore) {
				store.PutSignerReturns(nil)
			},
			expectInCache:  true,
			storeCallCount: 1,
		},
		{
			name:   "successful registration without verifier",
			signer: &vmock.Signer{},
			setupStore: func(store *vmock.SignerInfoStore) {
				store.PutSignerReturns(nil)
			},
			expectInCache:  true,
			storeCallCount: 1,
		},
		{
			name:   "store error rolls back registration",
			signer: &vmock.Signer{},
			setupStore: func(store *vmock.SignerInfoStore) {
				store.PutSignerReturns(errors.New("store error"))
			},
			expectedErr:    "failed to store entry in kvs",
			expectInCache:  false,
			storeCallCount: 1,
		},
		{
			name:   "already registered signer is ignored",
			signer: &vmock.Signer{},
			preRegister: func(s *Service) {
				existingSigner := &vmock.Signer{}
				s.signers[identity.UniqueID()] = signerEntry{Signer: existingSigner}
			},
			setupStore: func(_ *vmock.SignerInfoStore) {
				// should not be called
			},
			expectInCache:  true,
			storeCallCount: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			deserializer := &vmock.SigDeserializer{}
			auditStore := &vmock.AuditInfoStore{}
			signerStore := &vmock.SignerInfoStore{}
			tc.setupStore(signerStore)

			service := NewService(deserializer, auditStore, signerStore)

			if tc.preRegister != nil {
				tc.preRegister(service)
			}

			err := service.RegisterSigner(ctx, identity, tc.signer, tc.verifier)

			if tc.expectedErr != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.expectedErr)
			} else {
				require.NoError(t, err)
			}

			if tc.expectInCache {
				_, exists := service.signers[identity.UniqueID()]
				require.True(t, exists, "signer should be in cache")
			} else {
				_, exists := service.signers[identity.UniqueID()]
				require.False(t, exists, "signer should not be in cache")
			}

			require.Equal(t, tc.storeCallCount, signerStore.PutSignerCallCount())
		})
	}
}

func TestService_RegisterVerifier(t *testing.T) {
	t.Parallel()

	identity := view.Identity("test-identity")

	tests := []struct {
		name          string
		verifier      view.Verifier
		preRegister   func(*Service)
		expectedErr   string
		expectInCache bool
	}{
		{
			name:        "nil verifier returns error",
			verifier:    nil,
			expectedErr: "invalid verifier",
		},
		{
			name:          "successful registration",
			verifier:      &vmock.Verifier{},
			expectInCache: true,
		},
		{
			name:     "already registered verifier is ignored",
			verifier: &vmock.Verifier{},
			preRegister: func(s *Service) {
				existingVerifier := &vmock.Verifier{}
				s.verifiers[identity.UniqueID()] = verifierEntry{Verifier: existingVerifier}
			},
			expectInCache: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			service := NewService(&vmock.SigDeserializer{}, &vmock.AuditInfoStore{}, &vmock.SignerInfoStore{})

			if tc.preRegister != nil {
				tc.preRegister(service)
			}

			err := service.RegisterVerifier(identity, tc.verifier)

			if tc.expectedErr != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.expectedErr)
			} else {
				require.NoError(t, err)
			}

			if tc.expectInCache {
				_, exists := service.verifiers[identity.UniqueID()]
				require.True(t, exists, "verifier should be in cache")
			}
		})
	}
}

func TestService_RegisterAuditInfo(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	identity := view.Identity("test-identity")
	auditInfo := []byte("audit-info")

	tests := []struct {
		name        string
		setupStore  func(*vmock.AuditInfoStore)
		expectedErr string
	}{
		{
			name: "successful registration",
			setupStore: func(store *vmock.AuditInfoStore) {
				store.PutAuditInfoReturns(nil)
			},
		},
		{
			name: "store error",
			setupStore: func(store *vmock.AuditInfoStore) {
				store.PutAuditInfoReturns(errors.New("store error"))
			},
			expectedErr: "store error",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			auditStore := &vmock.AuditInfoStore{}
			tc.setupStore(auditStore)

			service := NewService(&vmock.SigDeserializer{}, auditStore, &vmock.SignerInfoStore{})

			err := service.RegisterAuditInfo(ctx, identity, auditInfo)

			if tc.expectedErr != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.expectedErr)
			} else {
				require.NoError(t, err)
			}

			require.Equal(t, 1, auditStore.PutAuditInfoCallCount())
			gotCtx, gotID, gotInfo := auditStore.PutAuditInfoArgsForCall(0)
			require.Equal(t, ctx, gotCtx)
			require.Equal(t, identity, gotID)
			require.Equal(t, auditInfo, gotInfo)
		})
	}
}

func TestService_GetAuditInfo(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	identity := view.Identity("test-identity")
	expectedInfo := []byte("audit-info")

	tests := []struct {
		name         string
		setupStore   func(*vmock.AuditInfoStore)
		expectedInfo []byte
		expectedErr  string
	}{
		{
			name: "successful retrieval",
			setupStore: func(store *vmock.AuditInfoStore) {
				store.GetAuditInfoReturns(expectedInfo, nil)
			},
			expectedInfo: expectedInfo,
		},
		{
			name: "store error",
			setupStore: func(store *vmock.AuditInfoStore) {
				store.GetAuditInfoReturns(nil, errors.New("not found"))
			},
			expectedErr: "not found",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			auditStore := &vmock.AuditInfoStore{}
			tc.setupStore(auditStore)

			service := NewService(&vmock.SigDeserializer{}, auditStore, &vmock.SignerInfoStore{})

			info, err := service.GetAuditInfo(ctx, identity)

			if tc.expectedErr != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.expectedErr)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.expectedInfo, info)
			}

			require.Equal(t, 1, auditStore.GetAuditInfoCallCount())
		})
	}
}

func TestService_IsMe(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	identity := view.Identity("test-identity")

	tests := []struct {
		name        string
		preRegister func(*Service)
		setupStore  func(*vmock.SignerInfoStore)
		expected    bool
	}{
		{
			name: "identity in cache",
			preRegister: func(s *Service) {
				s.signers[identity.UniqueID()] = signerEntry{Signer: &vmock.Signer{}}
			},
			setupStore: func(_ *vmock.SignerInfoStore) {
				// should not be called
			},
			expected: true,
		},
		{
			name: "identity not in cache, found in store",
			setupStore: func(store *vmock.SignerInfoStore) {
				store.FilterExistingSignersReturns([]view.Identity{identity}, nil)
			},
			expected: true,
		},
		{
			name: "identity not found",
			setupStore: func(store *vmock.SignerInfoStore) {
				store.FilterExistingSignersReturns([]view.Identity{}, nil)
			},
			expected: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			signerStore := &vmock.SignerInfoStore{}
			tc.setupStore(signerStore)

			service := NewService(&vmock.SigDeserializer{}, &vmock.AuditInfoStore{}, signerStore)

			if tc.preRegister != nil {
				tc.preRegister(service)
			}

			result := service.IsMe(ctx, identity)

			require.Equal(t, tc.expected, result)
		})
	}
}

func TestService_AreMe(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	id1 := view.Identity("identity-1")
	id2 := view.Identity("identity-2")
	id3 := view.Identity("identity-3")

	tests := []struct {
		name           string
		identities     []view.Identity
		preRegister    func(*Service)
		setupStore     func(*vmock.SignerInfoStore)
		expectedCount  int
		expectedHashes []string
	}{
		{
			name:       "all identities in cache",
			identities: []view.Identity{id1, id2},
			preRegister: func(s *Service) {
				s.signers[id1.UniqueID()] = signerEntry{Signer: &vmock.Signer{}}
				s.signers[id2.UniqueID()] = signerEntry{Signer: &vmock.Signer{}}
			},
			setupStore: func(_ *vmock.SignerInfoStore) {
				// should not be called
			},
			expectedCount:  2,
			expectedHashes: []string{id1.UniqueID(), id2.UniqueID()},
		},
		{
			name:       "mixed: some in cache, some in store",
			identities: []view.Identity{id1, id2, id3},
			preRegister: func(s *Service) {
				s.signers[id1.UniqueID()] = signerEntry{Signer: &vmock.Signer{}}
			},
			setupStore: func(store *vmock.SignerInfoStore) {
				store.FilterExistingSignersReturns([]view.Identity{id2}, nil)
			},
			expectedCount:  2,
			expectedHashes: []string{id1.UniqueID(), id2.UniqueID()},
		},
		{
			name:       "none found",
			identities: []view.Identity{id1, id2},
			setupStore: func(store *vmock.SignerInfoStore) {
				store.FilterExistingSignersReturns([]view.Identity{}, nil)
			},
			expectedCount: 0,
		},
		{
			name:       "store error returns cache results only",
			identities: []view.Identity{id1, id2},
			preRegister: func(s *Service) {
				s.signers[id1.UniqueID()] = signerEntry{Signer: &vmock.Signer{}}
			},
			setupStore: func(store *vmock.SignerInfoStore) {
				store.FilterExistingSignersReturns(nil, errors.New("store error"))
			},
			expectedCount:  1,
			expectedHashes: []string{id1.UniqueID()},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			signerStore := &vmock.SignerInfoStore{}
			tc.setupStore(signerStore)

			service := NewService(&vmock.SigDeserializer{}, &vmock.AuditInfoStore{}, signerStore)

			if tc.preRegister != nil {
				tc.preRegister(service)
			}

			result := service.AreMe(ctx, tc.identities...)

			require.Len(t, result, tc.expectedCount)
			for _, hash := range tc.expectedHashes {
				// Use assert here because each expected hash is an independent check.
				// We want to see all missing hashes in one test run rather than stop at the first failure.
				assert.Contains(t, result, hash)
			}
		})
	}
}

func TestService_Info(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	identity := view.Identity("test-identity")
	auditInfo := []byte("audit-info")
	expectedInfo := "identity-info"

	tests := []struct {
		name              string
		setupAuditStore   func(*vmock.AuditInfoStore)
		setupDeserializer func(*vmock.SigDeserializer)
		expectedContains  string
	}{
		{
			name: "successful info retrieval",
			setupAuditStore: func(store *vmock.AuditInfoStore) {
				store.GetAuditInfoReturns(auditInfo, nil)
			},
			setupDeserializer: func(des *vmock.SigDeserializer) {
				des.InfoReturns(expectedInfo, nil)
			},
			expectedContains: expectedInfo,
		},
		{
			name: "audit info not found",
			setupAuditStore: func(store *vmock.AuditInfoStore) {
				store.GetAuditInfoReturns(nil, errors.New("not found"))
			},
			setupDeserializer: func(_ *vmock.SigDeserializer) {
				// should not be called
			},
			expectedContains: "unable to identify identity",
		},
		{
			name: "deserializer fails",
			setupAuditStore: func(store *vmock.AuditInfoStore) {
				store.GetAuditInfoReturns(auditInfo, nil)
			},
			setupDeserializer: func(des *vmock.SigDeserializer) {
				des.InfoReturns("", errors.New("deserialization failed"))
			},
			expectedContains: "unable to identify identity",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			auditStore := &vmock.AuditInfoStore{}
			tc.setupAuditStore(auditStore)

			deserializer := &vmock.SigDeserializer{}
			tc.setupDeserializer(deserializer)

			service := NewService(deserializer, auditStore, &vmock.SignerInfoStore{})

			info := service.Info(ctx, identity)

			require.Contains(t, info, tc.expectedContains)
		})
	}
}

func TestService_GetSigner(t *testing.T) {
	t.Parallel()

	identity := view.Identity("test-identity")

	tests := []struct {
		name              string
		preRegister       func(*Service)
		setupDeserializer func(*vmock.SigDeserializer)
		expectedErr       string
		expectSigner      bool
		deserializeCount  int
	}{
		{
			name: "signer in cache",
			preRegister: func(s *Service) {
				s.signers[identity.UniqueID()] = signerEntry{Signer: &vmock.Signer{}}
			},
			setupDeserializer: func(_ *vmock.SigDeserializer) {
				// should not be called
			},
			expectSigner:     true,
			deserializeCount: 0,
		},
		{
			name: "signer not in cache, successful deserialization",
			setupDeserializer: func(des *vmock.SigDeserializer) {
				signer := &vmock.Signer{}
				des.DeserializeSignerReturnsOnCall(0, signer, nil)
			},
			expectSigner:     true,
			deserializeCount: 1,
		},
		{
			name: "deserialization fails",
			setupDeserializer: func(des *vmock.SigDeserializer) {
				des.DeserializeSignerReturns(nil, errors.New("deserialization failed"))
			},
			expectedErr:      "failed deserializing identity for signer",
			deserializeCount: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			deserializer := &vmock.SigDeserializer{}
			tc.setupDeserializer(deserializer)

			service := NewService(deserializer, &vmock.AuditInfoStore{}, &vmock.SignerInfoStore{})

			if tc.preRegister != nil {
				tc.preRegister(service)
			}

			signer, err := service.GetSigner(identity)

			if tc.expectedErr != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.expectedErr)
				require.Nil(t, signer)
			} else {
				require.NoError(t, err)
				if tc.expectSigner {
					require.NotNil(t, signer)
				}
			}

			require.Equal(t, tc.deserializeCount, deserializer.DeserializeSignerCallCount())
		})
	}
}

func TestService_GetVerifier(t *testing.T) {
	t.Parallel()

	identity := view.Identity("test-identity")

	tests := []struct {
		name              string
		preRegister       func(*Service)
		setupDeserializer func(*vmock.SigDeserializer)
		expectedErr       string
		expectVerifier    bool
		deserializeCount  int
	}{
		{
			name: "verifier in cache",
			preRegister: func(s *Service) {
				s.verifiers[identity.UniqueID()] = verifierEntry{Verifier: &vmock.Verifier{}}
			},
			setupDeserializer: func(_ *vmock.SigDeserializer) {
				// should not be called
			},
			expectVerifier:   true,
			deserializeCount: 0,
		},
		{
			name: "verifier not in cache, successful deserialization",
			setupDeserializer: func(des *vmock.SigDeserializer) {
				verifier := &vmock.Verifier{}
				des.DeserializeVerifierReturnsOnCall(0, verifier, nil)
			},
			expectVerifier:   true,
			deserializeCount: 1,
		},
		{
			name: "deserialization fails",
			setupDeserializer: func(des *vmock.SigDeserializer) {
				des.DeserializeVerifierReturns(nil, errors.New("deserialization failed"))
			},
			expectedErr:      "failed deserializing identity for verifier",
			deserializeCount: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			deserializer := &vmock.SigDeserializer{}
			tc.setupDeserializer(deserializer)

			service := NewService(deserializer, &vmock.AuditInfoStore{}, &vmock.SignerInfoStore{})

			if tc.preRegister != nil {
				tc.preRegister(service)
			}

			verifier, err := service.GetVerifier(identity)

			if tc.expectedErr != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.expectedErr)
				require.Nil(t, verifier)
			} else {
				require.NoError(t, err)
				if tc.expectVerifier {
					require.NotNil(t, verifier)
				}
			}

			require.Equal(t, tc.deserializeCount, deserializer.DeserializeVerifierCallCount())

			// A successful lookup is cached: asking again does not deserialize.
			if tc.expectedErr == "" {
				_, err := service.GetVerifier(identity)
				require.NoError(t, err)
				require.Equal(t, tc.deserializeCount, deserializer.DeserializeVerifierCallCount())
				require.Equal(t, 1, len(service.verifiers)+service.cachedVerifiers.Len())
			}
		})
	}
}

// LookupVerifier returns a cached verifier without deserializing, and
// deserializes an unknown identity on every call without caching it.
func TestService_LookupVerifier(t *testing.T) {
	t.Parallel()

	cached, uncached := view.Identity("cached"), view.Identity("uncached")
	cachedVerifier := &vmock.Verifier{}
	deserializer := &vmock.SigDeserializer{}
	deserializer.DeserializeVerifierReturns(&vmock.Verifier{}, nil)
	service := NewService(deserializer, &vmock.AuditInfoStore{}, &vmock.SignerInfoStore{})
	service.verifiers[cached.UniqueID()] = verifierEntry{Verifier: cachedVerifier}

	v, err := service.LookupVerifier(cached)
	require.NoError(t, err)
	require.Same(t, cachedVerifier, v)
	require.Zero(t, deserializer.DeserializeVerifierCallCount())

	for range 2 {
		v, err = service.LookupVerifier(uncached)
		require.NoError(t, err)
		require.NotNil(t, v)
	}
	require.Equal(t, 2, deserializer.DeserializeVerifierCallCount())
	require.Len(t, service.verifiers, 1)
	require.Zero(t, service.cachedVerifiers.Len(), "LookupVerifier does not cache")

	deserializer.DeserializeVerifierReturns(nil, errors.New("deserialization failed"))
	_, err = service.LookupVerifier(uncached)
	require.ErrorContains(t, err, "failed deserializing identity for verifier")
	require.Len(t, service.verifiers, 1)

	_, err = NewService(nil, nil, nil).LookupVerifier(uncached)
	require.ErrorContains(t, err, "no deserializer set")
}

func TestService_GetSigningIdentity(t *testing.T) {
	t.Parallel()

	identity := view.Identity("test-identity")

	tests := []struct {
		name        string
		setupSigner func() view.Signer
		preRegister func(*Service, view.Signer)
		expectedErr string
		expectSI    bool
	}{
		{
			name: "signer implements SigningIdentity",
			setupSigner: func() view.Signer {
				return &vmock.SigningIdentity{}
			},
			preRegister: func(s *Service, signer view.Signer) {
				s.signers[identity.UniqueID()] = signerEntry{Signer: signer}
			},
			expectSI: true,
		},
		{
			name: "signer does not implement SigningIdentity",
			setupSigner: func() view.Signer {
				return &vmock.Signer{}
			},
			preRegister: func(s *Service, signer view.Signer) {
				s.signers[identity.UniqueID()] = signerEntry{Signer: signer}
			},
			expectSI: true,
		},
		{
			name: "signer not found",
			setupSigner: func() view.Signer {
				return nil
			},
			preRegister: func(_ *Service, _ view.Signer) {
				// don't register
			},
			expectedErr: "cannot find signer",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			service := NewService(nil, &vmock.AuditInfoStore{}, &vmock.SignerInfoStore{})
			signer := tc.setupSigner()
			tc.preRegister(service, signer)

			si, err := service.GetSigningIdentity(identity)

			if tc.expectedErr != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.expectedErr)
				require.Nil(t, si)
			} else {
				require.NoError(t, err)
				if tc.expectSI {
					require.NotNil(t, si)
				}
			}
		})
	}
}

func TestSigningIdentityWrapper(t *testing.T) {
	t.Parallel()

	identity := view.Identity("test-identity")
	message := []byte("test-message")
	signature := []byte("test-signature")

	signer := &vmock.Signer{}
	signer.SignReturns(signature, nil)

	verifier := &vmock.Verifier{}
	service := NewService(&vmock.SigDeserializer{}, &vmock.AuditInfoStore{}, &vmock.SignerInfoStore{})
	require.NoError(t, service.RegisterVerifier(identity, verifier))

	si := &si{
		id:        identity,
		signer:    signer,
		verifiers: service,
	}

	t.Run("Sign", func(t *testing.T) {
		t.Parallel()
		sig, err := si.Sign(message)
		require.NoError(t, err)
		require.Equal(t, signature, sig)
		require.Equal(t, 1, signer.SignCallCount())
		require.Equal(t, message, signer.SignArgsForCall(0))
	})

	t.Run("Serialize", func(t *testing.T) {
		t.Parallel()
		serialized, err := si.Serialize()
		require.NoError(t, err)
		require.Equal(t, identity, view.Identity(serialized))
	})

	t.Run("GetPublicVersion", func(t *testing.T) {
		t.Parallel()
		pub := si.GetPublicVersion()
		require.Equal(t, si, pub)
	})

	t.Run("Verify", func(t *testing.T) {
		t.Parallel()
		require.NoError(t, si.Verify(message, signature))
		require.Equal(t, 1, verifier.VerifyCallCount())
		msg, sig := verifier.VerifyArgsForCall(0)
		require.Equal(t, message, msg)
		require.Equal(t, signature, sig)
	})

	t.Run("Verify without verifier", func(t *testing.T) {
		t.Parallel()
		deserializer := &vmock.SigDeserializer{}
		deserializer.DeserializeVerifierReturns(nil, errors.New("no verifier"))
		service := NewService(deserializer, &vmock.AuditInfoStore{}, &vmock.SignerInfoStore{})
		require.NoError(t, service.RegisterSigner(context.Background(), identity, signer, nil))
		signingIdentity, err := service.GetSigningIdentity(identity)
		require.NoError(t, err)
		require.ErrorContains(t, signingIdentity.Verify(message, signature), "no verifier")
	})
}

// An ephemeral signer evicted from the bounded cache is still recognised by IsMe, through
// the signer store, and its signer and verifier are rebuilt with the deserializer.
func TestService_EphemeralSignersAreBounded(t *testing.T) {
	t.Parallel()

	const bound = 4
	stored := map[string]bool{}
	signerKVS := &vmock.SignerInfoStore{}
	signerKVS.PutSignerCalls(func(_ context.Context, id view.Identity) error {
		stored[id.UniqueID()] = true
		return nil
	})
	signerKVS.FilterExistingSignersCalls(func(_ context.Context, ids ...view.Identity) ([]view.Identity, error) {
		var existing []view.Identity
		for _, id := range ids {
			if stored[id.UniqueID()] {
				existing = append(existing, id)
			}
		}
		return existing, nil
	})
	deserializer := &vmock.SigDeserializer{}
	deserializer.DeserializeSignerReturns(&vmock.Signer{}, nil)
	deserializer.DeserializeVerifierReturns(&vmock.Verifier{}, nil)
	service := NewService(deserializer, &vmock.AuditInfoStore{}, signerKVS, WithCacheSize(bound))

	ids := make([]view.Identity, 10*bound)
	for i := range ids {
		ids[i] = view.Identity(fmt.Sprintf("pseudonym-%d", i))
		require.NoError(t, service.RegisterEphemeralSigner(t.Context(), ids[i], &vmock.Signer{}, &vmock.Verifier{}))
	}
	require.LessOrEqual(t, service.cachedSigners.Len(), bound)
	require.LessOrEqual(t, service.cachedVerifiers.Len(), bound)
	require.Empty(t, service.signers, "an ephemeral signer is not kept for good")

	evicted := ids[0]
	_, cached := service.cachedSigners.Get(evicted.UniqueID())
	require.False(t, cached, "the first pseudonym has been evicted")
	require.True(t, service.IsMe(t.Context(), evicted))
	signer, err := service.GetSigner(evicted)
	require.NoError(t, err)
	require.NotNil(t, signer)
	require.Equal(t, 1, deserializer.DeserializeSignerCallCount())
	verifier, err := service.GetVerifier(evicted)
	require.NoError(t, err)
	require.NotNil(t, verifier)
	require.Equal(t, 1, deserializer.DeserializeVerifierCallCount())
}

// A signer registered with RegisterSigner, which a deserializer may not be able to rebuild,
// is never evicted, however many ephemeral signers follow it.
func TestService_RegisteredSignersAreKept(t *testing.T) {
	t.Parallel()

	const bound = 2
	deserializer := &vmock.SigDeserializer{}
	deserializer.DeserializeSignerReturns(nil, errors.New("not supported"))
	service := NewService(deserializer, &vmock.AuditInfoStore{}, &vmock.SignerInfoStore{}, WithCacheSize(bound))

	longTerm := view.Identity("x509")
	longTermSigner := &vmock.Signer{}
	require.NoError(t, service.RegisterSigner(t.Context(), longTerm, longTermSigner, &vmock.Verifier{}))
	for i := range 10 * bound {
		require.NoError(t, service.RegisterEphemeralSigner(t.Context(), view.Identity(fmt.Sprintf("pseudonym-%d", i)), &vmock.Signer{}, nil))
	}

	signer, err := service.GetSigner(longTerm)
	require.NoError(t, err)
	require.Same(t, longTermSigner, signer)
	require.Zero(t, deserializer.DeserializeSignerCallCount())
	_, err = service.GetVerifier(longTerm)
	require.NoError(t, err)
	require.Zero(t, deserializer.DeserializeVerifierCallCount())
}

func TestWithCacheSize(t *testing.T) {
	t.Parallel()

	for _, size := range []int{0, -1} {
		s := NewService(nil, nil, nil, WithCacheSize(size))
		for i := range DefaultCacheSize + 1 {
			_, _ = s.putSignerIfAbsent(fmt.Sprintf("k%d", i), signerEntry{}, true)
		}
		require.LessOrEqual(t, s.cachedSigners.Len(), DefaultCacheSize, "size %d keeps the default bound", size)
		require.Greater(t, s.cachedSigners.Len(), DefaultCacheSize/2)
	}
}
