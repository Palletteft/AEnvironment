package constants

const HeaderEnvInstanceID = "AEnvCore-EnvInstance-ID"

const HeaderMCPServerURL = "AEnvCore-MCPProxy-URL"

// Config center identifiers
const (
	ConfigGroup   = "compass_llm"
	ConfigProject = "aenv"
)

// ConfigEnvNamespaces maps environment name to [namespace, secret].
// Populated via command-line flags or defaults.
var ConfigEnvNamespaces = map[string][2]string{
	"dev":     {"aenv_test_default", ""},
	"test":    {"aenv_test_default", ""},
	"liveish": {"aenv_liveish_default", ""},
	"live":    {"aenv_live_default", ""},
}
