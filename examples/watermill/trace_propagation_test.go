package main_test

import (
	"context"
	"testing"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"
	"github.com/sarthak/opentelemetry-tutorial/examples/watermill/consumer"
	"github.com/sarthak/opentelemetry-tutorial/examples/watermill/publisher"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

func initTracing(t *testing.T) *sdktrace.TracerProvider {
	tp := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.AlwaysSample()))
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))
	return tp
}

func TestPublisherOptionA_ConsumerOptionA_Router(t *testing.T) {
	tp := initTracing(t)
	defer tp.Shutdown(context.Background())

	logger := watermill.NopLogger{}
	pubSub := gochannel.NewGoChannel(gochannel.Config{}, logger)
	defer pubSub.Close()

	topic := "pipeline.trigger.option_a"
	tracer := otel.Tracer("test")

	// Start root span in Service 1
	rootCtx, rootSpan := tracer.Start(context.Background(), "service1.trigger_pipeline")
	expectedTraceID := rootSpan.SpanContext().TraceID().String()
	rootSpan.End()

	router, err := message.NewRouter(message.RouterConfig{}, logger)
	if err != nil {
		t.Fatalf("failed to create router: %v", err)
	}
	defer router.Close()

	// Attach Option A Consumer Middleware
	router.AddMiddleware(consumer.TraceExtractionMiddleware(tracer))

	received := make(chan string, 1)

	router.AddNoPublisherHandler(
		"test_pipeline_handler",
		topic,
		pubSub,
		func(msg *message.Message) error {
			// Extract trace ID inside handler
			handlerSpan := trace.SpanFromContext(msg.Context())
			receivedTraceID := handlerSpan.SpanContext().TraceID().String()
			received <- receivedTraceID
			return nil
		},
	)

	routerCtx, cancelRouter := context.WithCancel(context.Background())
	defer cancelRouter()

	go func() {
		_ = router.Run(routerCtx)
	}()

	select {
	case <-router.Running():
	case <-time.After(time.Second):
		t.Fatal("router failed to start in time")
	}

	// Publish using Option A (Helper function)
	msg := message.NewMessage(watermill.NewUUID(), []byte(`{"pipeline_id": "pl-101"}`))
	err = publisher.PublishWithTrace(rootCtx, pubSub, topic, msg)
	if err != nil {
		t.Fatalf("failed to publish: %v", err)
	}

	select {
	case gotTraceID := <-received:
		if gotTraceID != expectedTraceID {
			t.Errorf("trace ID mismatch: expected %s, got %s", expectedTraceID, gotTraceID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for message consumption")
	}
}

func TestPublisherOptionB_ConsumerOptionB_Direct(t *testing.T) {
	tp := initTracing(t)
	defer tp.Shutdown(context.Background())

	logger := watermill.NopLogger{}
	pubSub := gochannel.NewGoChannel(gochannel.Config{}, logger)
	defer pubSub.Close()

	topic := "pipeline.trigger.option_b"
	tracer := otel.Tracer("test")

	// Start root span in Service 1
	rootCtx, rootSpan := tracer.Start(context.Background(), "service1.batch_trigger")
	expectedTraceID := rootSpan.SpanContext().TraceID().String()
	rootSpan.End()

	// Decorate publisher with Option B (Decorator)
	tracedPub := publisher.NewTracedPublisher(pubSub)

	received := make(chan string, 1)
	directCtx, cancelDirect := context.WithCancel(context.Background())
	defer cancelDirect()

	// Run Option B Consumer (Direct Channel) in background
	go func() {
		_ = consumer.ConsumeDirectly(directCtx, pubSub, topic, func(ctx context.Context, msg *message.Message) error {
			handlerSpan := trace.SpanFromContext(ctx)
			receivedTraceID := handlerSpan.SpanContext().TraceID().String()
			received <- receivedTraceID
			return nil
		})
	}()

	// Wait briefly for subscription readiness
	time.Sleep(50 * time.Millisecond)

	msg := message.NewMessage(watermill.NewUUID(), []byte(`{"pipeline_id": "pl-202"}`))
	msg.SetContext(rootCtx)

	err := tracedPub.Publish(topic, msg)
	if err != nil {
		t.Fatalf("failed to publish via decorator: %v", err)
	}

	select {
	case gotTraceID := <-received:
		if gotTraceID != expectedTraceID {
			t.Errorf("trace ID mismatch: expected %s, got %s", expectedTraceID, gotTraceID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for direct message consumption")
	}
}

func TestExtractTraceContext(t *testing.T) {
	tp := initTracing(t)
	defer tp.Shutdown(context.Background())

	tracer := otel.Tracer("test")
	ctx, span := tracer.Start(context.Background(), "test.publish")
	expectedTraceID := span.SpanContext().TraceID().String()
	span.End()

	msg := message.NewMessage(watermill.NewUUID(), []byte("payload"))
	otel.GetTextMapPropagator().Inject(ctx, propagation.MapCarrier(msg.Metadata))

	// Test ExtractTraceContext
	extractedCtx := consumer.ExtractTraceContext(msg)
	extractedSpan := trace.SpanFromContext(extractedCtx)

	if got := extractedSpan.SpanContext().TraceID().String(); got != expectedTraceID {
		t.Fatalf("expected trace ID %s, got %s", expectedTraceID, got)
	}

	// Test with nil/empty message
	if nilCtx := consumer.ExtractTraceContext(nil); nilCtx == nil {
		t.Fatal("expected non-nil context for nil message")
	}
}
