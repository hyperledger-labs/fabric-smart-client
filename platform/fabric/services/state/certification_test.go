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

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/transaction/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	endorsermock "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/endorser/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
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

	// A Namespace whose tx.Provider resolves no Certifier service must fall back
	// to ChaincodeCertifier.
	tx, _, _ := newTestStateTransaction("assetns")
	tx.Provider = &mockServiceProvider{
		getFn: func(any) (any, error) { return nil, errors.New("not found") },
	}

	c := tx.resolveCertifier()
	_, ok := c.(*ChaincodeCertifier)
	require.True(t, ok, "expected default ChaincodeCertifier, got %T", c)
}

type stubCertifier struct{}

func (*stubCertifier) CertifyInput(context.Context, *Namespace, string) error { return nil }
func (*stubCertifier) VerifyInputCertificationAt(context.Context, *Namespace, int, string) error {
	return nil
}

func TestResolveCertifierUsesRegistered(t *testing.T) {
	t.Parallel()

	// A Certifier registered on the provider overrides the injected platform default.
	registered := &stubCertifier{}
	tx, _, _ := newTestStateTransaction("assetns")
	tx.certifier = &ChaincodeCertifier{}
	tx.Provider = &mockServiceProvider{
		getFn: func(v any) (any, error) {
			if rt, ok := v.(reflect.Type); ok && rt == reflect.TypeFor[Certifier]() {
				return registered, nil
			}
			return nil, errors.New("not found")
		},
	}

	c := tx.resolveCertifier()
	require.Same(t, registered, c)
}

func TestResolveCertifierUsesInjectedWithoutLookup(t *testing.T) {
	t.Parallel()

	injected := &stubCertifier{}
	tx, _, _ := newTestStateTransaction("assetns")
	tx.certifier = injected
	tx.Provider = &mockServiceProvider{
		getFn: func(any) (any, error) { return nil, errors.New("not found") },
	}

	c := tx.resolveCertifier()
	require.Same(t, injected, c)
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
	key, err := fabric.CreateCompositeKey("S", []string{"1234"})
	require.NoError(t, err)
	n := newCertifierNamespace(t, "asset_transfer", key, h[:], map[string][]byte{"_root_": root})
	require.NoError(t, (&TrustedReadCertifier{}).VerifyInputCertificationAt(t.Context(), n, 0, key))
}

func TestTrustedReadCertifier_WholeState_Tampered(t *testing.T) {
	t.Parallel()
	root := []byte(`{"asset_id":"1234"}`)
	wrong := sha256.Sum256([]byte("different"))
	key, err := fabric.CreateCompositeKey("S", []string{"1234"})
	require.NoError(t, err)
	n := newCertifierNamespace(t, "asset_transfer", key, wrong[:], map[string][]byte{"_root_": root})
	err = (&TrustedReadCertifier{}).VerifyInputCertificationAt(t.Context(), n, 0, key)
	require.Error(t, err)
	require.ErrorContains(t, err, "hash mismatch")
}

func TestTrustedReadCertifier_FieldLevel_OK(t *testing.T) {
	t.Parallel()
	committed := []byte(`{"assetID":"1234","privateProperties":"hash"}`)
	key, err := fabric.CreateCompositeKey("A", []string{"1234"})
	require.NoError(t, err)
	// No _root_ mapping: field-level hiding; Verify only confirms the state is committed.
	n := newCertifierNamespace(t, "asset_transfer", key, committed, nil)
	require.NoError(t, (&TrustedReadCertifier{}).VerifyInputCertificationAt(t.Context(), n, 0, key))
}

func TestTrustedReadCertifier_MissingCommitted(t *testing.T) {
	t.Parallel()
	key, err := fabric.CreateCompositeKey("A", []string{"1234"})
	require.NoError(t, err)
	n := newCertifierNamespace(t, "asset_transfer", key, nil, nil)
	err = (&TrustedReadCertifier{}).VerifyInputCertificationAt(t.Context(), n, 0, key)
	require.Error(t, err)
	require.ErrorContains(t, err, "no committed value")
}

