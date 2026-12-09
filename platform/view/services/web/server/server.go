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

	"github.com/hyperledger-labs/fabric-smart-client/internal/utils"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/web/server/middleware"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

var logger = logging.MustGetLogger()

// shutdownGracePeriod bounds how long Stop lets in-flight handlers run undisturbed.
var shutdownGracePeriod = 5 * time.Second

type Options struct {
	ListenAddress string
	// TLS is the resolved server-side TLS for this listener. Resolution, validation and
	// file loading all happen in internal/view/services/tlsconfig before it gets here.
	TLS grpcconn.SecureOptions
}

// Server is an HTTP(S) listener serving the handlers registered on it.
type Server struct {
	options    Options
	httpServer *http.Server
	mux        *http.ServeMux
	addr       string
	// certs serves the listener's TLS certificate; nil without TLS. It is built by
	// NewServer so the certificate's expiry can be reported before Start.
	certs *grpcconn.CertReloader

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

// NewServer returns a listener for o; it binds nothing until Start. A TLS keypair that does
// not parse is reported by Start.
func NewServer(o Options) *Server {
	server := &Server{
		options: o,
	}
	if o.TLS.UseTLS {
		// On error certs stays nil and listen reports the same error from TLSConfig.
		server.certs, _ = grpcconn.NewCertReloader(o.TLS)
	}

	server.initializeServer()

	return server
}

// CertReloader returns the reloader serving the listener's TLS certificate, or nil when TLS
// is disabled or its keypair does not parse.
func (s *Server) CertReloader() *grpcconn.CertReloader {
	return s.certs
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
	// An ifrit runner gets no context; the signal is all it has.
	return s.Stop(context.Background())
}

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
	baseCtx, cancel := context.WithCancel(context.Background())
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

func (*Server) HandlerChain(h http.Handler, secure bool) http.Handler {
	if secure {
		return middleware.NewChain(middleware.RequireCert(), middleware.WithRequestID(utils.GenerateUUID)).Handler(h)
	}
	return middleware.NewChain(middleware.WithRequestID(utils.GenerateUUID)).Handler(h)
}

// RegisterHandler registers into the ServeMux a handler chain that borrows
// its security properties from the fabhttp.Server. This method is thread
// safe because ServeMux.Handle() is thread safe, and options are immutable.
// This method can be called either before or after Server.Start(). If the
// pattern exists the method panics.
func (s *Server) RegisterHandler(pattern string, handler http.Handler, secure bool) {
	logger.Debugf("register handler [%s][%v]", pattern, secure)
	s.mux.Handle(
		pattern,
		s.HandlerChain(
			handler,
			secure,
		),
	)
}

func (s *Server) Addr() string {
	return s.addr
}

func (s *Server) listen() (net.Listener, error) {
	// TLS first, so an invalid configuration does not leave the address bound.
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
		if s.certs != nil {
			// Served through GetCertificate so a reloaded certificate takes effect.
			// Certificates must stay empty: crypto/tls prefers Certificates[0] to
			// GetCertificate when the client sends no SNI.
			tlsConfig.Certificates = nil
			tlsConfig.GetCertificate = s.certs.GetCertificate
		}
		listener = tls.NewListener(listener, tlsConfig)
	} else {
		logger.Infof("TLS disabled")
	}
	return listener, nil
}
