/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"context"
	"fmt"
	"slices"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/endorser"
	emock "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/endorser/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

type testRWSet struct {
	state    map[fdriver.Namespace]map[fdriver.PKey]fdriver.RawValue
	metadata map[fdriver.Namespace]map[fdriver.PKey]fdriver.Metadata
	// committedMetadata is the metadata in the vault; metadata is what the
	// transaction writes.
	committedMetadata map[fdriver.Namespace]map[fdriver.PKey]fdriver.Metadata
	reads             map[fdriver.Namespace][]testRead
	writes            map[fdriver.Namespace][]testWrite

	getStateErr         error
	getStateMetadataErr error
	getReadAtErr        error
	getReadKeyAtErr     error
	getWriteAtErr       error
	setStateErr         error
	setStateMetadataErr error
}

type testRead struct {
	key     fdriver.PKey
	value   fdriver.RawValue
	version fdriver.RawVersion
}

type testWrite struct {
	key   fdriver.PKey
	value fdriver.RawValue
}

func newTestRWSet() *testRWSet {
	return &testRWSet{
		state:    map[fdriver.Namespace]map[fdriver.PKey]fdriver.RawValue{},
		metadata: map[fdriver.Namespace]map[fdriver.PKey]fdriver.Metadata{},
		reads:    map[fdriver.Namespace][]testRead{},
		writes:   map[fdriver.Namespace][]testWrite{},
	}
}

func (*testRWSet) IsValid() error {
	return nil
}

func (*testRWSet) IsClosed() bool {
	return false
}

func (t *testRWSet) Clear(ns fdriver.Namespace) error {
	delete(t.state, ns)
	delete(t.metadata, ns)
	delete(t.reads, ns)
	delete(t.writes, ns)
	return nil
}

func (t *testRWSet) AddReadAt(ns fdriver.Namespace, key string, version fdriver.RawVersion) error {
	v, _ := t.GetState(ns, key)
	r := testRead{key: key, value: cloneRaw(v), version: version}
	// Like the vault's read set, a key is read once and keeps its position.
	for i := range t.reads[ns] {
		if t.reads[ns][i].key == key {
			t.reads[ns][i] = r
			return nil
		}
	}
	t.reads[ns] = append(t.reads[ns], r)
	return nil
}

func (t *testRWSet) SetState(ns fdriver.Namespace, key fdriver.PKey, value fdriver.RawValue) error {
	if t.setStateErr != nil {
		return t.setStateErr
	}
	if _, ok := t.state[ns]; !ok {
		t.state[ns] = map[fdriver.PKey]fdriver.RawValue{}
	}
	t.state[ns][key] = cloneRaw(value)
	// Like the vault's write set, a key is written once and keeps its position.
	for i := range t.writes[ns] {
		if t.writes[ns][i].key == key {
			t.writes[ns][i].value = cloneRaw(value)
			return nil
		}
	}
	t.writes[ns] = append(t.writes[ns], testWrite{key: key, value: cloneRaw(value)})
	return nil
}

func (t *testRWSet) GetState(ns fdriver.Namespace, key fdriver.PKey, _ ...fdriver.GetStateOpt) (fdriver.RawValue, error) {
	if t.getStateErr != nil {
		return nil, t.getStateErr
	}
	if _, ok := t.state[ns]; !ok {
		return nil, nil
	}
	return cloneRaw(t.state[ns][key]), nil
}

func (t *testRWSet) GetDirectState(ns fdriver.Namespace, key fdriver.PKey) (fdriver.RawValue, error) {
	return t.GetState(ns, key)
}

func (t *testRWSet) DeleteState(ns fdriver.Namespace, key fdriver.PKey) error {
	return t.SetState(ns, key, nil)
}

func (t *testRWSet) GetStateMetadata(ns fdriver.Namespace, key fdriver.PKey, opts ...fdriver.GetStateOpt) (fdriver.Metadata, error) {
	if t.getStateMetadataErr != nil {
		return nil, t.getStateMetadataErr
	}
	// Without an option, both, unlike the vault: the tests that predate
	// committedMetadata read back what they set.
	from := fdriver.FromBoth
	if len(opts) == 1 {
		from = opts[0]
	}
	if meta, ok := t.metadata[ns][key]; ok && from != fdriver.FromStorage {
		return cloneMetadata(meta), nil
	}
	if from == fdriver.FromIntermediate {
		return nil, nil
	}
	return cloneMetadata(t.committedMetadata[ns][key]), nil
}

