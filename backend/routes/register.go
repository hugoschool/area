package routes

import (
	"net/http"

	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"

	"github.com/hugoschool/area/backend/providers"
)

func RegisterRoutes(router gin.IRouter) {
	router.GET("/ping", PingHandler)
	router.POST("/register", RegisterHandler)
	router.POST("/login", LoginHandler)
	router.GET("/users/me", AuthMiddleware(), MeHandler)
	router.GET("/providers", ProvidersHandler(providers.Default()))
}

func RegisterDocs(router gin.IRouter) {
	swaggerHandler := ginSwagger.WrapHandler(swaggerFiles.Handler)

	router.GET("/docs", func(c *gin.Context) {
		c.Redirect(http.StatusMovedPermanently, "/docs/index.html")
	})
	router.GET("/docs/*any", swaggerHandler)
}
