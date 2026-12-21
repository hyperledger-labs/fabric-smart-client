/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package identity_test

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/identity"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/identity/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/identity/driver/mock"
	vmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/mock"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	vconfig "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/memory"
)

const (
	testCacheSize = 100
)

func TestRegisterIdemixLocalMSP(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	cs := &vmock.ConfigService{}
	cs.IsSetStub = func(key string) bool { return key == "fabric.default" }

	kvsStore, err := memory.NewDriver().NewKVS(t.Context(), vstore.StoreSpec{})
	require.NoError(t, err)
	kvss, err := kvs.New(kvsStore, "", kvs.DefaultCacheSize)
	require.NoError(t, err)

	des := sig.NewMultiplexDeserializer()

	configService, err := config.NewService(cs, "default")
	require.NoError(t, err)
	mspManager := identity.NewLocalMSPManager(configService, kvss, nil, nil, nil, des, testCacheSize)

	require.NoError(t, mspManager.RegisterIdemixMSP(t.Context(), "apple", "./idemix/testdata/idemix", "idemix"))
	ii := mspManager.GetIdentityInfoByLabel(identity.IdemixMSP, "apple")
	require.NotNil(t, ii)
	require.Equal(t, "apple", ii.Name)
	require.Equal(t, "alice", ii.EnrollmentID)

	id, info, err := ii.GetIdentity(t.Context())
	require.NoError(t, err)
	require.NotNil(t, id)
	require.Nil(t, info)
}

func TestIdemixTypeFolder(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	cs, err := vconfig.NewService("./testdata/idemixtypefolder")
	require.NoError(t, err)
	kvsStore, err := memory.NewDriver().NewKVS(t.Context(), vstore.StoreSpec{})
	require.NoError(t, err)
	kvss, err := kvs.New(kvsStore, "", kvs.DefaultCacheSize)
	require.NoError(t, err)
	des := sig.NewMultiplexDeserializer()
	configService, err := config.NewService(cs, "default")
	require.NoError(t, err)
	mspManager := identity.NewLocalMSPManager(configService, kvss, nil, nil, nil, des, testCacheSize)

	require.NoError(t, mspManager.Load(t.Context()))
	require.Equal(t, []string{"idemix", "manager.id1", "manager.id2", "manager.id3", "apple"}, mspManager.Msps())

	for _, s := range mspManager.Msps()[:4] {
		require.NotNil(t, mspManager.GetIdentityInfoByLabel("idemix", s))
	}
}

// provisioningGoroutines counts the running idemix cache provisioning goroutines.
func provisioningGoroutines() int {
	buf := make([]byte, 1<<22)
	return strings.Count(string(buf[:runtime.Stack(buf, true)]), "idemix.(*IdentityCache).provisionIdentities(")
}

// TestRefreshStopsIdemixProvisioning loads idemix MSPs the way a node does, and
// checks that Refresh stops the provisioning goroutines of the caches it
// replaces and Close stops the rest.
func TestRefreshStopsIdemixProvisioning(t *testing.T) { //nolint:paralleltest // counts goroutines process-wide; idemix key import races inside fabric-amcl
	cs, err := vconfig.NewService("./testdata/idemixtypefolder")
	require.NoError(t, err)
	kvsStore, err := memory.NewDriver().NewKVS(t.Context(), vstore.StoreSpec{})
	require.NoError(t, err)
	kvss, err := kvs.New(kvsStore, "", kvs.DefaultCacheSize)
	require.NoError(t, err)
	configService, err := config.NewService(cs, "default")
	require.NoError(t, err)
	mspManager := identity.NewLocalMSPManager(configService, kvss, nil, nil, nil, sig.NewMultiplexDeserializer(), 1)

	idemixMSPs := []string{"idemix", "manager.id1", "manager.id2", "manager.id3"}
	// Each first identity request starts the provisioning of that MSP's cache.
	useIdemixMSPs := func() {
		for _, name := range idemixMSPs {
			_, err := mspManager.GetIdentityByID(t.Context(), name)
			require.NoError(t, err)
		}
	}

	before := provisioningGoroutines()
	require.NoError(t, mspManager.Load(t.Context()))
	useIdemixMSPs()
	require.Equal(t, before+len(idemixMSPs), provisioningGoroutines())

	for range 2 {
		require.NoError(t, mspManager.Refresh(t.Context()))
		useIdemixMSPs()
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			assert.Equal(c, before+len(idemixMSPs), provisioningGoroutines())
		}, time.Second, 10*time.Millisecond, "Refresh must stop the provisioning of the caches it replaces")
	}

	require.NoError(t, mspManager.Close())
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.Equal(c, before, provisioningGoroutines())
	}, time.Second, 10*time.Millisecond, "Close must stop the provisioning of every cache")
}

