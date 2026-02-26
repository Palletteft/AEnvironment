package interceptor

import (
	"context"
	"envhub/tracing/interceptor/internal"
	"envhub/tracing/interceptor/internal/spanconstant"
	log "envhub/logger"
	"time"

	"git.garena.com/shopee/platform/tracing"
	"github.com/IBM/sarama"
)

func KafkaWrapTracingHeader(ctx context.Context, hds map[string]string) {
	if spanContext := tracing.GetSpanContext(ctx); spanContext != nil {
		hds[spanconstant.DefaultTracingHeader] = spanContext.String()
	}
}

func KafkaParseTracingHeader(ctx context.Context, headers []*sarama.RecordHeader) context.Context {
	parentSpanContextString := ""

	for _, h := range headers {
		if string(h.Key) == spanconstant.DefaultTracingHeader {
			parentSpanContextString = string(h.Value)
			break
		}
	}

	if parentSpanContextString == "" {
		return ctx
	}

	parentSpanContext, err := tracing.NewSpanContextFromString(parentSpanContextString)
	if err != nil {
		log.WithCtx(ctx).Errorf("failed to parse parent span context from kafka headers, err=[%v]", err)
	}

	return tracing.WithSpanContext(ctx, parentSpanContext)
}

func KafkaProducer(ctx context.Context, pm *sarama.ProducerMessage, startTime time.Time, err error) {
	spanCtx := tracing.GetSpanContext(ctx)
	if spanCtx == nil || !tracing.IsSpanContextSampled(spanCtx) {
		return
	}

	ctx, span := tracing.StartSpan(ctx, kafkaPublishSpanName(pm.Topic), tracing.CustomNewSpanOpts([]tracing.NewSpanOption{tracing.StartTime(startTime)}))

	tracing.KafkaProducerSpanTags{
		Destination:    pm.Topic,
		PayloadSize:    pm.Value.Length(),
		KafkaPartition: int(pm.Partition),
	}.AddTo(span)

	span.SetTags(
		spanconstant.MessagingKafkaOffset, pm.Offset,
	)

	if err != nil {
		tracing.Error.Set(span, true)
	}

	kafkaReport(ctx, span)
}

func KafkaConsumer(ctx context.Context, samplingRate float64, msg *sarama.ConsumerMessage) (context.Context, func(hasError bool, tagKeyValues ...any)) {
	ctx, reportFunc := NewCustomSpan(ctx, kafkaConsumeSpanName(msg.Topic), samplingRate,
		string(tracing.MessagingKafkaPartition), msg.Partition,
		spanconstant.MessagingKafkaOffset, msg.Offset)

	return ctx, reportFunc
}

func kafkaReport(ctx context.Context, span tracing.Span) {
	if span == nil {
		return
	}

	internal.Report(ctx, span)
}

func kafkaPublishSpanName(topic string) string {
	return "Kafka Publish " + topic
}

func kafkaConsumeSpanName(topic string) string {
	return "Kafka Consume " + topic
}
