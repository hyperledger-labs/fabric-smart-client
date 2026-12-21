/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

// Envelope models a fabric envelope
type Envelope struct {
	driver.Envelope
}

// NewEnvelope wraps e, an envelope of the driver, for SDKs and tests built on FSC.
func NewEnvelope(e driver.Envelope) *Envelope {
	return &Envelope{Envelope: e}
}

// MarshalJSON encodes the serialized envelope as a JSON string, base64 like any []byte.
func (e *Envelope) MarshalJSON() ([]byte, error) {
	raw, err := e.Bytes()
	if err != nil {
		return nil, err
	}
	return json.Marshal(raw)
}

// UnmarshalJSON sets the envelope from JSON written by [Envelope.MarshalJSON].
func (e *Envelope) UnmarshalJSON(raw []byte) error {
	var r []byte
	err := json.Unmarshal(raw, &r)
	if err != nil {
		return err
	}
	return e.FromBytes(r)
}

func (e *Envelope) String() string {
	return e.Envelope.String()
}

// Chaincode invokes, queries and discovers the endorsers of a chaincode on a channel. Get
// it with [Channel.Chaincode]. The EventListener field receives the chaincode's events.
type Chaincode struct {
	chaincode driver.Chaincode
	fns       driver.FabricNetworkService
	// EventListener receives the events of this chaincode, see [EventListener.ChaincodeEvents].
	EventListener *EventListener
}

// Invoke returns a chaincode invocation proxy struct for the passed function and arguments.
// The invocation is signed by the default identity of the network unless
// [ChaincodeInvocation.WithInvokerIdentity] sets another one.
func (c *Chaincode) Invoke(function string, args ...any) *ChaincodeInvocation {
	ci := &ChaincodeInvocation{invocation: c.chaincode.NewInvocation(function, args...)}
	ci.WithInvokerIdentity(c.fns.LocalMembership().DefaultIdentity())
	return ci
}

// Query returns a query of the chaincode function with args. The query is signed by the
// default identity of the network unless [ChaincodeQuery.WithInvokerIdentity] sets another one.
func (c *Chaincode) Query(function string, args ...any) *ChaincodeQuery {
	ci := &ChaincodeQuery{invocation: c.chaincode.NewInvocation(function, args...)}
	ci.WithInvokerIdentity(c.fns.LocalMembership().DefaultIdentity())
	return ci
}

// Endorse returns an invocation of the chaincode function with args whose endorsements
// are collected but not submitted. It is signed by the default identity of the network
// unless [ChaincodeEndorse.WithInvokerIdentity] sets another one.
func (c *Chaincode) Endorse(function string, args ...any) *ChaincodeEndorse {
	ci := &ChaincodeEndorse{invocation: c.chaincode.NewInvocation(function, args...)}
	ci.WithInvokerIdentity(c.fns.LocalMembership().DefaultIdentity())
	return ci
}

// Discover returns a discovery of the chaincode's endorsers.
func (c *Chaincode) Discover() *ChaincodeDiscover {
	return &ChaincodeDiscover{ChaincodeDiscover: c.chaincode.NewDiscover()}
}

// IsAvailable reports whether discovery finds an endorser of this chaincode, under ctx.
func (c *Chaincode) IsAvailable(ctx context.Context) (bool, error) {
	return c.chaincode.IsAvailable(ctx)
}

// Version returns the version of this chaincode, found by discovery under ctx.
// It returns an error if a failure happens during the computation.
func (c *Chaincode) Version(ctx context.Context) (string, error) {
	return c.chaincode.Version(ctx)
}

// DiscoveredIdentities extract the identities of the discovered peers
func DiscoveredIdentities(d []driver.DiscoveredPeer) []view.Identity {
	// return all identities
	var ids []view.Identity
	for _, p := range d {
		ids = append(ids, p.Identity)
	}
	return ids
}

// ChaincodeDiscover discovers the endorsers of a chaincode. Get it with
// [Chaincode.Discover].
type ChaincodeDiscover struct {
	driver.ChaincodeDiscover
}

// Call invokes the discovery service and returns the discovered endorsers. It drops peers
// the channel's membership does not recognize, which can leave a set that no longer
// satisfies the chaincode's endorsement policy; with WithImplicitCollections, an
// organization left without peers is an error. It ends when ctx does; otherwise the query
// and the wait for the channel configuration are each bounded by the channel's discovery
// timeout.
func (d *ChaincodeDiscover) Call(ctx context.Context) ([]driver.DiscoveredPeer, error) {
	return d.ChaincodeDiscover.Call(ctx)
}

