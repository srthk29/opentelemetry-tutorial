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

// TracedPublisher wraps any Watermill message.Publisher to transparently
// inject OpenTelemetry trace context into every message published.
type TracedPublisher struct {
	publisher message.Publisher
	tracer    trace.Tracer
}

// NewTracedPublisher creates a decorator wrapping the provided publisher.
func NewTracedPublisher(pub message.Publisher) *TracedPublisher {
	return &TracedPublisher{
		publisher: pub,
		tracer:    otel.Tracer("watermill-publisher"),
	}
}

// Publish implements message.Publisher. For each message, it:
// 1. Checks msg.Context()
// 2. Starts a Producer span
// 3. Injects trace context into msg.Metadata via propagation.MapCarrier
// 4. Forwards the call to the underlying publisher
func (p *TracedPublisher) Publish(topic string, messages ...*message.Message) error {
	spans := make([]trace.Span, 0, len(messages))

	for _, msg := range messages {
		ctx := msg.Context()
		if ctx == nil {
			ctx = context.Background()
		}

		ctx, span := p.tracer.Start(ctx, topic+" publish",
			trace.WithSpanKind(trace.SpanKindProducer),
			trace.WithAttributes(
				semconv.MessagingSystemKey.String("watermill"),
				semconv.MessagingDestinationName(topic),
				semconv.MessagingOperationTypeKey.String("publish"),
			),
		)
		spans = append(spans, span)

		if msg.Metadata == nil {
			msg.Metadata = make(message.Metadata)
		}

		otel.GetTextMapPropagator().Inject(ctx, propagation.MapCarrier(msg.Metadata))
		msg.SetContext(ctx)
	}

	err := p.publisher.Publish(topic, messages...)

	for _, span := range spans {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}

	return err
}

// Close closes the underlying message publisher.
func (p *TracedPublisher) Close() error {
	return p.publisher.Close()
}
