package consumer

import (
	"context"

	"github.com/ThreeDotsLabs/watermill/message"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

// ExtractTraceContext extracts the OpenTelemetry trace context from a Watermill message's
// Metadata and returns the resultant context.Context.
//
// It uses msg.Context() as the base context, preserving any existing timeouts, cancellations,
// or context values already present on the message.
func ExtractTraceContext(msg *message.Message) context.Context {
	if msg == nil {
		return context.Background()
	}

	baseCtx := msg.Context()
	if baseCtx == nil {
		baseCtx = context.Background()
	}

	if len(msg.Metadata) == 0 {
		return baseCtx
	}

	return otel.GetTextMapPropagator().Extract(baseCtx, propagation.MapCarrier(msg.Metadata))
}

// ExtractTraceContextFromBase extracts trace context using an explicitly provided base context.
func ExtractTraceContextFromBase(ctx context.Context, msg *message.Message) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if msg == nil || len(msg.Metadata) == 0 {
		return ctx
	}

	return otel.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier(msg.Metadata))
}
