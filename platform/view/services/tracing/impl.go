/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package tracing

import (
	"context"
	"os"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.4.0"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/embedded"
	"go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc/credentials"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/tlsconfig"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

// TracerType names a tracing backend.
type TracerType string

const (
	// None records and exports nothing. A span with a parent is the parent's span; a root
	// span gets new IDs, which context-aware log lines carry (see [logging.Logger]).
	None TracerType = "none"
	// Otlp exports spans over gRPC to the OTLP collector at fsc.tracing.otlp.address.
	Otlp TracerType = "otlp"
	// File writes spans to the file at fsc.tracing.file.path.
	File TracerType = "file"
	// Console prints spans to standard output.
	Console TracerType = "console"
	// ServiceName is the service name [NewProviderFromConfig] exports spans under;
	// [NewProviderFromConfigService] uses the node's fsc.id instead.
	ServiceName = "FSC"
)

// Config is the node's tracing configuration, read from fsc.tracing.
type Config struct {
	// Provider is the tracing backend: [None], [Console], [File] or [Otlp], matched
	// case-insensitively. Empty means None; any other value fails [Config.Validate].
	Provider TracerType `yaml:"provider"`
	// File configures the File backend; the other backends ignore it.
	File FileConfig `yaml:"file"`
	// Otlp configures the Otlp backend; the other backends ignore it.
	Otlp OtlpConfig `yaml:"otlp"`
	// Sampling controls what fraction of traces is recorded; None ignores it.
	Sampling SamplingConfig `yaml:"sampling"`
}

// SamplingConfig controls what fraction of traces is recorded.
type SamplingConfig struct {
	// Ratio is the fraction of traces to sample, in [0, 1], decided from the trace ID, so
	// nodes with the same ratio decide alike. A span whose remote parent was sampled is
	// sampled; one whose remote parent wasn't, as from a node with tracing off or a client
	// that sends an unsampled traceparent, is sampled by the ratio. So 0 records only
	// traces sampled upstream.
	Ratio float64 `yaml:"ratio"`
}

// FileConfig configures the file backend.
type FileConfig struct {
	// Path is the file spans are written to, created or truncated when the provider is
	// built. The File backend requires it.
	Path string `yaml:"path"`
}

// OtlpConfig configures the OTLP collector connection.
type OtlpConfig struct {
	// Address is the collector's gRPC endpoint, host:port. The Otlp backend requires it.
	Address string `yaml:"address"`
	// TLS is the resolved client-side TLS for the collector connection. The yaml
	// tag skips fsc.tracing.otlp.tls: that block is resolved through tlsconfig so
	// an unknown key under it is an error, and so its files are read and validated
	// at startup.
	//
	// TLS is opt-in here. A collector reached over loopback needs none, and requiring it
	// would break every existing tracing setup, so an absent block still means plaintext.
	TLS grpcconn.SecureOptions `yaml:"-"`
}

var logger = logging.MustGetLogger()

// NewProviderFromConfigService returns a tracing provider configured from fsc.tracing,
// resolving the OTLP collector's TLS so a bad block fails here rather than at first export.
// An unset fsc.tracing.sampling.ratio defaults to 1, matching the OpenTelemetry SDK's
// default of sampling every trace.
func NewProviderFromConfigService(ctx context.Context, confService driver.ConfigService) (Provider, error) {
	c := Config{Sampling: SamplingConfig{Ratio: 1}}
	if err := confService.UnmarshalKey("fsc.tracing", &c); err != nil {
		return nil, err
	}
	// Resolved against itself: the collector is a connection this node dials, and fsc.tls is
	// server-shaped, so there is nothing for it to inherit.
	tlsOpts, err := tlsconfig.ResolveClient(confService, otlpTLSKey)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed resolving %s", otlpTLSKey)
	}
	c.Otlp.TLS = tlsOpts
	// fsc.id is config.IDKey; importing services/config here would add fsnotify and the
	// koanf parsers and providers to the libp2p module, whose tests import this package.
	return buildProviderFromConfig(ctx, c, confService.GetString("fsc.id"))
}

// otlpTLSKey is the configuration subtree holding the OTLP collector connection's TLS.
const otlpTLSKey = "fsc.tracing.otlp.tls"

// NewProviderFromConfig returns a tracing provider from an already-populated [Config],
// including any resolved TLS it carries. Nothing is defaulted: a zero Sampling.Ratio
// samples no root spans.
func NewProviderFromConfig(ctx context.Context, c Config) (Provider, error) {
	return buildProviderFromConfig(ctx, c, ServiceName)
}

// Validate reports whether c names a known provider, matched case-insensitively, with the
// settings that provider needs. A disabled configuration (empty provider or none) is
// always valid.
func (c Config) Validate() error {
	switch c.provider() {
	case "", None:
		return nil
	case Console:
	case File:
		if c.File.Path == "" {
			return errors.New("file provider requires fsc.tracing.file.path")
		}
	case Otlp:
		if c.Otlp.Address == "" {
			return errors.New("otlp provider requires fsc.tracing.otlp.address")
		}
	default:
		return errors.Errorf("unknown fsc.tracing.provider [%s], expected one of [%s, %s, %s, %s]", c.Provider, None, Console, File, Otlp)
	}
	if r := c.Sampling.Ratio; !(r >= 0 && r <= 1) { // also rejects NaN
		return errors.Errorf("fsc.tracing.sampling.ratio [%v] must be in [0, 1]", r)
	}
	return nil
}

