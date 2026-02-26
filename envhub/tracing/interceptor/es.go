package interceptor

import (
	"fmt"
	"envhub/tracing/interceptor/internal"
	"net/http"
	"strings"

	"git.garena.com/shopee/platform/tracing"
)

const (
	EsPathBulk          = "/_bulk"
	EsPathMSearch       = "/_msearch"
	EsPathMGet          = "/_mget"
	EsPathUpdate        = "/_update"
	EsPathCreate        = "/_create"
	EsPathSearch        = "/_search"
	EsPathCount         = "/_count"
	EsPathExplain       = "/_explain"
	EsPathUpdateByQuery = "/_update_by_query"
	EsPathDeleteByQuery = "/_delete_by_query"
	EsPathDoc           = "/_doc"
	EsPathAll           = "/_all"
	EsPathValidate      = "/_validate/query"
	EsPathSearchShards  = "/_search_shards"
)

func ESHandleBefore(r *http.Request) (interface{}, error) {
	spanCtx := tracing.GetSpanContext(r.Context())
	if spanCtx == nil || !tracing.IsSpanContextSampled(spanCtx) {
		return nil, nil
	}

	ctx, span := tracing.StartSpan(r.Context(), esRequestSpanName(r))

	r.WithContext(ctx)

	return span, nil
}

func ESHandleAfter(req *http.Request, resp *http.Response, p interface{}) error {
	if span, ok := p.(tracing.Span); ok && span != nil {
		httpTags := tracing.HTTPClientSpanTags{
			URL:                req.URL.Path,
			Method:             req.Method,
			StatusCode:         resp.StatusCode,
			Err:                nil,
			RequestBodyLength:  int(req.ContentLength),
			ResponseBodyLength: int(resp.ContentLength),
		}

		internal.Report(req.Context(), span, httpTags)

		return nil
	}
	return nil
}

func extractOperation(path string) string {
	switch {
	case strings.Contains(path, EsPathBulk):
		return EsPathBulk
	case strings.Contains(path, EsPathMSearch):
		return EsPathMSearch
	case strings.Contains(path, EsPathMGet):
		return EsPathMGet
	case strings.Contains(path, EsPathUpdate):
		return EsPathUpdate
	case strings.Contains(path, EsPathCreate):
		return EsPathCreate
	case strings.Contains(path, EsPathSearch):
		return EsPathSearch
	case strings.Contains(path, EsPathCount):
		return EsPathCount
	case strings.Contains(path, EsPathExplain):
		return EsPathExplain
	case strings.Contains(path, EsPathUpdateByQuery):
		return EsPathUpdateByQuery
	case strings.Contains(path, EsPathDeleteByQuery):
		return EsPathDeleteByQuery
	case strings.Contains(path, EsPathDoc):
		return EsPathDoc
	case strings.Contains(path, EsPathAll):
		return EsPathAll
	case strings.Contains(path, EsPathValidate):
		return EsPathValidate
	case strings.Contains(path, EsPathSearchShards):
		return EsPathSearchShards
	default:
		return "unknown"
	}
}

func esRequestSpanName(r *http.Request) string {
	return fmt.Sprintf("ES %s %s", r.Method, extractOperation(r.URL.Path))
}
