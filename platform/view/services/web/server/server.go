/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package server is the node's HTTP(S) server: the listener its web handlers, health checks
// and websocket streams are served on.
package server

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/internal/uuid"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/certreload"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
)

var logger = logging.MustGetLogger()

// shutdownGracePeriod bounds how long Stop lets in-flight handlers run undisturbed.
var shutdownGracePeriod = 5 * time.Second

// Options configures a [Server].
type Options struct {
	// ListenAddress is the address the server listens on.
	ListenAddress string
	// TLS is the server-side TLS of the listener. With a positive TLS.ReloadInterval, the
	// server re-reads TLS.CertFile and TLS.KeyFile every interval and serves the new pair; a
	// pair that does not load keeps the current one.
	TLS grpcconn.SecureOptions
}

// Server is an HTTP(S) listener serving the handlers registered on it.
type Server struct {
	options    Options
	httpServer *http.Server
	mux        *http.ServeMux
	addr       string
	// certs serves the listener's TLS certificate; nil without TLS or when certsErr is set.
	// It is built by NewServer so the certificate's expiry can be reported before Start.
	certs *certreload.Reloader
	// certsErr is why certs could not be built with TLS on; Start returns it.
	certsErr error

	// cancelRequests cancels the base context every request context derives from.
	cancelRequests context.CancelFunc
	// mu guards stopping and running, and orders handlers.Add before handlers.Wait.
	mu       sync.Mutex
	stopping bool
	// running is the number of handlers counted in handlers, so Stop knows without waiting
	// when none is left.
	running int
	// handlers counts running handlers, including those that hijacked their connection
	// (streaming views), which http.Server.Shutdown neither waits for nor closes. A handler
	// that hands its connection to another goroutine and returns is no longer counted.
	handlers sync.WaitGroup
}

// NewServer returns a listener for o; it binds nothing until Start. A TLS keypair that is
// missing or does not parse is reported by Start.
func NewServer(o Options) *Server {
	server := &Server{
		options: o,
	}
	if o.TLS.UseTLS {
		server.certs, server.certsErr = certreload.New(o.TLS.Certificate, o.TLS.Key, o.TLS.CertFile, o.TLS.KeyFile, o.TLS.ReloadInterval)
	}

	server.initializeServer()

	return server
}

// ReportCertExpiry sets g to the expiry of the served TLS certificate in Unix seconds, now and
// after every reload. It does nothing without TLS or a usable keypair.
func (s *Server) ReportCertExpiry(g metrics.Gauge) {
	if s.certs != nil {
		s.certs.ReportExpiry(g)
	}
}

// Run is an ifrit runner: it starts the server, closes ready, and stops the server on the
// first signal. It stops with no deadline, so a handler that ignores cancellation keeps Run
// from returning; call Stop with a context to bound the wait.
func (s *Server) Run(signals <-chan os.Signal, ready chan<- struct{}) error {
	err := s.Start()
	if err != nil {
		return err
	}

	close(ready)

	<-signals
	return s.Stop(context.Background()) //nolint:forbidigo // an ifrit runner gets no context; the signal is all it has
}

// Start binds the listen address and serves in the background. It returns an error if the
// TLS configuration is invalid or the address cannot be bound.
func (s *Server) Start() error {
	listener, err := s.listen()
	if err != nil {
		return err
	}
	s.addr = listener.Addr().String()

	s.certs.Start()
	go func() {
		_ = s.httpServer.Serve(listener)
	}()

	return nil
}

