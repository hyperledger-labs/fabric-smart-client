/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package grpcconn builds the gRPC clients and servers of an FSC node: their configuration,
// TLS credentials with certificate reloading, keepalive options and connection metrics.
//
// It also resolves, merges, validates and loads the TLS configuration of every FSC surface:
// one server-side template and one client-side template, reused everywhere, with the
// composite of the two on surfaces that both listen and dial. A block is written in the
// nested form Hyperledger Fabric uses (cert: {file: ...}, rootCAs: {files: [...]}), and
// every field is a pointer, so a field the configuration omits inherits from the parent
// block while a field it sets overrides that parent even when the value is false or an
// empty list.
//
// Resolving a block decodes it strictly, so an unknown key is an error naming both the key
// and the block; reads every file it names; validates the combination; and yields one
// [SecureOptions] holding the PEM contents, ready for a listener or a dialer. The
// configuration keys, and the replacements for those no longer supported, are documented in
// docs/configuration.md.
package grpcconn

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

type Server struct {
	// Listen address for the server specified as hostname:port
	address string
	// Listener for handling network requests
	listener net.Listener
	// GRPC server
	server *grpc.Server
	// certs serves the server's TLS certificate and reloads it from disk when configured;
	// nil without TLS.
	certs *CertReloader
	// lock to protect concurrent access to append / remove
	lock *sync.Mutex
	// Set of PEM-encoded X509 certificate authorities used to populate
	// the tlsConfig.ClientCAs indexed by subject
	clientRootCAs map[string]*x509.Certificate
	// TLS configuration used by the grpc server
	tls *tlsConfig
	// Server for gRPC Health Check Protocol.
	healthServer *health.Server
}

// NewServer creates a new implementation of a Server given a
// listen address
func NewServer(address string, serverConfig ServerConfig) (*Server, error) {
	defer commLogger.Infof("New GRPC Server at [%s], TLS [%v], RequireClientCert [%v], ClientRootCAs [%d]",
		address, serverConfig.SecOpts.UseTLS, serverConfig.SecOpts.RequireClientCert,
		len(serverConfig.SecOpts.ClientRootCAs))

	if address == "" {
		return nil, errors.New("missing address parameter")
	}
	// create our listener
	lis, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	return newServerFromListener(lis, serverConfig)
}

