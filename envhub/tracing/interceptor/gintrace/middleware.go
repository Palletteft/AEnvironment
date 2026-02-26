package gintrace

import (
	log "envhub/logger"
	"envhub/tracing/interceptor/internal"
	"envhub/tracing/interceptor/internal/spanconstant"

	"git.garena.com/shopee/platform/tracing"
	"git.garena.com/shopee/platform/tracing/propagation/textmap"
	"github.com/gin-gonic/gin"
)

var Impl *Trace

type Trace struct {
	cfg       config
	extractor textmap.Extractor
	generator tracing.SpanContextGenerator
}

func Init(generator tracing.SpanContextGenerator, opts ...Option) {
	cfg := apply(opts...)
	extractor := textmap.NewExtractor(textmap.RequestIDHeaderName(cfg.requestIDHeaderName))

	Impl = &Trace{
		cfg:       cfg,
		extractor: extractor,
		generator: generator,
	}
}

func (t *Trace) Before(c *gin.Context) tracing.Span {
	savedCtx := c.Request.Context()

	ctx, err := t.extractor.Extract(savedCtx, c.Request.Header)
	if err != nil {
		log.WithCtx(ctx).Errorf("extract data from request header, err=[%v]", err)
	}

	ctx, span := tracing.StartSpan(ctx, t.cfg.spanNameFunc(c),
		tracing.CustomSpanContextGenerator(t.generator),
		tracing.CustomSpanContextOpts(func() []tracing.SpanContextOption {
			if t.cfg.spanContextOptFunc != nil {
				return t.cfg.spanContextOptFunc(c)
			}
			return nil
		}()))

	c.Request = c.Request.WithContext(ctx)
	c.Header(t.cfg.requestIDHeaderName, span.Context().String())

	return span
}

func (t *Trace) After(c *gin.Context, span tracing.Span) {
	if tracing.IsSpanContextDebug(span.Context()) {
		addReqToSpan(c, span)
	}

	report(c, span)
}

func report(c *gin.Context, span tracing.Span) {
	if span == nil {
		return
	}

	httpTags := tracing.HTTPServerSpanTags{
		URL:                c.Request.URL.Path,
		ClientIP:           internal.GetRequestIP(c),
		StatusCode:         c.Writer.Status(),
		UserAgent:          c.Request.UserAgent(),
		RequestBodyLength:  int(c.Request.ContentLength),
		ResponseBodyLength: c.Writer.Size(),
	}

	internal.Report(c, span, httpTags)
}

func addReqToSpan(c *gin.Context, span tracing.Span) {
	reqBody, err := internal.GinRequestBody(c)
	if err != nil {
		log.WithCtx(c).Errorf("get request body error, err=[%v]", err)
	} else if len(reqBody) > 0 {
		span.LogFields(spanconstant.KeyRequest, string(reqBody))
	}
}
