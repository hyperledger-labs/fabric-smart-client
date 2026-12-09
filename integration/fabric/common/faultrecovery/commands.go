/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package faultrecovery

import (
	"context"
	"encoding/json"
	"time"

	"github.com/onsi/gomega"
	dto "github.com/prometheus/client_model/go"

	"github.com/hyperledger-labs/fabric-smart-client/integration"
	"github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/faultrecovery/views"
	cviews "github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/views"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/api"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/common"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
	nwonode "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/node"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
)

const (
	// viewTimeout bounds each view call, so a node that never answers fails the spec
	// instead of hanging it.
	viewTimeout = 2 * time.Minute
	// pollTimeout bounds one polled view call, so a call that blocks while a node
	// restarts is retried instead of using up the caller's whole timeout.
	pollTimeout = 20 * time.Second
)

// SubmitAndWaitFinal endorses and orders n transactions between alice and bob, one
// after the other, and returns their IDs once each is final on both nodes.
func SubmitAndWaitFinal(ii *integration.Infrastructure, n int) []string {
	return SubmitAndWaitFinalFrom(ii, "alice", n)
}

// SubmitAndWaitFinalFrom is SubmitAndWaitFinal with initiator, alice or one of her replica
// IDs such as fsc.alice.0, in alice's place.
func SubmitAndWaitFinalFrom(ii *integration.Infrastructure, initiator string, n int) []string {
	txIDs := make([]string, 0, n)
	for i := range n {
		tx := &views.Endorsed{}
		common.JSONUnmarshal(callView(ii, initiator, "endorse", submit(ii, i, "bob")).([]byte), tx)
		txIDs = append(txIDs, common.JSONUnmarshalString(callView(ii, initiator, "order", &views.Order{Tx: tx.Tx})))
	}
	WaitFinalOn(ii, initiator, txIDs...)
	WaitFinalOn(ii, "bob", txIDs...)
	return txIDs
}

// WaitFinal returns once every transaction in txIDs is final on alice and on bob.
//
// Finality is polled, so a node that is still restarting is retried until viewTimeout.
func WaitFinal(ii *integration.Infrastructure, txIDs ...string) {
	WaitFinalOn(ii, "alice", txIDs...)
	WaitFinalOn(ii, "bob", txIDs...)
}

// WaitFinalOn waits until each of txIDs is final on node, a node name or a replica ID such as fsc.bob.1.
func WaitFinalOn(ii *integration.Infrastructure, node string, txIDs ...string) {
	waitFinalOnWithOffset(2, ii, node, txIDs...)
}

// waitFinalOnWithOffset is WaitFinalOn reporting a failure offset frames above its caller.
func waitFinalOnWithOffset(offset int, ii *integration.Infrastructure, node string, txIDs ...string) {
	for _, txID := range txIDs {
		gomega.EventuallyWithOffset(offset, func() error {
			ctx, cancel := context.WithTimeout(context.Background(), pollTimeout)
			defer cancel()
			_, err := ii.Client(node).CallView(ctx, "finality", common.JSONMarshall(&cviews.Finality{TxID: txID}))
			return err
		}, viewTimeout, time.Second).Should(gomega.Succeed(), "tx [%s] not final on [%s]", txID, node)
	}
}

// StartFinality starts node's finality view for txID, bounded by viewTimeout, and returns
// the channel its result arrives on. node is a node name or a replica ID.
func StartFinality(ii *integration.Infrastructure, node, txID string) <-chan error {
	final := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), viewTimeout)
		defer cancel()
		_, err := ii.Client(node).CallView(ctx, "finality", common.JSONMarshall(&cviews.Finality{TxID: txID}))
		final <- err
	}()
	return final
}

// ExpectSettled waits until node, a node name or a replica ID, reads tx txID as Valid with
// value and its finality view returns no error.
func ExpectSettled(ii *integration.Infrastructure, node, txID string, value int) {
	waitSettled(ii, node, txID, "", value)
}

// ExpectSettledKey is ExpectSettled for a transaction EndorseKey returned: node reads value
// in the Asset stored under key.
func ExpectSettledKey(ii *integration.Infrastructure, node, txID, key string, value int) {
	waitSettled(ii, node, txID, key, value)
}