func TestRegisterX509LocalMSP(t *testing.T) {
	t.Parallel()

	cs := &vmock.ConfigService{}
	cs.IsSetStub = func(key string) bool { return key == "fabric.default" }

	kvsStore, err := memory.NewDriver().NewKVS(t.Context(), vstore.StoreSpec{})
	require.NoError(t, err)
	kvss, err := kvs.New(kvsStore, "", kvs.DefaultCacheSize)
	require.NoError(t, err)

	des := sig.NewMultiplexDeserializer()

	configService, err := config.NewService(cs, "default")
	require.NoError(t, err)
	mspManager := identity.NewLocalMSPManager(configService, kvss, nil, nil, nil, des, testCacheSize)

	require.NoError(t, mspManager.RegisterX509MSP(t.Context(), "apple", "./x509/testdata/msp", "x509"))
	ii := mspManager.GetIdentityInfoByLabel(identity.BccspMSP, "apple")
	require.NotNil(t, ii)
	require.Equal(t, "apple", ii.Name)
	require.Equal(t, "auditor.org1.example.com", ii.EnrollmentID)
	id, info, err := ii.GetIdentity(t.Context())
	require.NoError(t, err)
	require.NotNil(t, id)
	require.NotNil(t, info)
}

func TestX509TypeFolder(t *testing.T) { //nolint:paralleltest // TestRefresh adds an MSP to the same testdata folder
	cs, err := vconfig.NewService("./testdata/x509typefolder")
	require.NoError(t, err)

	kvsStore, err := memory.NewDriver().NewKVS(t.Context(), vstore.StoreSpec{})
	require.NoError(t, err)
	kvss, err := kvs.New(kvsStore, "", kvs.DefaultCacheSize)
	require.NoError(t, err)

	des := sig.NewMultiplexDeserializer()

	configService, err := config.NewService(cs, "default")
	require.NoError(t, err)
	mspManager := identity.NewLocalMSPManager(configService, kvss, nil, nil, nil, des, testCacheSize)

	require.NoError(t, mspManager.Load(t.Context()))
	require.Equal(t, []string{"Admin@org1.example.com", "auditor@org1.example.com", "issuer.id1@org1.example.com"}, mspManager.Msps())

	for _, s := range mspManager.Msps() {
		require.NotNil(t, mspManager.GetIdentityInfoByLabel(identity.BccspMSP, s))
	}
}

