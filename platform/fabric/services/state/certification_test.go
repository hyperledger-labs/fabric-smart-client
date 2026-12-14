/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

type transientStore struct {
	store  map[string][]byte
	setErr error
}

func (t *transientStore) SetTransient(key string, raw []byte) error {
	if t.setErr != nil {
		return t.setErr
	}
	if t.store == nil {
		t.store = map[string][]byte{}
	}
	t.store[key] = append([]byte(nil), raw...)
	return nil
}

func (t *transientStore) GetTransient(key string) []byte {
	return append([]byte(nil), t.store[key]...)
}

func TestResolveCertifierDefaultsToChaincode(t *testing.T) {
	t.Parallel()

	// On a network of another driver, a Namespace whose tx.Provider resolves no Certifier
	// service must fall back to chaincodeCertifier.
	tx, _, _ := newTestStateTransactionOn("assetns", "chaguar")
	tx.ServiceProvider = &mockServiceProvider{
		getFn: func(any) (any, error) { return nil, errors.New("not found") },
	}

	c := tx.resolveCertifier()
	_, ok := c.(*chaincodeCertifier)
	require.True(t, ok, "expected default chaincodeCertifier, got %T", c)
}

type stubCertifier struct{}

func (*stubCertifier) CertifyInput(context.Context, *Namespace, string) error { return nil }
func (*stubCertifier) VerifyInputCertificationAt(context.Context, *Namespace, int, string) error {
	return nil
}

// registering returns a service provider on which certifier is the registered Certifier.
func registering(certifier Certifier) *mockServiceProvider {
	return &mockServiceProvider{
		getFn: func(v any) (any, error) {
			if rt, ok := v.(reflect.Type); ok && rt == reflect.TypeFor[Certifier]() {
				return certifier, nil
			}
			return nil, errors.New("not found")
		},
	}
}

func TestResolveCertifierUsesRegistered(t *testing.T) {
	t.Parallel()

	// On a network of another driver, a Certifier registered on the provider is resolved
	// (not the default).
	registered := &stubCertifier{}
	tx, _, _ := newTestStateTransactionOn("assetns", "chaguar")
	tx.ServiceProvider = registering(registered)

	c := tx.resolveCertifier()
	require.Same(t, registered, c)
}

// On a node that runs Fabric and another platform, which registers its certifier, a Fabric
// transaction still verifies chaincode endorsements, and only the other platform's
// transactions use the registered certifier.
func TestResolveCertifierPerNetwork(t *testing.T) {
	t.Parallel()

	sp := registering(&TrustedReadCertifier{})
	fabricTx, _, _ := newTestStateTransactionOn("assetns", fabric.DriverName)
	fabricTx.ServiceProvider = sp
	otherTx, _, _ := newTestStateTransactionOn("assetns", "chaguar")
	otherTx.ServiceProvider = sp

	_, ok := fabricTx.resolveCertifier().(*chaincodeCertifier)
	require.True(t, ok, "a Fabric network uses chaincodeCertifier, got %T", fabricTx.resolveCertifier())
	_, ok = otherTx.resolveCertifier().(*TrustedReadCertifier)
	require.True(t, ok, "another network uses the registered certifier, got %T", otherTx.resolveCertifier())
}

// A transaction without a network service gets chaincodeCertifier, not the registered one.
func TestResolveCertifierWithoutNetworkService(t *testing.T) {
	t.Parallel()

	etx := newTestEndorserTransactionWithRWSet(newTestRWSet())
	etx.ServiceProvider = registering(&TrustedReadCertifier{})
	tx := &Transaction{Transaction: etx, Namespace: newNamespace(etx)}

	c := tx.resolveCertifier()
	_, ok := c.(*chaincodeCertifier)
	require.True(t, ok, "expected chaincodeCertifier, got %T", c)
}

