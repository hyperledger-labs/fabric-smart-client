/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/platform/common/services/grpc"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

// TxIDComponents are the inputs of a txID.
type TxIDComponents struct {
	Nonce   []byte
	Creator []byte
	// Channel is the channel of the transaction, the network's default channel if empty.
	// TransactionManager.ComputeTxID uses it on platforms whose txID depends on the
	// channel's MSPs; a chaincode invocation ignores it.
	Channel string
}

// ChaincodeInvocation models a client-side chaincode invocation
type ChaincodeInvocation interface {
	Endorse() (Envelope, error)

	Query() ([]byte, error)

	Submit() (string, []byte, error)

	WithTransientEntry(k string, v any) (ChaincodeInvocation, error)

	WithEndorsersByMSPIDs(mspIDs ...string) ChaincodeInvocation

	WithEndorsersFromMyOrg() ChaincodeInvocation

	WithSignerIdentity(id view.Identity) ChaincodeInvocation

	WithTxID(id TxIDComponents) ChaincodeInvocation

	WithEndorsersByConnConfig(ccs ...*grpc.ConnectionConfig) ChaincodeInvocation

	WithImplicitCollections(mspIDs ...string) ChaincodeInvocation

	// WithDiscoveredEndorsersByEndpoints sets the endpoints to be used to filter the result of
	// discovery. Discovery is used to identify the chaincode's endorsers, if not set otherwise.
	WithDiscoveredEndorsersByEndpoints(endpoints ...string) ChaincodeInvocation

	// WithMatchEndorsementPolicy enforces that the query is performed against a set of peers that satisfy the
	// endorsement policy of the chaincode
	WithMatchEndorsementPolicy() ChaincodeInvocation

	// WithNumRetries sets the number of times the chaincode operation should be retried before returning a failure
	WithNumRetries(numRetries uint) ChaincodeInvocation

	// WithRetrySleep sets the time interval between each retry. The wait ends early when the
	// context set with WithContext ends; the operation then fails with an error that wraps
	// the context's error and the last attempt's error.
	WithRetrySleep(duration time.Duration) ChaincodeInvocation

	// WithContext sets the context the invocation's calls to the peers and the waits between
	// retries run under.
	WithContext(ctx context.Context) ChaincodeInvocation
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
type ChaincodeDiscover interface {
	// Call invokes the discovery service and returns the discovered peers. The query ends
	// when ctx does, or when the channel's discovery timeout expires, whichever is first.
	Call(ctx context.Context) ([]DiscoveredPeer, error)
	WithFilterByMSPIDs(mspIDs ...string) ChaincodeDiscover
	WithImplicitCollections(mspIDs ...string) ChaincodeDiscover
}

// Chaincode exposes chaincode-related functions
type Chaincode interface {
	NewInvocation(function string, args ...any) ChaincodeInvocation
	NewDiscover() ChaincodeDiscover
	// IsAvailable reports whether discovery finds an endorser of this chaincode, under ctx.
	IsAvailable(ctx context.Context) (bool, error)
	// Version returns the version of this chaincode, found by discovery under ctx.
	// It returns an error if a failure happens during the computation.
	Version(ctx context.Context) (string, error)
}

// ChaincodeManager manages chaincodes
type ChaincodeManager interface {
	// Chaincode returns a chaincode handler for the passed chaincode name
	Chaincode(name string) Chaincode
}