// WithFilterByMSPIDs restricts the discovered peers to those of the given MSPs.
func (d *ChaincodeDiscover) WithFilterByMSPIDs(mspIDs ...string) *ChaincodeDiscover {
	d.ChaincodeDiscover.WithFilterByMSPIDs(mspIDs...)
	return d
}

// ChaincodeInvocation builds and submits a chaincode invocation. A builder method that
// fails records its error, and Call, Submit, Query and Endorse return the first one.
type ChaincodeInvocation struct {
	invocation driver.ChaincodeInvocation
	err        error
}

// Call invokes the chaincode function with the passed arguments, and any additional parameter set with
// the other functions on this struct.
// If no error occurs, it returns the transaction id and the response payload of the chaincode invocation.
func (i *ChaincodeInvocation) Call(ctx context.Context) (string, []byte, error) {
	return i.Submit(ctx)
}

// Submit returns the error a builder method recorded, if any, and otherwise submits the invocation.
func (i *ChaincodeInvocation) Submit(ctx context.Context) (string, []byte, error) {
	if i.err != nil {
		return "", nil, i.err
	}
	return i.invocation.Submit(ctx)
}

// Query returns the error a builder method recorded, if any, and otherwise runs the invocation as a query.
func (i *ChaincodeInvocation) Query(ctx context.Context) ([]byte, error) {
	if i.err != nil {
		return nil, i.err
	}
	return i.invocation.Query(ctx)
}

// Endorse returns the error a builder method recorded, if any, and otherwise collects the endorsements.
func (i *ChaincodeInvocation) Endorse(ctx context.Context) (driver.Envelope, error) {
	if i.err != nil {
		return nil, i.err
	}
	return i.invocation.Endorse(ctx)
}

// WithTransientEntry adds the entry k, v to the transient map of the invocation.
func (i *ChaincodeInvocation) WithTransientEntry(k string, v any) *ChaincodeInvocation {
	if i.err == nil {
		_, i.err = i.invocation.WithTransientEntry(k, v)
	}
	return i
}

// WithEndorsersByMSPIDs restricts the endorsers to peers of the given MSPs.
func (i *ChaincodeInvocation) WithEndorsersByMSPIDs(mspIDs ...string) *ChaincodeInvocation {
	i.invocation.WithEndorsersByMSPIDs(mspIDs...)
	return i
}

// WithEndorsersFromMyOrg restricts the endorsers to peers of the signer's MSP, unless
// [ChaincodeInvocation.WithEndorsersByMSPIDs] names the MSPs.
func (i *ChaincodeInvocation) WithEndorsersFromMyOrg() *ChaincodeInvocation {
	i.invocation.WithEndorsersFromMyOrg()
	return i
}

// WithInvokerIdentity sets the identity that signs the invocation, like WithSignerIdentity.
func (i *ChaincodeInvocation) WithInvokerIdentity(id view.Identity) *ChaincodeInvocation {
	i.WithSignerIdentity(id)
	return i
}

// WithNumRetries sets how many times the chaincode operation is attempted before it fails;
// numRetries counts the first attempt, so with 0 the operation fails without being tried.
func (i *ChaincodeInvocation) WithNumRetries(numRetries uint) *ChaincodeInvocation {
	i.invocation.WithNumRetries(numRetries)
	return i
}

// WithRetrySleep sets the time interval between each retry
func (i *ChaincodeInvocation) WithRetrySleep(duration time.Duration) *ChaincodeInvocation {
	i.invocation.WithRetrySleep(duration)
	return i
}

// WithSignerIdentity sets the identity that signs the invocation.
func (i *ChaincodeInvocation) WithSignerIdentity(id view.Identity) *ChaincodeInvocation {
	i.invocation.WithSignerIdentity(id)
	return i
}

// WithTxID sets the components the transaction ID is computed from.
func (i *ChaincodeInvocation) WithTxID(id driver.TxIDComponents) *ChaincodeInvocation {
	i.invocation.WithTxID(id)
	return i
}

// WithEndorsersByConnConfig sends the invocation to the peers at the given connections.
func (i *ChaincodeInvocation) WithEndorsersByConnConfig(ccs ...*grpcconn.ConnectionConfig) *ChaincodeInvocation {
	i.invocation.WithEndorsersByConnConfig(ccs...)
	return i
}

