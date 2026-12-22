/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

// TxIDComponents are the inputs of a txID.
type TxIDComponents struct {
	// Nonce is the nonce of the transaction. TransactionManager.ComputeTxID sets an empty
	// one to a random nonce.
	Nonce []byte
	// Creator is the serialized identity of the transaction's creator.
	Creator []byte
	// Channel is the channel of the transaction, the network's default channel if empty.
	// TransactionManager.ComputeTxID uses it on platforms whose txID depends on the
	// channel's MSPs; a chaincode invocation ignores it.
	Channel string
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/chaincode_invocation.go -fake-name ChaincodeInvocation . ChaincodeInvocation

// ChaincodeInvocation models a client-side chaincode invocation
//
// Implemented by FSC only; methods may be added in minor releases.
type ChaincodeInvocation interface {
	// Endorse collects the endorsements of the invocation and returns the signed
	// transaction envelope without submitting it. The endorsers are the peers of a
	// layout discovery picks to satisfy the endorsement policy. An endorser that
	// cannot be reached, or fails to process the proposal, is replaced within the
	// same attempt: discovery picks a layout without it, and only the peers of that
	// layout that have not endorsed yet receive the proposal. Endorse fails if no
	// such layout is left, or if the endorsers of three replacement layouts fail
	// too. Peers named with WithEndorsersByConnConfig are not replaced.
	Endorse(ctx context.Context) (Envelope, error)

	// Query evaluates the invocation on the endorsers and returns the payload of
	// their response. Every endorser that answers must endorse the invocation, and
	// all answers must have the same status, message and payload. An endorser that
	// cannot be reached, or returns no response, is left out if another endorser of
	// its organization answers; peers named with WithEndorsersByConnConfig count as
	// one organization. With WithMatchEndorsementPolicy the endorsers are those of
	// Endorse, replaced the same way, and every one of them must answer.
	Query(ctx context.Context) ([]byte, error)

	// Submit endorses the invocation as Endorse does, submits the transaction for
	// ordering and waits until it is final. It returns the transaction ID and the
	// payload of the endorsers' response.
	Submit(ctx context.Context) (string, []byte, error)

	// WithTransientEntry adds the transient entry k with value v to the proposal. v
	// must be a []byte, string, int, int64 or uint64; any other type is an error.
	WithTransientEntry(k string, v any) (ChaincodeInvocation, error)

	// WithEndorsersByMSPIDs restricts the endorsers to peers of the given MSPs.
	WithEndorsersByMSPIDs(mspIDs ...string) ChaincodeInvocation

	// WithEndorsersFromMyOrg restricts the endorsers to peers of the signer's MSP,
	// unless WithEndorsersByMSPIDs names the MSPs.
	WithEndorsersFromMyOrg() ChaincodeInvocation

	// WithSignerIdentity sets the identity that signs the proposal and the
	// transaction. An invocation without one fails.
	WithSignerIdentity(id view.Identity) ChaincodeInvocation

	// WithTxID sets the nonce and creator the transaction ID is computed from. An
	// empty creator is set to the signer, an empty nonce to a random one.
	WithTxID(id TxIDComponents) ChaincodeInvocation

	// WithEndorsersByConnConfig sends the proposal to the peers at the given
	// connections instead of discovering the endorsers.
	WithEndorsersByConnConfig(ccs ...*grpcconn.ConnectionConfig) ChaincodeInvocation

	// WithImplicitCollections selects as endorsers the peers of the given MSPs, as
	// the implicit collections of those organizations require; it takes precedence
	// over WithEndorsersByMSPIDs.
	WithImplicitCollections(mspIDs ...string) ChaincodeInvocation

	// WithMatchEndorsementPolicy enforces that the query is performed against a set of peers that satisfy the
	// endorsement policy of the chaincode
	WithMatchEndorsementPolicy() ChaincodeInvocation

	// WithNumRetries sets how many times the chaincode operation is attempted before it fails;
	// numRetries counts the first attempt, so with 0 the operation fails without being tried.
	WithNumRetries(numRetries uint) ChaincodeInvocation

	// WithRetrySleep sets the time interval between each retry. The wait ends early when the
	// context of Endorse, Query or Submit ends; the operation then fails with an error that
	// wraps the context's error and the last attempt's error.
	WithRetrySleep(duration time.Duration) ChaincodeInvocation
}

// DiscoveredPeer contains the information of a discovered peer
type DiscoveredPeer struct {
	// Identity is the identity of the peer (MSP Identity)
	Identity view.Identity
	// MSPID is the MSP ID of the peer
	MSPID string
	// Endpoint is the endpoint of the peer
	Endpoint string
	// TLSRootCerts is the TLS root certs of the peer
	TLSRootCerts [][]byte
}

// ChaincodeDiscover models a client-side chaincode's endorsers discovery operation
//
// Implemented by FSC only; methods may be added in minor releases.
type ChaincodeDiscover interface {
	// Call invokes the discovery service and returns the discovered endorsers. It drops
	// peers the channel's membership does not recognize, which can leave a set that no
	// longer satisfies the chaincode's endorsement policy; with WithImplicitCollections, an
	// organization left without peers is an error. It ends when ctx does;
	// otherwise the query and the wait for the channel configuration are each bounded
	// by the channel's discovery timeout.
	Call(ctx context.Context) ([]DiscoveredPeer, error)
	// WithFilterByMSPIDs restricts the discovered peers to those of the given MSPs.
	WithFilterByMSPIDs(mspIDs ...string) ChaincodeDiscover
	// WithImplicitCollections discovers the peers of each of the given MSPs; it takes
	// precedence over WithFilterByMSPIDs.
	WithImplicitCollections(mspIDs ...string) ChaincodeDiscover
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/chaincode.go -fake-name Chaincode . Chaincode

// Chaincode exposes chaincode-related functions
//
// Implemented by FSC only; methods may be added in minor releases.
type Chaincode interface {
	// NewInvocation returns an invocation of function with args, using the
	// channel's retry settings. Each arg must be a []byte, string, int, int64 or
	// uint64; another type makes the invocation fail when it runs.
	NewInvocation(function string, args ...any) ChaincodeInvocation
	// NewDiscover returns a discovery of the endorsers of this chaincode.
	NewDiscover() ChaincodeDiscover
	// IsAvailable reports whether discovery finds an endorser of this chaincode, under ctx.
	IsAvailable(ctx context.Context) (bool, error)
	// Version returns the version of this chaincode, found by discovery under ctx.
	// It returns an error if a failure happens during the computation.
	Version(ctx context.Context) (string, error)
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/chaincode_manager.go -fake-name ChaincodeManager . ChaincodeManager

// ChaincodeManager manages chaincodes
//
// Implemented by FSC only; methods may be added in minor releases.
type ChaincodeManager interface {
	// Chaincode returns a chaincode handler for the passed chaincode name
	Chaincode(name string) Chaincode
}
