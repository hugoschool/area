package routes

import (
	"net/http"

	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"

	"github.com/hugoschool/area/backend/providers"
)

func RegisterRoutes(router gin.IRouter) {
	oauthHandler := NewOAuthHandler(providers.Default())

	router.GET("/ping", PingHandler)
	router.POST("/register", RegisterHandler)
	router.POST("/login", LoginHandler)
	router.POST("/providers/:provider/link", AuthMiddleware(), oauthHandler.Link)
	router.GET("/providers/:provider/callback", oauthHandler.Callback)
	router.GET("/users/me", AuthMiddleware(), MeHandler)
	router.GET("/users/me/providers", AuthMiddleware(), UserProvidersHandler(providers.Default()))
	router.DELETE("/users/me/providers/:provider", AuthMiddleware(), UserProviderUnlinkHandler)
	router.GET("/providers", ProvidersHandler(providers.Default()))
}

func RegisterDocs(router gin.IRouter) {
	swaggerHandler := ginSwagger.WrapHandler(swaggerFiles.Handler)

	router.GET("/docs", func(c *gin.Context) {
		c.Redirect(http.StatusMovedPermanently, "/docs/index.html")
	})
	router.GET("/docs/*any", swaggerHandler)
}
