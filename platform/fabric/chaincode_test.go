/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

func TestEnvelope(t *testing.T) {
	t.Parallel()

	menv := &fdrivermock.Envelope{}
	env := NewEnvelope(menv)

	menv.StringReturns("myenv")
	require.Equal(t, "myenv", env.String())

	menv.BytesReturns([]byte("bytes"), nil)
	raw, err := env.MarshalJSON()
	require.NoError(t, err)

	var encoded []byte
	require.NoError(t, json.Unmarshal(raw, &encoded))
	require.Equal(t, []byte("bytes"), encoded)

	menv.FromBytesReturns(nil)
	require.NoError(t, env.UnmarshalJSON(raw))
}

type mockChaincode struct {
	driver.Chaincode
	mci *dummyChaincodeInvocation
	mcd *dummyChaincodeDiscover
}

func (m *mockChaincode) NewInvocation(_ string, _ ...any) driver.ChaincodeInvocation {
	return m.mci
}

func (m *mockChaincode) NewDiscover() driver.ChaincodeDiscover {
	return m.mcd
}

func (*mockChaincode) IsAvailable(context.Context) (bool, error) {
	return true, nil
}

func (*mockChaincode) Version(context.Context) (string, error) {
	return "v1", nil
}

func TestChaincode(t *testing.T) {
	t.Parallel()

	mfns := &fdrivermock.FabricNetworkService{}
	mlm := &fdrivermock.LocalMembership{}
	mfns.LocalMembershipReturns(mlm)
	mlm.DefaultIdentityReturns([]byte("defaultid"))

	mci := &dummyChaincodeInvocation{}
	mcd := &dummyChaincodeDiscover{}
	mcc := &mockChaincode{mci: mci, mcd: mcd}

	cc := &Chaincode{chaincode: mcc, fns: mfns}

	inv := cc.Invoke("f1", "a1")
	require.NotNil(t, inv)
	require.Equal(t, 1, mci.withSignerIdentityCallCount)

	query := cc.Query("f2", "a2")
	require.NotNil(t, query)
	require.Equal(t, 2, mci.withSignerIdentityCallCount)

	endorse := cc.Endorse("f3", "a3")
	require.NotNil(t, endorse)
	require.Equal(t, 3, mci.withSignerIdentityCallCount)

	disc := cc.Discover()
	require.NotNil(t, disc)

	av, err := cc.IsAvailable(t.Context())
	require.NoError(t, err)
	require.True(t, av)

	v, err := cc.Version(t.Context())
	require.NoError(t, err)
	require.Equal(t, "v1", v)
}

func TestChaincodeInvocation(t *testing.T) {
	t.Parallel()

	mci := &dummyChaincodeInvocation{
		submitResultID: "tx1",
		submitResult:   []byte("res"),
	}
	inv := &ChaincodeInvocation{invocation: mci}

	id, res, err := inv.Call(t.Context())
	require.NoError(t, err)
	require.Same(t, t.Context(), mci.ctx)
	require.Equal(t, "tx1", id)
	require.Equal(t, []byte("res"), res)

	inv.WithTransientEntry("k", "v")

	type testCase struct {
		name  string
		call  func()
		check func() int
	}

	tests := []testCase{
		{"WithSignerIdentity", func() { inv.WithInvokerIdentity([]byte("id")) }, func() int { return mci.withSignerIdentityCallCount }},
		{"WithEndorsersByMSPIDs", func() { inv.WithEndorsersByMSPIDs("msp1") }, func() int { return mci.withEndorsersByMSPIDsCallCount }},
		{"WithEndorsersFromMyOrg", func() { inv.WithEndorsersFromMyOrg() }, func() int { return mci.withEndorsersFromMyOrgCallCount }},
		{"WithNumRetries", func() { inv.WithNumRetries(5) }, func() int { return mci.withNumRetriesCallCount }},
		{"WithRetrySleep", func() { inv.WithRetrySleep(time.Second) }, func() int { return mci.withRetrySleepCallCount }},
		{"WithTxID", func() { inv.WithTxID(driver.TxIDComponents{Nonce: []byte("n"), Creator: []byte("c")}) }, func() int { return mci.withTxIDCallCount }},
		{"WithMatchEndorsementPolicy", func() { inv.WithMatchEndorsementPolicy() }, func() int { return mci.withMatchEndorsementPolicyCallCount }},
		{"WithImplicitCollections", func() { inv.WithImplicitCollections("msp1") }, func() int { return mci.withImplicitCollectionsCallCount }},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			before := tc.check()
			tc.call()
			require.Equal(t, before+1, tc.check())
		})
	}
}