// waitSettled implements ExpectSettled and ExpectSettledKey, reporting a failure at their
// caller; an empty key reads the Asset stored under txID.
func waitSettled(ii *integration.Infrastructure, node, txID, key string, value int) {
	gomega.EventuallyWithOffset(2, func(g gomega.Gomega) {
		res, err := queryKey(ii, node, txID, key)
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(res).To(gomega.Equal(&views.QueryResult{Status: fdriver.Valid, Value: value}))
	}, RecoveryTimeout, time.Second).Should(gomega.Succeed(), "tx [%s] not settled on [%s]", txID, node)
	waitFinalOnWithOffset(3, ii, node, txID)
}

// TrySubmit endorses and orders one transaction between alice and bob, like
// SubmitAndWaitFinal, and returns its ID and the error of the view or decoding that
// failed. The ID is empty when endorsing failed, so no transaction exists that could
// commit. It reports every failure as an error, so it is safe to call from a goroutine.
func TrySubmit(ii *integration.Infrastructure, value int) (string, error) {
	return TrySubmitTo(ii, value, "bob")
}

// TrySubmitTo is TrySubmit with responders, FSC node names, in place of bob.
func TrySubmitTo(ii *integration.Infrastructure, value int, responders ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), viewTimeout)
	defer cancel()
	raw, err := ii.Client("alice").CallView(ctx, "endorse", common.JSONMarshall(submit(ii, value, responders...)))
	if err != nil {
		return "", err
	}
	tx := &views.Endorsed{}
	if err := json.Unmarshal(raw.([]byte), tx); err != nil {
		return "", err
	}
	res, err := ii.Client("alice").CallView(ctx, "order", common.JSONMarshall(&views.Order{Tx: tx.Tx}))
	if err != nil {
		return tx.TxID, err
	}
	var txID string
	if err := json.Unmarshal(res.([]byte), &txID); err != nil {
		return tx.TxID, err
	}
	return txID, nil
}

// Submission is the outcome of one TrySubmit.
type Submission struct {
	Value int
	TxID  string
	Err   error
}

// SubmitUntil runs TrySubmit with values 0, 1, ... one after the other until ctx ends,
// and returns every submission in order. A submission in progress when ctx ends runs to
// completion.
func SubmitUntil(ctx context.Context, ii *integration.Infrastructure) []Submission {
	var subs []Submission
	for i := 0; ctx.Err() == nil; i++ {
		txID, err := TrySubmit(ii, i) //nolint:contextcheck // ctx only says when to stop; cancelling a submission in progress would record a failure the caller did not cause
		subs = append(subs, Submission{Value: i, TxID: txID, Err: err})
	}
	return subs
}

// Broadcast runs alice's broadcast view on a transaction Endorse returned and returns its
// ID once the ordering service accepted it, without waiting for finality.
func Broadcast(ii *integration.Infrastructure, tx *views.Endorsed) string {
	return common.JSONUnmarshalString(callView(ii, "alice", "broadcast", &views.Order{Tx: tx.Tx}))
}

// Endorse runs alice's endorse view with bob as responder and returns the endorsed
// transaction, not yet ordered, for Order. On Fabric, bob's vault then holds the
// transaction as Busy.
func Endorse(ii *integration.Infrastructure, value int) *views.Endorsed {
	return EndorseFrom(ii, value, "bob")
}

// EndorseFrom is Endorse with responders, FSC node names, in place of bob: alice collects
// an endorsement from each in turn.
func EndorseFrom(ii *integration.Infrastructure, value int, responders ...string) *views.Endorsed {
	tx := &views.Endorsed{}
	common.JSONUnmarshal(callView(ii, "alice", "endorse", submit(ii, value, responders...)).([]byte), tx)
	return tx
}

// EndorseKey is Endorse for a transaction that writes value to the Asset stored under key;
// see views.Submit.
func EndorseKey(ii *integration.Infrastructure, key string, value int) *views.Endorsed {
	in := submit(ii, value, "bob")
	in.Key = key
	tx := &views.Endorsed{}
	common.JSONUnmarshal(callView(ii, "alice", "endorse", in).([]byte), tx)
	return tx
}

