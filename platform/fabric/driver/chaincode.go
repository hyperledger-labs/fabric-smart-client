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
	Nonce   []byte
	Creator []byte
	// Channel is the channel of the transaction, the network's default channel if empty.
	// TransactionManager.ComputeTxID uses it on platforms whose txID depends on the
	// channel's MSPs; a chaincode invocation ignores it.
	Channel string
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/chaincode_invocation.go -fake-name ChaincodeInvocation . ChaincodeInvocation

// ChaincodeInvocation models a client-side chaincode invocation
type ChaincodeInvocation interface {
	Endorse(ctx context.Context) (Envelope, error)

	Query(ctx context.Context) ([]byte, error)

	Submit(ctx context.Context) (string, []byte, error)

	WithTransientEntry(k string, v any) (ChaincodeInvocation, error)

	WithEndorsersByMSPIDs(mspIDs ...string) ChaincodeInvocation

	WithEndorsersFromMyOrg() ChaincodeInvocation

	WithSignerIdentity(id view.Identity) ChaincodeInvocation

	WithTxID(id TxIDComponents) ChaincodeInvocation

	WithEndorsersByConnConfig(ccs ...*grpcconn.ConnectionConfig) ChaincodeInvocation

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
type ChaincodeDiscover interface {
	// Call invokes the discovery service and returns the discovered peers. The query ends
	// when ctx does, or when the channel's discovery timeout expires, whichever is first.
	Call(ctx context.Context) ([]DiscoveredPeer, error)
	WithFilterByMSPIDs(mspIDs ...string) ChaincodeDiscover
	WithImplicitCollections(mspIDs ...string) ChaincodeDiscover
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/chaincode.go -fake-name Chaincode . Chaincode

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

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/chaincode_manager.go -fake-name ChaincodeManager . ChaincodeManager

// ChaincodeManager manages chaincodes
type ChaincodeManager interface {
	// Chaincode returns a chaincode handler for the passed chaincode name
	Chaincode(name string) Chaincode
}