// WithImplicitCollections selects as endorsers the peers of the given MSPs, as the
// implicit collections of those organizations require; it replaces the MSPs of an earlier
// call and takes precedence over [ChaincodeInvocation.WithEndorsersByMSPIDs].
func (i *ChaincodeInvocation) WithImplicitCollections(mspIDs ...string) *ChaincodeInvocation {
	i.invocation.WithImplicitCollections(mspIDs...)
	return i
}

// WithMatchEndorsementPolicy sends the invocation to a set of peers that satisfies the
// endorsement policy of the chaincode.
func (i *ChaincodeInvocation) WithMatchEndorsementPolicy() *ChaincodeInvocation {
	i.invocation.WithMatchEndorsementPolicy()
	return i
}

// ChaincodeQuery builds and runs a chaincode query. A builder method that fails records
// its error, and Call, Submit, Query and Endorse return the first one.
type ChaincodeQuery struct {
	invocation driver.ChaincodeInvocation
	err        error
}

// Call runs the query, like Query.
func (q *ChaincodeQuery) Call(ctx context.Context) ([]byte, error) {
	return q.Query(ctx)
}

// Submit returns the error a builder method recorded, if any, and otherwise submits the query as an invocation.
func (q *ChaincodeQuery) Submit(ctx context.Context) (string, []byte, error) {
	if q.err != nil {
		return "", nil, q.err
	}
	return q.invocation.Submit(ctx)
}

// Query returns the error a builder method recorded, if any, and otherwise runs the query.
func (q *ChaincodeQuery) Query(ctx context.Context) ([]byte, error) {
	if q.err != nil {
		return nil, q.err
	}
	return q.invocation.Query(ctx)
}

// Endorse returns the error a builder method recorded, if any, and otherwise collects the endorsements.
func (q *ChaincodeQuery) Endorse(ctx context.Context) (driver.Envelope, error) {
	if q.err != nil {
		return nil, q.err
	}
	return q.invocation.Endorse(ctx)
}

// WithTransientEntry adds the entry k, v to the transient map of the query.
func (q *ChaincodeQuery) WithTransientEntry(k string, v any) *ChaincodeQuery {
	if q.err == nil {
		_, q.err = q.invocation.WithTransientEntry(k, v)
	}
	return q
}

// WithEndorsersByMSPIDs restricts the endorsers to peers of the given MSPs.
func (q *ChaincodeQuery) WithEndorsersByMSPIDs(mspIDs ...string) *ChaincodeQuery {
	q.invocation.WithEndorsersByMSPIDs(mspIDs...)
	return q
}

// WithEndorsersFromMyOrg restricts the endorsers to peers of the signer's MSP, unless
// [ChaincodeQuery.WithEndorsersByMSPIDs] names the MSPs.
func (q *ChaincodeQuery) WithEndorsersFromMyOrg() *ChaincodeQuery {
	q.invocation.WithEndorsersFromMyOrg()
	return q
}

// WithInvokerIdentity sets the identity that signs the query, like WithSignerIdentity.
func (q *ChaincodeQuery) WithInvokerIdentity(id view.Identity) *ChaincodeQuery {
	q.WithSignerIdentity(id)
	return q
}

// WithTxID sets the components the transaction ID is computed from.
func (q *ChaincodeQuery) WithTxID(id driver.TxIDComponents) *ChaincodeQuery {
	q.invocation.WithTxID(id)
	return q
}

// WithMatchEndorsementPolicy enforces that the query is performed against a set of peers that satisfy the
// endorsement policy of the chaincode
func (q *ChaincodeQuery) WithMatchEndorsementPolicy() *ChaincodeQuery {
	q.invocation.WithMatchEndorsementPolicy()
	return q
}

// WithNumRetries sets how many times the chaincode operation is attempted before it fails;
// numRetries counts the first attempt, so with 0 the operation fails without being tried.
func (q *ChaincodeQuery) WithNumRetries(numRetries uint) *ChaincodeQuery {
	q.invocation.WithNumRetries(numRetries)
	return q
}

// WithRetrySleep sets the time interval between each retry
func (q *ChaincodeQuery) WithRetrySleep(duration time.Duration) *ChaincodeQuery {
	q.invocation.WithRetrySleep(duration)
	return q
}