// newCertifierNamespace builds a Namespace whose input at index 0 reads `committed` from the
// ledger, optionally with a transient field-mapping (for whole-state hiding). Returns the key.
func newCertifierNamespace(t *testing.T, ns, key string, committed []byte, mapping map[string][]byte) *Namespace {
	t.Helper()
	tx, rwset, driverTx := newTestStateTransaction(ns)
	require.NoError(t, rwset.SetState(t.Context(), ns, key, committed))
	require.NoError(t, rwset.AddReadAt(t.Context(), ns, key, nil))
	if mapping != nil {
		fmKey, err := fieldMappingKey(ns, key)
		require.NoError(t, err)
		raw, err := json.Marshal(mapping)
		require.NoError(t, err)
		driverTx.transient[fmKey] = raw
	}
	return tx.Namespace
}

func TestTrustedReadCertifier_WholeState_OK(t *testing.T) {
	t.Parallel()
	root := []byte(`{"asset_id":"1234","price":10}`)
	h := sha256.Sum256(root)
	key, err := kvs.CreateCompositeKey("S", []string{"1234"})
	require.NoError(t, err)
	n := newCertifierNamespace(t, "asset_transfer", key, h[:], map[string][]byte{"_root_": root})
	require.NoError(t, (&TrustedReadCertifier{}).VerifyInputCertificationAt(t.Context(), n, 0, key))
}

func TestTrustedReadCertifier_WholeState_Tampered(t *testing.T) {
	t.Parallel()
	root := []byte(`{"asset_id":"1234"}`)
	wrong := sha256.Sum256([]byte("different"))
	key, err := kvs.CreateCompositeKey("S", []string{"1234"})
	require.NoError(t, err)
	n := newCertifierNamespace(t, "asset_transfer", key, wrong[:], map[string][]byte{"_root_": root})
	err = (&TrustedReadCertifier{}).VerifyInputCertificationAt(t.Context(), n, 0, key)
	require.Error(t, err)
	require.ErrorContains(t, err, "hash mismatch")
}

func TestTrustedReadCertifier_FieldLevel_OK(t *testing.T) {
	t.Parallel()
	committed := []byte(`{"assetID":"1234","privateProperties":"hash"}`)
	key, err := kvs.CreateCompositeKey("A", []string{"1234"})
	require.NoError(t, err)
	// No _root_ mapping: field-level hiding; Verify only confirms the state is committed.
	n := newCertifierNamespace(t, "asset_transfer", key, committed, nil)
	require.NoError(t, (&TrustedReadCertifier{}).VerifyInputCertificationAt(t.Context(), n, 0, key))
}

func TestTrustedReadCertifier_MissingCommitted(t *testing.T) {
	t.Parallel()
	key, err := kvs.CreateCompositeKey("A", []string{"1234"})
	require.NoError(t, err)
	n := newCertifierNamespace(t, "asset_transfer", key, nil, nil)
	err = (&TrustedReadCertifier{}).VerifyInputCertificationAt(t.Context(), n, 0, key)
	require.Error(t, err)
	require.ErrorContains(t, err, "no committed value")
}

func TestCertificationTypeFunctions(t *testing.T) {
	t.Parallel()

	ts := &transientStore{store: map[string][]byte{}}

	err := setCertificationType(ts)
	require.NoError(t, err)
	require.Equal(t, []byte(chaincodeCertification), ts.store[certificationType])

	require.NoError(t, checkChaincodeCertified(ts))

	err = checkChaincodeCertified(&transientStore{store: map[string][]byte{}})
	require.ErrorContains(t, err, "no certification type found")

	tsUnknown := &transientStore{store: map[string][]byte{certificationType: []byte("unknown")}}
	err = checkChaincodeCertified(tsUnknown)
	require.Error(t, err)
	require.ErrorContains(t, err, "not recognized")

	err = setCertificationType(&transientStore{setErr: errors.New("set transient failed")})
	require.ErrorContains(t, err, "failed appending certification type")
	require.ErrorContains(t, err, "set transient failed")
}

func TestCertificationPayloadFunctions(t *testing.T) {
	t.Parallel()

	ts := &transientStore{store: map[string][]byte{}}
	key := "asset1"
	value := []byte("cert-bytes")

	err := setCertification(ts, key, value)
	require.NoError(t, err)

	got, err := getCertification(ts, key)
	require.NoError(t, err)
	require.Equal(t, value, got)

	tsErr := &transientStore{setErr: errors.New("set transient failed")}
	err = setCertification(tsErr, key, value)
	require.Error(t, err)
	require.ErrorContains(t, err, "failed appending certification type")

	// Invalid UTF-8 cannot be part of a composite key.
	err = setCertification(ts, "\xff", value)
	require.ErrorContains(t, err, "failed creating certification composite key")
	_, err = getCertification(ts, "\xff")
	require.ErrorContains(t, err, "failed creating certification composite key")
}

