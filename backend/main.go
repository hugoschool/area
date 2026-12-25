package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"

	_ "github.com/hugoschool/area/backend/docs"

	"github.com/hugoschool/area/backend/admin"
	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/routes"
)

// @title AREA API
// @version 1.0
// @description AREA backend API
// @BasePath /
// @tag.name System
// @tag.description Health checks and server status.
// @tag.name Auth
// @tag.description Account registration and login.
// @tag.name Users
// @tag.description The authenticated user and their linked accounts.
// @tag.name Providers
// @tag.description External services and OAuth account linking.
// @tag.name Catalog
// @tag.description Services, actions, reactions and conditions available to workflows.
// @tag.name Workflows
// @tag.description Create and manage workflows.
// @tag.name Runs
// @tag.description Trigger and inspect workflow executions.
// @tag.name Webhooks
// @tag.description Receive events that trigger workflows.
// @tag.name Admin
// @tag.description Administration area for administrators.
func main() {
	err := godotenv.Load()
	if err != nil {
		// Don't use fatal on this
		log.Printf("Error loading .env file")
	}

	if err := database.Connect(os.Getenv("DATABASE_URL")); err != nil {
		panic(err)
	}

	bootCtx, cancelBoot := context.WithTimeout(context.Background(), 10*time.Second)
	promoted, err := admin.PromoteConfiguredAdmins(bootCtx, admin.ConfiguredAdminUsernames())
	cancelBoot()
	if err != nil {
		log.Printf("admin: promoting configured administrators: %v", err)
	} else if promoted > 0 {
		log.Printf("admin: promoted %d configured administrator(s)", promoted)
	}

	if os.Getenv("JWT_SECRET") == "" {
		panic("JWT_SECRET environment variable is not set")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Keep workflow workers on their own context so HTTP handlers can drain
	// while workers keep consuming the queue, then cancel the workers after.
	workerCtx, cancelWorkers := context.WithCancel(context.Background())
	defer cancelWorkers()

	router := gin.Default()
	router.Use(cors.New(corsConfig()))
	workflowService := routes.NewWorkflowService(false)
	workflowService.Start(workerCtx)
	routes.RegisterRoutes(router, routes.WithWorkflowService(workflowService))
	routes.RegisterDocs(router)

	// Uses PORT env by default
	// See Gin's deployment docs
	addr := ":8080"
	if port := os.Getenv("PORT"); port != "" {
		addr = ":" + port
	}
	server := &http.Server{
		Addr:              addr,
		Handler:           router,
		ReadTimeout:       30 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	go func() {
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server: %v", err)
		}
	}()

	<-ctx.Done()
	// Stop accepting new HTTP work and drain in-flight handlers first. The
	// workers keep draining the queue during this window, so a handler blocked
	// on a full queue can still finish. Then stop dispatching and cancel the
	// workflow workers; runs left pending are recovered on the next start.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("server shutdown: %v", err)
	}
	workflowService.Stop()
	cancelWorkers()
}

func corsConfig() cors.Config {
	origins := []string{
		"http://localhost:5173", // local web dev server
		"http://localhost:3000", // docker web dev server
		"http://localhost",      // Capacitor Android (http scheme)
		"https://localhost",     // Capacitor Android (default https scheme)
	}
	if raw := os.Getenv("CORS_ALLOWED_ORIGINS"); raw != "" {
		origins = nil
		for _, origin := range strings.Split(raw, ",") {
			if origin = strings.TrimSpace(origin); origin != "" {
				origins = append(origins, origin)
			}
		}
	}

	return cors.Config{
		AllowOrigins:     origins,
		AllowMethods:     []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Authorization"},
		AllowCredentials: true, // required for the OAuth account-link state cookie
	}
}
