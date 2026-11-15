package consumer

import (
	"context"

	"github.com/ThreeDotsLabs/watermill/message"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"
)

// PipelineHandlerFunc defines a processing function that accepts an extracted trace context.
type PipelineHandlerFunc func(ctx context.Context, msg *message.Message) error

// ConsumeDirectly reads messages directly from a Watermill Subscriber channel (without Router),
// extracts the propagated OpenTelemetry trace context from each message's metadata, and runs
// the handler inside a Consumer span.
func ConsumeDirectly(ctx context.Context, sub message.Subscriber, topic string, handler PipelineHandlerFunc) error {
	messages, err := sub.Subscribe(ctx, topic)
	if err != nil {
		return err
	}

	tracer := otel.Tracer("watermill-consumer-direct")

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()

		case msg, ok := <-messages:
			if !ok {
				return nil // Channel closed
			}

			// Process message inside extracted trace context
			processMessage(ctx, tracer, msg, handler)
		}
	}
}

func processMessage(parentCtx context.Context, tracer trace.Tracer, msg *message.Message, handler PipelineHandlerFunc) {
	// 1. Extract parent trace context from message metadata
	extractedCtx := ExtractTraceContextFromBase(parentCtx, msg)

	// 2. Start a Consumer span parented to the extracted trace
	ctx, span := tracer.Start(extractedCtx, "pipeline.event.process_direct",
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			semconv.MessagingSystemKey.String("watermill"),
			semconv.MessagingOperationTypeKey.String("process"),
			attribute.String("messaging.message.id", msg.UUID),
		),
	)
	defer span.End()

	// 3. Trigger the pipeline handler with the traced context
	if err := handler(ctx, msg); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		msg.Nack()
		return
	}

	msg.Ack()
}
