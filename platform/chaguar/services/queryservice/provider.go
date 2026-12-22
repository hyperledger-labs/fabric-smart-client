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

	"github.com/Chaguar/common/api/applicationpb"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/lookup"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// ConfigTransactionInfo is a config transaction and the version the committer recorded it
// under.
type ConfigTransactionInfo struct {
	// Envelope is the envelope of the config transaction.
	Envelope *cb.Envelope
	// Version is the version the committer recorded the config transaction under. It is not
	// checked against Envelope.
	Version uint64
}

//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o ../../../../internal/chaguar/mock/query_service.go -fake-name QueryService . QueryService

// QueryService queries the committer's query service of one network.
//
// A query that fails with codes.Unavailable is retried once, on another configured
// endpoint when one is healthy. Each attempt runs under ctx and under
// queryService.requestTimeout, whichever ends first.
//
// Implemented by FSC only; methods may be added in minor releases.
type QueryService interface {
	// GetState returns the committed value of key in ns, or nil if key does not exist. A
	// deleted key may come back as a value with empty Raw instead of nil, so callers treat
	// both alike.
	GetState(ctx context.Context, ns, key string) (*driver.VaultValue, error)
	// GetStates returns the committed values of the given keys per namespace, in one query.
	// A key that does not exist is missing from the result; a deleted key may come back
	// with empty Raw instead.
	GetStates(ctx context.Context, keys map[string][]string) (map[string]map[string]driver.VaultValue, error)
	// GetTransactionStatus returns the status of txID, a committerpb.Status of
	// github.com/Chaguar/common, and an error if the committer does not know txID.
	GetTransactionStatus(ctx context.Context, txID string) (int32, error)
	// GetTransactionStatuses returns the statuses of txIDs, each a committerpb.Status of
	// github.com/Chaguar/common, in one query, keyed by transaction ID. A transaction the
	// committer does not know is missing from the result.
	GetTransactionStatuses(ctx context.Context, txIDs []string) (map[string]int32, error)
	// GetConfigTransaction returns the envelope and version of the most recent config
	// transaction.
	GetConfigTransaction(ctx context.Context) (*ConfigTransactionInfo, error)
	// GetNamespacePolicies returns the endorsement policies registered for every namespace.
	// The type is that of the Chaguar release FSC builds against (github.com/Chaguar/common,
	// see FSC's go.mod), so it changes with that release.
	GetNamespacePolicies(ctx context.Context) (*applicationpb.NamespacePolicies, error)
}

//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o ../../../../internal/chaguar/mock/provider.go -fake-name Provider . Provider

// Provider returns the query service of a network.
//
// Implemented by FSC only; methods may be added in minor releases.
type Provider interface {
	// Get returns the [QueryService] of network.
	Get(network string) (QueryService, error)
}

// GetQueryService returns the query service of network from the Provider that sp holds.
func GetQueryService(sp view.ServiceProvider, network string) (QueryService, error) {
	provider, err := lookup.Get[Provider](sp)
	if err != nil {
		return nil, err
	}
	return provider.Get(network)
}
