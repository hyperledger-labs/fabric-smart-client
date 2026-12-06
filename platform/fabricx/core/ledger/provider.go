/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ledger

import (
	"reflect"

	"github.com/Chaguar/common/api/committerpb"
	"google.golang.org/grpc"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/lazy"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/core/committer/queryservice"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/grpc_client_provider.go --fake-name GRPCClientProvider github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/core/ledger.GRPCClientProvider
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/service_provider.go --fake-name ServicesProvider github.com/hyperledger-labs/fabric-smart-client/platform/view/driver.Provider
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/sidecar_service_client.go --fake-name SidecarServiceClient github.com/Chaguar/common/api/committerpb.SidecarServiceClient
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/query_client.go --fake-name QueryServiceClient github.com/Chaguar/common/api/committerpb.QueryServiceClient
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/config_provider.go --fake-name ConfigProvider github.com/hyperledger-labs/fabric-smart-client/platform/fabric/core/generic/driver/config.Provider
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/config_service.go --fake-name ConfigService github.com/hyperledger-labs/fabric-smart-client/platform/fabric/core/generic/driver/config.ConfigService
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/query_service.go --fake-name QueryService github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/core/committer/queryservice.QueryService
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/query_service_provider.go --fake-name QueryServiceProvider github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/core/committer/queryservice.Provider

// GRPCClientProvider provides gRPC client connections for a given network.
//
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/grpc_client_provider.go --fake-name GRPCClientProvider . GRPCClientProvider
type GRPCClientProvider interface {
	// NotificationServiceClient returns a gRPC client connection for the specified network,
	// avoiding the endpoint whose target is skip if another one is configured. It picks among
	// connections the provider dialled once and keeps, so a ledger calls it on every call.
	NotificationServiceClient(network, skip string) (*grpc.ClientConn, error)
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

// NewLedger returns a ledger instance for the specified network.
// The channel parameter must be empty as FabricX does not support channels.
func (p *Provider) NewLedger(network, _ string) (driver.Ledger, error) {
	return p.ledgers.Get(network)
}

// buildLedger creates a new ledger instance for the specified network. On every call the
// ledger picks one of the GRPCClientProvider's connections, which are dialled once and kept,
// so it moves to another committer of the node's organization when the one it used becomes
// unavailable, without opening a connection per call.
func (p *Provider) buildLedger(network string) (driver.Ledger, error) {
	// The first pick dials the network's endpoints, so a broken configuration fails the build
	// rather than every call.
	if _, err := p.grpcClientProvider.NotificationServiceClient(network, ""); err != nil {
		return nil, err
	}
	newClient := func(skip string) (committerpb.SidecarServiceClient, string, error) {
		cc, err := p.grpcClientProvider.NotificationServiceClient(network, skip)
		if err != nil {
			return nil, "", err
		}
		return committerpb.NewSidecarServiceClient(cc), cc.Target(), nil
	}

	// get the query service
	qs, err := p.queryServiceProvider.Get(network, "")
	if err != nil {
		return nil, err
	}

	return NewWithClientFactory(newClient, qs), nil
}

// GetLedgerProvider fetches the Provider for the specified network and channel
func GetLedgerProvider(sp vdriver.Provider) (*Provider, error) {
	lp, err := sp.GetService(reflect.TypeFor[*Provider]())
	if err != nil {
		return nil, errors.Wrap(err, "could not find ledger provider")
	}
	provider, ok := lp.(*Provider)
	if !ok {
		return nil, errors.Errorf("unexpected provider type [%T]", lp)
	}
	return provider, nil
}
