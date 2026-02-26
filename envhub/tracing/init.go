package tracing

import (
	"envhub/tracing/interceptor/gintrace"
	"envhub/utils/common"
	"reflect"
	"sync"

	jt "git.garena.com/shopee/platform/jaeger-tracer"
	"git.garena.com/shopee/platform/tracing"
)

var ginOnce sync.Once

// const DefaultSamplingRate = 0.05
const DefaultSamplingRate = 1

func Init() {
	if reflect.TypeOf(tracer) == reflect.TypeOf(&Tracer{}) {
		return
	}

	ginOnce.Do(func() {
		gintrace.Init(newSpanContextGenerator(DefaultSamplingRate))
	})

	t, c := jt.NewJaegerTracer(common.GetServiceName())
	tracer = &Tracer{
		tracer:       t,
		closer:       c,
		samplingRate: DefaultSamplingRate,
	}

	tracing.SetGlobalTracer(t)
}

func newSpanContextGenerator(samplingRate float64) tracing.SpanContextGenerator {
	if samplingRate < 0 || samplingRate > 1 {
		return tracing.NewSpanContextGenerator(common.GetServiceName())
	}

	return tracing.NewSpanContextGenerator(common.GetServiceName(), tracing.WithSampler(customSampler(samplingRate)))
}

// customSampler is a temporary solution for replacing the default sampler
func customSampler(samplingRate float64) tracing.Sampler {
	return tracing.NewProbabilisticSampler(samplingRate)
}
