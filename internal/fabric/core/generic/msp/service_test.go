/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package msp_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	genericconfig "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/msp"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/msp/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/msp/driver/mock"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/memory"
)

const (
	testCacheSize = 100
)

func TestRegisterIdemixLocalMSP(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	cp := &mock.ConfigProvider{}
	cp.IsSetReturns(false)

	kvsStore, err := memory.NewDriver().NewKVS(t.Context(), "")
	require.NoError(t, err)
	kvss, err := kvs.New(kvsStore, "", kvs.DefaultCacheSize)
	require.NoError(t, err)

	des := sig.NewMultiplexDeserializer()

	config, err := genericconfig.NewService(cp, "default", true)
	require.NoError(t, err)
	mspService := msp.NewLocalMSPManager(config, kvss, nil, nil, nil, des, testCacheSize)

	require.NoError(t, mspService.RegisterIdemixMSP(t.Context(), "apple", "./idemix/testdata/idemix", "idemix"))
	ii := mspService.GetIdentityInfoByLabel(msp.IdemixMSP, "apple")
	require.NotNil(t, ii)
	require.Equal(t, "apple", ii.ID)
	require.Equal(t, "alice", ii.EnrollmentID)

	id, info, err := ii.GetIdentity(t.Context())
	require.NoError(t, err)
	require.NotNil(t, id)
	require.Nil(t, info)
}

func TestIdemixTypeFolder(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	cp, err := config.NewProvider("./testdata/idemixtypefolder")
	require.NoError(t, err)
	kvsStore, err := memory.NewDriver().NewKVS(t.Context(), "")
	require.NoError(t, err)
	kvss, err := kvs.New(kvsStore, "", kvs.DefaultCacheSize)
	require.NoError(t, err)
	des := sig.NewMultiplexDeserializer()
	config, err := genericconfig.NewService(cp, "default", true)
	require.NoError(t, err)
	mspService := msp.NewLocalMSPManager(config, kvss, nil, nil, nil, des, testCacheSize)

	require.NoError(t, mspService.Load(t.Context()))
	require.Equal(t, []string{"idemix", "manager.id1", "manager.id2", "manager.id3", "apple"}, mspService.Msps())

	for _, s := range mspService.Msps()[:4] {
		require.NotNil(t, mspService.GetIdentityInfoByLabel("idemix", s))
	}
}

func TestRegisterX509LocalMSP(t *testing.T) {
	t.Parallel()

	cp := &mock.ConfigProvider{}
	cp.IsSetReturns(false)

	kvsStore, err := memory.NewDriver().NewKVS(t.Context(), "")
	require.NoError(t, err)
	kvss, err := kvs.New(kvsStore, "", kvs.DefaultCacheSize)
	require.NoError(t, err)

	des := sig.NewMultiplexDeserializer()

	config, err := genericconfig.NewService(cp, "default", true)
	require.NoError(t, err)
	mspService := msp.NewLocalMSPManager(config, kvss, nil, nil, nil, des, testCacheSize)

	require.NoError(t, mspService.RegisterX509MSP(t.Context(), "apple", "./x509/testdata/msp", "x509"))
	ii := mspService.GetIdentityInfoByLabel(msp.BccspMSP, "apple")
	require.NotNil(t, ii)
	require.Equal(t, "apple", ii.ID)
	require.Equal(t, "auditor.org1.example.com", ii.EnrollmentID)
	id, info, err := ii.GetIdentity(t.Context())
	require.NoError(t, err)
	require.NotNil(t, id)
	require.NotNil(t, info)
}

func TestX509TypeFolder(t *testing.T) { //nolint:paralleltest // TestRefresh adds an MSP to the same testdata folder
	cp, err := config.NewProvider("./testdata/x509typefolder")
	require.NoError(t, err)

	kvsStore, err := memory.NewDriver().NewKVS(t.Context(), "")
	require.NoError(t, err)
	kvss, err := kvs.New(kvsStore, "", kvs.DefaultCacheSize)
	require.NoError(t, err)

	des := sig.NewMultiplexDeserializer()

	config, err := genericconfig.NewService(cp, "default", true)
	require.NoError(t, err)
	mspService := msp.NewLocalMSPManager(config, kvss, nil, nil, nil, des, testCacheSize)

	require.NoError(t, mspService.Load(t.Context()))
	require.Equal(t, []string{"Admin@org1.example.com", "auditor@org1.example.com", "issuer.id1@org1.example.com"}, mspService.Msps())

	for _, s := range mspService.Msps() {
		require.NotNil(t, mspService.GetIdentityInfoByLabel(msp.BccspMSP, s))
	}
}

