package routes

import (
	"net/http"

	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/config"
	"github.com/hugoschool/area/backend/connectors"
	"github.com/hugoschool/area/backend/providers"
	"github.com/hugoschool/area/backend/workflow"
)

// Dependencies are the explicit runtime dependencies of the HTTP routes.
type Dependencies struct {
	DB        *gorm.DB
	Config    config.Config
	Registry  *providers.Registry
	Workflows *workflow.Service
}

func NewWorkflowService(db *gorm.DB, registry *providers.Registry, cfg config.Config, sync bool) *workflow.Service {
	catalog := workflow.NewCatalog()
	runtime := connectors.NewRuntime(connectors.Dependencies{
		DB:                       db,
		Providers:                registry,
		GitHubAPIBaseURL:         cfg.Connectors.GitHubAPIBaseURL,
		GoogleGmailAPIBaseURL:    cfg.Connectors.GoogleGmailAPIBaseURL,
		GoogleCalendarAPIBaseURL: cfg.Connectors.GoogleCalendarAPIBaseURL,
		GooglePollInterval:       cfg.Connectors.GooglePollInterval,
		DiscordAPIBaseURL:        cfg.Connectors.DiscordAPIBaseURL,
		DiscordGatewayURL:        cfg.Connectors.DiscordGatewayURL,
		DiscordBotToken:          cfg.Connectors.DiscordBotToken,
		AllowPrivateTargets:      cfg.Connectors.AllowPrivateTargets,
	})
	if err := connectors.Register(catalog, runtime); err != nil {
		panic(err)
	}
	return workflow.NewService(db, catalog, workflow.Options{
		Sync:          sync,
		PublicBaseURL: cfg.Auth.PublicBaseURL,
		FeedFetcher:   runtime.FetchFeed,
	})
}

func RegisterRoutes(router gin.IRouter, deps Dependencies) {
	if deps.DB == nil || deps.Registry == nil || deps.Workflows == nil {
		panic("routes: DB, registry and workflow service are required")
	}

	registry := deps.Registry
	jwtSecret := deps.Config.Auth.JWTSecret
	auth := AuthMiddleware(deps.DB, jwtSecret)
	oauthHandler := NewOAuthHandler(registry, deps.DB, deps.Config)
	authHandler := NewAuthHandler(registry, deps.DB, deps.Config)

	// System
	router.GET("/ping", PingHandler)
	router.GET("/health", HealthHandler(deps.DB))
	router.GET("/version", VersionHandler)

	// Auth
	router.POST("/login", LoginHandler(deps.DB, jwtSecret))
	router.POST("/register", RegisterHandler(deps.DB, jwtSecret))
	router.GET("/auth/providers", authHandler.Providers)
	router.GET("/auth/providers/:provider/login", authHandler.Login)
	router.POST("/auth/providers/:provider/login", authHandler.LoginRequest)
	router.POST("/auth/providers/:provider/link", auth, authHandler.Link)
	router.GET("/auth/providers/:provider/callback", authHandler.Callback)
	router.POST("/auth/exchange", AuthExchangeHandler(deps.DB, jwtSecret))

	// Users
	router.GET("/users/me", auth, MeHandler)
	router.GET("/users/me/providers", auth, UserProvidersHandler(deps.DB, registry))
	router.DELETE("/users/me/providers/:provider", auth, UserProviderUnlinkHandler(deps.DB, deps.Workflows))

	// Providers
	router.GET("/providers", ProvidersHandler(registry))
	router.GET("/providers/:provider/callback", oauthHandler.Callback)
	router.POST("/providers/:provider/link", auth, oauthHandler.Link)
	router.POST("/providers/:provider/install", auth, oauthHandler.Install)

	// Catalog
	router.GET("/catalog", CatalogHandler(registry, deps.Workflows.Catalog()))

	// Workflows
	router.GET("/workflows", auth, ListWorkflowsHandler(deps.Workflows))
	router.POST("/workflows", auth, CreateWorkflowHandler(deps.Workflows))
	router.DELETE("/workflows/:id", auth, DeleteWorkflowHandler(deps.Workflows))
	router.GET("/workflows/:id", auth, GetWorkflowHandler(deps.Workflows))
	router.PATCH("/workflows/:id", auth, PatchWorkflowHandler(deps.Workflows))
	router.PUT("/workflows/:id", auth, ReplaceWorkflowHandler(deps.Workflows))

	// Runs
	router.GET("/workflows/:id/runs", auth, ListRunsHandler(deps.Workflows))
	router.POST("/workflows/:id/runs", auth, ManualRunHandler(deps.Workflows))
	router.GET("/workflows/:id/runs/:runId", auth, GetRunHandler(deps.Workflows))

	// Administration
	adminRoutes := router.Group("/admin", auth, AdminMiddleware())
	adminRoutes.GET("/users", AdminListUsersHandler(deps.DB))
	adminRoutes.GET("/users/:id", AdminGetUserHandler(deps.DB, registry))
	adminRoutes.PATCH("/users/:id", AdminSetUserDisabledHandler(deps.DB))
	adminRoutes.GET("/users/:id/workflows", AdminListUserWorkflowsHandler(deps.DB, deps.Workflows))
	adminRoutes.GET("/users/:id/workflows/:workflowId", AdminGetUserWorkflowHandler(deps.DB, deps.Workflows))
	adminRoutes.GET("/users/:id/workflows/:workflowId/runs", AdminListUserRunsHandler(deps.DB, deps.Workflows))
	adminRoutes.GET("/users/:id/workflows/:workflowId/runs/:runId", AdminGetUserRunHandler(deps.DB, deps.Workflows))
	adminRoutes.GET("/services", AdminListServicesHandler(deps.DB, registry))
	adminRoutes.GET("/services/:service", AdminGetServiceHandler(deps.DB, registry))
	adminRoutes.PATCH("/services/:service", AdminSetServiceDisabledHandler(deps.DB, registry))
	adminRoutes.GET("/audit-logs", AdminListAuditLogsHandler(deps.DB))

	// Webhooks
	router.POST("/providers/:provider/webhooks/:token", ProviderWebhookHandler(deps.Workflows))
	router.POST("/webhooks/:token", WebhookHandler(deps.Workflows))
}

func RegisterDocs(router gin.IRouter) {
	swaggerHandler := ginSwagger.WrapHandler(swaggerFiles.Handler)

	router.GET("/docs", func(c *gin.Context) {
		c.Redirect(http.StatusMovedPermanently, "/docs/index.html")
	})
	router.GET("/docs/*any", swaggerHandler)
}
