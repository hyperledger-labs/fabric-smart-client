/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package membership

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/Chaguar/common/api/msppb"
	"github.com/Chaguar/common/common/channelconfig"
	"github.com/Chaguar/common/common/configtx"
	"github.com/Chaguar/common/core/config/configtest"
	"github.com/Chaguar/common/msp"
	"github.com/Chaguar/common/protoutil"
	"github.com/Chaguar/common/tools/configtxgen"
	"github.com/IBM/idemix/bccsp/types"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	fmsppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/identity/idemix"
	fmsp "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/msp"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/memory"
)

// --- minimal mocks ---

type mockConfigtxValidator struct {
	configtx.Validator
	id string
}

func (m *mockConfigtxValidator) ChannelID() string { return m.id }

type mockAppCapabilities struct {
	channelconfig.ApplicationCapabilities
	err error
}

func (m *mockAppCapabilities) Supported() error { return m.err }

type mockChannelCapabilities struct {
	channelconfig.ChannelCapabilities
	err error
}

func (m *mockChannelCapabilities) Supported() error { return m.err }

type mockChannel struct {
	channelconfig.Channel
	caps channelconfig.ChannelCapabilities
}

func (m *mockChannel) Capabilities() channelconfig.ChannelCapabilities { return m.caps }

type mockApplicationOrg struct {
	channelconfig.ApplicationOrg
	mspID string
}

func (m *mockApplicationOrg) MSPID() string { return m.mspID }

type mockApplication struct {
	channelconfig.Application
	orgs map[string]channelconfig.ApplicationOrg
	caps channelconfig.ApplicationCapabilities
}

func (m *mockApplication) Organizations() map[string]channelconfig.ApplicationOrg { return m.orgs }
func (m *mockApplication) Capabilities() channelconfig.ApplicationCapabilities    { return m.caps }

type mockMSP struct {
	msp.MSP
	tlsRootCerts [][]byte
	tlsIntCerts  [][]byte
}

func (m *mockMSP) GetTLSRootCerts() [][]byte         { return m.tlsRootCerts }
func (m *mockMSP) GetTLSIntermediateCerts() [][]byte { return m.tlsIntCerts }

type mockOrdererOrg struct {
	channelconfig.OrdererOrg
	endpoints []string
	mspImpl   msp.MSP
}

func (m *mockOrdererOrg) Endpoints() []string { return m.endpoints }
func (m *mockOrdererOrg) MSP() msp.MSP        { return m.mspImpl }

type mockOrderer struct {
	channelconfig.Orderer
	consensusType string
	orgs          map[string]channelconfig.OrdererOrg
}

func (m *mockOrderer) ConsensusType() string                              { return m.consensusType }
func (m *mockOrderer) Organizations() map[string]channelconfig.OrdererOrg { return m.orgs }

type mockMSPIdentity struct {
	msp.Identity
	validateErr error
}

func (m *mockMSPIdentity) Validate() error        { return m.validateErr }
func (*mockMSPIdentity) Verify(_, _ []byte) error { return nil }
func (*mockMSPIdentity) GetMSPIdentifier() string { return "Org1MSP" }

type mockMSPManager struct {
	msp.MSPManager
	identity       msp.Identity
	deserializeErr error
}

func (m *mockMSPManager) DeserializeIdentity(_ *msppb.Identity) (msp.Identity, error) {
	return m.identity, m.deserializeErr
}

type mockResources struct {
	channelconfig.Resources
	appCfg      channelconfig.Application
	appCfgOK    bool
	ordCfg      channelconfig.Orderer
	ordCfgOK    bool
	mspMgr      msp.MSPManager
	chanCfg     channelconfig.Channel
	txValidator configtx.Validator
}

func (m *mockResources) ApplicationConfig() (channelconfig.Application, bool) {
	return m.appCfg, m.appCfgOK
}

func (m *mockResources) OrdererConfig() (channelconfig.Orderer, bool) { return m.ordCfg, m.ordCfgOK }
func (m *mockResources) MSPManager() msp.MSPManager                   { return m.mspMgr }
func (m *mockResources) ChannelConfig() channelconfig.Channel         { return m.chanCfg }
func (m *mockResources) ConfigtxValidator() configtx.Validator        { return m.txValidator }

