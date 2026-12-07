package main

import (
	"log"
	"os"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"

	_ "github.com/hugoschool/area/backend/docs"

	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/routes"
)

// @title AREA API
// @version 1.0
// @description AREA backend API
// @BasePath /
func main() {
	err := godotenv.Load()
	if err != nil {
		// Don't use fatal on this
		log.Printf("Error loading .env file")
	}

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
	// See Gin's deployment docs
	err = router.Run()
	if err != nil {
		panic(err)
	}
}
