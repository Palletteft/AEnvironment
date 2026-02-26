package interceptor

import (
	"context"
	"envhub/tracing/interceptor/internal"
	"envhub/utils/common"

	"git.garena.com/shopee/platform/tracing"
)

func NewFuncSpan(ctx context.Context, depth int) (context.Context, func(hasError bool)) {
	spanCtx := tracing.GetSpanContext(ctx)
	if spanCtx == nil || !tracing.IsSpanContextSampled(spanCtx) {
		return ctx, func(hasError bool) {}
	}

	ctx, span := tracing.StartSpan(ctx, internal.CallerName(depth+1))

	return ctx, func(hasError bool) {
		if hasError {
			tracing.Error.Set(span, true)
		}

		internal.Report(ctx, span)
	}
}

func TryStartSpan(ctx context.Context, name string, tagKeyValues ...any) (context.Context, func(hasError bool, tagKeyValues ...any)) {
	var (
		spanCtx = tracing.GetSpanContext(ctx)
		span    tracing.Span
	)

	if spanCtx == nil || !tracing.IsSpanContextSampled(spanCtx) {
		return ctx, func(hasError bool, tagKeyValues ...any) {}
	}

	ctx, span = tracing.StartSpan(ctx, name)
	span.SetTags(tagKeyValues...)

	return ctx, func(hasError bool, tagKeyValues ...any) {
		if hasError {
			tracing.Error.Set(span, true)
		}

		span.SetTags(tagKeyValues...)
		internal.Report(ctx, span)
	}
}

func NewCustomSpan(ctx context.Context, name string, samplingRate float64, tagKeyValues ...any) (context.Context, func(hasError bool, tagKeyValues ...any)) {
	var (
		spanCtx = tracing.GetSpanContext(ctx)
		span    tracing.Span
	)

	if spanCtx != nil {
		if tracing.IsSpanContextSampled(spanCtx) {
			ctx, span = tracing.StartSpan(ctx, name)
		} else {
			return ctx, func(hasError bool, tagKeyValues ...any) {}
		}
	} else {
		ctx, span = tracing.StartSpan(ctx, name,
			tracing.CustomSpanContextGenerator(tracing.NewSpanContextGenerator(common.GetServiceName(), tracing.WithSampler(tracing.NewProbabilisticSampler(samplingRate)))),
		)
	}

	span.SetTags(tagKeyValues...)

	return ctx, func(hasError bool, tagKeyValues ...any) {
		if hasError {
			tracing.Error.Set(span, true)
		}

		span.SetTags(tagKeyValues...)
		internal.Report(ctx, span)
	}
}
