package constants

const HeaderEnvInstanceID = "AEnvCore-EnvInstance-ID"

const HeaderMCPServerURL = "AEnvCore-MCPProxy-URL"

// Config center identifiers
const (
	ConfigGroup   = "compass_llm"
	ConfigProject = "llmadminplt"
)

// ConfigEnvNamespaces maps environment name to [namespace, secret].
// Populated via command-line flags or defaults.
var ConfigEnvNamespaces = map[string][2]string{
	"dev":     {"aenv_test_default", "a020a1f66c69110d1a62a6a5c4d7cf6a736c909e172c23d0ed6e324f17963c7a"},
	"test":    {"aenv_test_default", "a020a1f66c69110d1a62a6a5c4d7cf6a736c909e172c23d0ed6e324f17963c7a"},
	"liveish": {"aenv_liveish_default", "3752652bb4688b688c27f261c4b9526fb1f74233d4e71d42c0a71a5ac867dffb"},
	"live":    {"aenv_live_default", "3752652bb4688b688c27f261c4b9526fb1f74233d4e71d42c0a71a5ac867dffb"},
}
