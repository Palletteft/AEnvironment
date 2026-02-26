package gintrace

import (
	"envhub/tracing/interceptor/internal/spanconstant"
	"fmt"

	"git.garena.com/shopee/platform/service-governance/viewercontext/attr"
	"git.garena.com/shopee/platform/tracing"
	"github.com/gin-gonic/gin"
)

const (
	defaultDebugQueryKey = "_show_debug_info"
)

// config contains the settings for instrumentation
type config struct {
	requestIDHeaderName  string
	sensitiveFields      []string
	spanNameFunc         SpanNameFunc
	spanContextOptFunc   SpanContextOptFunc
	viewerContextOptFunc ViewerContextOptFunc
}

// Option specifies instrumentation config options.
type Option interface {
	apply(*config)
}

type optionFunc func(c *config)

func (fn optionFunc) apply(c *config) {
	fn(c)
}

type SpanNameFunc func(ctx *gin.Context) string
type SpanContextOptFunc func(ctx *gin.Context) []tracing.SpanContextOption
type ViewerContextOptFunc func(ctx *gin.Context) []attr.AttrFunc

// WithRequestIDHeaderName specifies custom request id header key.
// If none are specified, default key `X-Request-Id` will be used

// WithSensitiveFields takes in a variadic parameter sensitiveFields and sets it in the config struct

// WithSpanNameFunc specifies a func for generation of custom span name.
// If none are specified, defaultSpanNameFunc will be used

// WithSpanContextOptionFunc specifies a func for generation of span context options
// which are used to generate new span context.

// WithViewerContextOptionFunc specifies a func for generation of viewer context options
// which are used to initialize new viewer context.

func apply(opts ...Option) config {
	c := config{
		requestIDHeaderName:  spanconstant.TraceRequestIDHeaderName,
		sensitiveFields:      nil,
		spanNameFunc:         defaultSpanNameFunc,
		spanContextOptFunc:   defaultSpanContextFunc,
		viewerContextOptFunc: nil,
	}
	for _, opt := range opts {
		opt.apply(&c)
	}
	return c
}

func defaultSpanNameFunc(c *gin.Context) string {
	return fmt.Sprintf("HTTP Server %v %v ", c.Request.Method, c.Request.URL.Path)
}

func defaultSpanContextFunc(c *gin.Context) []tracing.SpanContextOption {
	return []tracing.SpanContextOption{
		tracing.IsDebug(isDebugRequest(c)),
	}
}

func isDebugRequest(c *gin.Context) bool {
	// checks whether the request is a debug request to force sampling on Jaeger
	debugFlagVal := c.Query(defaultDebugQueryKey)
	return debugFlagVal == "1" || debugFlagVal == "2"
}
