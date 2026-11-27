package telemetry

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
)

// ProdConfig extends Config with production-oriented OTLP export, batching, and sampling settings.
type ProdConfig struct {
	Config

	// EnableGzip enables gzip compression on OTLP gRPC payloads.
	EnableGzip bool
	// ExportTimeout caps how long a single OTLP export RPC may take.
	ExportTimeout time.Duration
	// BatchTimeout is the maximum delay before flushing a partial trace batch.
	BatchTimeout time.Duration
	// MaxQueueSize bounds the in-memory span queue when the collector is unreachable.
	MaxQueueSize int
	// MaxExportBatchSize caps the number of spans per exported batch.
	MaxExportBatchSize int
	// SampleRatio sets the head-sampling ratio (0.0 to 1.0) for new root traces.
	SampleRatio float64
}

// DefaultProdConfig returns production-hardened defaults tuned to pair with
// jaeger-droplet-1gb.yaml and prometheus-1gb.yaml.
func DefaultProdConfig(serviceName string) ProdConfig {
	cfg := DefaultConfig(serviceName)
	cfg.Environment = envOrDefault("DEPLOYMENT_ENV", "production")
	cfg.MetricExportInterval = 30 * time.Second

	// Production defaults to TLS unless explicitly opted out.
	cfg.Insecure = os.Getenv("OTEL_EXPORTER_OTLP_INSECURE") == "true"

	sampleRatio := 1.0
	if raw := os.Getenv("OTEL_TRACES_SAMPLER_ARG"); raw != "" {
		if parsed, err := strconv.ParseFloat(raw, 64); err == nil && parsed >= 0 && parsed <= 1 {
			sampleRatio = parsed
		}
	}

	return ProdConfig{
		Config:             cfg,
		EnableGzip:         true,
		ExportTimeout:      5 * time.Second,
		BatchTimeout:       2 * time.Second,
		MaxQueueSize:       2048,
		MaxExportBatchSize: 256,
		SampleRatio:        sampleRatio,
	}
}

// SetupProd initializes the OpenTelemetry SDK with production OTLP gRPC options
// (gzip compression, timeouts, retries, bounded batching, and parent-based sampling).
func SetupProd(ctx context.Context, cfg ProdConfig) (shutdown func(context.Context) error, err error) {
	var shutdownFuncs []func(context.Context) error

	shutdown = func(ctx context.Context) error {
		var errs []error
		for _, fn := range shutdownFuncs {
			if fnErr := fn(ctx); fnErr != nil {
				errs = append(errs, fnErr)
			}
		}
		return errors.Join(errs...)
	}

	res, resErr := resource.Merge(
		resource.Default(),
		resource.NewSchemaless(
			semconv.ServiceName(cfg.ServiceName),
			semconv.ServiceVersion(cfg.ServiceVersion),
			semconv.DeploymentEnvironment(cfg.Environment),
		),
	)
	if resErr != nil {
		return shutdown, fmt.Errorf("failed to create resource: %w", resErr)
	}

	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	tp, tpErr := initProdTracerProvider(ctx, cfg, res)
	if tpErr != nil {
		return shutdown, fmt.Errorf("failed to initialize production tracer provider: %w", tpErr)
	}
	otel.SetTracerProvider(tp)
	shutdownFuncs = append(shutdownFuncs, tp.Shutdown)

	mp, mpErr := initProdMeterProvider(ctx, cfg, res)
	if mpErr != nil {
		return shutdown, fmt.Errorf("failed to initialize production meter provider: %w", mpErr)
	}
	otel.SetMeterProvider(mp)
	shutdownFuncs = append(shutdownFuncs, mp.Shutdown)

	return shutdown, nil
}

func initProdTracerProvider(ctx context.Context, cfg ProdConfig, res *resource.Resource) (*sdktrace.TracerProvider, error) {
	opts := []otlptracegrpc.Option{
		otlptracegrpc.WithEndpoint(cfg.OTLPEndpoint),
		otlptracegrpc.WithTimeout(cfg.ExportTimeout),
		otlptracegrpc.WithRetry(otlptracegrpc.RetryConfig{
			Enabled:         true,
			InitialInterval: 1 * time.Second,
			MaxInterval:     10 * time.Second,
			MaxElapsedTime:  30 * time.Second,
		}),
	}
	if cfg.EnableGzip {
		opts = append(opts, otlptracegrpc.WithCompressor("gzip"))
	}
	if cfg.Insecure {
		opts = append(opts, otlptracegrpc.WithInsecure())
	} else {
		creds, err := buildTLSCredentials(cfg.Config)
		if err != nil {
			return nil, fmt.Errorf("configuring TLS credentials for tracer: %w", err)
		}
		opts = append(opts, otlptracegrpc.WithTLSCredentials(creds))
	}

	spanExporter, err := otlptracegrpc.New(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("creating OTLP gRPC trace exporter: %w", err)
	}

	sampler := sdktrace.ParentBased(sdktrace.TraceIDRatioBased(cfg.SampleRatio))

	return sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(
			spanExporter,
			sdktrace.WithMaxQueueSize(cfg.MaxQueueSize),
			sdktrace.WithMaxExportBatchSize(cfg.MaxExportBatchSize),
			sdktrace.WithBatchTimeout(cfg.BatchTimeout),
		),
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sampler),
	), nil
}

func initProdMeterProvider(ctx context.Context, cfg ProdConfig, res *resource.Resource) (*sdkmetric.MeterProvider, error) {
	opts := []otlpmetricgrpc.Option{
		otlpmetricgrpc.WithEndpoint(cfg.OTLPEndpoint),
		otlpmetricgrpc.WithTimeout(cfg.ExportTimeout),
		otlpmetricgrpc.WithRetry(otlpmetricgrpc.RetryConfig{
			Enabled:         true,
			InitialInterval: 1 * time.Second,
			MaxInterval:     10 * time.Second,
			MaxElapsedTime:  30 * time.Second,
		}),
	}
	if cfg.EnableGzip {
		opts = append(opts, otlpmetricgrpc.WithCompressor("gzip"))
	}
	if cfg.Insecure {
		opts = append(opts, otlpmetricgrpc.WithInsecure())
	} else {
		creds, err := buildTLSCredentials(cfg.Config)
		if err != nil {
			return nil, fmt.Errorf("configuring TLS credentials for meter: %w", err)
		}
		opts = append(opts, otlpmetricgrpc.WithTLSCredentials(creds))
	}

	metricExporter, err := otlpmetricgrpc.New(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("creating OTLP gRPC metric exporter: %w", err)
	}

	reader := sdkmetric.NewPeriodicReader(
		metricExporter,
		sdkmetric.WithInterval(cfg.MetricExportInterval),
	)

	return sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(res),
		sdkmetric.WithReader(reader),
	), nil
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