// TryEndorseFrom is EndorseFrom that returns the view's error instead of failing the
// spec, so a spec can expect the endorsement to fail. It is safe to call from a goroutine.
func TryEndorseFrom(ii *integration.Infrastructure, value int, responders ...string) (*views.Endorsed, error) {
	ctx, cancel := context.WithTimeout(context.Background(), viewTimeout)
	defer cancel()
	raw, err := ii.Client("alice").CallView(ctx, "endorse", common.JSONMarshall(submit(ii, value, responders...)))
	if err != nil {
		return nil, err
	}
	tx := &views.Endorsed{}
	if err := json.Unmarshal(raw.([]byte), tx); err != nil {
		return nil, err
	}
	return tx, nil
}

// submit returns the Submit of value with responders, FSC node names, as its endorsers.
func submit(ii *integration.Infrastructure, value int, responders ...string) *views.Submit {
	ids := make([]view.Identity, len(responders))
	for i, r := range responders {
		ids[i] = ii.Identity(r)
	}
	return &views.Submit{Value: value, Responders: ids}
}

// Order runs alice's order view on a transaction Endorse returned and returns its ID
// once it is final on alice.
func Order(ii *integration.Infrastructure, tx *views.Endorsed) string {
	return common.JSONUnmarshalString(callView(ii, "alice", "order", &views.Order{Tx: tx.Tx}))
}

// EndorseLiar runs alice's endorseLiar view with bob as responder and returns how
// alice rejected bob's endorsement. The view fails when alice accepts it.
func EndorseLiar(ii *integration.Infrastructure, value int) *views.Rejected {
	res := &views.Rejected{}
	common.JSONUnmarshal(callView(ii, "alice", "endorseLiar", submit(ii, value, "bob")).([]byte), res)
	return res
}

// EndorseForgedTxID runs alice's forgedTxID view with bob as responder and returns how
// bob refused the transaction whose txID alice chose. The view fails when bob endorses it.
func EndorseForgedTxID(ii *integration.Infrastructure, value int) *views.Rejected {
	res := &views.Rejected{}
	common.JSONUnmarshal(callView(ii, "alice", "forgedTxID", submit(ii, value, "bob")).([]byte), res)
	return res
}

// ExchangeRecipients runs alice's honestExchange view with bob and returns the recipient
// identities the two exchanged.
func ExchangeRecipients(ii *integration.Infrastructure) *views.Exchanged {
	res := &views.Exchanged{}
	common.JSONUnmarshal(callView(ii, "alice", "honestExchange", &views.Recipient{Responder: ii.Identity("bob")}).([]byte), res)
	return res
}

// ExchangeForgedRecipient runs alice's forgedRecipient view with bob, claiming claim
// without a proof of ownership, and returns how bob refused it. The view fails when bob
// accepts the claim.
func ExchangeForgedRecipient(ii *integration.Infrastructure, claim []byte) *views.RecipientRefused {
	res := &views.RecipientRefused{}
	common.JSONUnmarshal(callView(ii, "alice", "forgedRecipient", &views.Recipient{Responder: ii.Identity("bob"), Claim: claim}).([]byte), res)
	return res
}

// RecipientOwner returns the FSC node bob's endpoint service routes the recipient
// identity id to; for an empty id, that of bob's own default identity.
func RecipientOwner(ii *integration.Infrastructure, id []byte) *views.Owner {
	res := &views.Owner{}
	common.JSONUnmarshal(callView(ii, "bob", "recipientOwner", &views.RecipientOwner{Identity: id}).([]byte), res)
	return res
}