func (c Config) provider() TracerType {
	return TracerType(strings.ToLower(string(c.Provider)))
}

func buildProviderFromConfig(ctx context.Context, c Config, serviceName string) (Provider, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}

	var exporter sdktrace.SpanExporter
	var err error
	switch c.provider() {
	case Otlp:
		logger.Debugf("OTLP tracer provider selected")
		exporter, err = grpcExporter(ctx, &c.Otlp)
	case File:
		logger.Debugf("File tracing provider selected")
		exporter, err = fileExporter(&c.File)
	case Console:
		logger.Debugf("Console tracing provider selected")
		exporter, err = stdouttrace.New(stdouttrace.WithPrettyPrint())
	default: // "" or none: Validate rejects every other value
		logger.Debugf("Tracing disabled")
		// No globals: they would make the otelgrpc handlers trace every gRPC call.
		return rootIDsProvider{sdk: sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.NeverSample()))}, nil
	}
	if err != nil {
		return nil, errors.WithMessage(err, "failed to initialize span exporter")
	}
	logger.Debugf("Initializing tracing provider with sampling: %v", c.Sampling)
	return providerWithExporter(ctx, exporter, c.Sampling, serviceName)
}

// rootIDsProvider is the provider of a node with tracing off. A span with a parent is the
// parent's span, as with a noop provider, so a trace that passes through the node stays
// connected; a root span gets new IDs, for the log lines, and is neither sampled nor
// recorded. Nothing is exported.
type rootIDsProvider struct {
	embedded.TracerProvider

	sdk *sdktrace.TracerProvider
}

func (p rootIDsProvider) Tracer(name string, options ...trace.TracerOption) trace.Tracer {
	return rootIDsTracer{sdk: p.sdk.Tracer(name, options...)}
}

type rootIDsTracer struct {
	embedded.Tracer

	sdk trace.Tracer
}

var passThrough = noop.NewTracerProvider().Tracer("")

// Start returns the span to the caller, who owns ending it.
func (t rootIDsTracer) Start(ctx context.Context, spanName string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	if c := trace.NewSpanStartConfig(opts...); trace.SpanContextFromContext(ctx).IsValid() && !c.NewRoot() {
		return passThrough.Start(ctx, spanName, opts...) //nolint:spancheck // the caller ends the span
	}
	return t.sdk.Start(ctx, spanName, opts...) //nolint:spancheck // the caller ends the span
}

func fileExporter(c *FileConfig) (sdktrace.SpanExporter, error) {
	f, err := os.Create(c.Path)
	if err != nil {
		return nil, errors.Wrap(err, "failed to open output file")
	}
	return stdouttrace.New(stdouttrace.WithPrettyPrint(), stdouttrace.WithWriter(f))
}

func grpcExporter(ctx context.Context, c *OtlpConfig) (sdktrace.SpanExporter, error) {
	opts := []otlptracegrpc.Option{otlptracegrpc.WithEndpoint(c.Address)}
	tlsCfg, err := c.TLS.TLSConfig()
	if err != nil {
		return nil, errors.WithMessage(err, "failed building OTLP exporter TLS")
	}
	if tlsCfg == nil {
		// Unchanged default: TLS here is opt-in, so an absent block keeps the plaintext
		// behaviour every existing tracing setup relies on.
		opts = append(opts, otlptracegrpc.WithInsecure())
	} else {
		opts = append(opts, otlptracegrpc.WithTLSCredentials(credentials.NewTLS(tlsCfg)))
	}

	logger.Debugf("Tracing enabled: otlp, TLS [%v]", tlsCfg != nil)
	return otlptrace.New(ctx, otlptracegrpc.NewClient(opts...))
}

func providerWithExporter(ctx context.Context, exporter sdktrace.SpanExporter, sampling SamplingConfig, serviceName string) (*sdktrace.TracerProvider, error) {
	// Ensure default SDK resources and the required service name are set.
	r, err := resource.New(ctx, resource.WithAttributes(
		// the service name used to display traces in backends
		semconv.ServiceNameKey.String(serviceName),
	))
	if err != nil {
		return nil, errors.WithMessage(err, "failed creating resource")
	}
	ratio := sdktrace.TraceIDRatioBased(sampling.Ratio)
	tracerProvider := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter, sdktrace.WithExportTimeout(1*time.Second)),
		sdktrace.WithResource(r),
		sdktrace.WithSampler(sdktrace.ParentBased(ratio, sdktrace.WithRemoteParentNotSampled(ratio))),
	)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	otel.SetTracerProvider(tracerProvider)
	return tracerProvider, nil
}
