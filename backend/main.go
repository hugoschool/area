package main

import (
	"net/http"
	"os"

	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"

	_ "github.com/hugoschool/area/backend/docs"

	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/routes"
)

// @title AREA API
// @version 1.0
// @description AREA backend API
// @BasePath /
func main() {
	// Applies pending migrations, then opens the GORM connection.
	if err := database.Connect(os.Getenv("DATABASE_URL")); err != nil {
		panic(err)
	}

	router := gin.Default()

	swaggerHandler := ginSwagger.WrapHandler(swaggerFiles.Handler)

	router.GET("/ping", routes.PingHandler)

	router.GET("/docs", func(c *gin.Context) {
		c.Redirect(http.StatusMovedPermanently, "/docs/index.html")
	})
	router.GET("/docs/*any", swaggerHandler)

	// Uses PORT env by default
	// See deployment docs
	err := router.Run()
	if err != nil {
		panic(err)
	}
}