// EndorseEventually is Endorse for a responder whose connection is failing over, such as
// a replicated node whose replica holding alice's connection died: an attempt that goes
// out before alice sees the connection close fails within SessionCloseTimeout, so the
// endorse view is retried until one more attempt has had its time.
func EndorseEventually(ii *integration.Infrastructure, value int) *views.Endorsed {
	tx := &views.Endorsed{}
	gomega.EventuallyWithOffset(1, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), pollTimeout)
		defer cancel()
		raw, err := ii.Client("alice").CallView(ctx, "endorse", common.JSONMarshall(submit(ii, value, "bob")))
		if err != nil {
			return err
		}
		return json.Unmarshal(raw.([]byte), tx)
	}, SessionCloseTimeout+pollTimeout, time.Second).Should(gomega.Succeed(), "tx with value %d not endorsed", value)
	return tx
}

// OrderEventually is Order for a network that rejects broadcasts while it recovers,
// such as raft orderers electing a new leader: it retries the order view until it
// succeeds. An attempt can take as long as the view's own finality timeout, so the
// retries get several attempts' worth of time.
func OrderEventually(ii *integration.Infrastructure, tx *views.Endorsed) {
	gomega.EventuallyWithOffset(1, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), viewTimeout)
		defer cancel()
		_, err := ii.Client("alice").CallView(ctx, "order", common.JSONMarshall(&views.Order{Tx: tx.Tx}))
		return err
	}, 3*viewTimeout, time.Second).Should(gomega.Succeed(), "tx [%s] not ordered", tx.TxID)
}

// Query returns what node knows about the transaction txID; see views.QueryView.
func Query(ii *integration.Infrastructure, node, txID string) (*views.QueryResult, error) {
	return queryKey(ii, node, txID, "")
}

// queryKey is Query reading the Asset stored under key, if set; see views.Query.
func queryKey(ii *integration.Infrastructure, node, txID, key string) (*views.QueryResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), pollTimeout)
	defer cancel()
	raw, err := ii.Client(node).CallView(ctx, "query", common.JSONMarshall(&views.Query{TxID: txID, Key: key}))
	if err != nil {
		return nil, err
	}
	res := &views.QueryResult{}
	if err := json.Unmarshal(raw.([]byte), res); err != nil {
		return nil, err
	}
	return res, nil
}

// LedgerOf returns what node reads through the ledger API about txID, a committed
// transaction, and the error it gets for unknownTxID; see cviews.LedgerView.
func LedgerOf(ii *integration.Infrastructure, node, txID, unknownTxID string) *cviews.LedgerResult {
	res := &cviews.LedgerResult{}
	common.JSONUnmarshal(callView(ii, node, "ledger", &cviews.Ledger{TxID: txID, UnknownTxID: unknownTxID}).([]byte), res)
	return res
}

// MetricSum returns the sum of every series of the counter or gauge family name on
// node's metrics endpoint, or for a histogram the number of observations; zero if the
// node exports none, as it does for a counter never incremented.
func MetricSum(ii *integration.Infrastructure, node, name string) float64 {
	families, err := ii.WebClient(node).Metrics()
	gomega.ExpectWithOffset(1, err).NotTo(gomega.HaveOccurred())
	return sumFamily(families, name)
}

// MetricSumG is MetricSum for a polled function: it asserts the scrape through g, so a
// failed scrape is retried.
func MetricSumG(g gomega.Gomega, ii *integration.Infrastructure, node, name string) float64 {
	families, err := ii.WebClient(node).Metrics()
	g.Expect(err).NotTo(gomega.HaveOccurred(), "metrics of [%s]", node)
	return sumFamily(families, name)
}

// sumFamily returns the sum of every series of the counter or gauge family name in
// families, or for a histogram the number of observations; zero if families has none.
func sumFamily(families map[string]*dto.MetricFamily, name string) float64 {
	var sum float64
	for _, m := range families[name].GetMetric() {
		// A family holds one metric type; the getters of the others return zero.
		sum += m.GetCounter().GetValue() + m.GetGauge().GetValue() + float64(m.GetHistogram().GetSampleCount())
	}
	return sum
}

func callView(ii *integration.Infrastructure, node, fid string, in any) any {
	ctx, cancel := context.WithTimeout(context.Background(), viewTimeout)
	defer cancel()
	res, err := ii.Client(node).CallView(ctx, fid, common.JSONMarshall(in))
	gomega.ExpectWithOffset(2, err).NotTo(gomega.HaveOccurred(), "view [%s] on [%s] failed", fid, node)
	return res
}

