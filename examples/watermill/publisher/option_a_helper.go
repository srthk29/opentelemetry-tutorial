package publisher

import (
	"context"

	"github.com/ThreeDotsLabs/watermill/message"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"
)

// PublishWithTrace publishes a Watermill message while injecting the current OpenTelemetry
// trace context into msg.Metadata using W3C TraceContext headers ("traceparent").
//
// It starts a producer span according to OpenTelemetry messaging semantic conventions.
func PublishWithTrace(ctx context.Context, pub message.Publisher, topic string, msg *message.Message) error {
	tr := otel.Tracer("watermill-publisher")

	// 1. Start a Producer span
	ctx, span := tr.Start(ctx, topic+" publish",
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(
			semconv.MessagingSystemKey.String("watermill"),
			semconv.MessagingDestinationName(topic),
			semconv.MessagingOperationTypeKey.String("publish"),
		),
	)
	defer span.End()

	// 2. Ensure message metadata map is allocated to prevent panic when setting headers
	if msg.Metadata == nil {
		msg.Metadata = make(message.Metadata)
	}

	// 3. Inject trace context into message metadata.
	// Note: Watermill's message.Metadata has underlying type map[string]string,
	// so it can be cast directly to propagation.MapCarrier.
	otel.GetTextMapPropagator().Inject(ctx, propagation.MapCarrier(msg.Metadata))

	// 4. Update the in-memory message context so downstream callers or plugins have it
	msg.SetContext(ctx)

	// 5. Publish to the broker
	if err := pub.Publish(topic, msg); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return err
	}

	return nil
}
