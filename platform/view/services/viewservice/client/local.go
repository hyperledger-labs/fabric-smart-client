/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package client

import (
	"context"
	"encoding/json"
	"sync"

	"go.opentelemetry.io/otel/trace"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
)

const (
	fidLabel tracing.LabelName = "fid"
)

// LocalClient calls the views of the node it runs in, without the view service.
type LocalClient struct {
	serviceLocator driver.Provider
	mu             sync.Mutex
	tracer         trace.Tracer
}

// NewLocalClient returns a LocalClient for the node whose services registry provides.
func NewLocalClient(registry driver.Provider) *LocalClient {
	return &LocalClient{
		serviceLocator: registry,
	}
}

// CallView runs view fid with input in the node and returns its result, marshalled to JSON
// unless the view returns bytes. The view runs under ctx.
func (n *LocalClient) CallView(ctx context.Context, fid string, in []byte) (any, error) {
	tracer, err := n.getTracer()
	if err != nil {
		return nil, err
	}
	ctx, span := tracer.Start(ctx, "CallView",
		trace.WithSpanKind(trace.SpanKindClient),
		tracing.WithAttributes(tracing.String(fidLabel, fid)))
	defer span.End()
	manager, err := viewservice.GetManager(n.serviceLocator)
	if err != nil {
		return nil, errors.Wrapf(err, "failed getting view manager [%s]", fid)
	}
	span.AddEvent("start_new_view")
	f, err := manager.NewView(fid, in)
	span.AddEvent("end_new_view")
	if err != nil {
		return nil, errors.Wrapf(viewservice.ErrViewInstantiationFailed, "failed instantiating view [%s]: %v", fid, err)
	}
	span.AddEvent("start_initiate_view")
	result, err := manager.InitiateView(ctx, f)
	span.AddEvent("end_initiate_view")
	if err != nil {
		return nil, errors.Wrapf(view.ErrViewExecutionFailed, "failed running view [%s]: %v", fid, err)
	}
	raw, ok := result.([]byte)
	if !ok {
		raw, err = json.Marshal(result)
		if err != nil {
			return nil, errors.Wrapf(err, "failed marshalling result produced by view %s", fid)
		}
	}
	return raw, nil
}

// getTracer returns the tracer of the node's tracing provider, looking the provider up
// until a lookup succeeds.
func (n *LocalClient) getTracer() (trace.Tracer, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.tracer == nil {
		tracingProvider, err := tracing.GetProvider(n.serviceLocator)
		if err != nil {
			return nil, err
		}
		n.tracer = tracingProvider.Tracer("node_view_client", tracing.WithMetricsOpts(tracing.MetricsOpts{
			LabelNames: []tracing.LabelName{fidLabel},
		}))
	}
	return n.tracer, nil
}
