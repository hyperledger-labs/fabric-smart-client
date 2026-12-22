/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ledger

import (
	"github.com/Chaguar/common/api/committerpb"
	"google.golang.org/grpc"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/lookup"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/lazy"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/queryservice"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// GRPCClientProvider provides gRPC client connections for a given network.
//
// Implemented by FSC only; methods may be added in minor releases.
//
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o ../../../../internal/chaguar/mock/grpc_client_provider.go --fake-name GRPCClientProvider . GRPCClientProvider
type GRPCClientProvider interface {
	// NotificationServiceClient returns a gRPC client connection for the specified network.
	// skip is a connection it returned before, or nil. It returns the first connection,
	// in configuration order, that is neither skip nor failing; when every connection is
	// skip or failing, it returns the first one, which can be skip. It picks among
	// connections the provider dialled once and keeps, so a ledger calls it on every call.
	NotificationServiceClient(network string, skip *grpc.ClientConn) (*grpc.ClientConn, error)
}

// Provider provides ledger implementations to access transactions and blocks on the ledger.
type Provider struct {
	queryServiceProvider queryservice.Provider
	grpcClientProvider   GRPCClientProvider
	ledgers              lazy.Provider[string, driver.Ledger]
}

// NewProvider creates a new Provider instance with the given gRPC client provider.
func NewProvider(grpcClientProvider GRPCClientProvider, queryServiceProvider queryservice.Provider) *Provider {
	p := &Provider{
		grpcClientProvider:   grpcClientProvider,
		queryServiceProvider: queryServiceProvider,
	}
	p.ledgers = lazy.NewProvider[string, driver.Ledger](func(s string) (driver.Ledger, error) {
		return p.buildLedger(s)
	})
	return p
}

// Ledger returns the ledger of the specified network, built on the first call and cached.
// A Chaguar network has one ledger, whatever the channel.
func (p *Provider) Ledger(network string) (driver.Ledger, error) {
	return p.ledgers.Get(network)
}

// buildLedger creates a new ledger instance for the specified network. On every call the
// ledger picks one of the GRPCClientProvider's connections, which are dialled once and kept,
// so it moves to another configured committer, if one is healthy, when the one it used
// becomes unavailable, without opening a connection per call.
func (p *Provider) buildLedger(network string) (driver.Ledger, error) {
	// The first pick dials the network's endpoints, so a broken configuration fails the build
	// rather than every call.
	if _, err := p.grpcClientProvider.NotificationServiceClient(network, nil); err != nil {
		return nil, err
	}
	newClient := func(skip *grpc.ClientConn) (committerpb.SidecarServiceClient, *grpc.ClientConn, error) {
		cc, err := p.grpcClientProvider.NotificationServiceClient(network, skip)
		if err != nil {
			return nil, nil, err
		}
		return committerpb.NewSidecarServiceClient(cc), cc, nil
	}

	// get the query service
	qs, err := p.queryServiceProvider.Get(network)
	if err != nil {
		return nil, err
	}

	return NewWithClientFactory(newClient, qs), nil
}

// GetProvider returns the Provider registered with sp, and an error if none is.
func GetProvider(sp view.ServiceProvider) (*Provider, error) {
	return lookup.Get[*Provider](sp)
}