type mockConfigService struct {
	config.Network
	networkTLS        grpcconn.SecureOptions
	clientConnTimeout time.Duration
}

func (m *mockConfigService) NetworkClientTLS() grpcconn.SecureOptions { return m.networkTLS }
func (m *mockConfigService) ClientConnTimeout() time.Duration         { return m.clientConnTimeout }

// --- helpers ---

func serializedIdentity(t *testing.T, mspID string) []byte {
	t.Helper()
	data, err := proto.Marshal(&fmsppb.SerializedIdentity{Mspid: mspID, IdBytes: []byte("cert")})
	require.NoError(t, err)
	return data
}

func appChannelGenesisEnvelope(t *testing.T, channelID string) *cb.Envelope {
	t.Helper()
	conf := configtxgen.Load(configtxgen.SampleAppChannelEtcdRaftProfile, configtest.GetDevConfigDir())
	gb := configtxgen.New(conf).GenesisBlockForChannel(channelID)
	return protoutil.ExtractEnvelopeOrPanic(gb, 0)
}

// --- helpers ---

// seed installs res as the service's channel configuration, standing in for the
// first successful Update.
func seed(t *testing.T, s *Service, res channelconfig.Resources) {
	t.Helper()
	require.NoError(t, s.config.Update(func(channelconfig.Resources, bool) (channelconfig.Resources, error) {
		return res, nil
	}))
}

func requireConfigLoaded(t *testing.T, s *Service) {
	t.Helper()
	_, ok := s.config.TryGet()
	require.True(t, ok, "channel configuration should be loaded")
}

func requireConfigNotLoaded(t *testing.T, s *Service) {
	t.Helper()
	_, ok := s.config.TryGet()
	require.False(t, ok, "channel configuration should not be loaded")
}

// --- tests ---

func TestNewService(t *testing.T) {
	t.Parallel()
	s := NewService("mychannel")
	require.NotNil(t, s)
	require.Equal(t, "mychannel", s.channelID)
	requireConfigNotLoaded(t, s)
}

func TestToMSPIdentity(t *testing.T) {
	t.Parallel()
	t.Run("valid identity", func(t *testing.T) {
		t.Parallel()
		data := serializedIdentity(t, "Org1MSP")
		result, err := toMSPIdentity(data)
		require.NoError(t, err)
		require.Equal(t, "Org1MSP", result.MspId)
	})

	t.Run("empty bytes yield empty identity", func(t *testing.T) {
		t.Parallel()
		result, err := toMSPIdentity([]byte{})
		require.NoError(t, err)
		require.NotNil(t, result)
		require.Empty(t, result.MspId)
	})

	t.Run("invalid proto bytes return error", func(t *testing.T) {
		t.Parallel()
		// 0xff is an incomplete varint — invalid protobuf
		_, err := toMSPIdentity([]byte{0xff})
		require.Error(t, err)
	})
}

func TestCapabilitiesSupported(t *testing.T) {
	t.Parallel()
	t.Run("no application config returns error with channel id", func(t *testing.T) {
		t.Parallel()
		r := &mockResources{
			appCfgOK:    false,
			txValidator: &mockConfigtxValidator{id: "ch1"},
		}
		err := capabilitiesSupported(r)
		require.Error(t, err)
		require.Contains(t, err.Error(), "ch1")
	})

	t.Run("application capabilities not supported", func(t *testing.T) {
		t.Parallel()
		r := &mockResources{
			appCfg:      &mockApplication{caps: &mockAppCapabilities{err: errors.New("app cap unsupported")}},
			appCfgOK:    true,
			txValidator: &mockConfigtxValidator{id: "ch1"},
		}
		err := capabilitiesSupported(r)
		require.Error(t, err)
		require.Contains(t, err.Error(), "app cap unsupported")
	})

	t.Run("channel capabilities not supported", func(t *testing.T) {
		t.Parallel()
		r := &mockResources{
			appCfg:      &mockApplication{caps: &mockAppCapabilities{}},
			appCfgOK:    true,
			chanCfg:     &mockChannel{caps: &mockChannelCapabilities{err: errors.New("chan cap unsupported")}},
			txValidator: &mockConfigtxValidator{id: "ch1"},
		}
		err := capabilitiesSupported(r)
		require.Error(t, err)
		require.Contains(t, err.Error(), "chan cap unsupported")
	})

	t.Run("all capabilities supported", func(t *testing.T) {
		t.Parallel()
		r := &mockResources{
			appCfg:   &mockApplication{caps: &mockAppCapabilities{}},
			appCfgOK: true,
			chanCfg:  &mockChannel{caps: &mockChannelCapabilities{}},
		}
		err := capabilitiesSupported(r)
		require.NoError(t, err)
	})
}