// newServerFromListener creates a new implementation of a Server given
// an existing net.Listener instance using default keepalive
func newServerFromListener(listener net.Listener, serverConfig ServerConfig) (*Server, error) {
	grpcServer := &Server{
		address:  listener.Addr().String(),
		listener: listener,
		lock:     &sync.Mutex{},
	}

	// set up our server options
	var serverOpts []grpc.ServerOption

	secureConfig := serverConfig.SecOpts
	if secureConfig.UseTLS {
		// both key and cert are required
		if secureConfig.Key == nil || secureConfig.Certificate == nil {
			return nil, errors.New("serverConfig.SecOpts must contain both Key and Certificate when UseTLS is true")
		}
		certs, err := NewCertReloader(secureConfig)
		if err != nil {
			return nil, err
		}
		grpcServer.certs = certs

		// set up our TLS config
		if len(secureConfig.CipherSuites) == 0 {
			secureConfig.CipherSuites = defaultTLSCipherSuites
		}
		// The listener's default ceiling is TLS 1.3, matching the dialled default in
		// tlsconfig.go's SecureOptions.TLSConfig: an explicit MaxVersion wins, and an
		// unconfigured one defaults independently of MinVersion, so a floor-only override
		// keeps the 1.3 ceiling instead of capping itself at that floor.
		minVersion := cmp.Or(secureConfig.MinVersion, uint16(tls.VersionTLS12))
		maxVersion := cmp.Or(secureConfig.MaxVersion, uint16(tls.VersionTLS13))
		if err := validateVersionRange(minVersion, maxVersion); err != nil {
			return nil, err
		}

		// Go's crypto/tls negotiates an ML-DSA certificate only over TLS 1.3; below that
		// ceiling every handshake using it would fail, so refuse to start instead.
		if leafCert, _ := certs.GetCertificate(nil); leafCert.Leaf.PublicKeyAlgorithm == x509.MLDSA && maxVersion < tls.VersionTLS13 {
			return nil, errors.New("an ML-DSA certificate needs TLS 1.3, raise maxVersion to 772")
		}

		grpcServer.tls = newTLSConfig(&tls.Config{
			VerifyPeerCertificate:  secureConfig.VerifyCertificate,
			GetCertificate:         certs.GetCertificate,
			SessionTicketsDisabled: true,
			CipherSuites:           secureConfig.CipherSuites,
			MinVersion:             minVersion,
			MaxVersion:             maxVersion,
		})

		if serverConfig.SecOpts.TimeShift > 0 {
			timeShift := serverConfig.SecOpts.TimeShift
			grpcServer.tls.config.Time = func() time.Time {
				return time.Now().Add((-1) * timeShift)
			}
		}
		// The same client-auth rule as SecureOptions.TLSConfig, so fsc.grpc and fsc.web
		// interpret clientAuthRequired and clientRootCAs identically.
		grpcServer.tls.config.ClientAuth = secureConfig.clientAuth()
		if len(secureConfig.ClientRootCAs) > 0 {
			grpcServer.clientRootCAs = make(map[string]*x509.Certificate)
			grpcServer.tls.config.ClientCAs = x509.NewCertPool()
			for _, clientRootCA := range secureConfig.ClientRootCAs {
				if err := grpcServer.appendClientRootCA(clientRootCA); err != nil {
					return nil, err
				}
			}
		}

		// create credentials and add to server options
		creds := newServerTransportCredentials(grpcServer.tls, serverConfig.Logger)
		serverOpts = append(serverOpts, grpc.Creds(creds))
	}
	// set max send and recv msg sizes
	serverOpts = append(serverOpts, grpc.MaxSendMsgSize(cmp.Or(serverConfig.MaxSendMsgSize, MaxSendMsgSize)))
	serverOpts = append(serverOpts, grpc.MaxRecvMsgSize(cmp.Or(serverConfig.MaxRecvMsgSize, MaxRecvMsgSize)))
	// set the keepalive options
	serverOpts = append(serverOpts, serverKeepaliveOptions(serverConfig.KeepAliveConfig)...)
	// set connection timeout
	if serverConfig.ConnectionTimeout <= 0 {
		serverConfig.ConnectionTimeout = DefaultConnectionTimeout
	}
	serverOpts = append(
		serverOpts,
		grpc.ConnectionTimeout(serverConfig.ConnectionTimeout))
	// set the interceptors
	if len(serverConfig.StreamInterceptors) > 0 {
		serverOpts = append(
			serverOpts,
			grpc.ChainStreamInterceptor(serverConfig.StreamInterceptors...),
		)
	}

	if len(serverConfig.UnaryInterceptors) > 0 {
		serverOpts = append(
			serverOpts,
			grpc.ChainUnaryInterceptor(serverConfig.UnaryInterceptors...),
		)
	}

	if serverConfig.ServerStatsHandler != nil {
		serverOpts = append(serverOpts, grpc.StatsHandler(serverConfig.ServerStatsHandler))
	}

	// Stop relies on this to wait for handlers, not only connections.
	serverOpts = append(serverOpts, grpc.WaitForHandlers(true))

	grpcServer.server = grpc.NewServer(serverOpts...)

	if serverConfig.HealthCheckEnabled {
		grpcServer.healthServer = health.NewServer()
		healthpb.RegisterHealthServer(grpcServer.server, grpcServer.healthServer)
	}

	return grpcServer, nil
}

// SetServerCertificate serves cert from the next TLS handshake on, until the next reload.
// A cert whose leaf does not parse is refused with a warning. It panics when TLS is disabled.
func (gServer *Server) SetServerCertificate(cert tls.Certificate) {
	if err := gServer.certs.set(cert); err != nil {
		commLogger.Warnf("keeping the current TLS certificate: %v", err)
	}
}

// CertReloader returns the reloader serving the server's TLS certificate, or nil when TLS is
// disabled.
func (gServer *Server) CertReloader() *CertReloader {
	return gServer.certs
}

// Address returns the listen address for this Server instance
func (gServer *Server) Address() string {
	return gServer.address
}

// Listener returns the net.Listener for the Server instance
func (gServer *Server) Listener() net.Listener {
	return gServer.listener
}

// Server returns the grpc.Server for the Server instance
func (gServer *Server) Server() *grpc.Server {
	return gServer.server
}

// RegisterService registers a gRPC service on the server, so Server is a
// grpc.ServiceRegistrar. It must be called before Start.
func (gServer *Server) RegisterService(desc *grpc.ServiceDesc, impl any) {
	gServer.server.RegisterService(desc, impl)
}