func TestCertificationTypeFunctions(t *testing.T) {
	t.Parallel()

	ts := &transientStore{store: map[string][]byte{}}

	err := SetCertificationType(ts, ChaincodeCertification, nil)
	require.NoError(t, err)
	require.Equal(t, []byte(ChaincodeCertification), ts.store[CertificationType])

	typ, value, err := GetCertificationType(ts)
	require.NoError(t, err)
	require.Equal(t, ChaincodeCertification, typ)
	require.Nil(t, value)

	emptyType, emptyValue, err := GetCertificationType(&transientStore{store: map[string][]byte{}})
	require.NoError(t, err)
	require.Empty(t, emptyType)
	require.Nil(t, emptyValue)

	err = SetCertificationType(ts, "unknown", nil)
	require.Error(t, err)
	require.ErrorContains(t, err, "not recognized")

	tsUnknown := &transientStore{store: map[string][]byte{CertificationType: []byte("unknown")}}
	_, _, err = GetCertificationType(tsUnknown)
	require.Error(t, err)
	require.ErrorContains(t, err, "not recognized")

	err = SetCertificationType(&transientStore{setErr: errors.New("set transient failed")}, ChaincodeCertification, nil)
	require.ErrorContains(t, err, "failed appending certification type")
	require.ErrorContains(t, err, "set transient failed")
}

func TestCertificationPayloadFunctions(t *testing.T) {
	t.Parallel()

	ts := &transientStore{store: map[string][]byte{}}
	key := "asset1"
	value := []byte("cert-bytes")

	err := SetCertification(ts, key, value)
	require.NoError(t, err)

	got, err := GetCertification(ts, key)
	require.NoError(t, err)
	require.Equal(t, value, got)

	tsErr := &transientStore{setErr: errors.New("set transient failed")}
	err = SetCertification(tsErr, key, value)
	require.Error(t, err)
	require.ErrorContains(t, err, "failed appending certification type")

	// Invalid UTF-8 cannot be part of a composite key.
	err = SetCertification(ts, "\xff", value)
	require.ErrorContains(t, err, "failed creating certification composite key")
	_, err = GetCertification(ts, "\xff")
	require.ErrorContains(t, err, "failed creating certification composite key")
}

func TestCertificationKey(t *testing.T) {
	t.Parallel()

	composite, err := fabric.CreateCompositeKey("asset", []string{"owner", "id1"})
	require.NoError(t, err)

	key, err := certificationKey(composite)
	require.NoError(t, err)
	require.Equal(t, "\x00Certification\x00asset\x00owner\x00id1\x00", key)
}

func TestCertificationViewFactory(t *testing.T) {
	t.Parallel()

	f := &CertificationViewFactory{}
	v, err := f.NewView([]byte(`{"Channel":"mych","Namespace":"myns","Key":"k1"}`))
	require.NoError(t, err)

	cv, ok := v.(*CertificationView)
	require.True(t, ok)
	require.Equal(t, "mych", cv.Channel)
	require.Equal(t, "myns", cv.Namespace)
	require.Equal(t, "k1", cv.Key)

	_, err = f.NewView([]byte("{bad-json"))
	require.Error(t, err)
	require.ErrorContains(t, err, "failed unmarshalling input")
}