func TestRefresh(t *testing.T) {
	t.Parallel()
	cs, err := vconfig.NewService("./testdata/x509typefolder")
	require.NoError(t, err)

	kvsStore, err := memory.NewDriver().NewKVS(t.Context(), vstore.StoreSpec{})
	require.NoError(t, err)
	kvss, err := kvs.New(kvsStore, "", kvs.DefaultCacheSize)
	require.NoError(t, err)
	des := sig.NewMultiplexDeserializer()
	configService, err := config.NewService(cs, "default")
	require.NoError(t, err)
	mspManager := identity.NewLocalMSPManager(configService, kvss, nil, nil, nil, des, testCacheSize)

	require.NoError(t, mspManager.Load(t.Context()))
	require.Equal(t, []string{"Admin@org1.example.com", "auditor@org1.example.com", "issuer.id1@org1.example.com"}, mspManager.Msps())

	for _, s := range mspManager.Msps() {
		require.NotNil(t, mspManager.GetIdentityInfoByLabel(identity.BccspMSP, s))
	}

	// copy new identity and refresh
	require.NoError(t, os.CopyFS("./testdata/x509typefolder/msps/manager@org2.example.com", os.DirFS("./testdata/manager@org2.example.com")))

	require.NoError(t, mspManager.Refresh(t.Context()))
	require.Equal(t, []string{
		"Admin@org1.example.com",
		"auditor@org1.example.com",
		"issuer.id1@org1.example.com",
		"manager@org2.example.com",
	}, mspManager.Msps())

	for _, s := range mspManager.Msps() {
		require.NotNil(t, mspManager.GetIdentityInfoByLabel(identity.BccspMSP, s))
	}

	require.NoError(t, os.RemoveAll("./testdata/x509typefolder/msps/manager@org2.example.com"))

	require.NoError(t, mspManager.Refresh(t.Context()))
	require.Equal(t, []string{
		"Admin@org1.example.com",
		"auditor@org1.example.com",
		"issuer.id1@org1.example.com",
	}, mspManager.Msps())

	for _, s := range mspManager.Msps() {
		require.NotNil(t, mspManager.GetIdentityInfoByLabel(identity.BccspMSP, s))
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
	DefaultSigningIdentity() view.SerializableSigner
	SignerService() driver.SignerService
	CacheSize() int
	Config() driver.Config
	IsMe(ctx context.Context, id view.Identity) bool
	AddMSP(ctx context.Context, name, mspType, enrollmentID string, IdentityGetter fdriver.GetIdentityFunc, closer func()) error
	GetIdentityByID(ctx context.Context, id string) (view.Identity, error)
	Identity(ctx context.Context, label string) (view.Identity, error)
	GetIdentityInfoByIdentity(ctx context.Context, mspType string, id view.Identity) *driver.MSP
	AnonymousIdentity(ctx context.Context) (view.Identity, error)
	RegisterX509MSP(ctx context.Context, id, path, mspID string) error
	Load(ctx context.Context) error
}

// setup creates a test fixture with a configured MSP service and its dependencies.
// It initializes:
// - A mock ConfigService configured to return "default_msp" as the default MSP
// - An in-memory KVS for storage
// - Mock SignerService and BinderService for testing identity operations
// - A configured MSP service ready for testing
func setup(t *testing.T) (mspManager, *mock.SignerService, *mock.BinderService, driver.Config) {
	t.Helper()
	cs := &vmock.ConfigService{}
	cs.IsSetStub = func(key string) bool { return key == "fabric.default" }
	cs.GetStringReturns("default_msp")

	kvsStore, err := memory.NewDriver().NewKVS(t.Context(), vstore.StoreSpec{})
	require.NoError(t, err)
	kvss, err := kvs.New(kvsStore, "", kvs.DefaultCacheSize)
	require.NoError(t, err)

	des := sig.NewMultiplexDeserializer()

	configService, err := config.NewService(cs, "default")
	require.NoError(t, err)

	signerService := &mock.SignerService{}
	binderService := &mock.BinderService{}
	defaultViewIdentity := view.Identity("default_view_identity")

	mspManager := identity.NewLocalMSPManager(configService, kvss, signerService, binderService, defaultViewIdentity, des, testCacheSize)

	return mspManager, signerService, binderService, configService
}

func TestService_DefaultAccessors(t *testing.T) {
	t.Parallel()
	mspManager, signerService, _, configService := setup(t)
	require.Equal(t, "default_msp", mspManager.DefaultMSP())
	require.Equal(t, signerService, mspManager.SignerService())
	require.Equal(t, testCacheSize, mspManager.CacheSize())
	require.Equal(t, configService, mspManager.Config())
}

func TestService_SetDefaultIdentity(t *testing.T) {
	t.Parallel()
	t.Run("MatchingDefaultMSP", func(t *testing.T) {
		t.Parallel()
		mspManager, _, _, _ := setup(t)

		// Load() is needed to initialize the internal defaultMSP field
		// We expect it to fail since no MSPs are configured, but it will set defaultMSP
		_ = mspManager.Load(t.Context())

		id := view.Identity("id1")
		sid := &mock.SigningIdentity{}
		mspManager.SetDefaultIdentity("default_msp", id, sid)
		require.Equal(t, id, mspManager.DefaultIdentity())
		require.Equal(t, sid, mspManager.DefaultSigningIdentity())
	})

	t.Run("NonMatchingID", func(t *testing.T) {
		t.Parallel()
		mspManager, _, _, _ := setup(t)

		// Load() is needed to initialize the internal defaultMSP field
		_ = mspManager.Load(t.Context())

		// Set initial identity
		initialID := view.Identity("initial_id")
		initialSid := &mock.SigningIdentity{}
		mspManager.SetDefaultIdentity("default_msp", initialID, initialSid)

		// Try to set with non-matching id - should be no-op
		newID := view.Identity("new_id")
		newSid := &mock.SigningIdentity{}
		mspManager.SetDefaultIdentity("non_matching_msp", newID, newSid)

		// Verify identity remains unchanged
		require.Equal(t, initialID, mspManager.DefaultIdentity())
		require.Equal(t, initialSid, mspManager.DefaultSigningIdentity())
	})
}

func TestService_IsMe(t *testing.T) {
	t.Parallel()
	id := view.Identity("id1")

	t.Run("True", func(t *testing.T) {
		t.Parallel()
		mspManager, signerService, _, _ := setup(t)
		signerService.IsMeReturns(true)
		require.True(t, mspManager.IsMe(t.Context(), id))
	})

	t.Run("False", func(t *testing.T) {
		t.Parallel()
		mspManager, signerService, _, _ := setup(t)
		signerService.IsMeReturns(false)
		require.False(t, mspManager.IsMe(t.Context(), id))
	})
}

func TestService_GetIdentityByID(t *testing.T) {
	t.Parallel()
	mspManager, _, binderService, _ := setup(t)
	id := view.Identity("id1")

	require.NoError(t, mspManager.AddMSP(t.Context(), "apple", identity.BccspMSP, "enrollment1", func(context.Context) (view.Identity, []byte, error) {
		return id, nil, nil
	}, nil))

	t.Run("ByMSPName", func(t *testing.T) {
		t.Parallel()
		resID, err := mspManager.GetIdentityByID(t.Context(), "apple")
		require.NoError(t, err)
		require.Equal(t, id, resID)
	})

	t.Run("ByEnrollmentID", func(t *testing.T) {
		t.Parallel()
		resID, err := mspManager.GetIdentityByID(t.Context(), "enrollment1")
		require.NoError(t, err)
		require.Equal(t, id, resID)
	})

	t.Run("ViaBinderService", func(t *testing.T) {
		t.Parallel()
		binderID := view.Identity("binder_id")
		binderService.GetIdentityReturns(binderID, nil)
		resID, err := mspManager.GetIdentityByID(t.Context(), "non_existent")
		require.NoError(t, err)
		require.Equal(t, binderID, resID)
	})

	t.Run("NotFound", func(t *testing.T) {
		t.Parallel()
		mspManager, _, binderService, _ := setup(t)
		binderService.GetIdentityReturns(nil, errors.New("identity not found"))
		_, err := mspManager.GetIdentityByID(t.Context(), "non_existent")
		require.Error(t, err)
		require.ErrorContains(t, err, "identity [non_existent] not found")
	})
}

func TestService_Identity(t *testing.T) {
	t.Parallel()
	mspManager, _, _, _ := setup(t)
	id := view.Identity("id1")
	require.NoError(t, mspManager.AddMSP(t.Context(), "apple", identity.BccspMSP, "enrollment1", func(context.Context) (view.Identity, []byte, error) {
		return id, nil, nil
	}, nil))

	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		resID, err := mspManager.Identity(t.Context(), "apple")
		require.NoError(t, err)
		require.Equal(t, id, resID)
	})

	t.Run("NotFound", func(t *testing.T) {
		t.Parallel()
		resID, err := mspManager.Identity(t.Context(), "unknown")
		require.Error(t, err)
		require.Nil(t, resID)
	})
}

