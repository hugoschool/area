package main

import (
	"os"

	"github.com/gin-gonic/gin"

	_ "github.com/hugoschool/area/backend/docs"

	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/routes"
)

// @title AREA API
// @version 1.0
// @description AREA backend API
// @BasePath /
func main() {
	if err := database.Connect(os.Getenv("DATABASE_URL")); err != nil {
		panic(err)
	}

	if os.Getenv("JWT_SECRET") == "" {
		panic("JWT_SECRET environment variable is not set")
	}

	router := gin.Default()
	routes.RegisterRoutes(router)
	routes.RegisterDocs(router)

	// Uses PORT env by default
	// See deployment docs
	err := router.Run()
	if err != nil {
		panic(err)
	}
}
