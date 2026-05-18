package constant

const (
	ConfigGroup            = "compass_llm"
	ConfigProject          = "llmadminplt"
	ConfigNameSpaceTest    = "compass_llm_test_default"
	ConfigNameSpaceLive    = "compass_llm_live_default"
	ConfigNameSpaceLiveish = "compass_llm_liveish_default"
	ConfigSecretTest       = "a020a1f66c69110d1a62a6a5c4d7cf6a736c909e172c23d0ed6e324f17963c7a"
	ConfigSecretLive       = "3752652bb4688b688c27f261c4b9526fb1f74233d4e71d42c0a71a5ac867dffb"
	ConfigSecretLiveish    = "3752652bb4688b688c27f261c4b9526fb1f74233d4e71d42c0a71a5ac867dffb"
)

const (
	HeaderAdaptRequestId         = "x-request-id" // 兼容通用的request id响应头，比如openai
	HeaderRequestId              = "x-compass-request-id"
	HeaderAuthorization          = "Authorization"
	HeaderContentType            = "Content-Type"
	HeaderUserIdentity           = "x-user-identity"
	GoogleHeaderAuthorization    = "x-goog-api-key"
	AnthropicHeaderAuthorization = "x-api-key"
	HeaderModel                  = "Model"
	HeaderServiceTier            = "Service-Tier"
	HeaderAISTenant              = "AIS-Tenant"
	ContextProject               = "project"
	ContextResponseMetadata      = "response_metadata"
)

const (
	DefaultLocalLogDir = "./log"
	DefaultLogDir      = "/data/log"
	DefaultLogFileName = "app.log"
	LogLevelInfo       = "INFO"
)