func TestService_GetIdentityInfoByIdentity_BCCSP(t *testing.T) {
	t.Parallel()
	mspManager, _, _, _ := setup(t)
	id := view.Identity("id1")

	require.NoError(t, mspManager.AddMSP(t.Context(), "apple", identity.BccspMSP, "enrollment1", func(context.Context) (view.Identity, []byte, error) {
		return id, nil, nil
	}, nil))

	t.Run("MatchingDefaultMSP", func(t *testing.T) {
		t.Parallel()
		info := mspManager.GetIdentityInfoByIdentity(t.Context(), identity.BccspMSP, id)
		require.NotNil(t, info)
		require.Equal(t, "apple", info.Name)
	})

	t.Run("NotFound", func(t *testing.T) {
		t.Parallel()
		require.Nil(t, mspManager.GetIdentityInfoByIdentity(t.Context(), identity.BccspMSP, view.Identity("unknown")))
	})
}

// AddMSP registers a BCCSP identity in memory as an identity of the node's view identity, so
// that it follows a rotation of the view identity.
func TestService_AddMSPRegistersLocalIdentity(t *testing.T) {
	t.Parallel()
	mspManager, _, binderService, _ := setup(t)
	id := view.Identity("id1")

	require.NoError(t, mspManager.AddMSP(t.Context(), "apple", identity.BccspMSP, "enrollment1", func(context.Context) (view.Identity, []byte, error) {
		return id, nil, nil
	}, nil))

	require.Zero(t, binderService.BindCallCount())
	require.Equal(t, 1, binderService.AddLocalIdentitiesCallCount())
	_, longTerm, ids := binderService.AddLocalIdentitiesArgsForCall(0)
	require.Equal(t, view.Identity("default_view_identity"), longTerm)
	require.Equal(t, []view.Identity{id}, ids)
}