// Stop closes the listener and returns once every in-flight handler has returned, so
// callers can release resources the handlers use. Handlers first get a grace period of 5s,
// or until ctx is done if that comes first, to finish; the contexts of those still running
// are then cancelled, and Stop waits for them until ctx is done. It returns an error
// wrapping ctx.Err() when handlers are still running then; they are left running. With a
// ctx that is already done, Stop closes the listener and cancels the handlers without
// waiting; with no handler running, it returns nil.
func (s *Server) Stop(ctx context.Context) error {
	s.certs.Stop()
	graceCtx, cancel := context.WithTimeout(ctx, shutdownGracePeriod)
	defer cancel()
	// Shutdown's error only reports connections still active at the deadline; the
	// handler wait below covers those and the hijacked ones it does not track.
	_ = s.httpServer.Shutdown(graceCtx)

	s.mu.Lock()
	s.stopping = true
	idle := s.running == 0
	s.mu.Unlock()
	if idle {
		return nil
	}
	done := make(chan struct{})
	go func() {
		s.handlers.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-graceCtx.Done():
	}
	logger.Warnf("in-flight handlers still running after the grace period, cancelling their contexts")
	s.cancelRequests()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return errors.Wrap(ctx.Err(), "in-flight handlers still running")
	}
}

// track counts the handlers h runs, so Stop can wait for them, and rejects requests
// that arrive once Stop has started waiting.
func (s *Server) track(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		if s.stopping {
			s.mu.Unlock()
			http.Error(w, "server is shutting down", http.StatusServiceUnavailable)
			return
		}
		s.handlers.Add(1)
		s.running++
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			s.running--
			s.mu.Unlock()
			s.handlers.Done()
		}()
		h.ServeHTTP(w, r)
	})
}

func (s *Server) initializeServer() {
	baseCtx, cancel := context.WithCancel(context.Background()) //nolint:forbidigo // the root of the server's own lifetime, the parent of every request's context; Stop cancels it
	s.cancelRequests = cancel
	s.mux = http.NewServeMux()
	s.httpServer = &http.Server{
		Addr:              s.options.ListenAddress,
		Handler:           s.track(s.mux),
		BaseContext:       func(net.Listener) context.Context { return baseCtx },
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}
}

// ClientAuth says whether a handler requires a verified client certificate. Every value
// other than NoClientAuth, the zero value included, requires one.
type ClientAuth int

const (
	// RequireClientCert refuses a request without a verified client certificate with
	// 401 Unauthorized.
	RequireClientCert ClientAuth = iota + 1
	// NoClientAuth serves a request without a client certificate.
	NoClientAuth
)

// String returns "none" for NoClientAuth and "required" for every other value.
func (a ClientAuth) String() string {
	if a == NoClientAuth {
		return "none"
	}
	return "required"
}

// HandlerChain returns h wrapped in the middleware every handler of the server runs: a
// request ID and, unless auth is NoClientAuth, the client certificate check.
func (*Server) HandlerChain(h http.Handler, auth ClientAuth) http.Handler {
	if h == nil {
		h = http.DefaultServeMux
	}
	h = withRequestID(h, uuid.New)
	if auth != NoClientAuth {
		h = requireCert(h)
	}
	return h
}

// RegisterHandler registers handler for pattern, wrapped by HandlerChain with auth. It is
// safe for concurrent use and can be called before or after Start. It panics if pattern is
// already registered.
func (s *Server) RegisterHandler(pattern string, handler http.Handler, auth ClientAuth) {
	logger.Debugf("register handler [%s][%s]", pattern, auth)
	s.mux.Handle(pattern, s.HandlerChain(handler, auth))
}

// Addr returns the address the server listens on once Start has succeeded, and is empty
// before.
func (s *Server) Addr() string {
	return s.addr
}

func (s *Server) listen() (net.Listener, error) {
	// TLS first, so an invalid configuration does not leave the address bound.
	if s.certsErr != nil {
		return nil, s.certsErr
	}
	tlsConfig, err := s.options.TLS.TLSConfig()
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", s.options.ListenAddress)
	if err != nil {
		return nil, err
	}
	if tlsConfig != nil {
		logger.Infof("TLS enabled")
		// Served through GetCertificate so a reloaded certificate takes effect.
		// Certificates must stay empty: crypto/tls prefers Certificates[0] to
		// GetCertificate when the client sends no SNI.
		tlsConfig.Certificates = nil
		tlsConfig.GetCertificate = s.certs.GetCertificate
		listener = tls.NewListener(listener, tlsConfig)
	} else {
		logger.Infof("TLS disabled")
	}
	return listener, nil
}