func TestRefresh(t *testing.T) {
	t.Parallel()
	cp, err := config.NewProvider("./testdata/x509typefolder")
	require.NoError(t, err)

	kvsStore, err := memory.NewDriver().NewKVS(t.Context(), "")
	require.NoError(t, err)
	kvss, err := kvs.New(kvsStore, "", kvs.DefaultCacheSize)
	require.NoError(t, err)
	des := sig.NewMultiplexDeserializer()
	config, err := genericconfig.NewService(cp, "default", true)
	require.NoError(t, err)
	mspService := msp.NewLocalMSPManager(config, kvss, nil, nil, nil, des, testCacheSize)

	require.NoError(t, mspService.Load(t.Context()))
	require.Equal(t, []string{"Admin@org1.example.com", "auditor@org1.example.com", "issuer.id1@org1.example.com"}, mspService.Msps())

	for _, s := range mspService.Msps() {
		require.NotNil(t, mspService.GetIdentityInfoByLabel(msp.BccspMSP, s))
	}

	// copy new identity and refresh
	require.NoError(t, os.CopyFS("./testdata/x509typefolder/msps/manager@org2.example.com", os.DirFS("./testdata/manager@org2.example.com")))

	require.NoError(t, mspService.Refresh(t.Context()))
	require.Equal(t, []string{
		"Admin@org1.example.com",
		"auditor@org1.example.com",
		"issuer.id1@org1.example.com",
		"manager@org2.example.com",
	}, mspService.Msps())

	for _, s := range mspService.Msps() {
		require.NotNil(t, mspService.GetIdentityInfoByLabel(msp.BccspMSP, s))
	}

	require.NoError(t, os.RemoveAll("./testdata/x509typefolder/msps/manager@org2.example.com"))

	require.NoError(t, mspService.Refresh(t.Context()))
	require.Equal(t, []string{
		"Admin@org1.example.com",
		"auditor@org1.example.com",
		"issuer.id1@org1.example.com",
	}, mspService.Msps())

	for _, s := range mspService.Msps() {
		require.NotNil(t, mspService.GetIdentityInfoByLabel(msp.BccspMSP, s))
	}
}

// mspManager is a test interface that defines the methods needed for testing the MSP
// service.
// It allows us to test the service's exported behavior without depending on internal
// implementation details.
type mspManager interface {
	DefaultMSP() string
	SetDefaultIdentity(id string, defaultIdentity view.Identity, defaultSigningIdentity driver.SigningIdentity)
	DefaultIdentity() view.Identity
	DefaultSigningIdentity() fdriver.SigningIdentity
	SignerService() driver.SignerService
	CacheSize() int
	Config() driver.Config
	IsMe(ctx context.Context, id view.Identity) bool
	AddMSP(ctx context.Context, name, mspType, enrollmentID string, IdentityGetter fdriver.GetIdentityFunc) error
	GetIdentityByID(ctx context.Context, id string) (view.Identity, error)
	Identity(ctx context.Context, label string) (view.Identity, error)
	GetIdentityInfoByIdentity(ctx context.Context, mspType string, id view.Identity) *fdriver.IdentityInfo
	AnonymousIdentity(ctx context.Context) (view.Identity, error)
	RegisterX509MSP(ctx context.Context, id, path, mspID string) error
	Load(ctx context.Context) error
}

