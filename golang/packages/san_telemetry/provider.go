package san_telemetry

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// FileConfig configures NewFileProvider. The zero value works: spans go to
// ./traces in batches, in files of up to 50 MiB, keeping the newest 20.
type FileConfig struct {
	// Dir is the folder for the trace files. Default "traces".
	Dir string
	// Prefix starts every file name: <Prefix>-20261128-210000-123.json.
	// Default "traces". Give each program its own Dir or Prefix.
	Prefix string
	// MaxFileSize is the file threshold in bytes: a write that would take the
	// current file past it starts a new file first. Default 50 MiB; negative
	// means no threshold (one file per run).
	MaxFileSize int64
	// MaxFiles is how many files are kept; the oldest beyond it are deleted
	// when a new file starts. Default 20; negative keeps them all.
	MaxFiles int

	// ServiceName is the service.name Jaeger lists the traces under. Empty
	// falls back to $OTEL_SERVICE_NAME, then "unknown_service:<exe name>".
	ServiceName string

	// Sync writes each span as soon as it ends, so a crash loses none; it costs
	// one write per span. By default spans are written in batches, and a crash
	// loses what was not written yet (at most about FlushInterval).
	Sync bool
	// FlushInterval is how long a batch waits before it is written. Default 1s.
	// Not used with Sync.
	FlushInterval time.Duration

	// Options are applied after the provider's own, e.g. sdktrace.WithSampler,
	// or sdktrace.WithResource to replace the resource.
	Options []sdktrace.TracerProviderOption
}

// FileProvider is a TracerProvider whose spans are written to trace files as
// OTLP JSON lines. Use it like any TracerProvider (otel.SetTracerProvider(p),
// p.Tracer(name)), and call Shutdown before the program exits.
type FileProvider struct {
	*sdktrace.TracerProvider
	w  *RotatingWriter
	lw *lineWriter // shared by the exporter and TraceServiceHandler
}

// NewFileProvider returns a TracerProvider that writes its spans to files in
// cfg.Dir. It does not set the global provider.
func NewFileProvider(ctx context.Context, cfg FileConfig) (*FileProvider, error) {
	w, err := NewRotatingWriter(cfg.Dir, cfg.Prefix, cfg.MaxFileSize, cfg.MaxFiles)
	if err != nil {
		return nil, err
	}
	lw := &lineWriter{w: w}
	exp, err := newFileExporter(ctx, lw)
	if err != nil {
		w.Close()
		return nil, err
	}

	res, err := newResource(ctx, cfg.ServiceName)
	if err != nil {
		w.Close()
		return nil, err
	}

	opts := []sdktrace.TracerProviderOption{sdktrace.WithResource(res)}
	if cfg.Sync {
		opts = append(opts, sdktrace.WithSyncer(exp))
	} else {
		interval := cfg.FlushInterval
		if interval <= 0 {
			interval = time.Second
		}
		opts = append(opts, sdktrace.WithBatcher(exp, sdktrace.WithBatchTimeout(interval)))
	}
	opts = append(opts, cfg.Options...)

	return &FileProvider{TracerProvider: sdktrace.NewTracerProvider(opts...), w: w, lw: lw}, nil
}

// newResource describes the program the spans come from. It is built on each
// call rather than taken from resource.Default, which reads the environment
// only once per process. Later entries win: serviceName over
// $OTEL_SERVICE_NAME / $OTEL_RESOURCE_ATTRIBUTES over the SDK's own
// "unknown_service:<exe name>".
func newResource(ctx context.Context, serviceName string) (*resource.Resource, error) {
	exe, err := os.Executable()
	if err != nil {
		exe = os.Args[0]
	}
	opts := []resource.Option{
		resource.WithAttributes(attribute.String("service.name", "unknown_service:"+filepath.Base(exe))),
		resource.WithTelemetrySDK(),
		resource.WithFromEnv(),
	}
	if serviceName != "" {
		opts = append(opts, resource.WithAttributes(attribute.String("service.name", serviceName)))
	}
	res, err := resource.New(ctx, opts...)
	if err != nil && !errors.Is(err, resource.ErrPartialResource) {
		return nil, err // a partial resource (e.g. a malformed env var) is still used
	}
	return res, nil
}

// Shutdown writes the spans still waiting in a batch, then closes the file.
// Spans that end after Shutdown are dropped.
func (p *FileProvider) Shutdown(ctx context.Context) error {
	return errors.Join(p.TracerProvider.Shutdown(ctx), p.w.Close())
}

// Files lists the provider's trace files, oldest first.
func (p *FileProvider) Files() ([]string, error) {
	return p.w.Files()
}
