package interceptor

import (
	"context"
	"envhub/tracing/interceptor/internal"

	"git.garena.com/shopee/platform/tracing"
)

func RedisInterceptor(ctx context.Context, depth int) func() {
	spanCtx := tracing.GetSpanContext(ctx)
	if spanCtx == nil || !tracing.IsSpanContextSampled(spanCtx) {
		return func() {}
	}

	ctx, span := tracing.StartSpan(ctx, redisSpanName(internal.CallerFuncName(depth+1)))

	return func() {
		redisReport(ctx, span)
	}
}

func redisReport(ctx context.Context, span tracing.Span) {
	if span == nil {
		return
	}

	// cacheTags := tracing.CacheClientSpanTags{
	// 	CacheType:        "",
	// 	PeerAddress:      "",
	// 	CacheLogicalName: "",
	// 	Cmd:              "",
	// 	Err:              nil,
	// 	RequestLength:    0,
	// 	ResponseLength:   0,
	// }

	internal.Report(ctx, span)
}

func redisSpanName(name string) string {
	return "Redis " + name
}
