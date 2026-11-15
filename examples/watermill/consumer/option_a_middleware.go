package consumer

import (
	"github.com/ThreeDotsLabs/watermill/message"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"
)

// TraceExtractionMiddleware creates a Watermill Router middleware that extracts
// OpenTelemetry trace context from incoming message metadata and starts a Consumer span.
//
// The newly created span context is attached to the message via msg.SetContext(ctx),
// so subsequent handlers and triggered pipeline stages can access it through msg.Context().
func TraceExtractionMiddleware(tracer trace.Tracer) message.HandlerMiddleware {
	if tracer == nil {
		tracer = otel.Tracer("watermill-consumer-router")
	}

	return func(next message.HandlerFunc) message.HandlerFunc {
		return func(msg *message.Message) ([]*message.Message, error) {
			// 1. Extract parent trace context from incoming message metadata
			parentCtx := ExtractTraceContext(msg)

			// 2. Start a Consumer span parented to the extracted trace
			ctx, span := tracer.Start(parentCtx, "pipeline.event.process",
				trace.WithSpanKind(trace.SpanKindConsumer),
				trace.WithAttributes(
					semconv.MessagingSystemKey.String("watermill"),
					semconv.MessagingOperationTypeKey.String("process"),
					attribute.String("messaging.message.id", msg.UUID),
				),
			)
			defer span.End()

			// 3. Attach span context back into the message
			msg.SetContext(ctx)

			// 4. Execute downstream handler (which triggers the pipeline)
			outgoingMessages, err := next(msg)
			if err != nil {
				span.RecordError(err)
				span.SetStatus(codes.Error, err.Error())
			}

			return outgoingMessages, err
		}
	}
}