// WithSignerIdentity sets the identity that signs the query.
func (q *ChaincodeQuery) WithSignerIdentity(id view.Identity) *ChaincodeQuery {
	q.invocation.WithSignerIdentity(id)
	return q
}

// WithEndorsersByConnConfig sends the query to the peers at the given connections.
func (q *ChaincodeQuery) WithEndorsersByConnConfig(ccs ...*grpcconn.ConnectionConfig) *ChaincodeQuery {
	q.invocation.WithEndorsersByConnConfig(ccs...)
	return q
}

// WithImplicitCollections selects as endorsers the peers of the given MSPs, as the
// implicit collections of those organizations require; it replaces the MSPs of an earlier
// call and takes precedence over [ChaincodeQuery.WithEndorsersByMSPIDs].
func (q *ChaincodeQuery) WithImplicitCollections(mspIDs ...string) *ChaincodeQuery {
	q.invocation.WithImplicitCollections(mspIDs...)
	return q
}

// ChaincodeEndorse builds a chaincode invocation and collects its endorsements. A builder
// method that fails records its error, and Call returns the first one.
type ChaincodeEndorse struct {
	invocation driver.ChaincodeInvocation
	err        error
}

// Call returns the error a builder method recorded, if any, and otherwise collects the
// endorsements and returns the signed transaction envelope without submitting it.
func (e *ChaincodeEndorse) Call(ctx context.Context) (*Envelope, error) {
	if e.err != nil {
		return nil, e.err
	}
	env, err := e.invocation.Endorse(ctx)
	if err != nil {
		return nil, err
	}
	return NewEnvelope(env), nil
}

// WithTransientEntry adds the entry k, v to the transient map of the invocation.
func (e *ChaincodeEndorse) WithTransientEntry(k string, v any) *ChaincodeEndorse {
	if e.err == nil {
		_, e.err = e.invocation.WithTransientEntry(k, v)
	}
	return e
}

// WithTransientEntries adds entries to the transient map of the invocation, in key
// order, so a failure records the error of the first failing key.
func (e *ChaincodeEndorse) WithTransientEntries(entries map[string]any) *ChaincodeEndorse {
	for _, k := range slices.Sorted(maps.Keys(entries)) {
		e.WithTransientEntry(k, entries[k])
	}
	return e
}

// WithEndorsersByMSPIDs restricts the endorsers to peers of the given MSPs.
func (e *ChaincodeEndorse) WithEndorsersByMSPIDs(mspIDs ...string) *ChaincodeEndorse {
	e.invocation.WithEndorsersByMSPIDs(mspIDs...)
	return e
}

// WithEndorsersFromMyOrg restricts the endorsers to peers of the signer's MSP, unless
// [ChaincodeEndorse.WithEndorsersByMSPIDs] names the MSPs.
func (e *ChaincodeEndorse) WithEndorsersFromMyOrg() *ChaincodeEndorse {
	e.invocation.WithEndorsersFromMyOrg()
	return e
}

// WithInvokerIdentity sets the identity that signs the invocation.
func (e *ChaincodeEndorse) WithInvokerIdentity(id view.Identity) *ChaincodeEndorse {
	e.invocation.WithSignerIdentity(id)
	return e
}

// WithTxID sets the components the transaction ID is computed from.
func (e *ChaincodeEndorse) WithTxID(id driver.TxIDComponents) *ChaincodeEndorse {
	e.invocation.WithTxID(id)
	return e
}

// WithImplicitCollections selects as endorsers the peers of the given MSPs, as the
// implicit collections of those organizations require; it takes precedence over
// [ChaincodeEndorse.WithEndorsersByMSPIDs].
func (e *ChaincodeEndorse) WithImplicitCollections(mspIDs ...string) *ChaincodeEndorse {
	e.invocation.WithImplicitCollections(mspIDs...)
	return e
}

// WithNumRetries sets how many times the chaincode operation is attempted before it fails;
// numRetries counts the first attempt, so with 0 the operation fails without being tried.
func (e *ChaincodeEndorse) WithNumRetries(numRetries uint) *ChaincodeEndorse {
	e.invocation.WithNumRetries(numRetries)
	return e
}

// WithRetrySleep sets the time interval between each retry
func (e *ChaincodeEndorse) WithRetrySleep(duration time.Duration) *ChaincodeEndorse {
	e.invocation.WithRetrySleep(duration)
	return e
}
