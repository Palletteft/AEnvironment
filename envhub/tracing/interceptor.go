package tracing

import (
	"context"
	"net/http"
	"time"

	"git.garena.com/shopee/platform/tracing"
	"github.com/IBM/sarama"
	"github.com/gin-gonic/gin"
	gormV2 "gorm.io/gorm"
)

type Interceptor interface {
	Close()

	NewFuncSpan(ctx context.Context, depth int) (context.Context, func(hasError bool))
	TryStartSpan(ctx context.Context, name string, tagKeyValues ...any) (context.Context, func(hasError bool, tagKeyValues ...any))
	NewCustomSpan(ctx context.Context, name string, tagKeyValues ...any) (context.Context, func(hasError bool, tagKeyValues ...any))

	GinMiddlewareBefore(c *gin.Context) tracing.Span
	GinMiddlewareAfter(c *gin.Context, span tracing.Span)

	HandleBefore(r *http.Request) (interface{}, error)
	HandleAfter(req *http.Request, resp *http.Response, p interface{}) error

	GormV2InjectSpanContext(ctx context.Context) func(db *gormV2.DB) *gormV2.DB
	GormV2StartSpan(scope *gormV2.DB, funcName string)
	GormV2ReportSpan(scope *gormV2.DB)

	RedisInterceptor(ctx context.Context, depth int) func()

	KafkaWrapTracingHeader(ctx context.Context, hds map[string]string)
	KafkaParseTracingHeader(ctx context.Context, headers []*sarama.RecordHeader) context.Context
	KafkaProducer(ctx context.Context, pm *sarama.ProducerMessage, startTime time.Time, err error)
	KafkaConsumer(ctx context.Context, msg *sarama.ConsumerMessage) (context.Context, func(hasError bool, tagKeyValues ...any))
}

var tracer Interceptor

func GinMiddleware() gin.HandlerFunc {
	if tracer == nil {
		tracer = &NoopTracer{}
	}

	return func(c *gin.Context) {
		span := tracer.GinMiddlewareBefore(c)

		c.Next()

		tracer.GinMiddlewareAfter(c, span)
	}
}

func GormV2InjectTraceRequestID(ctx context.Context) func(db *gormV2.DB) *gormV2.DB {
	if tracer == nil {
		tracer = &NoopTracer{}
	}

	return tracer.GormV2InjectSpanContext(ctx)
}

func GormV2StartSpan(scope *gormV2.DB, funcName string) {
	if tracer == nil {
		tracer = &NoopTracer{}
	}

	tracer.GormV2StartSpan(scope, funcName)
}

func GormV2ReportSpan(scope *gormV2.DB) {
	if tracer == nil {
		tracer = &NoopTracer{}
	}

	tracer.GormV2ReportSpan(scope)
}