type dummyChaincodeInvocation struct {
	calls int
	driver.ChaincodeInvocation
	withSignerIdentityCallCount         int
	withEndorsersByMSPIDsCallCount      int
	withEndorsersFromMyOrgCallCount     int
	withNumRetriesCallCount             int
	withRetrySleepCallCount             int
	withTxIDCallCount                   int
	withMatchEndorsementPolicyCallCount int
	withImplicitCollectionsCallCount    int
	submitResultID                      string
	submitResult                        []byte
	queryResult                         []byte
	endorseResult                       driver.Envelope
	ctx                                 context.Context
}

func (d *dummyChaincodeInvocation) Submit(ctx context.Context) (string, []byte, error) {
	d.calls++
	d.ctx = ctx
	return d.submitResultID, d.submitResult, nil
}

func (d *dummyChaincodeInvocation) Query(ctx context.Context) ([]byte, error) {
	d.calls++
	d.ctx = ctx
	return d.queryResult, nil
}

func (d *dummyChaincodeInvocation) Endorse(ctx context.Context) (driver.Envelope, error) {
	d.calls++
	d.ctx = ctx
	return d.endorseResult, nil
}

func (d *dummyChaincodeInvocation) WithSignerIdentity(_ view.Identity) driver.ChaincodeInvocation {
	d.withSignerIdentityCallCount++
	return d
}

func (d *dummyChaincodeInvocation) WithTransientEntry(k string, _ any) (driver.ChaincodeInvocation, error) {
	if k == "bad" {
		return nil, errors.New("bad transient entry")
	}
	return d, nil
}

func (d *dummyChaincodeInvocation) WithEndorsersByMSPIDs(...string) driver.ChaincodeInvocation {
	d.withEndorsersByMSPIDsCallCount++
	return d
}

func (d *dummyChaincodeInvocation) WithEndorsersFromMyOrg() driver.ChaincodeInvocation {
	d.withEndorsersFromMyOrgCallCount++
	return d
}

func (d *dummyChaincodeInvocation) WithNumRetries(uint) driver.ChaincodeInvocation {
	d.withNumRetriesCallCount++
	return d
}

func (d *dummyChaincodeInvocation) WithRetrySleep(time.Duration) driver.ChaincodeInvocation {
	d.withRetrySleepCallCount++
	return d
}

func (d *dummyChaincodeInvocation) WithTxID(driver.TxIDComponents) driver.ChaincodeInvocation {
	d.withTxIDCallCount++
	return d
}

func (d *dummyChaincodeInvocation) WithMatchEndorsementPolicy() driver.ChaincodeInvocation {
	d.withMatchEndorsementPolicyCallCount++
	return d
}

func (d *dummyChaincodeInvocation) WithImplicitCollections(...string) driver.ChaincodeInvocation {
	d.withImplicitCollectionsCallCount++
	return d
}

func TestChaincodeQuery(t *testing.T) {
	t.Parallel()

	mci := &dummyChaincodeInvocation{
		queryResult: []byte("res"),
	}
	q := &ChaincodeQuery{invocation: mci}

	res, err := q.Call(t.Context())
	require.NoError(t, err)
	require.Same(t, t.Context(), mci.ctx)
	require.Equal(t, []byte("res"), res)

	q.WithTransientEntry("k", "v")
	q.WithEndorsersByMSPIDs("msp1")
	q.WithEndorsersFromMyOrg()
	q.WithInvokerIdentity([]byte("id"))
	require.Equal(t, 1, mci.withSignerIdentityCallCount)

	q.WithTxID(driver.TxIDComponents{Nonce: []byte("n"), Creator: []byte("c")})
	q.WithMatchEndorsementPolicy()
	q.WithNumRetries(5)
	q.WithRetrySleep(time.Second)
}

func TestChaincodeEndorse(t *testing.T) {
	t.Parallel()

	menv := &fdrivermock.Envelope{}
	mci := &dummyChaincodeInvocation{
		endorseResult: menv,
	}
	e := &ChaincodeEndorse{invocation: mci}

	env, err := e.Call(t.Context())
	require.NoError(t, err)
	require.Same(t, t.Context(), mci.ctx)
	require.NotNil(t, env)

	e.WithTransientEntry("k", "v").WithTransientEntries(map[string]any{"k2": "v2"})

	e.WithEndorsersByMSPIDs("msp1")
	e.WithEndorsersFromMyOrg()
	e.WithInvokerIdentity([]byte("id"))
	require.Equal(t, 1, mci.withSignerIdentityCallCount)
	e.WithTxID(driver.TxIDComponents{Nonce: []byte("n"), Creator: []byte("c")})
	e.WithImplicitCollections("msp1")
	e.WithNumRetries(5)
	e.WithRetrySleep(time.Second)
}

