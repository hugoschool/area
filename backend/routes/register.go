package routes

import (
	"net/http"
	"os"

	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"

	"github.com/hugoschool/area/backend/connectors"
	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/providers"
	"github.com/hugoschool/area/backend/workflow"
)

type routeOptions struct {
	workflows *workflow.Service
}

type Option func(*routeOptions)

func WithWorkflowService(service *workflow.Service) Option {
	return func(options *routeOptions) {
		options.workflows = service
	}
}

func NewWorkflowService(sync bool) *workflow.Service {
	catalog := workflow.NewCatalog()
	if err := connectors.Register(catalog); err != nil {
		panic(err)
	}
	return workflow.NewService(database.DB(), catalog, workflow.Options{
		Sync:          sync,
		PublicBaseURL: os.Getenv("PUBLIC_BASE_URL"),
		FeedFetcher:   connectors.FetchFeed,
	})
}

func RegisterRoutes(router gin.IRouter, options ...Option) {
	settings := &routeOptions{}
	for _, option := range options {
		option(settings)
	}
	if settings.workflows == nil {
		settings.workflows = NewWorkflowService(false)
	}

	registry := providers.Default()
	oauthHandler := NewOAuthHandler(registry)

	router.GET("/ping", PingHandler)
	router.POST("/register", RegisterHandler)
	router.POST("/login", LoginHandler)
	router.POST("/providers/:provider/link", AuthMiddleware(), oauthHandler.Link)
	router.GET("/providers/:provider/callback", oauthHandler.Callback)
	router.GET("/users/me", AuthMiddleware(), MeHandler)
	router.GET("/users/me/providers", AuthMiddleware(), UserProvidersHandler(registry))
	router.DELETE("/users/me/providers/:provider", AuthMiddleware(), UserProviderUnlinkHandler(settings.workflows))
	router.GET("/providers", ProvidersHandler(registry))

	router.GET("/catalog", CatalogHandler(registry, settings.workflows.Catalog()))

	router.GET("/workflows", AuthMiddleware(), ListWorkflowsHandler(settings.workflows))
	router.POST("/workflows", AuthMiddleware(), CreateWorkflowHandler(settings.workflows))
	router.GET("/workflows/:id", AuthMiddleware(), GetWorkflowHandler(settings.workflows))
	router.PUT("/workflows/:id", AuthMiddleware(), ReplaceWorkflowHandler(settings.workflows))
	router.PATCH("/workflows/:id", AuthMiddleware(), PatchWorkflowHandler(settings.workflows))
	router.DELETE("/workflows/:id", AuthMiddleware(), DeleteWorkflowHandler(settings.workflows))
	router.POST("/workflows/:id/runs", AuthMiddleware(), ManualRunHandler(settings.workflows))
	router.GET("/workflows/:id/runs", AuthMiddleware(), ListRunsHandler(settings.workflows))
	router.GET("/workflows/:id/runs/:runId", AuthMiddleware(), GetRunHandler(settings.workflows))
	router.POST("/webhooks/:token", WebhookHandler(settings.workflows))
	router.POST("/providers/:provider/webhooks/:token", ProviderWebhookHandler(settings.workflows))
}

func RegisterDocs(router gin.IRouter) {
	swaggerHandler := ginSwagger.WrapHandler(swaggerFiles.Handler)

	router.GET("/docs", func(c *gin.Context) {
		c.Redirect(http.StatusMovedPermanently, "/docs/index.html")
	})
	router.GET("/docs/*any", swaggerHandler)
}