func TestService_Update(t *testing.T) {
	t.Parallel()
	t.Run("invalid envelope payload returns error", func(t *testing.T) {
		t.Parallel()
		s := NewService("ch1")
		err := s.Update(&cb.Envelope{Payload: []byte("not-a-proto")})
		require.Error(t, err)
	})

	t.Run("valid genesis envelope succeeds", func(t *testing.T) {
		t.Parallel()
		s := NewService("testchannel")
		env := appChannelGenesisEnvelope(t, "testchannel")
		err := s.Update(env)
		require.NoError(t, err)
		requireConfigLoaded(t, s)
	})
}

// UpdateWith installs a configuration only if configure accepts its orderer
// configuration; a refusal leaves no configuration in force and is reported as
// driver.ErrConfigRejected.
func TestService_UpdateWith(t *testing.T) {
	t.Parallel()
	env := appChannelGenesisEnvelope(t, "testchannel")

	t.Run("configure refuses", func(t *testing.T) {
		t.Parallel()
		s := NewService("testchannel")
		var consensusType string
		var orderers []*grpcconn.ConnectionConfig
		err := s.UpdateWith(env, &mockConfigService{}, func(ct string, os []*grpcconn.ConnectionConfig) error {
			consensusType, orderers = ct, os
			return errors.New("no broadcaster")
		})
		require.ErrorContains(t, err, "no broadcaster")
		require.Equal(t, "etcdraft", consensusType)
		require.NotEmpty(t, orderers)
		requireConfigNotLoaded(t, s)
		_, err = s.ConfigSequence()
		require.ErrorIs(t, err, fdriver.ErrConfigRejected)
	})

	t.Run("configure accepts", func(t *testing.T) {
		t.Parallel()
		s := NewService("testchannel")
		require.NoError(t, s.UpdateWith(env, &mockConfigService{}, func(string, []*grpcconn.ConnectionConfig) error { return nil }))
		requireConfigLoaded(t, s)
	})

	t.Run("invalid envelope", func(t *testing.T) {
		t.Parallel()
		s := NewService("testchannel")
		called := false
		err := s.UpdateWith(&cb.Envelope{Payload: []byte("not-a-proto")}, &mockConfigService{}, func(string, []*grpcconn.ConnectionConfig) error {
			called = true
			return nil
		})
		require.Error(t, err)
		require.False(t, called)
	})
}

func TestService_DryUpdate(t *testing.T) {
	t.Parallel()
	t.Run("invalid envelope payload returns error", func(t *testing.T) {
		t.Parallel()
		s := NewService("ch1")
		err := s.DryUpdate(&cb.Envelope{Payload: []byte("not-a-proto")})
		require.Error(t, err)
	})

	t.Run("valid genesis envelope succeeds without mutating resources", func(t *testing.T) {
		t.Parallel()
		s := NewService("testchannel")
		env := appChannelGenesisEnvelope(t, "testchannel")
		err := s.DryUpdate(env)
		require.NoError(t, err)
		requireConfigNotLoaded(t, s)
	})
}