type dummyChaincodeDiscover struct {
	driver.ChaincodeDiscover
	callResult []driver.DiscoveredPeer
}

func (d *dummyChaincodeDiscover) Call(context.Context) ([]driver.DiscoveredPeer, error) {
	return d.callResult, nil
}
func (d *dummyChaincodeDiscover) WithFilterByMSPIDs(...string) driver.ChaincodeDiscover { return d }

func TestChaincodeDiscover(t *testing.T) {
	t.Parallel()

	mcd := &dummyChaincodeDiscover{
		callResult: []driver.DiscoveredPeer{{Identity: []byte("p1")}},
	}
	d := &ChaincodeDiscover{ChaincodeDiscover: mcd}

	peers, err := d.Call(t.Context())
	require.NoError(t, err)
	require.Len(t, peers, 1)

	d.WithFilterByMSPIDs("msp1")

	ids := DiscoveredIdentities(peers)
	require.Len(t, ids, 1)
	require.Equal(t, []byte("p1"), []byte(ids[0]))
}

// A failing WithTransientEntry makes Call return its error without calling the
// chaincode, and the builder methods after it change nothing.
func TestChaincodeBuildersStickyError(t *testing.T) {
	t.Parallel()

	inv := &dummyChaincodeInvocation{}
	_, _, err := (&ChaincodeInvocation{invocation: inv}).WithTransientEntry("bad", 1).WithTransientEntry("k", "v").Call(t.Context())
	require.EqualError(t, err, "bad transient entry")
	require.Zero(t, inv.calls)

	q := &dummyChaincodeInvocation{}
	_, err = (&ChaincodeQuery{invocation: q}).WithTransientEntry("bad", 1).Call(t.Context())
	require.EqualError(t, err, "bad transient entry")
	require.Zero(t, q.calls)

	e := &dummyChaincodeInvocation{}
	_, err = (&ChaincodeEndorse{invocation: e}).WithTransientEntries(map[string]any{"bad": 1}).Call(t.Context())
	require.EqualError(t, err, "bad transient entry")
	require.Zero(t, e.calls)
}

// TestBuilderErrorStopsEveryRun checks that an error recorded by WithTransientEntry
// stops Submit, Query and Endorse too, not only Call, and that nothing reaches the driver.
func TestBuilderErrorStopsEveryRun(t *testing.T) {
	t.Parallel()

	mci := &dummyChaincodeInvocation{}
	inv := (&ChaincodeInvocation{invocation: mci}).WithTransientEntry("bad", nil)
	_, _, err := inv.Submit(t.Context())
	require.ErrorContains(t, err, "bad transient entry")
	_, err = inv.Query(t.Context())
	require.ErrorContains(t, err, "bad transient entry")
	_, err = inv.Endorse(t.Context())
	require.ErrorContains(t, err, "bad transient entry")

	q := (&ChaincodeQuery{invocation: mci}).WithTransientEntry("bad", nil)
	_, _, err = q.Submit(t.Context())
	require.ErrorContains(t, err, "bad transient entry")
	_, err = q.Query(t.Context())
	require.ErrorContains(t, err, "bad transient entry")
	_, err = q.Endorse(t.Context())
	require.ErrorContains(t, err, "bad transient entry")

	require.Zero(t, mci.calls)
}

// Every builder method of the invocation wrappers returns the wrapper, so a chain never
// drops to the driver invocation, whose Submit, Query and Endorse ignore a recorded error.
func TestChaincodeBuildersNeverReturnTheDriverInvocation(t *testing.T) {
	t.Parallel()
	inner := reflect.TypeFor[driver.ChaincodeInvocation]()
	for _, typ := range []reflect.Type{reflect.TypeFor[*ChaincodeInvocation](), reflect.TypeFor[*ChaincodeQuery]()} {
		for m := range typ.Methods() {
			for out := range m.Type.Outs() {
				require.NotEqual(t, inner, out, "%s.%s returns the driver invocation", typ, m.Name)
			}
		}
	}
}

// A recorded WithTransientEntry error survives a builder method the wrapper did not
// define before, so Submit returns it instead of submitting without the entry.
func TestChaincodeInvocationKeepsErrorThroughEveryBuilder(t *testing.T) {
	t.Parallel()
	ci := &fdrivermock.ChaincodeInvocation{}
	ci.WithTransientEntryReturns(nil, errors.New("bad entry"))
	inv := &ChaincodeInvocation{invocation: ci}
	_, _, err := inv.WithTransientEntry("k", nil).WithSignerIdentity([]byte("id")).WithImplicitCollections("Org1MSP").Submit(t.Context())
	require.ErrorContains(t, err, "bad entry")
	require.Zero(t, ci.SubmitCallCount())
}
