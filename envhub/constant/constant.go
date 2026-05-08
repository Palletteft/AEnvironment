package constant

import "os"

const (
	ConfigGroup            = "compass_llm"
	ConfigProject          = "llmadminplt"
	ConfigNameSpaceTest    = "compass_llm_test_default"
	ConfigNameSpaceLive    = "compass_llm_live_default"
	ConfigNameSpaceLiveish = "compass_llm_liveish_default"
)

var (
	ConfigSecretTest    = os.Getenv("ENVHUB_CONFIG_SECRET_TEST")
	ConfigSecretLive    = os.Getenv("ENVHUB_CONFIG_SECRET_LIVE")
	ConfigSecretLiveish = os.Getenv("ENVHUB_CONFIG_SECRET_LIVEISH")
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
	LogFilePath  = "./log/app.log"
	LogLevelInfo = "INFO"
)
