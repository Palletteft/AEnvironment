package interceptor

import (
	"context"
	"errors"
	"envhub/tracing/interceptor/internal"
	"envhub/tracing/interceptor/internal/spanconstant"

	"git.garena.com/shopee/platform/tracing"
	gormV2 "gorm.io/gorm"
)

func GormV2InjectSpanContext(ctx context.Context) func(db *gormV2.DB) *gormV2.DB {
	return func(db *gormV2.DB) *gormV2.DB {
		spanCtx := tracing.GetSpanContext(ctx)
		if spanCtx == nil {
			return db
		}

		return db.InstanceSet(spanconstant.GormSpanContextKey, spanCtx)
	}
}

func GormV2StartSpan(scope *gormV2.DB, funcName string) {
	if spanContext, exist := scope.InstanceGet(spanconstant.GormSpanContextKey); exist {
		if spanCtx, ok := spanContext.(tracing.SpanContext); ok && tracing.IsSpanContextSampled(spanCtx) {
			ctx := scope.Statement.Context
			if ctx == nil {
				ctx = context.Background()
			}
			_, span := tracing.StartSpan(tracing.WithSpanContext(ctx, spanCtx), dbRequestSpanName(funcName))
			scope.InstanceSet(spanconstant.GormSpanKey, span)
		}
	}
}

func GormV2ReportSpan(scope *gormV2.DB) {
	if spanVal, exist := scope.InstanceGet(spanconstant.GormSpanKey); exist {
		if span, ok := spanVal.(tracing.Span); ok {
			if scope.Error != nil && !errors.Is(scope.Error, gormV2.ErrRecordNotFound) {
				tracing.Error.Set(span, true)
			}
			ctx := scope.Statement.Context
			if ctx == nil {
				ctx = context.Background()
			}
			internal.Report(ctx, span)
		}
	}
}

func dbRequestSpanName(funcName string) string {
	return "DB " + funcName
}