// Echo runs alice's echo view against bob; with block, bob's responder holds the session
// open without replying. It returns the view's error.
func Echo(ii *integration.Infrastructure, block bool) error {
	return EchoWith(ii, ii.Client("alice"), block)
}

// EchoWith is Echo called through c, a view client of alice.
func EchoWith(ii *integration.Infrastructure, c api.ViewClient, block bool) error {
	return EchoTo(ii, c, "bob", block)
}

// EchoTo is EchoWith with responder, an FSC node name, in place of bob.
func EchoTo(ii *integration.Infrastructure, c api.ViewClient, responder string, block bool) error {
	return callEcho(context.Background(), c, &views.Echo{Responder: ii.Identity(responder), Block: block})
}

// EchoToLabel runs alice's echo view through her view client with label, a node name or alias,
// as the responder, which alice resolves through her endpoint service rather than by the
// identity the platform recorded at startup. It returns the view's error.
func EchoToLabel(ii *integration.Infrastructure, label string) error {
	return callEcho(context.Background(), ii.Client("alice"), &views.Echo{Responder: view.Identity(label)})
}

// AwaitEcho runs alice's echo view through c, a view client of alice, with bob's responder
// waiting for a second message that never comes. It returns the view's error.
func AwaitEcho(ii *integration.Infrastructure, c api.ViewClient) error {
	return callEcho(context.Background(), c, &views.Echo{Responder: ii.Identity("bob"), Await: true})
}

// callEcho runs alice's echo view through c with in; the call ends when ctx does, at the
// latest after viewTimeout.
func callEcho(ctx context.Context, c api.ViewClient, in *views.Echo) error {
	ctx, cancel := context.WithTimeout(ctx, viewTimeout)
	defer cancel()
	_, err := c.CallView(ctx, "echo", common.JSONMarshall(in))
	return err
}

// ExpectConnectionInUse waits until conn of node, a node name or a replica ID, holds want on
// one endpoint and has given up every other endpoint it used, and returns that endpoint. A
// connection reports each endpoint it has used as a series of its own, such as each peer a
// node's delivery has used, so the endpoint in use is the one series that is not
// disconnected.
func ExpectConnectionInUse(ii *integration.Infrastructure, node string, conn fsc.Connection, want connstate.State, timeout time.Duration) string {
	var endpoint string
	gomega.EventuallyWithOffset(1, func(g gomega.Gomega) {
		families, err := ii.WebClient(node).Metrics()
		g.Expect(err).NotTo(gomega.HaveOccurred())
		live := map[string]connstate.State{}
		for c, st := range fsc.ParseConnectionState(families, conn) {
			if st != connstate.Disconnected {
				live[c.Endpoint] = st
			}
		}
		g.Expect(live).To(gomega.HaveLen(1))
		for e, st := range live {
			g.Expect(st).To(gomega.Equal(want))
			endpoint = e
		}
	}, timeout, 500*time.Millisecond).Should(gomega.Succeed(), "%+v of [%s] never held state %d on one endpoint", conn, node, want)
	return endpoint
}

// ConnectedReplica returns the replica of node that holds the one connection open through
// node's load balancer, and node's other replicas.
func ConnectedReplica(ii *integration.Infrastructure, node string) (*nwonode.Replica, []*nwonode.Replica) {
	conns := ii.FscPlatform.LoadBalancer(node).Connections()
	gomega.ExpectWithOffset(1, conns).To(gomega.HaveLen(1), "connections through the load balancer of [%s]", node)
	var held *nwonode.Replica
	var others []*nwonode.Replica
	for _, r := range ii.FscPlatform.Peers {
		if r.Name != node {
			continue
		}
		if _, ok := conns[ii.FscPlatform.PeerAddress(r, fsc.P2PPort)]; ok {
			held = r
		} else {
			others = append(others, r)
		}
	}
	gomega.ExpectWithOffset(1, held).NotTo(gomega.BeNil(), "no replica of [%s] holds connection %v", node, conns)
	return held, others
}
