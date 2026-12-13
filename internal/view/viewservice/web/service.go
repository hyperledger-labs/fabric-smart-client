/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package web is the HTTP binding of the view service (see viewservicepb.ProcessCommandHTTPPath).
// Its handlers decode protojson messages and call the same viewservicepb.ViewServiceServer that
// serves gRPC, so authentication, binding, replay protection, view execution and response
// signing are one implementation for both transports. Decoding ignores unknown fields, as
// gRPC does, so peers of different versions interoperate when a message gains a field.
package web

import (
	"context"
	stderrors "errors"
	"io"
	"net"
	"net/http"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/viewservicepb"
)

var logger = logging.MustGetLogger()

// writeSlack is how long a response may take to write once the view's deadline has passed.
const writeSlack = 30 * time.Second

// NewProcessCommandHandler serves ProcessCommand. Every request whose body decodes as a
// SignedCommand gets 200 and the SignedCommandResponse svc returns, failures included, as on
// gRPC. Other statuses report what keeps a command from existing: 400 for an undecodable
// body, 405 for a method other than POST, 413 for a body over maxRecvMsgSize, and 500 when
// svc itself returns an error, except 503 for a node that drains before it stops or runs as
// many commands as it allows (gRPC Unavailable: retry later or on another replica) and 409
// for a view the node's shutdown cancelled (gRPC Aborted: check the view's outcome rather
// than retrying). The write deadline is extended to viewTimeout plus slack, so a view that
// runs up to its timeout still delivers its response.
func NewProcessCommandHandler(svc viewservicepb.ViewServiceServer, maxRecvMsgSize int, viewTimeout time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(viewTimeout + writeSlack))

		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(maxRecvMsgSize)))
		if err != nil {
			if _, ok := stderrors.AsType[*http.MaxBytesError](err); ok {
				http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "failed reading request body", http.StatusBadRequest)
			return
		}
		sc := &viewservicepb.SignedCommand{}
		if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(body, sc); err != nil {
			http.Error(w, "request body is not a SignedCommand", http.StatusBadRequest)
			return
		}
		resp, err := svc.ProcessCommand(withPeer(r.Context(), r), sc)
		if err != nil {
			code, msg := httpStatus(err)
			if code == http.StatusInternalServerError {
				logger.Errorf("view service failed processing command from [%s]: %s", r.RemoteAddr, err)
			}
			http.Error(w, msg, code)
			return
		}
		raw, err := protojson.Marshal(resp)
		if err != nil {
			logger.Errorf("failed encoding view service response: %s", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	})
}

// withPeer returns ctx carrying r's caller address and TLS state as a gRPC peer, the form
// the view service reads them in on every transport.
func withPeer(ctx context.Context, r *http.Request) context.Context {
	p := &peer.Peer{Addr: remoteAddr(r.RemoteAddr)}
	if r.TLS != nil {
		p.AuthInfo = credentials.TLSInfo{State: *r.TLS}
	}
	return peer.NewContext(ctx, p)
}

// remoteAddr is an HTTP request's remote address as a net.Addr.
type remoteAddr string

func (remoteAddr) Network() string  { return "tcp" }
func (a remoteAddr) String() string { return string(a) }

var _ net.Addr = remoteAddr("")

// httpStatus maps an error the view service returns to the HTTP status and body that report
// it. Only the fixed messages of the Unavailable and Aborted statuses reach the client; other errors stay on the
// server.
func httpStatus(err error) (int, string) {
	switch st := status.Convert(err); st.Code() {
	case codes.Unavailable:
		return http.StatusServiceUnavailable, st.Message()
	case codes.Aborted:
		return http.StatusConflict, st.Message()
	default:
		return http.StatusInternalServerError, "internal error"
	}
}