func TestCertificationKey(t *testing.T) {
	t.Parallel()

	composite, err := kvs.CreateCompositeKey("asset", []string{"owner", "id1"})
	require.NoError(t, err)

	key, err := certificationKey(composite)
	require.NoError(t, err)
	require.Equal(t, "\x00Certification\x00asset\x00owner\x00id1\x00", key)
}

func TestRecipientSerializationHelpers(t *testing.T) {
	t.Parallel()

	rd := &recipientData{Identity: []byte("alice")}
	raw, err := rd.Bytes()
	require.NoError(t, err)
	rd2 := &recipientData{}
	require.NoError(t, rd2.FromBytes(raw))
	require.Equal(t, rd.Identity, rd2.Identity)
	require.Error(t, rd2.FromBytes([]byte("{bad-json")))

	ex := &exchangeRecipientRequest{
		Channel:       "ch1",
		WalletID:      []byte("wallet"),
		RecipientData: rd,
	}
	exRaw, err := ex.Bytes()
	require.NoError(t, err)
	ex2 := &exchangeRecipientRequest{}
	require.NoError(t, ex2.FromBytes(exRaw))
	require.Equal(t, ex.Channel, ex2.Channel)
	require.Equal(t, ex.WalletID, ex2.WalletID)
	require.NotNil(t, ex2.RecipientData)
	require.Equal(t, rd.Identity, ex2.RecipientData.Identity)
	require.Error(t, ex2.FromBytes([]byte("{bad-json")))

	rr := &recipientRequest{Network: "network1"}
	rrRaw, err := rr.Bytes()
	require.NoError(t, err)
	rr2 := &recipientRequest{}
	require.NoError(t, rr2.FromBytes(rrRaw))
	require.Equal(t, rr.Network, rr2.Network)
	require.Error(t, rr2.FromBytes([]byte("{bad-json")))
}

func TestNamespaceVerifyInputCertificationAtBranches(t *testing.T) {
	t.Parallel()

	t.Run("missing certification type", func(t *testing.T) {
		t.Parallel()
		tx, _, _ := newTestStateTransaction("assetns")
		err := tx.VerifyInputCertificationAt(t.Context(), 0, "k1")
		require.Error(t, err)
		require.ErrorContains(t, err, "no certification type found")
	})

	t.Run("unknown certification type", func(t *testing.T) {
		t.Parallel()
		tx, _, driverTx := newTestStateTransaction("assetns")
		driverTx.transient[certificationType] = []byte("unknown")
		err := tx.VerifyInputCertificationAt(t.Context(), 0, "k1")
		require.Error(t, err)
		require.ErrorContains(t, err, "not recognized")
	})

	t.Run("rwset retrieval failure", func(t *testing.T) {
		t.Parallel()
		tx, _, driverTx := newTestStateTransaction("assetns")
		driverTx.transient[certificationType] = []byte(chaincodeCertification)
		driverTx.getRWSetErr = errors.New("rwset failed")
		err := tx.VerifyInputCertificationAt(t.Context(), 0, "k1")
		require.Error(t, err)
		require.ErrorContains(t, err, "failed getting rw set")
	})

	t.Run("read key retrieval failure", func(t *testing.T) {
		t.Parallel()
		tx, rwset, driverTx := newTestStateTransaction("assetns")
		driverTx.transient[certificationType] = []byte(chaincodeCertification)
		rwset.getReadKeyAtErr = errors.New("read key failed")
		err := tx.VerifyInputCertificationAt(t.Context(), 0, "k1")
		require.Error(t, err)
		require.ErrorContains(t, err, "failed getting state")
	})

	t.Run("missing certification payload", func(t *testing.T) {
		t.Parallel()
		tx, rws, driverTx := newTestStateTransaction("assetns")
		driverTx.transient[certificationType] = []byte(chaincodeCertification)
		key, err := kvs.CreateCompositeKey("asset", []string{"1"})
		require.NoError(t, err)
		require.NoError(t, rws.AddReadAt(t.Context(), "assetns", key, nil))

		err = tx.VerifyInputCertificationAt(t.Context(), 0, key)
		require.Error(t, err)
		require.ErrorContains(t, err, "no certification found")
	})

	t.Run("channel lookup failure", func(t *testing.T) {
		t.Parallel()
		tx, rws, driverTx := newTestStateTransaction("assetns")
		driverTx.transient[certificationType] = []byte(chaincodeCertification)
		tx.ServiceProvider = &mockServiceProvider{
			getFn: func(_ any) (any, error) {
				return nil, errors.New("service missing")
			},
		}
		key, err := kvs.CreateCompositeKey("asset", []string{"1"})
		require.NoError(t, err)
		require.NoError(t, rws.AddReadAt(t.Context(), "assetns", key, nil))
		require.NoError(t, setCertification(tx, key, []byte("fake-envelope")))

		err = tx.VerifyInputCertificationAt(t.Context(), 0, key)
		require.Error(t, err)
		require.ErrorContains(t, err, "failed getting channel")
	})
}