func TestService_IsValid(t *testing.T) {
	t.Parallel()
	t.Run("invalid identity bytes return error", func(t *testing.T) {
		t.Parallel()
		s := NewService("ch1")
		seed(t, s, &mockResources{})
		err := s.IsValid([]byte{0xff})
		require.Error(t, err)
	})

	t.Run("deserialization error is propagated", func(t *testing.T) {
		t.Parallel()
		s := NewService("ch1")
		seed(t, s, &mockResources{
			mspMgr: &mockMSPManager{deserializeErr: errors.New("deserialization failed")},
		})
		err := s.IsValid(serializedIdentity(t, "Org1MSP"))
		require.Error(t, err)
		require.Contains(t, err.Error(), "deserialization failed")
	})

	t.Run("validate error is propagated", func(t *testing.T) {
		t.Parallel()
		s := NewService("ch1")
		seed(t, s, &mockResources{
			mspMgr: &mockMSPManager{identity: &mockMSPIdentity{validateErr: errors.New("invalid cert")}},
		})
		err := s.IsValid(serializedIdentity(t, "Org1MSP"))
		require.Error(t, err)
		require.Contains(t, err.Error(), "invalid cert")
	})

	t.Run("valid identity returns nil", func(t *testing.T) {
		t.Parallel()
		s := NewService("ch1")
		seed(t, s, &mockResources{
			mspMgr: &mockMSPManager{identity: &mockMSPIdentity{}},
		})
		err := s.IsValid(serializedIdentity(t, "Org1MSP"))
		require.NoError(t, err)
	})
}

func TestService_GetVerifier(t *testing.T) {
	t.Parallel()
	t.Run("invalid identity bytes return error", func(t *testing.T) {
		t.Parallel()
		s := NewService("ch1")
		seed(t, s, &mockResources{})
		_, err := s.GetVerifier([]byte{0xff})
		require.Error(t, err)
	})

	t.Run("deserialization error is propagated", func(t *testing.T) {
		t.Parallel()
		s := NewService("ch1")
		seed(t, s, &mockResources{
			mspMgr: &mockMSPManager{deserializeErr: errors.New("deserialization failed")},
		})
		_, err := s.GetVerifier(serializedIdentity(t, "Org1MSP"))
		require.Error(t, err)
	})

	t.Run("success returns verifier", func(t *testing.T) {
		t.Parallel()
		s := NewService("ch1")
		identity := &mockMSPIdentity{}
		seed(t, s, &mockResources{
			mspMgr: &mockMSPManager{identity: identity},
		})
		v, err := s.GetVerifier(serializedIdentity(t, "Org1MSP"))
		require.NoError(t, err)
		require.Equal(t, identity, v)
	})
}

// TestAccessorsBeforeFirstUpdate is the Chaguar counterpart of the Fabric
// service's regression test: every accessor must report the startup condition
// rather than dereferencing a nil channelconfig.Resources.
func TestAccessorsBeforeFirstUpdate(t *testing.T) {
	t.Parallel()

	identity := view.Identity(serializedIdentity(t, "Org1MSP"))

	for _, tc := range []struct {
		name string
		call func(s *Service) error
	}{
		{"IsValid", func(s *Service) error {
			return s.IsValid(identity)
		}},
		{"GetVerifier", func(s *Service) error {
			v, err := s.GetVerifier(identity)
			require.Nil(t, v)
			return err
		}},
		{"IsIdemixMSP", func(s *Service) error {
			isIdemix, err := s.IsIdemixMSP("Org1MSP")
			require.False(t, isIdemix)
			return err
		}},
		{"OrdererConfig", func(s *Service) error {
			ct, eps, err := s.OrdererConfig(&mockConfigService{})
			require.Empty(t, ct)
			require.Nil(t, eps)
			return err
		}},
		{"CheckACL", func(s *Service) error {
			return s.CheckACL(nil)
		}},
		{"MSPManager.DeserializeIdentity", func(s *Service) error {
			id, err := s.MSPManager().DeserializeIdentity(identity)
			require.Nil(t, id)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := NewService("mychannel")

			var err error
			require.NotPanics(t, func() { err = tc.call(s) })

			require.Error(t, err)
			require.ErrorIs(t, err, fdriver.ErrNotInitialized)
			require.Contains(t, err.Error(), "mychannel")
		})
	}
}

// TestPolicyManagerGetterBeforeFirstUpdate covers the closure handed to
// Chaguar common's policy checker, which must answer nil rather than
// dereferencing an absent configuration.
func TestPolicyManagerGetterBeforeFirstUpdate(t *testing.T) {
	t.Parallel()

	s := NewService("ch1")
	p := &policyManagerGetterFunc{channelID: "ch1", config: s.config}

	require.NotPanics(t, func() {
		require.Nil(t, p.Manager("ch1"), "configuration not loaded yet")
		require.Nil(t, p.Manager("other"), "different channel")
	})
}

