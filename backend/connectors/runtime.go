package connectors

import (
	"net/http"

	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/providers"
)

// Dependencies are the explicit runtime dependencies of the built-in connectors.
type Dependencies struct {
	DB                  *gorm.DB
	Providers           *providers.Registry
	GitHubAPIBaseURL    string
	DiscordAPIBaseURL   string
	DiscordGatewayURL   string
	DiscordBotToken     string
	AllowPrivateTargets bool
}

// Runtime holds the configured dependencies and outbound HTTP client used by
// connector handlers.
type Runtime struct {
	db                  *gorm.DB
	providers           *providers.Registry
	githubAPIBaseURL    string
	discordAPIBase      string
	discordGateway      string
	discordBot          string
	allowPrivateTargets bool
	client              *http.Client
}

// NewRuntime builds a connector runtime with an outbound client configured for
// the requested SSRF policy.
func NewRuntime(deps Dependencies) *Runtime {
	return &Runtime{
		db:                  deps.DB,
		providers:           deps.Providers,
		githubAPIBaseURL:    deps.GitHubAPIBaseURL,
		discordAPIBase:      deps.DiscordAPIBaseURL,
		discordGateway:      deps.DiscordGatewayURL,
		discordBot:          deps.DiscordBotToken,
		allowPrivateTargets: deps.AllowPrivateTargets,
		client:              newOutboundClient(deps.AllowPrivateTargets),
	}
}