func TestNamespaceCertifyInputBranches(t *testing.T) {
	t.Parallel()

	t.Run("missing certification type", func(t *testing.T) {
		t.Parallel()
		tx, _, _ := newTestStateTransaction("assetns")
		err := tx.certifyInput(t.Context(), "k1")
		require.Error(t, err)
		require.ErrorContains(t, err, "no certification type found")
	})

	t.Run("unknown certification type", func(t *testing.T) {
		t.Parallel()
		tx, _, driverTx := newTestStateTransaction("assetns")
		driverTx.transient[certificationType] = []byte("unknown")
		err := tx.certifyInput(t.Context(), "k1")
		require.Error(t, err)
		require.ErrorContains(t, err, "not recognized")
	})

	t.Run("channel lookup failure", func(t *testing.T) {
		t.Parallel()
		tx, _, driverTx := newTestStateTransaction("assetns")
		driverTx.transient[certificationType] = []byte(chaincodeCertification)
		tx.ServiceProvider = &mockServiceProvider{
			getFn: func(_ any) (any, error) {
				return nil, errors.New("service missing")
			},
		}

		err := tx.certifyInput(t.Context(), "k1")
		require.Error(t, err)
		require.ErrorContains(t, err, "failed getting channel")
	})
}

type testCertificationVault struct {
	cert      []byte
	certErr   error
	nsCalled  vstore.Namespace
	keyCalled vstore.PKey
}

func (*testCertificationVault) GetState(context.Context, vstore.Namespace, vstore.PKey, any) error {
	return nil
}

func (t *testCertificationVault) GetStateCertification(_ context.Context, namespace vstore.Namespace, key vstore.PKey) ([]byte, error) {
	t.nsCalled = namespace
	t.keyCalled = key
	if t.certErr != nil {
		return nil, t.certErr
	}
	return append([]byte(nil), t.cert...), nil
}

type testCertificationVaultProvider struct {
	vault         Vault
	err           error
	networkCalled string
	channelCalled string
}

func (t *testCertificationVaultProvider) Vault(network, channel string) (Vault, error) {
	t.networkCalled = network
	t.channelCalled = channel
	if t.err != nil {
		return nil, t.err
	}
	return t.vault, nil
}

type testDiscover struct{ peers []driver.DiscoveredPeer }

func (d *testDiscover) Call(context.Context) ([]driver.DiscoveredPeer, error) { return d.peers, nil }
func (d *testDiscover) WithFilterByMSPIDs(...string) driver.ChaincodeDiscover { return d }
func (d *testDiscover) WithImplicitCollections(...string) driver.ChaincodeDiscover {
	return d
}