func TestService_GetIdentityInfoByIdentity_Idemix(t *testing.T) {
	t.Parallel()
	mspManager, _, _, _ := setup(t)
	idemixID := view.Identity("idemix_id")
	require.NoError(t, mspManager.AddMSP(t.Context(), "orange", identity.IdemixMSP, "enrollment2", func(context.Context) (view.Identity, []byte, error) {
		return idemixID, nil, nil
	}, nil))

	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		info := mspManager.GetIdentityInfoByIdentity(t.Context(), identity.IdemixMSP, idemixID)
		require.NotNil(t, info)
		require.Equal(t, "orange", info.Name)
	})

	t.Run("NotFound", func(t *testing.T) {
		t.Parallel()
		require.Nil(t, mspManager.GetIdentityInfoByIdentity(t.Context(), identity.IdemixMSP, view.Identity("unknown")))
	})
}

func TestService_AnonymousIdentity(t *testing.T) {
	t.Parallel()

	t.Run("BindsDefaultViewIdentity", func(t *testing.T) {
		t.Parallel()
		mspManager, _, binderService, _ := setup(t)
		idemixID := view.Identity("idemix_id")

		initialCount := binderService.BindCallCount()

		require.NoError(t, mspManager.AddMSP(t.Context(), "idemix", identity.IdemixMSP, "idemix_enrollment", func(context.Context) (view.Identity, []byte, error) {
			return idemixID, nil, nil
		}, nil))

		anonID, err := mspManager.AnonymousIdentity(t.Context())
		require.NoError(t, err)
		require.Equal(t, idemixID, anonID)
		require.Equal(t, initialCount+1, binderService.BindCallCount())
		// a pseudonym is new on every call; registering it in memory would grow without bound
		require.Zero(t, binderService.AddLocalIdentitiesCallCount())
	})

	t.Run("IdentityNotFound", func(t *testing.T) {
		t.Parallel()
		mspManager, _, _, _ := setup(t)
		anonID, err := mspManager.AnonymousIdentity(t.Context())
		require.Error(t, err)
		require.Nil(t, anonID)
	})

	t.Run("BindFails", func(t *testing.T) {
		t.Parallel()
		mspManager, _, binderService, _ := setup(t)
		idemixID := view.Identity("idemix_id")
		binderService.BindReturns(errors.New("bind failed"))

		require.NoError(t, mspManager.AddMSP(t.Context(), "idemix", identity.IdemixMSP, "idemix_enrollment", func(context.Context) (view.Identity, []byte, error) {
			return idemixID, nil, nil
		}, nil))

		anonID, err := mspManager.AnonymousIdentity(t.Context())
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
		mspManager, _, binderService, _ := setup(t)
		ctx := callerContext(t)
		require.NoError(t, mspManager.AddMSP(ctx, "idemix", identity.IdemixMSP, "", func(context.Context) (view.Identity, []byte, error) {
			return view.Identity("idemix_id"), nil, nil
		}, nil))
		_, err := mspManager.AnonymousIdentity(ctx)
		require.NoError(t, err)
		c, _, _ := binderService.BindArgsForCall(0)
		require.Equal(t, "caller", callerValue(c))
	})

	t.Run("RegisterX509MSP", func(t *testing.T) {
		t.Parallel()
		mspManager, signerService, binderService, _ := setup(t)
		require.NoError(t, mspManager.RegisterX509MSP(callerContext(t), "apple", "./x509/testdata/msp", "x509"))
		c, _, _, _ := signerService.RegisterSignerArgsForCall(0)
		require.Equal(t, "caller", callerValue(c))
		c, _, _ = binderService.AddLocalIdentitiesArgsForCall(0)
		require.Equal(t, "caller", callerValue(c))
	})

	t.Run("GetIdentityByID", func(t *testing.T) {
		t.Parallel()
		mspManager, _, _, _ := setup(t)
		ctx := callerContext(t)
		var got any
		require.NoError(t, mspManager.AddMSP(ctx, "idemix", identity.IdemixMSP, "", func(c context.Context) (view.Identity, []byte, error) {
			got = callerValue(c)
			return view.Identity("idemix_id"), nil, nil
		}, nil))
		_, err := mspManager.GetIdentityByID(ctx, "idemix")
		require.NoError(t, err)
		require.Equal(t, "caller", got)
	})
}