func (t *testRWSet) SetStateMetadata(ns fdriver.Namespace, key fdriver.PKey, metadata fdriver.Metadata) error {
	if t.setStateMetadataErr != nil {
		return t.setStateMetadataErr
	}
	if _, ok := t.metadata[ns]; !ok {
		t.metadata[ns] = map[fdriver.PKey]fdriver.Metadata{}
	}
	t.metadata[ns][key] = cloneMetadata(metadata)
	return nil
}

func (t *testRWSet) GetReadKeyAt(ns fdriver.Namespace, i int) (fdriver.PKey, error) {
	if t.getReadKeyAtErr != nil {
		return "", t.getReadKeyAtErr
	}
	if i < 0 || i >= len(t.reads[ns]) {
		return "", fmt.Errorf("read index out of range: %d", i)
	}
	return t.reads[ns][i].key, nil
}

func (t *testRWSet) GetReadVersion(ns fdriver.Namespace, key fdriver.PKey) (fdriver.RawVersion, error) {
	for _, r := range t.reads[ns] {
		if r.key == key {
			return r.version, nil
		}
	}
	return nil, fmt.Errorf("no read of key %s", key)
}

func (t *testRWSet) GetReadAt(ns fdriver.Namespace, i int) (fdriver.PKey, fdriver.RawValue, error) {
	if t.getReadAtErr != nil {
		return "", nil, t.getReadAtErr
	}
	if i < 0 || i >= len(t.reads[ns]) {
		return "", nil, fmt.Errorf("read index out of range: %d", i)
	}
	r := t.reads[ns][i]
	return r.key, cloneRaw(r.value), nil
}

func (t *testRWSet) GetWriteAt(ns fdriver.Namespace, i int) (fdriver.PKey, fdriver.RawValue, error) {
	if t.getWriteAtErr != nil {
		return "", nil, t.getWriteAtErr
	}
	if i < 0 || i >= len(t.writes[ns]) {
		return "", nil, fmt.Errorf("write index out of range: %d", i)
	}
	w := t.writes[ns][i]
	return w.key, cloneRaw(w.value), nil
}

func (t *testRWSet) NumReads(ns fdriver.Namespace) int {
	return len(t.reads[ns])
}

func (t *testRWSet) NumWrites(ns fdriver.Namespace) int {
	return len(t.writes[ns])
}

func (t *testRWSet) Namespaces() []fdriver.Namespace {
	set := map[fdriver.Namespace]struct{}{}
	for ns := range t.state {
		set[ns] = struct{}{}
	}
	for ns := range t.reads {
		set[ns] = struct{}{}
	}
	for ns := range t.writes {
		set[ns] = struct{}{}
	}
	namespaces := make([]fdriver.Namespace, 0, len(set))
	for ns := range set {
		namespaces = append(namespaces, ns)
	}
	slices.Sort(namespaces)
	return namespaces
}

func (*testRWSet) AppendRWSet(_ []byte, _ ...fdriver.Namespace) error {
	return nil
}

func (*testRWSet) Bytes() ([]byte, error) {
	return []byte("rwset"), nil
}

func (*testRWSet) Done() {}

func (*testRWSet) Equals(_ any, _ ...fdriver.Namespace) error {
	return nil
}

// testTxRaw is the JSON a testDriverTransaction marshals to: a Fabric transaction, which its
// senders convert to an envelope.
var testTxRaw = []byte(`{"Type":3,"Raw":"eyJUVHhJRCI6InR4MSIsIlRDaGFubmVsIjoiY2gxIn0="}`)

type testDriverTransaction struct {
	id               string
	network          string
	channel          string
	function         string
	chaincode        string
	chaincodeVersion string
	params           [][]byte
	transient        fdriver.TransientMap
	rwset            fdriver.RWSet

	getRWSetErr      error
	setParameterErr  error
	bytesRaw         []byte
	bytesErr         error
	proposalResponse []byte
	proposalErr      error
}

func newTestDriverTransaction(rwset fdriver.RWSet) *testDriverTransaction {
	return &testDriverTransaction{
		id:               "tx-id",
		network:          "net",
		channel:          "ch",
		function:         "fn",
		chaincode:        "cc",
		chaincodeVersion: "v1",
		transient:        fdriver.TransientMap{},
		rwset:            rwset,
		bytesRaw:         testTxRaw,
		proposalResponse: []byte("proposal-response"),
	}
}