// ServerCertificate returns the TLS certificate the server currently presents. It panics
// when TLS is disabled.
func (gServer *Server) ServerCertificate() tls.Certificate {
	cert, _ := gServer.certs.GetCertificate(nil)
	return *cert
}

// TLSEnabled is a flag indicating whether or not TLS is enabled for the
// Server instance
func (gServer *Server) TLSEnabled() bool {
	return gServer.tls != nil
}

// MutualTLSRequired is a flag indicating whether or not client certificates
// are required for this Server instance
func (gServer *Server) MutualTLSRequired() bool {
	return gServer.TLSEnabled() &&
		gServer.tls.Config().ClientAuth == tls.RequireAndVerifyClientCert
}

// Start starts the underlying grpc.Server, and the periodic certificate reload when one is
// configured. It blocks until the server stops.
func (gServer *Server) Start() error {
	gServer.certs.Start()
	// if health check is enabled, set the health status for all registered services
	if gServer.healthServer != nil {
		for name := range gServer.server.GetServiceInfo() {
			gServer.healthServer.SetServingStatus(
				name,
				healthpb.HealthCheckResponse_SERVING,
			)
		}

		gServer.healthServer.SetServingStatus(
			"",
			healthpb.HealthCheckResponse_SERVING,
		)
	}
	return gServer.server.Serve(gServer.listener)
}

// SetNotServing makes the health service report NOT_SERVING for the server and every
// registered service, so that health-checking clients and load balancers stop sending new
// calls while running ones finish. It does nothing without HealthCheckEnabled.
func (gServer *Server) SetNotServing() {
	if gServer.healthServer != nil {
		gServer.healthServer.Shutdown()
	}
}

// Stop closes the listener and every connection, cancels the contexts of in-flight RPCs,
// and returns once their handlers have returned, so callers can release resources the
// handlers use. It waits until ctx is done; handlers still running then are left running,
// and Stop returns an error wrapping ctx.Err(). With a ctx that is already done, it still
// closes the listener, the connections close in the background, and it may return that
// error even when no handler is running.
func (gServer *Server) Stop(ctx context.Context) error {
	gServer.certs.Stop()
	done := make(chan struct{})
	go func() {
		gServer.server.Stop()
		close(done)
	}()
	var err error
	select {
	case <-done:
	case <-ctx.Done():
		err = errors.Wrapf(ctx.Err(), "grpc server [%s]: stopped waiting for in-flight handlers", gServer.address)
	}
	// grpc.Server.Stop closes only the listeners it serves; a server stopped before Start
	// would otherwise keep its address bound. Closing a served listener again is harmless.
	_ = gServer.listener.Close()
	return err
}

// internal function to add a PEM-encoded clientRootCA
func (gServer *Server) appendClientRootCA(clientRoot []byte) error {
	certs, subjects, err := pemToX509Certs(clientRoot)
	if err != nil {
		return errors.WithMessage(err, "failed to append client root certificate(s)")
	}

	if len(certs) < 1 {
		return errors.New("no client root certificates found")
	}

	for i, cert := range certs {
		// first add to the ClientCAs
		gServer.tls.AddClientRootCA(cert)
		// add it to our clientRootCAs map using subject as key
		gServer.clientRootCAs[subjects[i]] = cert
	}

	return nil
}

// SetClientRootCAs sets the list of authorities used to verify client
// certificates based on a list of PEM-encoded X509 certificate authorities.
// It reports an error when TLS is disabled, since there is no TLS
// configuration to hold the authorities.
func (gServer *Server) SetClientRootCAs(clientRoots [][]byte) error {
	gServer.lock.Lock()
	defer gServer.lock.Unlock()

	if !gServer.TLSEnabled() {
		return errors.New("failed to set client root certificate(s): TLS is not enabled")
	}

	// create a new map and CertPool
	clientRootCAs := make(map[string]*x509.Certificate)
	for _, clientRoot := range clientRoots {
		certs, subjects, err := pemToX509Certs(clientRoot)
		if err != nil {
			return errors.WithMessage(err, "failed to set client root certificate(s)")
		}

		for i, cert := range certs {
			clientRootCAs[subjects[i]] = cert
		}
	}

	// create a new CertPool and populate with the new clientRootCAs
	certPool := x509.NewCertPool()
	for _, clientRoot := range clientRootCAs {
		certPool.AddCert(clientRoot)
	}

	gServer.clientRootCAs = clientRootCAs
	gServer.tls.SetClientCAs(certPool)
	return nil
}