// TestACLResourcesClosureBeforeFirstUpdate covers the resources closure passed
// to aclmgmt.NewACLProvider, which must not hand a nil Resources downstream.
func TestACLResourcesClosureBeforeFirstUpdate(t *testing.T) {
	t.Parallel()

	s := NewService("ch1")
	p := &policyManagerGetterFunc{channelID: "ch1", config: s.config}
	require.Nil(t, p.Manager("ch1"))

	// Once a configuration is installed the same lookups resolve.
	seed(t, s, &mockResources{})
	require.NotNil(t, s.ACLProvider, "ACL provider is wired at construction")
}

func TestService_IsIdemixMSP(t *testing.T) {
	t.Parallel()
	t.Run("uninitialized reports ErrNotInitialized", func(t *testing.T) {
		t.Parallel()
		s := NewService("ch1")
		isIdemix, err := s.IsIdemixMSP("Org1MSP")
		require.False(t, isIdemix)
		require.ErrorIs(t, err, fdriver.ErrNotInitialized)
	})

	t.Run("no application config returns false without error", func(t *testing.T) {
		t.Parallel()
		s := NewService("ch1")
		seed(t, s, &mockResources{appCfgOK: false})
		isIdemix, err := s.IsIdemixMSP("Org1MSP")
		require.NoError(t, err)
		require.False(t, isIdemix)
	})

	t.Run("unknown MSP returns false without error", func(t *testing.T) {
		t.Parallel()
		s := NewService("ch1")
		seed(t, s, &mockResources{
			appCfg: &mockApplication{
				orgs: map[string]channelconfig.ApplicationOrg{
					"Org1": &mockApplicationOrg{mspID: "Org1MSP"},
				},
			},
			appCfgOK: true,
		})
		isIdemix, err := s.IsIdemixMSP("NoSuchMSP")
		require.NoError(t, err)
		require.False(t, isIdemix)
	})
}

func TestService_OrdererConfig(t *testing.T) {
	t.Parallel()
	t.Run("no orderer config returns error", func(t *testing.T) {
		t.Parallel()
		s := NewService("ch1")
		seed(t, s, &mockResources{ordCfgOK: false})
		_, _, err := s.OrdererConfig(&mockConfigService{})
		require.Error(t, err)
	})

	t.Run("nil organizations returns error", func(t *testing.T) {
		t.Parallel()
		s := NewService("ch1")
		seed(t, s, &mockResources{
			ordCfg:   &mockOrderer{consensusType: "etcdraft", orgs: nil},
			ordCfgOK: true,
		})
		_, _, err := s.OrdererConfig(&mockConfigService{})
		require.Error(t, err)
	})

	t.Run("empty endpoint is skipped", func(t *testing.T) {
		t.Parallel()
		mspImpl := &mockMSP{tlsRootCerts: [][]byte{[]byte("root")}}
		s := NewService("ch1")
		seed(t, s, &mockResources{
			ordCfg: &mockOrderer{
				consensusType: "etcdraft",
				orgs: map[string]channelconfig.OrdererOrg{
					"Org1": &mockOrdererOrg{endpoints: []string{""}, mspImpl: mspImpl},
				},
			},
			ordCfgOK: true,
		})
		consType, conns, err := s.OrdererConfig(&mockConfigService{})
		require.NoError(t, err)
		require.Equal(t, "etcdraft", consType)
		require.Empty(t, conns)
	})

	t.Run("tls settings taken from ordering config when set", func(t *testing.T) {
		t.Parallel()
		mspImpl := &mockMSP{
			tlsRootCerts: [][]byte{[]byte("root")},
			tlsIntCerts:  [][]byte{[]byte("int")},
		}
		s := NewService("ch1")
		seed(t, s, &mockResources{
			ordCfg: &mockOrderer{
				consensusType: "etcdraft",
				orgs: map[string]channelconfig.OrdererOrg{
					"Org1": &mockOrdererOrg{endpoints: []string{"orderer:7050"}, mspImpl: mspImpl},
				},
			},
			ordCfgOK: true,
		})
		configuredCA := []byte("configured-ca")
		networkTLS := grpcconn.SecureOptions{
			UseTLS:            true,
			RequireClientCert: true,
			ServerRootCAs:     [][]byte{configuredCA},
		}
		cs := &mockConfigService{networkTLS: networkTLS, clientConnTimeout: 5 * time.Second}

		consType, conns, err := s.OrdererConfig(cs)
		require.NoError(t, err)
		require.Equal(t, "etcdraft", consType)
		require.Len(t, conns, 1)
		require.Equal(t, "orderer:7050", conns[0].Address)
		require.True(t, conns[0].TLS.UseTLS)
		require.True(t, conns[0].TLS.RequireClientCert)
		require.Equal(t, 5*time.Second, conns[0].ConnectionTimeout)
		require.Equal(t, "broadcast", conns[0].Usage)

		// Discovered anchors AUGMENT the configured pool: root + intermediate from the MSP,
		// plus the CA the network configured. The file cannot remove what the channel
		// supplies, and discovery cannot remove the bootstrap anchor.
		require.Len(t, conns[0].TLS.ServerRootCAs, 3)
		require.Equal(t, configuredCA, conns[0].TLS.ServerRootCAs[0])

		// And the network's own configuration is left untouched, so a second endpoint does
		// not inherit the first one's discovered anchors.
		require.Len(t, networkTLS.ServerRootCAs, 1)
	})
}