// newChaincodeCertifierNamespace builds a Namespace whose input at index 0 reads key at version
// and is certified by an envelope whose single proposal response names the one endorser the
// channel discovers, "peer". It returns that response and the certification's rwset.
func newChaincodeCertifierNamespace(t *testing.T, ns, key string, version []byte) (*Namespace, *fdrivermock.ProposalResponse, *testRWSet) {
	t.Helper()
	tx, rws, _ := newTestStateTransaction(ns)
	require.NoError(t, rws.AddReadAt(t.Context(), ns, key, version))
	require.NoError(t, setCertificationType(tx))
	require.NoError(t, setCertification(tx, key, []byte("envelope")))

	certRWS := newTestRWSet()
	response := &fdrivermock.ProposalResponse{}
	response.EndorserReturns(view.Identity("peer"))
	certTx := &fdrivermock.Transaction{}
	certTx.ChannelReturns("ch")
	certTx.FunctionReturns(certificationFnc)
	certTx.ParametersReturns([][]byte{[]byte(key), []byte(tx.ID())})
	certTx.ProposalResponsesReturns([]driver.ProposalResponse{response}, nil)
	certTx.GetRWSetReturns(certRWS, nil)

	chaincode := &fdrivermock.Chaincode{}
	chaincode.NewDiscoverReturns(&testDiscover{peers: []driver.DiscoveredPeer{{Identity: view.Identity("peer")}}})
	chaincodes := &fdrivermock.ChaincodeManager{}
	chaincodes.ChaincodeReturns(chaincode)
	ch := &fdrivermock.Channel{}
	ch.NameReturns("ch")
	ch.ChaincodeManagerReturns(chaincodes)
	ch.ChannelMembershipReturns(&fdrivermock.ChannelMembership{})
	tm := &fdrivermock.TransactionManager{}
	tm.NewTransactionFromEnvelopeBytesReturns(certTx, nil)
	fns := &fdrivermock.FabricNetworkService{}
	fns.NameReturns("net")
	fns.ChannelReturns(ch, nil)
	fns.TransactionManagerReturns(tm)
	fns.LocalMembershipReturns(&fdrivermock.LocalMembership{})
	fnsp := &fdrivermock.FabricNetworkServiceProvider{}
	fnsp.FabricNetworkServiceReturns(fns, nil)
	tx.ServiceProvider = helpersProvider(nil, fabric.NewNetworkServiceProvider(fnsp, nil))

	return tx.Namespace, response, certRWS
}

func TestChaincodeCertifier_VerifyInputCertificationAt(t *testing.T) {
	t.Parallel()
	const ns, key = "ns", "key"
	version := []byte{0, 0, 0, 0, 0, 0, 0, 1}

	for _, tc := range []struct {
		name        string
		forged      bool
		unversioned bool   // the transaction reads key with no version
		read        []byte // the certification's read version of key; nil for no read
		wantErr     string
	}{
		{name: "valid", read: version},
		{name: "unversioned read certified at the zero version", unversioned: true, read: make([]byte, 8)},
		{name: "unversioned read certified at another version", unversioned: true, read: version, wantErr: "invalid certification, expected version [] for [key], got [0000000000000001]"},
		{name: "forged signature", forged: true, read: version, wantErr: "signature of party [" + view.Identity("peer").String() + "] does not verify"},
		{name: "other version", read: []byte{0, 0, 0, 0, 0, 0, 0, 2}, wantErr: "invalid certification, expected version [0000000000000001] for [key], got [0000000000000002]"},
		{name: "no read", wantErr: "failed getting certified read version of [key]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			txRead := version
			if tc.unversioned {
				txRead = nil
			}
			n, response, certRWS := newChaincodeCertifierNamespace(t, ns, key, txRead)
			if tc.forged {
				response.VerifyEndorsementReturns(errors.New("invalid signature"))
			}
			if tc.read != nil {
				require.NoError(t, certRWS.AddReadAt(t.Context(), ns, key, tc.read))
			}
			require.NoError(t, certRWS.SetState(t.Context(), ns, key, []byte("value")))

			err := (&chaincodeCertifier{}).VerifyInputCertificationAt(t.Context(), n, 0, key)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				require.Empty(t, n.certifiedInputs)
				return
			}
			require.NoError(t, err)
			require.Equal(t, map[string][]byte{key: []byte("value")}, n.certifiedInputs)
		})
	}
}
