package internal

import (
	"context"
	"envhub/constant"

	"envhub/tracing/interceptor/internal/spanconstant"

	"git.garena.com/shopee/platform/tracing"
)

const (
	internalSpanTagPrefix = "internal."
	podSpanTagPrefix      = "pod."
)

var ctxKeys = []string{
	constant.HeaderRequestId,
}

var podKeys = []spanconstant.PodSpanTagKey{
	spanconstant.PodIPKey,
}

// Inject injects the context values into the span.
func Inject(ctx context.Context, span tracing.Span) {
	if !tracing.IsSpanContextSampled(span.Context()) {
		return
	}

	keyValues := make([]interface{}, 0, 2*(len(ctxKeys)+len(podKeys)))

	for _, key := range ctxKeys {
		if value := ctx.Value(key); value != nil {
			keyValues = append(keyValues, internalSpanTagPrefix+key, value)
		}
	}

	for _, key := range podKeys {
		keyValues = append(keyValues, string(podSpanTagPrefix+key), GetPodEnv(key))
	}

	span.SetTags(keyValues...)
}

func Report(ctx context.Context, span tracing.Span, tagsList ...tracing.SpanTags) {
	if span == nil {
		return
	}

	for _, tags := range tagsList {
		tags.AddTo(span)
	}

	Inject(ctx, span)
	span.Finish()
}
