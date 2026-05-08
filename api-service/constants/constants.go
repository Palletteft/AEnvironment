package constants

import "os"

const HeaderEnvInstanceID = "AEnvCore-EnvInstance-ID"

const HeaderMCPServerURL = "AEnvCore-MCPProxy-URL"

// Config center identifiers
const (
	ConfigGroup   = "compass_llm"
	ConfigProject = "llmadminplt"
)

// ConfigEnvNamespaces maps environment name to [namespace, secret].
var ConfigEnvNamespaces = map[string][2]string{
	"dev":     {"compass_llm_test_default", os.Getenv("AENV_CONFIG_SECRET_TEST")},
	"test":    {"compass_llm_test_default", os.Getenv("AENV_CONFIG_SECRET_TEST")},
	"liveish": {"compass_llm_liveish_default", os.Getenv("AENV_CONFIG_SECRET_LIVEISH")},
	"live":    {"compass_llm_live_default", os.Getenv("AENV_CONFIG_SECRET_LIVE")},
}
