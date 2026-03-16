package constants

const HeaderEnvInstanceID = "AEnvCore-EnvInstance-ID"

const HeaderMCPServerURL = "AEnvCore-MCPProxy-URL"

// Config center identifiers
const (
	ConfigGroup   = "compass_llm"
	ConfigProject = "llmadminplt"
)

// ConfigEnvNamespaces maps environment name to [namespace, secret].
var ConfigEnvNamespaces = map[string][2]string{
	"dev":     {"compass_llm_test_default", "a020a1f66c69110d1a62a6a5c4d7cf6a736c909e172c23d0ed6e324f17963c7a"},
	"test":    {"compass_llm_test_default", "a020a1f66c69110d1a62a6a5c4d7cf6a736c909e172c23d0ed6e324f17963c7a"},
	"liveish": {"compass_llm_liveish_default", "3752652bb4688b688c27f261c4b9526fb1f74233d4e71d42c0a71a5ac867dffb"},
	"live":    {"compass_llm_live_default", "3752652bb4688b688c27f261c4b9526fb1f74233d4e71d42c0a71a5ac867dffb"},
}
