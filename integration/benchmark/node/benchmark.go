/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package node

import (
	"context"
	"crypto/tls"
	"fmt"
	"os"
	"runtime"
	"time"

	"golang.org/x/sync/errgroup"
	realgrpc "google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	"github.com/hyperledger-labs/fabric-smart-client/integration"
	"github.com/hyperledger-labs/fabric-smart-client/integration/benchmark"
	viewclient "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/cmd/commands/view"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
	"github.com/hyperledger-labs/fabric-smart-client/node"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/client"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/viewservicepb"
)

// grpcBufferSize is used to increase the grpc read and write buffer sizes from default 32k to 128k
const grpcBufferSize = 128 * 1024

type NamedFactory struct {
	Name    string
	Factory view.Factory
}

func GenerateConfig(testdataDir string) error {
	fscTopology := fsc.NewTopology()
	fscTopology.SetLogging("error", "")
	fscTopology.AddNodeByName("test-node")

	_, err := integration.GenerateAt(8099, testdataDir, false, fscTopology)
	if err != nil {
		return err
	}

	return nil
}

func SetupNode(confPath string, factories ...NamedFactory) (*node.Node, error) {
	fsc, err := node.New(confPath)
	if err != nil {
		return nil, err
	}
	if err := fsc.InstallSDK(viewsdk.Compose(fsc, &viewsdk.Module{})); err != nil {
		return nil, err
	}

	// Register the factories before Start, so a client cannot reach the node before them.
	if err := fsc.Install(context.Background()); err != nil {
		return nil, err
	}
	reg, err := viewservice.GetRegistry(fsc)
	if err != nil {
		return nil, err
	}
	for _, f := range factories {
		if err := reg.RegisterFactory(f.Name, f.Factory); err != nil {
			return nil, err
		}
	}

	if err := fsc.Start(context.Background()); err != nil {
		_ = fsc.Stop(context.Background())
		return nil, err
	}

	return fsc, nil
}

func SetupClient(confPath string) (*benchmark.ViewClient, func(), error) {
	config, err := viewclient.ConfigFromFile(confPath)
	if err != nil {
		return nil, nil, err
	}

	signer, err := client.NewX509SigningIdentity(config.SignerConfig.IdentityPath, config.SignerConfig.KeyPath)
	if err != nil {
		return nil, nil, err
	}

	signerIdentity, err := signer.Serialize()
	if err != nil {
		return nil, nil, err
	}

	caPEM, err := os.ReadFile(config.TLSConfig.PeerCACertPath)
	if err != nil {
		return nil, nil, err
	}
	cc := &grpcconn.ConnectionConfig{
		Address:           config.Address,
		ConnectionTimeout: 10 * time.Second,
		TLS: grpcconn.SecureOptions{
			UseTLS:        true,
			ServerRootCAs: [][]byte{caPEM},
		},
	}

	grpcClient, err := grpcconn.NewClient(cc.ClientConfig())
	if err != nil {
		return nil, nil, err
	}

	// note that we create the grpc connection here directly in order to set InsecureSkipVerify=true
	conn, err := realgrpc.NewClient(config.Address,
		realgrpc.WithTransportCredentials(
			credentials.NewTLS(&tls.Config{InsecureSkipVerify: true}),
		),
		realgrpc.WithWriteBufferSize(grpcBufferSize),
		realgrpc.WithReadBufferSize(grpcBufferSize),
	)
	if err != nil {
		return nil, nil, err
	}

	tlsCert := grpcClient.Certificate()
	tlsCertHash, err := grpcconn.GetTLSCertHash(&tlsCert)
	if err != nil {
		return nil, nil, err
	}

	vc := &benchmark.ViewClient{
		SignF:       signer.Sign,
		Creator:     signerIdentity,
		TLSCertHash: tlsCertHash,
		Client:      viewservicepb.NewViewServiceClient(conn),
	}
	closeFunc := func() {
		if err := conn.Close(); err != nil {
			fmt.Printf("failed to close connection: %v\n", err)
		}
	}

	return vc, closeFunc, nil
}

func WarmupClients(ccs []*benchmark.ViewClient, makeCaller func(*benchmark.ViewClient) func(ctx context.Context) error) error {
	g, ctx := errgroup.WithContext(context.Background())
	for _, cc := range ccs {
		caller := makeCaller(cc)
		for range runtime.NumCPU() {
			g.Go(func() error {
				for range 100 {
					err := caller(ctx)
					if err != nil {
						return err
					}
				}
				return nil
			})
		}
	}
	return g.Wait()
}