func (*testDriverTransaction) Creator() view.Identity                  { return view.Identity("creator") }
func (*testDriverTransaction) Nonce() []byte                           { return []byte("nonce") }
func (t *testDriverTransaction) ID() string                            { return t.id }
func (t *testDriverTransaction) Network() string                       { return t.network }
func (t *testDriverTransaction) Channel() string                       { return t.channel }
func (t *testDriverTransaction) Function() string                      { return t.function }
func (t *testDriverTransaction) Parameters() [][]byte                  { return cloneRawSlices(t.params) }
func (t *testDriverTransaction) Chaincode() string                     { return t.chaincode }
func (t *testDriverTransaction) ChaincodeVersion() string              { return t.chaincodeVersion }
func (*testDriverTransaction) Results() ([]byte, error)                { return nil, nil }
func (*testDriverTransaction) From(fdriver.Transaction) error          { return nil }
func (*testDriverTransaction) SetFromBytes([]byte) error               { return nil }
func (*testDriverTransaction) SetFromEnvelopeBytes([]byte) error       { return nil }
func (*testDriverTransaction) Proposal() fdriver.Proposal              { return nil }
func (*testDriverTransaction) SignedProposal() fdriver.SignedProposal  { return nil }
func (t *testDriverTransaction) ResetTransient()                       { t.transient = fdriver.TransientMap{} }
func (*testDriverTransaction) SetRWSet() error                         { return nil }
func (t *testDriverTransaction) RWS() fdriver.RWSet                    { return t.rwset }
func (*testDriverTransaction) Done() error                             { return nil }
func (*testDriverTransaction) Close()                                  {}
func (*testDriverTransaction) Raw() ([]byte, error)                    { return []byte("raw"), nil }
func (*testDriverTransaction) Endorse() error                          { return nil }
func (*testDriverTransaction) EndorseWithIdentity(view.Identity) error { return nil }
func (*testDriverTransaction) EndorseWithSigner(view.Identity, fdriver.Signer) error {
	return nil
}

func (*testDriverTransaction) EndorseProposal() error { return nil }

func (*testDriverTransaction) EndorseProposalWithIdentity(view.Identity) error { return nil }

func (*testDriverTransaction) EndorseProposalResponse() error { return nil }

func (*testDriverTransaction) EndorseProposalResponseWithIdentity(view.Identity) error { return nil }

func (*testDriverTransaction) AppendProposalResponse(fdriver.ProposalResponse) error { return nil }

func (*testDriverTransaction) ProposalHasBeenEndorsedBy(view.Identity) error { return nil }

func (*testDriverTransaction) StoreTransient() error { return nil }

func (*testDriverTransaction) ProposalResponses() ([]fdriver.ProposalResponse, error) {
	return nil, nil
}
func (*testDriverTransaction) Envelope() (fdriver.Envelope, error) { return nil, nil }

func (t *testDriverTransaction) FunctionAndParameters() (string, []string) {
	res := make([]string, 0, len(t.params))
	for _, p := range t.params {
		res = append(res, string(p))
	}
	return t.function, res
}

func (t *testDriverTransaction) SetProposal(chaincode, version, function string, params ...string) {
	t.chaincode = chaincode
	t.chaincodeVersion = version
	t.function = function
	t.params = make([][]byte, 0, len(params))
	for _, p := range params {
		t.params = append(t.params, []byte(p))
	}
}

func (t *testDriverTransaction) AppendParameter(p []byte) {
	t.params = append(t.params, cloneRaw(p))
}

func (t *testDriverTransaction) SetParameterAt(i int, p []byte) error {
	if t.setParameterErr != nil {
		return t.setParameterErr
	}
	if i < 0 || i >= len(t.params) {
		return fmt.Errorf("parameter index out of range: %d", i)
	}
	t.params[i] = cloneRaw(p)
	return nil
}

func (t *testDriverTransaction) Transient() fdriver.TransientMap {
	if t.transient == nil {
		t.transient = fdriver.TransientMap{}
	}
	return t.transient
}