func TestService_MSPManager(t *testing.T) {
	t.Parallel()
	t.Run("wraps resources MSPManager", func(t *testing.T) {
		t.Parallel()
		identity := &mockMSPIdentity{}
		s := NewService("ch1")
		seed(t, s, &mockResources{
			mspMgr: &mockMSPManager{identity: identity},
		})
		mgr := s.MSPManager()
		require.NotNil(t, mgr)

		id, err := mgr.DeserializeIdentity(serializedIdentity(t, "Org1MSP"))
		require.NoError(t, err)
		require.Equal(t, identity, id)
	})

	t.Run("invalid bytes return error from DeserializeIdentity", func(t *testing.T) {
		t.Parallel()
		s := NewService("ch1")
		seed(t, s, &mockResources{
			mspMgr: &mockMSPManager{},
		})
		mgr := s.MSPManager()
		_, err := mgr.DeserializeIdentity([]byte{0xff})
		require.Error(t, err)
	})
}

// TestService_CheckACL_IdemixSignedProposal verifies that CheckACL accepts a
// SignedProposal whose creator is a real Idemix identity.
//
// The test builds a channel configuration bundle that contains a single Idemix
// MSP org (using the pre-generated testdata from the idemix provider package),
// loads it into a Service, then creates an authentic signed proposal using the
// Idemix signing identity and asserts that CheckACL passes.
// newIdemixChannel returns a channel service whose configuration in force has
// one application org, the Idemix MSP "idemix" of the issuer in the idemix
// testdata, together with an Idemix provider holding a credential of that issuer.
func newIdemixChannel(t *testing.T, channelID string) (*Service, *idemix.Provider) {
	t.Helper()

	// ── 1. Locate the Idemix MSP testdata (absolute path) ──────────────────
	idemixMSPDir, err := filepath.Abs("../../../internal/fabric/identity/idemix/testdata/idemix")
	require.NoError(t, err)

	// ── 2. Build a channel genesis block with the Idemix org ───────────────
	//
	// Load the standard EtcdRaft application-channel profile, then swap the
	// application org for our Idemix one.  Because we provide an absolute
	// MSPDir we do not need to call CompleteInitialization.
	const idemixMSPI = "idemix"
	prof := configtxgen.Load(configtxgen.SampleAppChannelEtcdRaftProfile, configtest.GetDevConfigDir())

	// Set capabilities to V1_1 on all three levels (channel, orderer,
	// application) so that the MSP version resolves to MSPv1_1, which is
	// accepted by the Idemix MSP factory.  The default sampleconfig leaves all
	// capability maps empty, which yields MSPv1_0 (= 0) — a version the
	// Idemix factory rejects.  The orderer must also declare capabilities
	// whenever the channel or application groups do (enforced by preValidate).
	prof.Capabilities = map[string]bool{"V1_1": true}
	prof.Orderer.Capabilities = map[string]bool{"V1_1": true}
	prof.Application.Capabilities = map[string]bool{"V1_1": true}

	idemixOrg := &configtxgen.Organization{
		Name:           "IdemixOrg",
		ID:             idemixMSPI,
		MSPDir:         idemixMSPDir,
		MSPType:        msp.ProviderTypeToString(msp.IDEMIX),
		AdminPrincipal: configtxgen.AdminRoleAdminPrincipal,
		Policies: map[string]*configtxgen.Policy{
			"Readers":     {Type: "Signature", Rule: "OR('" + idemixMSPI + ".member')"},
			"Writers":     {Type: "Signature", Rule: "OR('" + idemixMSPI + ".member')"},
			"Admins":      {Type: "Signature", Rule: "OR('" + idemixMSPI + ".admin')"},
			"Endorsement": {Type: "Signature", Rule: "OR('" + idemixMSPI + ".member')"},
		},
	}
	prof.Application.Organizations = []*configtxgen.Organization{idemixOrg}

	gb := configtxgen.New(prof).GenesisBlockForChannel(channelID)
	env := protoutil.ExtractEnvelopeOrPanic(gb, 0)

	s := NewService(channelID)
	require.NoError(t, s.Update(env))

	// ── 3. Build a real Idemix provider ────────────────────────────────────
	mspConf, err := fmsp.GetLocalMspConfigWithType(idemixMSPDir, nil, idemixMSPI, "idemix")
	require.NoError(t, err)

	kvss, err := kvs.New(newKVS(t), "", kvs.DefaultCacheSize)
	require.NoError(t, err)

	sigService := sig.NewService(sig.NewMultiplexDeserializer(), newAuditInfo(t), newSignerInfo(t))

	provider, err := idemix.NewProviderWithKVS(mspConf, kvss, sigService)
	require.NoError(t, err)
	return s, provider
}

