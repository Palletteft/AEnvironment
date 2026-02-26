package tracing

import (
	"context"
	"envhub/tracing/interceptor"
	"envhub/tracing/interceptor/gintrace"
	"fmt"
	"io"
	"net/http"
	"time"

	"git.garena.com/shopee/platform/tracing"
	"github.com/IBM/sarama"
	"github.com/gin-gonic/gin"
	gormV2 "gorm.io/gorm"
)

type Tracer struct {
	tracer       tracing.Tracer
	closer       io.Closer
	samplingRate float64
}

type NoopTracer struct {
}

func (t *Tracer) Close() {
	if t != nil && t.closer != nil {
		_ = t.closer.Close()
	}
}

func (t *NoopTracer) Close() {}

func (t *Tracer) NewFuncSpan(ctx context.Context, depth int) (context.Context, func(hasError bool)) {
	return interceptor.NewFuncSpan(ctx, depth+1)
}

func (t *NoopTracer) NewFuncSpan(ctx context.Context, depth int) (context.Context, func(hasError bool)) {
	return ctx, func(hasError bool) {}
}

func (t *Tracer) TryStartSpan(ctx context.Context, name string, tagKeyValues ...any) (context.Context, func(hasError bool, tagKeyValues ...any)) {
	return interceptor.TryStartSpan(ctx, name, tagKeyValues...)
}

func (t *NoopTracer) TryStartSpan(ctx context.Context, name string, tagKeyValues ...any) (context.Context, func(hasError bool, tagKeyValues ...any)) {
	return ctx, func(hasError bool, tagKeyValues ...any) {}
}

func (t *Tracer) NewCustomSpan(ctx context.Context, name string, tagKeyValues ...any) (context.Context, func(hasError bool, tagKeyValues ...any)) {
	return interceptor.NewCustomSpan(ctx, name, t.samplingRate, tagKeyValues...)
}

func (t *NoopTracer) NewCustomSpan(ctx context.Context, name string, tagKeyValues ...any) (context.Context, func(hasError bool, tagKeyValues ...any)) {
	return ctx, func(hasError bool, tagKeyValues ...any) {}
}

func (t *Tracer) GinMiddlewareBefore(c *gin.Context) tracing.Span {
	return gintrace.Impl.Before(c)
}

func (t *Tracer) GinMiddlewareAfter(c *gin.Context, span tracing.Span) {
	if span == nil {
		return
	}

	gintrace.Impl.After(c, span)
}

func (t *NoopTracer) GinMiddlewareBefore(c *gin.Context) tracing.Span {
	return nil
}

func (t *NoopTracer) GinMiddlewareAfter(c *gin.Context, span tracing.Span) {}

func (t *Tracer) HandleBefore(r *http.Request) (interface{}, error) {
	return interceptor.ESHandleBefore(r)
}

func (t *NoopTracer) HandleBefore(r *http.Request) (interface{}, error) {
	return nil, nil
}

func (t *Tracer) HandleAfter(req *http.Request, resp *http.Response, p interface{}) error {
	// timeout cause resp to be nil
	if resp == nil {
		return nil
	}

	return interceptor.ESHandleAfter(req, resp, p)
}

func (t *NoopTracer) HandleAfter(req *http.Request, resp *http.Response, p interface{}) error {
	return nil
}

func (t *Tracer) GormV2InjectSpanContext(ctx context.Context) func(db *gormV2.DB) *gormV2.DB {
	return interceptor.GormV2InjectSpanContext(ctx)
}

func (t *NoopTracer) GormV2InjectSpanContext(ctx context.Context) func(db *gormV2.DB) *gormV2.DB {
	return func(db *gormV2.DB) *gormV2.DB {
		return db
	}
}

func (t *Tracer) GormV2StartSpan(scope *gormV2.DB, funcName string) {
	interceptor.GormV2StartSpan(scope, funcName)
}

func (t *NoopTracer) GormV2StartSpan(scope *gormV2.DB, funcName string) {
	return
}

func (t *Tracer) GormV2ReportSpan(scope *gormV2.DB) {
	interceptor.GormV2ReportSpan(scope)
}

func (t *NoopTracer) GormV2ReportSpan(scope *gormV2.DB) {
	return
}

func (t *Tracer) RedisInterceptor(ctx context.Context, depth int) func() {
	return interceptor.RedisInterceptor(ctx, depth+1)
}

func (t *NoopTracer) RedisInterceptor(ctx context.Context, depth int) func() {
	return func() {}
}

func (t *Tracer) KafkaWrapTracingHeader(ctx context.Context, hds map[string]string) {
	interceptor.KafkaWrapTracingHeader(ctx, hds)
}

func (t *NoopTracer) KafkaWrapTracingHeader(ctx context.Context, hds map[string]string) {
	return
}

func (t *Tracer) KafkaParseTracingHeader(ctx context.Context, headers []*sarama.RecordHeader) context.Context {
	return interceptor.KafkaParseTracingHeader(ctx, headers)
}

func (t *NoopTracer) KafkaParseTracingHeader(ctx context.Context, headers []*sarama.RecordHeader) context.Context {
	return ctx
}

func (t *Tracer) KafkaProducer(ctx context.Context, pm *sarama.ProducerMessage, startTime time.Time, err error) {
	interceptor.KafkaProducer(ctx, pm, startTime, err)
}

func (t *NoopTracer) KafkaProducer(ctx context.Context, pm *sarama.ProducerMessage, startTime time.Time, err error) {
	return
}

func (t *Tracer) KafkaConsumer(ctx context.Context, msg *sarama.ConsumerMessage) (context.Context, func(hasError bool, tagKeyValues ...any)) {
	return interceptor.KafkaConsumer(ctx, t.samplingRate, msg)
}

func (t *NoopTracer) KafkaConsumer(ctx context.Context, msg *sarama.ConsumerMessage) (context.Context, func(hasError bool, tagKeyValues ...any)) {
	return ctx, func(hasError bool, tagKeyValues ...any) {}
}

func WithTracer[T any](ctx context.Context, provider string, operationName string, operation string, operationDuration string, fn func(context.Context) (T, error), tags ...any) (T, error) {
	spanName := fmt.Sprintf("%s %s", provider, operation)

	spanCtx := tracing.GetSpanContext(ctx)
	var tracingCtx context.Context
	var reportFunc func(hasError bool, tagKeyValues ...any)

	// 如果没有 span context，强制创建一个根 span
	if spanCtx == nil {
		tracingCtx, reportFunc = NewCustomSpan(ctx, spanName, tags...)
	} else {
		tracingCtx, reportFunc = TryStartSpan(ctx, spanName, tags...)
	}

	start := time.Now()
	result, err := fn(tracingCtx)
	duration := time.Since(start)

	finalTags := []any{
		operationName, operation,
		operationDuration, duration.Milliseconds(),
	}
	finalTags = append(finalTags, tags...)

	reportFunc(err != nil, finalTags...)
	return result, err
}
