/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package queryservice provides access to the query service of the Chaguar committer:
// reads of committed state, transaction statuses, the configuration transaction and the
// namespace policies.
package queryservice

import (
	"context"
	"reflect"

	"github.com/Chaguar/common/api/applicationpb"
	"github.com/hyperledger/fabric-protos-go-apiv2/common"
	"google.golang.org/grpc"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	driver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver/ledger"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

// GRPCClientProvider provides gRPC client connections for a given network.
type GRPCClientProvider interface {
	// QueryServiceClient returns a gRPC client connection for the specified network,
	// avoiding the endpoint whose target is skip if another one is configured. An empty skip
	// skips nothing.
	QueryServiceClient(network, skip string) (*grpc.ClientConn, error)
}

// ConfigTransactionInfo is a config transaction and the version the committer recorded it
// under.
type ConfigTransactionInfo struct {
	Envelope *common.Envelope
	Version  uint64
}

// QueryService queries the committer's query service of one network.
//
// Every query runs under ctx and under its own deadline, the query service's requestTimeout,
// whichever ends first. A query whose endpoint is unavailable is retried once on another
// endpoint, if one is configured.
type QueryService interface {
	// GetState returns the committed value of key in ns, or nil if key does not exist.
	GetState(ctx context.Context, ns driver.Namespace, key driver.PKey) (*driver.VaultValue, error)
	// GetStates returns the committed values of the given keys per namespace, in one query.
	// A key that does not exist is missing from the result.
	GetStates(ctx context.Context, keys map[driver.Namespace][]driver.PKey) (map[driver.Namespace]map[driver.PKey]driver.VaultValue, error)
	// GetTransactionStatus returns the status of txID, and an error if the committer does not
	// know txID.
	GetTransactionStatus(ctx context.Context, txID string) (int32, error)
	// GetTransactionStatuses returns the statuses of txIDs, in one query, keyed by transaction
	// ID. A transaction the committer does not know is missing from the result.
	GetTransactionStatuses(ctx context.Context, txIDs []string) (map[string]int32, error)
	// GetConfigTransaction returns the envelope and version of the most recent config
	// transaction.
	GetConfigTransaction(ctx context.Context) (*ConfigTransactionInfo, error)
	// GetNamespacePolicies returns the endorsement policies registered for every namespace.
	GetNamespacePolicies(ctx context.Context) (*applicationpb.NamespacePolicies, error)
}

// Provider returns the query service of a network and channel.
type Provider interface {
	Get(network, channel string) (QueryService, error)
}

// GetQueryService returns the query service of network and channel from the Provider that
// sp holds.
func GetQueryService(sp vdriver.Provider, network, channel string) (QueryService, error) {
	qsp, err := sp.GetService(reflect.TypeFor[*Provider]())
	if err != nil {
		return nil, errors.Wrap(err, "could not find provider")
	}
	provider, ok := qsp.(Provider)
	if !ok {
		return nil, errors.Errorf("unexpected provider type [%T]", qsp)
	}
	return provider.Get(network, channel)
}