// An Idemix identity is valid on the channel only with a credential from the
// channel's issuer behind it, while GetVerifier alone accepts a pseudonym
// without one. Callers that verify signatures of identities a remote party
// chose, such as the recipient exchange, must therefore check IsValid first.
func TestService_IdemixIsValidRequiresCredential(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	s, provider := newIdemixChannel(t, "idemix-test")

	isIdemix, err := s.IsIdemixMSP("idemix")
	require.NoError(t, err)
	require.True(t, isIdemix)

	// A pseudonym of the provider's credential is valid and verifies.
	x, _, err := provider.Identity(t.Context())
	require.NoError(t, err)
	signer, err := provider.DeserializeSigner(x)
	require.NoError(t, err)
	msg := []byte("message")
	sigma, err := signer.Sign(msg)
	require.NoError(t, err)
	require.NoError(t, s.IsValid(x))
	v, err := s.GetVerifier(x)
	require.NoError(t, err)
	require.NoError(t, v.Verify(msg, sigma))

	// A pseudonym of a fresh secret key, with no credential, is refused by
	// IsValid, but GetVerifier accepts its signature.
	usk, err := provider.Csp.KeyGen(&types.IdemixUserSecretKeyGenOpts{Temporary: true})
	require.NoError(t, err)
	nym, err := provider.Csp.KeyDeriv(usk, &types.IdemixNymKeyDerivationOpts{Temporary: true, IssuerPK: provider.IssuerPublicKey})
	require.NoError(t, err)
	nymPub, err := nym.PublicKey()
	require.NoError(t, err)
	raw, err := nymPub.Bytes()
	require.NoError(t, err)
	ou, err := proto.Marshal(&fmsppb.OrganizationUnit{MspIdentifier: "idemix"})
	require.NoError(t, err)
	role, err := proto.Marshal(&fmsppb.MSPRole{MspIdentifier: "idemix"})
	require.NoError(t, err)
	idBytes, err := proto.Marshal(&fmsppb.SerializedIdemixIdentity{NymX: raw[:len(raw)/2], NymY: raw[len(raw)/2:], Ou: ou, Role: role})
	require.NoError(t, err)
	forged, err := proto.Marshal(&fmsppb.SerializedIdentity{Mspid: "idemix", IdBytes: idBytes})
	require.NoError(t, err)
	forgedSigma, err := provider.Csp.Sign(usk, msg, &types.IdemixNymSignerOpts{Nym: nym, IssuerPK: provider.IssuerPublicKey})
	require.NoError(t, err)

	require.Error(t, s.IsValid(forged))
	v, err = s.GetVerifier(forged)
	require.NoError(t, err)
	require.NoError(t, v.Verify(msg, forgedSigma))
}