// setup creates a test fixture with a configured MSP service and its dependencies.
// It initializes:
// - A mock ConfigProvider configured to return "default_msp" as the default MSP
// - An in-memory KVS for storage
// - Mock SignerService and BinderService for testing identity operations
// - A configured MSP service ready for testing
func setup(t *testing.T) (mspManager, *mock.SignerService, *mock.BinderService, driver.Config) {
	t.Helper()
	cp := &mock.ConfigProvider{}
	cp.IsSetReturns(false)
	cp.GetStringReturns("default_msp")

	kvsStore, err := memory.NewDriver().NewKVS(t.Context(), "")
	require.NoError(t, err)
	kvss, err := kvs.New(kvsStore, "", kvs.DefaultCacheSize)
	require.NoError(t, err)

	des := sig.NewMultiplexDeserializer()

	config, err := genericconfig.NewService(cp, "default", true)
	require.NoError(t, err)

	signerService := &mock.SignerService{}
	binderService := &mock.BinderService{}
	defaultViewIdentity := view.Identity("default_view_identity")

	mspService := msp.NewLocalMSPManager(config, kvss, signerService, binderService, defaultViewIdentity, des, testCacheSize)

	return mspService, signerService, binderService, config
}

func TestService_DefaultAccessors(t *testing.T) {
	t.Parallel()
	mspService, signerService, _, config := setup(t)
	require.Equal(t, "default_msp", mspService.DefaultMSP())
	require.Equal(t, signerService, mspService.SignerService())
	require.Equal(t, testCacheSize, mspService.CacheSize())
	require.Equal(t, config, mspService.Config())
}

func TestService_SetDefaultIdentity(t *testing.T) {
	t.Parallel()
	t.Run("MatchingDefaultMSP", func(t *testing.T) {
		t.Parallel()
		mspService, _, _, _ := setup(t)

		// Load() is needed to initialize the internal defaultMSP field
		// We expect it to fail since no MSPs are configured, but it will set defaultMSP
		_ = mspService.Load(t.Context())

		id := view.Identity("id1")
		sid := &mock.SigningIdentity{}
		mspService.SetDefaultIdentity("default_msp", id, sid)
		require.Equal(t, id, mspService.DefaultIdentity())
		require.Equal(t, sid, mspService.DefaultSigningIdentity())
	})

	t.Run("NonMatchingID", func(t *testing.T) {
		t.Parallel()
		mspService, _, _, _ := setup(t)

		// Load() is needed to initialize the internal defaultMSP field
		_ = mspService.Load(t.Context())

		// Set initial identity
		initialID := view.Identity("initial_id")
		initialSid := &mock.SigningIdentity{}
		mspService.SetDefaultIdentity("default_msp", initialID, initialSid)

		// Try to set with non-matching id - should be no-op
		newID := view.Identity("new_id")
		newSid := &mock.SigningIdentity{}
		mspService.SetDefaultIdentity("non_matching_msp", newID, newSid)

		// Verify identity remains unchanged
		require.Equal(t, initialID, mspService.DefaultIdentity())
		require.Equal(t, initialSid, mspService.DefaultSigningIdentity())
	})
}

func TestService_IsMe(t *testing.T) {
	t.Parallel()
	id := view.Identity("id1")

	t.Run("True", func(t *testing.T) {
		t.Parallel()
		mspService, signerService, _, _ := setup(t)
		signerService.IsMeReturns(true)
		require.True(t, mspService.IsMe(t.Context(), id))
	})

	t.Run("False", func(t *testing.T) {
		t.Parallel()
		mspService, signerService, _, _ := setup(t)
		signerService.IsMeReturns(false)
		require.False(t, mspService.IsMe(t.Context(), id))
	})
}

