package main

import (
	"context"
	"log"
	"os"
	"strings"

	"github.com/gin-contrib/cors"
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
	router.Use(cors.New(corsConfig()))
	workflowService := routes.NewWorkflowService(false)
	workflowService.Start(context.Background())
	routes.RegisterRoutes(router, routes.WithWorkflowService(workflowService))
	routes.RegisterDocs(router)

	// Uses PORT env by default
	// See Gin's deployment docs
	err = router.Run()
	if err != nil {
		panic(err)
	}
}

func corsConfig() cors.Config {
	origins := []string{
		"http://localhost:5173", // local web dev server
		"http://localhost:3000", // docker web dev server
		"http://localhost",      // Capacitor Android
	}
	if raw := os.Getenv("CORS_ALLOWED_ORIGINS"); raw != "" {
		origins = strings.Split(raw, ",")
	}

	return cors.Config{
		AllowOrigins:     origins,
		AllowMethods:     []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Authorization"},
		AllowCredentials: true, // required for the OAuth account-link state cookie
	}
}