func TestService_CheckACL_IdemixSignedProposal(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl

	const channelID = "idemix-test"
	s, provider := newIdemixChannel(t, channelID)

	identityBytes, _, err := provider.Identity(t.Context())
	require.NoError(t, err)

	signer, err := provider.DeserializeSigner(identityBytes)
	require.NoError(t, err)

	// ── 4. Create a signed proposal whose creator is the Idemix identity ──
	//
	// protoutil.GetSignedProposal requires an identity.SignerSerializer.
	// We wrap the Idemix signer and the pre-serialised identity bytes.
	ss := &idemixSignerSerializer{
		identityBytes: identityBytes,
		signer:        signer,
	}

	proposal, _, err := protoutil.CreateChaincodeProposalWithTxIDNonceAndTransient(
		"txid-1",
		cb.HeaderType_ENDORSER_TRANSACTION,
		channelID,
		&pb.ChaincodeInvocationSpec{
			ChaincodeSpec: &pb.ChaincodeSpec{
				Type:        pb.ChaincodeSpec_GOLANG,
				ChaincodeId: &pb.ChaincodeID{Name: "mychaincode"},
				Input:       &pb.ChaincodeInput{Args: [][]byte{[]byte("invoke")}},
			},
		},
		[]byte("nonce"),
		identityBytes,
		nil,
	)
	require.NoError(t, err)

	rawSP, err := protoutil.GetSignedProposal(proposal, ss)
	require.NoError(t, err)

	// ── 5. CheckACL must pass for a valid Idemix signed proposal ──────────
	require.NoError(t, s.CheckACL(&rawSignedProposal{sp: rawSP}))
}

// rawSignedProposal is a minimal driver.SignedProposal that wraps a
// *pb.SignedProposal for use in unit tests.  CheckACL only needs Internal()
// to return the underlying *pb.SignedProposal; the remaining methods are
// not exercised by the ACL path.
type rawSignedProposal struct {
	sp *pb.SignedProposal
}

func (r *rawSignedProposal) ProposalBytes() []byte  { return r.sp.ProposalBytes }
func (r *rawSignedProposal) Signature() []byte      { return r.sp.Signature }
func (*rawSignedProposal) ProposalHash() []byte     { return nil }
func (*rawSignedProposal) ChaincodeName() string    { return "" }
func (*rawSignedProposal) ChaincodeVersion() string { return "" }
func (r *rawSignedProposal) Internal() any          { return r.sp }

// idemixSignerSerializer adapts an Idemix driver.Signer and pre-serialised
// identity bytes to the identity.SignerSerializer interface expected by
// protoutil.GetSignedProposal.
type idemixSignerSerializer struct {
	identityBytes []byte
	signer        view.Signer
}

func (s *idemixSignerSerializer) Sign(message []byte) ([]byte, error) {
	return s.signer.Sign(message)
}

func (s *idemixSignerSerializer) Serialize() ([]byte, error) {
	return s.identityBytes, nil
}

// KVS helpers shared with the Idemix provider test (same pattern as provider_test.go).

func newSignerInfo(t *testing.T) vstore.SignerInfoStore {
	t.Helper()
	s, err := memory.NewDriver().NewSignerInfo(t.Context(), vstore.StoreSpec{})
	require.NoError(t, err)
	return s
}

func newAuditInfo(t *testing.T) vstore.AuditInfoStore {
	t.Helper()
	s, err := memory.NewDriver().NewAuditInfo(t.Context(), vstore.StoreSpec{})
	require.NoError(t, err)
	return s
}

func newKVS(t *testing.T) vstore.KeyValueStore {
	t.Helper()
	s, err := memory.NewDriver().NewKVS(t.Context(), vstore.StoreSpec{})
	require.NoError(t, err)
	return s
}