func TestService_GetIdentityByID(t *testing.T) {
	t.Parallel()
	mspService, _, binderService, _ := setup(t)
	id := view.Identity("id1")

	require.NoError(t, mspService.AddMSP(t.Context(), "apple", msp.BccspMSP, "enrollment1", func(context.Context) (view.Identity, []byte, error) {
		return id, nil, nil
	}))

	t.Run("ByMSPName", func(t *testing.T) {
		t.Parallel()
		resID, err := mspService.GetIdentityByID(t.Context(), "apple")
		require.NoError(t, err)
		require.Equal(t, id, resID)
	})

	t.Run("ByEnrollmentID", func(t *testing.T) {
		t.Parallel()
		resID, err := mspService.GetIdentityByID(t.Context(), "enrollment1")
		require.NoError(t, err)
		require.Equal(t, id, resID)
	})

	t.Run("ViaBinderService", func(t *testing.T) {
		t.Parallel()
		binderID := view.Identity("binder_id")
		binderService.GetIdentityReturns(binderID, nil)
		resID, err := mspService.GetIdentityByID(t.Context(), "non_existent")
		require.NoError(t, err)
		require.Equal(t, binderID, resID)
	})

	t.Run("NotFound", func(t *testing.T) {
		t.Parallel()
		mspService, _, binderService, _ := setup(t)
		binderService.GetIdentityReturns(nil, errors.New("identity not found"))
		_, err := mspService.GetIdentityByID(t.Context(), "non_existent")
		require.Error(t, err)
		require.ErrorContains(t, err, "identity [non_existent] not found")
	})
}

func TestService_Identity(t *testing.T) {
	t.Parallel()
	mspService, _, _, _ := setup(t)
	id := view.Identity("id1")
	require.NoError(t, mspService.AddMSP(t.Context(), "apple", msp.BccspMSP, "enrollment1", func(context.Context) (view.Identity, []byte, error) {
		return id, nil, nil
	}))

	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		resID, err := mspService.Identity(t.Context(), "apple")
		require.NoError(t, err)
		require.Equal(t, id, resID)
	})

	t.Run("NotFound", func(t *testing.T) {
		t.Parallel()
		resID, err := mspService.Identity(t.Context(), "unknown")
		require.Error(t, err)
		require.Nil(t, resID)
	})
}

func TestService_GetIdentityInfoByIdentity_BCCSP(t *testing.T) {
	t.Parallel()
	mspService, _, _, _ := setup(t)
	id := view.Identity("id1")

	require.NoError(t, mspService.AddMSP(t.Context(), "apple", msp.BccspMSP, "enrollment1", func(context.Context) (view.Identity, []byte, error) {
		return id, nil, nil
	}))

	t.Run("MatchingDefaultMSP", func(t *testing.T) {
		t.Parallel()
		info := mspService.GetIdentityInfoByIdentity(t.Context(), msp.BccspMSP, id)
		require.NotNil(t, info)
		require.Equal(t, "apple", info.ID)
	})

	t.Run("NotFound", func(t *testing.T) {
		t.Parallel()
		require.Nil(t, mspService.GetIdentityInfoByIdentity(t.Context(), msp.BccspMSP, view.Identity("unknown")))
	})
}

// AddMSP registers a BCCSP identity in memory as an identity of the node's view identity, so
// that it follows a rotation of the view identity.
func TestService_AddMSPRegistersLocalIdentity(t *testing.T) {
	t.Parallel()
	mspService, _, binderService, _ := setup(t)
	id := view.Identity("id1")

	require.NoError(t, mspService.AddMSP(t.Context(), "apple", msp.BccspMSP, "enrollment1", func(context.Context) (view.Identity, []byte, error) {
		return id, nil, nil
	}))

	require.Zero(t, binderService.BindCallCount())
	require.Equal(t, 1, binderService.AddLocalIdentitiesCallCount())
	_, longTerm, ids := binderService.AddLocalIdentitiesArgsForCall(0)
	require.Equal(t, view.Identity("default_view_identity"), longTerm)
	require.Equal(t, []view.Identity{id}, ids)
}

func TestService_GetIdentityInfoByIdentity_Idemix(t *testing.T) {
	t.Parallel()
	mspService, _, _, _ := setup(t)
	idemixID := view.Identity("idemix_id")
	require.NoError(t, mspService.AddMSP(t.Context(), "orange", msp.IdemixMSP, "enrollment2", func(context.Context) (view.Identity, []byte, error) {
		return idemixID, nil, nil
	}))

	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		info := mspService.GetIdentityInfoByIdentity(t.Context(), msp.IdemixMSP, idemixID)
		require.NotNil(t, info)
		require.Equal(t, "orange", info.ID)
	})

	t.Run("NotFound", func(t *testing.T) {
		t.Parallel()
		require.Nil(t, mspService.GetIdentityInfoByIdentity(t.Context(), msp.IdemixMSP, view.Identity("unknown")))
	})
}