func (t *testDriverTransaction) GetRWSet() (fdriver.RWSet, error) {
	if t.getRWSetErr != nil {
		return nil, t.getRWSetErr
	}
	return t.rwset, nil
}

func (t *testDriverTransaction) Bytes() ([]byte, error) {
	if t.bytesErr != nil {
		return nil, t.bytesErr
	}
	return cloneRaw(t.bytesRaw), nil
}

func (t *testDriverTransaction) ProposalResponse() ([]byte, error) {
	if t.proposalErr != nil {
		return nil, t.proposalErr
	}
	return cloneRaw(t.proposalResponse), nil
}

func (t *testDriverTransaction) BytesNoTransient() ([]byte, error) {
	return t.Bytes()
}

func cloneRaw(in []byte) []byte {
	if in == nil {
		return nil
	}
	out := make([]byte, len(in))
	copy(out, in)
	return out
}

func cloneRawSlices(in [][]byte) [][]byte {
	out := make([][]byte, 0, len(in))
	for _, v := range in {
		out = append(out, cloneRaw(v))
	}
	return out
}

func cloneMetadata(in fdriver.Metadata) fdriver.Metadata {
	if in == nil {
		return nil
	}
	out := fdriver.Metadata{}
	for k, v := range in {
		out[k] = cloneRaw(v)
	}
	return out
}

func newTestEndorserTransactionWithRWSet(rwset *testRWSet) *endorser.Transaction {
	fabricTx := fabric.NewTransaction(nil, newTestDriverTransaction(rwset))
	return &endorser.Transaction{Transaction: fabricTx}
}

func newTestStateTransaction(ns string) (*Transaction, *testRWSet, *testDriverTransaction) {
	rwset := newTestRWSet()
	driverTx := newTestDriverTransaction(rwset)
	conf := &emock.ConfigService{}
	conf.DriverNameReturns("generic")
	fns := &emock.FabricNetworkService{}
	fns.ConfigServiceReturns(conf)
	endorserTx := &endorser.Transaction{Transaction: fabric.NewTransaction(fabric.NewNetworkService(nil, fns, "net"), driverTx)}
	stateTx := &Transaction{
		Transaction: endorserTx,
		Namespace:   NewNamespaceForName(endorserTx, ns, false),
	}
	return stateTx, rwset, driverTx
}

type testBindingStore struct {
	bindings map[string]view.Identity
	// failLongTerm makes PutBindings and ReplaceBinding fail when binding to this long-term identity.
	failLongTerm view.Identity
}

func newTestBindingStore() *testBindingStore {
	return &testBindingStore{bindings: map[string]view.Identity{}}
}

func (t *testBindingStore) GetLongTerm(_ context.Context, ephemeral view.Identity) (view.Identity, error) {
	return t.bindings[string(ephemeral)], nil
}

func (t *testBindingStore) HaveSameBinding(_ context.Context, this, that view.Identity) (bool, error) {
	return t.bindings[string(this)].Equal(t.bindings[string(that)]), nil
}

func (t *testBindingStore) PutBindings(_ context.Context, longTerm view.Identity, ephemeral ...view.Identity) error {
	if t.failLongTerm != nil && longTerm.Equal(t.failLongTerm) {
		return fmt.Errorf("put bindings for [%s] failed", longTerm)
	}
	for _, e := range ephemeral {
		t.bindings[string(e)] = longTerm
	}
	return nil
}

func (t *testBindingStore) ReplaceBinding(_ context.Context, longTerm, ephemeral view.Identity) error {
	if t.failLongTerm != nil && longTerm.Equal(t.failLongTerm) {
		return fmt.Errorf("replace binding for [%s] failed", longTerm)
	}
	t.bindings[string(ephemeral)] = longTerm
	return nil
}

type testLocalMembership struct {
	defaultIdentity view.Identity
	byLabel         map[string]view.Identity
}

func (t *testLocalMembership) DefaultIdentity() view.Identity {
	return t.defaultIdentity
}

func (t *testLocalMembership) AnonymousIdentity(context.Context) (view.Identity, error) {
	return t.defaultIdentity, nil
}

func (t *testLocalMembership) IsMe(_ context.Context, id view.Identity) bool {
	return t.defaultIdentity.Equal(id)
}

func (*testLocalMembership) DefaultSigningIdentity() fdriver.SigningIdentity {
	return nil
}

