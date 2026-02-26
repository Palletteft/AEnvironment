package spanconstant

const (
	KeyRequest               = "request"
	TraceRequestIDHeaderName = "Trace-Request-Id"
	DefaultTracingHeader     = "TracingSpanContext"
	GormSpanContextKey       = "gorm-tracing:sc"
	GormSpanKey              = "gorm-tracing:span"
)

type PodSpanTagKey string

const (
	PodIPKey = PodSpanTagKey("ip")
)

const (
	MessagingKafkaOffset = "messaging.kafka_offset"
)