func TestService_AnonymousIdentity(t *testing.T) {
	t.Parallel()

	t.Run("BindsDefaultViewIdentity", func(t *testing.T) {
		t.Parallel()
		mspService, _, binderService, _ := setup(t)
		idemixID := view.Identity("idemix_id")

		initialCount := binderService.BindCallCount()

		require.NoError(t, mspService.AddMSP(t.Context(), "idemix", msp.IdemixMSP, "idemix_enrollment", func(context.Context) (view.Identity, []byte, error) {
			return idemixID, nil, nil
		}))

		anonID, err := mspService.AnonymousIdentity(t.Context())
		require.NoError(t, err)
		require.Equal(t, idemixID, anonID)
		require.Equal(t, initialCount+1, binderService.BindCallCount())
		// a pseudonym is new on every call; registering it in memory would grow without bound
		require.Zero(t, binderService.AddLocalIdentitiesCallCount())
	})

	t.Run("IdentityNotFound", func(t *testing.T) {
		t.Parallel()
		mspService, _, _, _ := setup(t)
		anonID, err := mspService.AnonymousIdentity(t.Context())
		require.Error(t, err)
		require.Nil(t, anonID)
	})

	t.Run("BindFails", func(t *testing.T) {
		t.Parallel()
		mspService, _, binderService, _ := setup(t)
		idemixID := view.Identity("idemix_id")
		binderService.BindReturns(errors.New("bind failed"))

		require.NoError(t, mspService.AddMSP(t.Context(), "idemix", msp.IdemixMSP, "idemix_enrollment", func(context.Context) (view.Identity, []byte, error) {
			return idemixID, nil, nil
		}))

		anonID, err := mspService.AnonymousIdentity(t.Context())
		require.Error(t, err)
		require.Nil(t, anonID)
	})
}

type callerKey struct{}

// callerContext returns a context that callerValue recognizes.
func callerContext(t *testing.T) context.Context {
	t.Helper()
	return context.WithValue(t.Context(), callerKey{}, "caller")
}

func callerValue(ctx context.Context) any { return ctx.Value(callerKey{}) }

// The caller's context reaches the binder and the signer service, so a cancelled
// view stops the writes and their spans have the view's span as parent.
func TestService_PassesCallerContext(t *testing.T) {
	t.Parallel()

	t.Run("AnonymousIdentity", func(t *testing.T) {
		t.Parallel()
		mspService, _, binderService, _ := setup(t)
		ctx := callerContext(t)
		require.NoError(t, mspService.AddMSP(ctx, "idemix", msp.IdemixMSP, "", func(context.Context) (view.Identity, []byte, error) {
			return view.Identity("idemix_id"), nil, nil
		}))
		_, err := mspService.AnonymousIdentity(ctx)
		require.NoError(t, err)
		c, _, _ := binderService.BindArgsForCall(0)
		require.Equal(t, "caller", callerValue(c))
	})

	t.Run("RegisterX509MSP", func(t *testing.T) {
		t.Parallel()
		mspService, signerService, binderService, _ := setup(t)
		require.NoError(t, mspService.RegisterX509MSP(callerContext(t), "apple", "./x509/testdata/msp", "x509"))
		c, _, _, _ := signerService.RegisterSignerArgsForCall(0)
		require.Equal(t, "caller", callerValue(c))
		c, _, _ = binderService.AddLocalIdentitiesArgsForCall(0)
		require.Equal(t, "caller", callerValue(c))
	})

	t.Run("GetIdentityByID", func(t *testing.T) {
		t.Parallel()
		mspService, _, _, _ := setup(t)
		ctx := callerContext(t)
		var got any
		require.NoError(t, mspService.AddMSP(ctx, "idemix", msp.IdemixMSP, "", func(c context.Context) (view.Identity, []byte, error) {
			got = callerValue(c)
			return view.Identity("idemix_id"), nil, nil
		}))
		_, err := mspService.GetIdentityByID(ctx, "idemix")
		require.NoError(t, err)
		require.Equal(t, "caller", got)
	})
}