func (*testLocalMembership) RegisterX509MSP(context.Context, string, string, string) error {
	return nil
}

func (*testLocalMembership) RegisterIdemixMSP(context.Context, string, string, string) error {
	return nil
}

func (t *testLocalMembership) GetIdentityByID(_ context.Context, id string) (view.Identity, error) {
	if t.byLabel != nil {
		if v, ok := t.byLabel[id]; ok {
			return v, nil
		}
	}
	return nil, fmt.Errorf("identity [%s] not found", id)
}

func (*testLocalMembership) GetIdentityInfoByLabel(string, string) *fdriver.IdentityInfo {
	return nil
}

func (*testLocalMembership) GetIdentityInfoByIdentity(context.Context, string, view.Identity) *fdriver.IdentityInfo {
	return nil
}

func (*testLocalMembership) Refresh(context.Context) error {
	return nil
}

type testIdentityProvider struct {
	identityByLabel map[string]view.Identity
	defaultIdentity view.Identity
}

func (t *testIdentityProvider) Identity(label string) (view.Identity, error) {
	if t.identityByLabel != nil {
		if v, ok := t.identityByLabel[label]; ok {
			return v, nil
		}
	}
	return t.defaultIdentity, nil
}

type testFabricDriverFNS struct {
	name             string
	localMembership  fdriver.LocalMembership
	identityProvider fdriver.IdentityProvider
	channel          fdriver.Channel
	channelErr       error
	// channelNames records the names Channel was asked for.
	channelNames []string
	// sigService is the network's signature service; testKeys if nil.
	sigService fdriver.SignerService
}

func (t *testFabricDriverFNS) Name() string {
	if t.name == "" {
		return "fns"
	}
	return t.name
}

func (*testFabricDriverFNS) OrderingService() fdriver.Ordering {
	return nil
}

func (*testFabricDriverFNS) TransactionManager() fdriver.TransactionManager {
	return nil
}

func (*testFabricDriverFNS) ProcessorManager() fdriver.ProcessorManager {
	return nil
}

func (t *testFabricDriverFNS) LocalMembership() fdriver.LocalMembership {
	return t.localMembership
}

func (t *testFabricDriverFNS) IdentityProvider() fdriver.IdentityProvider {
	return t.identityProvider
}

func (t *testFabricDriverFNS) Channel(name string) (fdriver.Channel, error) {
	t.channelNames = append(t.channelNames, name)
	if t.channelErr != nil {
		return nil, t.channelErr
	}
	return t.channel, nil
}

func (*testFabricDriverFNS) Ledger(string) (fdriver.Ledger, error) {
	return nil, nil
}

func (*testFabricDriverFNS) Committer(string) (fdriver.Committer, error) {
	return nil, nil
}

func (t *testFabricDriverFNS) SignerService() fdriver.SignerService {
	if t.sigService != nil {
		return t.sigService
	}
	return testKeys
}

func (*testFabricDriverFNS) ConfigService() fdriver.ConfigService {
	return nil
}

type testFabricDriverFNSProvider struct {
	fns fdriver.FabricNetworkService
	err error
}

func (*testFabricDriverFNSProvider) Names() []string {
	return []string{""}
}

func (*testFabricDriverFNSProvider) DefaultName() string {
	return ""
}

func (t *testFabricDriverFNSProvider) FabricNetworkService(string) (fdriver.FabricNetworkService, error) {
	if t.err != nil {
		return nil, t.err
	}
	return t.fns, nil
}

func newTestFabricNetworkServiceProvider(defaultIdentity view.Identity, channel fdriver.Channel) *fabric.NetworkServiceProvider {
	localMembership := &testLocalMembership{
		defaultIdentity: defaultIdentity,
		byLabel: map[string]view.Identity{
			"alice": defaultIdentity,
			"bob":   view.Identity("bob-id"),
		},
	}
	identityProvider := &testIdentityProvider{
		defaultIdentity: defaultIdentity,
		identityByLabel: map[string]view.Identity{
			"alice": defaultIdentity,
			"bob":   view.Identity("bob-id"),
		},
	}
	fns := &testFabricDriverFNS{
		name:             "fns",
		localMembership:  localMembership,
		identityProvider: identityProvider,
		channel:          channel,
	}
	return fabric.NewNetworkServiceProvider(&testFabricDriverFNSProvider{fns: fns}, nil)
}