func TestRecipientSerializationHelpers(t *testing.T) {
	t.Parallel()

	rd := &RecipientData{Identity: []byte("alice")}
	raw, err := rd.Bytes()
	require.NoError(t, err)
	rd2 := &RecipientData{}
	require.NoError(t, rd2.FromBytes(raw))
	require.Equal(t, rd.Identity, rd2.Identity)
	require.Error(t, rd2.FromBytes([]byte("{bad-json")))

	ex := &ExchangeRecipientRequest{
		Channel:       "ch1",
		WalletID:      []byte("wallet"),
		RecipientData: rd,
	}
	exRaw, err := ex.Bytes()
	require.NoError(t, err)
	ex2 := &ExchangeRecipientRequest{}
	require.NoError(t, ex2.FromBytes(exRaw))
	require.Equal(t, ex.Channel, ex2.Channel)
	require.Equal(t, ex.WalletID, ex2.WalletID)
	require.NotNil(t, ex2.RecipientData)
	require.Equal(t, rd.Identity, ex2.RecipientData.Identity)
	require.Error(t, ex2.FromBytes([]byte("{bad-json")))

	rr := &RecipientRequest{Network: "network1"}
	rrRaw, err := rr.Bytes()
	require.NoError(t, err)
	rr2 := &RecipientRequest{}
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
		driverTx.transient[CertificationType] = []byte("unknown")
		err := tx.VerifyInputCertificationAt(t.Context(), 0, "k1")
		require.Error(t, err)
		require.ErrorContains(t, err, "not recognized")
	})

	t.Run("rwset retrieval failure", func(t *testing.T) {
		t.Parallel()
		tx, _, driverTx := newTestStateTransaction("assetns")
		driverTx.transient[CertificationType] = []byte(ChaincodeCertification)
		driverTx.getRWSetErr = errors.New("rwset failed")
		err := tx.VerifyInputCertificationAt(t.Context(), 0, "k1")
		require.Error(t, err)
		require.ErrorContains(t, err, "failed getting rw set")
	})

	t.Run("read key retrieval failure", func(t *testing.T) {
		t.Parallel()
		tx, rwset, driverTx := newTestStateTransaction("assetns")
		driverTx.transient[CertificationType] = []byte(ChaincodeCertification)
		rwset.getReadKeyAtErr = errors.New("read key failed")
		err := tx.VerifyInputCertificationAt(t.Context(), 0, "k1")
		require.Error(t, err)
		require.ErrorContains(t, err, "failed getting state")
	})

	t.Run("missing certification payload", func(t *testing.T) {
		t.Parallel()
		tx, rws, driverTx := newTestStateTransaction("assetns")
		driverTx.transient[CertificationType] = []byte(ChaincodeCertification)
		key, err := fabric.CreateCompositeKey("asset", []string{"1"})
		require.NoError(t, err)
		require.NoError(t, rws.AddReadAt(t.Context(), "assetns", key, nil))

		err = tx.VerifyInputCertificationAt(t.Context(), 0, key)
		require.Error(t, err)
		require.ErrorContains(t, err, "no certification found")
	})

	t.Run("channel lookup failure", func(t *testing.T) {
		t.Parallel()
		tx, rws, driverTx := newTestStateTransaction("assetns")
		driverTx.transient[CertificationType] = []byte(ChaincodeCertification)
		tx.Provider = &mockServiceProvider{
			getFn: func(_ any) (any, error) {
				return nil, errors.New("service missing")
			},
		}
		key, err := fabric.CreateCompositeKey("asset", []string{"1"})
		require.NoError(t, err)
		require.NoError(t, rws.AddReadAt(t.Context(), "assetns", key, nil))
		require.NoError(t, SetCertification(tx, key, []byte("fake-envelope")))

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
		driverTx.transient[CertificationType] = []byte("unknown")
		err := tx.certifyInput(t.Context(), "k1")
		require.Error(t, err)
		require.ErrorContains(t, err, "not recognized")
	})

	t.Run("channel lookup failure", func(t *testing.T) {
		t.Parallel()
		tx, _, driverTx := newTestStateTransaction("assetns")
		driverTx.transient[CertificationType] = []byte(ChaincodeCertification)
		tx.Provider = &mockServiceProvider{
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
	nsCalled  driver.Namespace
	keyCalled driver.PKey
}

func (*testCertificationVault) GetState(context.Context, driver.Namespace, driver.PKey, any) error {
	return nil
}

func (t *testCertificationVault) GetStateCertification(_ context.Context, namespace driver.Namespace, key driver.PKey) ([]byte, error) {
	t.nsCalled = namespace
	t.keyCalled = key
	if t.certErr != nil {
		return nil, t.certErr
	}
	return append([]byte(nil), t.cert...), nil
}

type testCertificationVaultService struct {
	vault         Vault
	err           error
	networkCalled string
	channelCalled string
}

func (t *testCertificationVaultService) Vault(network, channel string) (Vault, error) {
	t.networkCalled = network
	t.channelCalled = channel
	if t.err != nil {
		return nil, t.err
	}
	return t.vault, nil
}

func TestCertificationViewCall(t *testing.T) {
	t.Parallel()

	newContext := func(vs VaultService) *mockViewContext {
		nsp := newTestFabricNetworkServiceProvider(
			view.Identity("me"),
			&mockDriverChannel{name: "default-channel", metadata: &mockDriverMetadataService{}},
		)
		return &mockViewContext{
			getServiceFn: func(v any) (any, error) {
				rt, ok := v.(reflect.Type)
				if !ok {
					return nil, errors.New("unexpected service key")
				}
				switch rt {
				case reflect.TypeFor[*VaultService]():
					return vs, nil
				case reflect.TypeFor[*fabric.NetworkServiceProvider]():
					return nsp, nil
				default:
					return nil, errors.New("service missing")
				}
			},
		}
	}

	t.Run("vault lookup failure", func(t *testing.T) {
		t.Parallel()
		ctx := &mockViewContext{
			getServiceFn: func(any) (any, error) {
				return nil, errors.New("service missing")
			},
		}
		v := &CertificationView{CertificationRequest: &CertificationRequest{
			Channel:   "ch",
			Namespace: "ns",
			Key:       "k1",
		}}
		_, err := v.Call(ctx)
		require.Error(t, err)
		require.ErrorContains(t, err, "service missing")
	})

	t.Run("certification retrieval failure", func(t *testing.T) {
		t.Parallel()
		vs := &testCertificationVaultService{
			vault: &testCertificationVault{certErr: errors.New("cert failed")},
		}
		ctx := newContext(vs)
		v := &CertificationView{CertificationRequest: &CertificationRequest{
			Channel:   "custom-channel",
			Namespace: "assetns",
			Key:       "asset1",
		}}
		_, err := v.Call(ctx)
		require.Error(t, err)
		require.ErrorContains(t, err, "failed getting certification")
		require.Equal(t, "fns", vs.networkCalled)
		require.Equal(t, "custom-channel", vs.channelCalled)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		vault := &testCertificationVault{cert: []byte("cert-bytes")}
		vs := &testCertificationVaultService{vault: vault}
		ctx := newContext(vs)
		v := &CertificationView{CertificationRequest: &CertificationRequest{
			Channel:   "custom-channel",
			Namespace: "assetns",
			Key:       "asset1",
		}}
		out, err := v.Call(ctx)
		require.NoError(t, err)
		require.Equal(t, []byte("cert-bytes"), out)
		require.Equal(t, driver.Namespace("assetns"), vault.nsCalled)
		require.Equal(t, driver.PKey("asset1"), vault.keyCalled)
		require.Equal(t, "fns", vs.networkCalled)
		require.Equal(t, "custom-channel", vs.channelCalled)
	})
}

type testDiscover struct{ peers []fdriver.DiscoveredPeer }

func (d *testDiscover) Call(context.Context) ([]fdriver.DiscoveredPeer, error) { return d.peers, nil }
func (d *testDiscover) WithFilterByMSPIDs(...string) fdriver.ChaincodeDiscover { return d }
func (d *testDiscover) WithImplicitCollections(...string) fdriver.ChaincodeDiscover {
	return d
}

// newChaincodeCertifierNamespace builds a Namespace whose input at index 0 reads key at version
// and is certified by an envelope whose single proposal response names the one endorser the
// channel discovers, "peer". It returns that response and the certification's rwset.
func newChaincodeCertifierNamespace(t *testing.T, ns, key string, version []byte) (*Namespace, *endorsermock.ProposalResponse, *testRWSet) {
	t.Helper()
	tx, rws, _ := newTestStateTransaction(ns)
	require.NoError(t, rws.AddReadAt(t.Context(), ns, key, version))
	require.NoError(t, SetCertificationType(tx, ChaincodeCertification, nil))
	require.NoError(t, SetCertification(tx, key, []byte("envelope")))

	certRWS := newTestRWSet()
	response := &endorsermock.ProposalResponse{}
	response.EndorserReturns(view.Identity("peer"))
	certTx := &endorsermock.Transaction{}
	certTx.ChannelReturns("ch")
	certTx.FunctionReturns(CertificationFnc)
	certTx.ParametersReturns([][]byte{[]byte(key), []byte(tx.ID())})
	certTx.ProposalResponsesReturns([]fdriver.ProposalResponse{response}, nil)
	certTx.GetRWSetReturns(certRWS, nil)

	chaincode := &mock.Chaincode{}
	chaincode.NewDiscoverReturns(&testDiscover{peers: []fdriver.DiscoveredPeer{{Identity: view.Identity("peer")}}})
	chaincodes := &mock.ChaincodeManager{}
	chaincodes.ChaincodeReturns(chaincode)
	ch := &endorsermock.Channel{}
	ch.NameReturns("ch")
	ch.ChaincodeManagerReturns(chaincodes)
	ch.ChannelMembershipReturns(&endorsermock.ChannelMembership{})
	tm := &endorsermock.TransactionManager{}
	tm.NewTransactionFromEnvelopeBytesReturns(certTx, nil)
	fns := &endorsermock.FabricNetworkService{}
	fns.NameReturns("net")
	fns.ChannelReturns(ch, nil)
	fns.TransactionManagerReturns(tm)
	fns.LocalMembershipReturns(&endorsermock.LocalMembership{})
	fnsp := &endorsermock.FabricNetworkServiceProvider{}
	fnsp.FabricNetworkServiceReturns(fns, nil)
	tx.Provider = helpersProvider(nil, fabric.NewNetworkServiceProvider(fnsp, nil))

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

			err := (&ChaincodeCertifier{}).VerifyInputCertificationAt(t.Context(), n, 0, key)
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
