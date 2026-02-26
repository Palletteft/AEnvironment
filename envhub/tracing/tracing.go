package tracing

import (
	"context"

	"git.garena.com/shopee/platform/tracing"
)

// GlobalTracer returns the global tracer.

// SpanContext returns the span context from the context.
func SpanContext(ctx context.Context) tracing.SpanContext {
	return tracing.GetSpanContext(ctx)
}

// SetSpanContext sets the span context to the context.

// IsDebug returns whether the span context is debug.

// NewFuncSpan creates a new span for a function.
//
// The depth parameter is used to determine the span name of the function,
// For simplicity, the depth is 2, which means the span name is the caller of the function that calls NewFuncSpan.

// NewFuncSpanWithDepth creates a new span for a function with a custom depth.

// TryStartSpan creates a new span with a custom name.
// The tagKeyValues parameter is used to set tags for the span, in the format of key-value pairs, e.g. "key1", value1, "key2", value2.
//
// Start a new span and return the report function if there is span context in ctx and the span context is sampled.
// If no span context in ctx or the span context is not sampled, return a noop span.
func TryStartSpan(ctx context.Context, name string, tagKeyValues ...any) (context.Context, func(hasError bool, tagKeyValues ...any)) {
	if tracer == nil {
		tracer = &NoopTracer{}
	}

	return tracer.TryStartSpan(ctx, name, tagKeyValues...)
}

// NewCustomSpan creates a new span with a custom name.
// The tagKeyValues parameter is used to set tags for the span, in the format of key-value pairs, e.g. "key1", value1, "key2", value2.
//
// If no span context in ctx, create a root span with a new span context, otherwise create a child span and set the child span context to ctx.
// So if you want to parallelize the span, you should pass the same parent ctx and ignore the returned ctx.
//
// If the span context is not sampled, return a noop span.
func NewCustomSpan(ctx context.Context, name string, tagKeyValues ...any) (context.Context, func(hasError bool, tagKeyValues ...any)) {
	if tracer == nil {
		tracer = &NoopTracer{}
	}

	return tracer.NewCustomSpan(ctx, name, tagKeyValues...)
}
