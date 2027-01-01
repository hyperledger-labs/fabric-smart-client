/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package client

import (
	"context"
	"crypto/tls"
	"io"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/viewservicepb"
)

// Transport carries signed view commands to a node's view service. The Client builds, signs
// and checks every command and response itself; a transport only moves the messages, so
// every transport gives the same results and errors.
//
// A call fails once its ctx ends, unless the node has answered it before. The error then wraps
// that of ctx and carries its gRPC status: errors.Is matches context.Canceled or
// context.DeadlineExceeded, and status.Code returns the code of the same name.
// status.Code also returns Unavailable for a node that drains or is busy, Aborted for a view the
// node's shutdown cancelled, ResourceExhausted for a message larger than the receiver
// accepts, and Unknown for a view service that fails without a response.
type Transport interface {
	// Open returns a view service client and a closer that releases what Open acquired.
	// It fails as a call does if ctx has ended.
	Open(ctx context.Context) (viewservicepb.ViewServiceClient, io.Closer, error)
	// Certificate returns the client TLS certificate the transport presents, or nil or an empty
	// certificate when it presents none. Commands name its hash, which the view service checks
	// against the connection.
	Certificate() *tls.Certificate
}

// TransportType selects how a Client reaches the view service.
type TransportType string

const (
	// TransportGRPC reaches the view service on the node's fsc.grpc listener.
	TransportGRPC TransportType = "grpc"
	// TransportHTTP reaches the view service's HTTP binding on the node's fsc.web listener.
	TransportHTTP TransportType = "http"
)

// grpcTransport opens one gRPC connection per command.
type grpcTransport struct {
	address string
	client  *grpcconn.Client
}

// Open dials the node. The dial waits for the connection until ctx ends or the connection
// timeout passes, whichever comes first.
func (t *grpcTransport) Open(ctx context.Context) (viewservicepb.ViewServiceClient, io.Closer, error) {
	if err := contextErr(ctx); err != nil {
		return nil, nil, err
	}
	conn, err := t.client.NewConnection(ctx, t.address)
	if err != nil {
		if conn != nil {
			_ = conn.Close()
		}
		err = errors.Wrapf(err, "failed creating connection to [%s]", t.address)
		if ctxErr := contextErr(ctx); ctxErr != nil {
			// Keep err: it names a failed TLS handshake, which the dial retries until ctx ends.
			return nil, nil, errors.Join(ctxErr, err)
		}
		return nil, nil, err
	}
	return grpcClient{ViewServiceClient: viewservicepb.NewViewServiceClient(conn)}, conn, nil
}

func (t *grpcTransport) Certificate() *tls.Certificate {
	cert := t.client.Certificate()
	return &cert
}
