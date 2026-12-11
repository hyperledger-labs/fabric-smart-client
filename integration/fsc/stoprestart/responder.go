/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package stoprestart

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/hyperledger-labs/fabric-smart-client/integration/assert"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

type Responder struct{}

func (*Responder) Call(viewCtx view.Context) (any, error) {
	tracerProvider, err := tracing.GetProvider(viewCtx)
	assert.NoError(err, "failed getting tracer provider")
	tracer := tracerProvider.Tracer("stoprestart")

	// Retrieve the session opened by the initiator
	session := viewCtx.Session()

	// Read the message from the initiator
	ch := session.Receive()
	var payload []byte
	var rcvCtx context.Context
	var rcvSpan trace.Span
	select {
	case msg := <-ch:
		payload = msg.Payload
		rcvCtx, rcvSpan = tracer.Start(msg.Ctx, "responder_receive", trace.WithSpanKind(trace.SpanKindServer))
		defer rcvSpan.End()
		rcvSpan.AddLink(trace.Link{SpanContext: trace.SpanContextFromContext(viewCtx.Context())})
	case <-time.After(5 * time.Second):
		return nil, errors.New("time out reached")
	}

	// Respond with a pong if a ping is received, an error otherwise
	m := string(payload)
	if m == SlowPing {
		// A view still running when the node stops: a graceful stop lets it finish.
		time.Sleep(SlowResponderDelay)
		m = "ping"
	}
	switch {
	case m != "ping":
		// reply with an error
		err := session.SendError(rcvCtx, fmt.Appendf(nil, "expected ping, got %s", m))
		assert.NoError(err)
		return nil, errors.Errorf("expected ping, got %s", m)
	default:
		// reply with pong
		err := session.Send(rcvCtx, []byte("pong"))
		assert.NoError(err)
	}

	// Return
	return "OK", nil
}
