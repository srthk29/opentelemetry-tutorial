package main

import (
	"context"
	"fmt"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"
	"github.com/sarthak/opentelemetry-tutorial/examples/watermill/consumer"
	"github.com/sarthak/opentelemetry-tutorial/examples/watermill/publisher"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

func initTracer() (*sdktrace.TracerProvider, error) {
	// Use stdout trace exporter with pretty printing to visually inspect the spans
	exporter, err := stdouttrace.New(stdouttrace.WithPrettyPrint())
	if err != nil {
		return nil, err
	}

	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSyncer(exporter),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	)
	otel.SetTracerProvider(tp)

	// Set standard W3C TraceContext propagator
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	return tp, nil
}

// simulatePipelineExecution simulates downstream pipeline execution steps
func simulatePipelineExecution(ctx context.Context, stageName string) {
	tr := otel.Tracer("pipeline-runner")
	ctx, span := tr.Start(ctx, fmt.Sprintf("Pipeline Stage: %s", stageName))
	defer span.End()

	sc := span.SpanContext()
	fmt.Printf("   -> Executing [%s] | TraceID: %s | SpanID: %s\n", stageName, sc.TraceID(), sc.SpanID())
	time.Sleep(50 * time.Millisecond)
}

func main() {
	tp, err := initTracer()
	if err != nil {
		panic(err)
	}
	defer func() { _ = tp.Shutdown(context.Background()) }()

	logger := watermill.NewStdLogger(false, false)
	pubSub := gochannel.NewGoChannel(gochannel.Config{}, logger)
	defer pubSub.Close()

	topic := "pipeline.events"
	tracer := otel.Tracer("orchestrator")

	// =========================================================================
	// Service 2 (Pipelines Consumer Service): Set up Router with Option A
	// =========================================================================
	router, err := message.NewRouter(message.RouterConfig{}, logger)
	if err != nil {
		panic(err)
	}
	defer router.Close()

	// Add Option A: OpenTelemetry Extraction Middleware
	router.AddMiddleware(consumer.TraceExtractionMiddleware(tracer))

	router.AddNoPublisherHandler(
		"pipeline_trigger_handler",
		topic,
		pubSub,
		func(msg *message.Message) error {
			// msg.Context() carries the extracted trace from the publisher
			ctx := msg.Context()
			sc := trace.SpanFromContext(ctx).SpanContext()

			fmt.Println("\n[Service 2 (Pipelines)] Received Watermill Message!")
			fmt.Printf("   Traceparent Header: %s\n", msg.Metadata.Get("traceparent"))
			fmt.Printf("   Current Span TraceID: %s | SpanID: %s\n", sc.TraceID(), sc.SpanID())

			// Run pipeline stages nested inside the propagated trace
			simulatePipelineExecution(ctx, "Data Preprocessing")
			simulatePipelineExecution(ctx, "Model Inference")
			simulatePipelineExecution(ctx, "Result Persistence")
			return nil
		},
	)

	routerCtx, cancelRouter := context.WithCancel(context.Background())
	defer cancelRouter()

	go func() {
		if err := router.Run(routerCtx); err != nil {
			fmt.Printf("Router stopped: %v\n", err)
		}
	}()

	<-router.Running()

	// =========================================================================
	// Service 1 (Publisher Service): Publish Event with Option A (Helper)
	// =========================================================================
	fmt.Println("\n[Service 1 (Publisher)] Initiating pipeline trigger...")
	rootCtx, rootSpan := tracer.Start(context.Background(), "service1.start_pipeline_job")
	rootSC := rootSpan.SpanContext()
	fmt.Printf("   Root TraceID: %s | Root SpanID: %s\n", rootSC.TraceID(), rootSC.SpanID())

	msg := message.NewMessage(watermill.NewUUID(), []byte(`{"job_id":"job-8812","model":"embedding-v2"}`))

	// Publish message using Option A
	if err := publisher.PublishWithTrace(rootCtx, pubSub, topic, msg); err != nil {
		panic(err)
	}
	rootSpan.End()

	// Allow consumer to finish processing before main exits
	time.Sleep(300 * time.Millisecond)
	fmt.Println("\nFinished pipeline event processing demo successfully.")
}
