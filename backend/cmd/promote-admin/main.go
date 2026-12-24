// Command promote-admin grants the administrator role to an existing user.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/joho/godotenv"

	"github.com/hugoschool/area/backend/admin"
	"github.com/hugoschool/area/backend/config"
	"github.com/hugoschool/area/backend/database"
)

const auditSource = "script:promote-admin"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "promote-admin: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return errors.New("usage: promote-admin <username>")
	}
	username := args[0]

	_ = godotenv.Load()
	cfg := config.Load(os.Getenv)
	if cfg.Database.URL == "" {
		return errors.New("DATABASE_URL is not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := database.Connect(cfg.Database.URL, cfg.Database.Options())
	if err != nil {
		return fmt.Errorf("connecting to database: %w", err)
	}

	user, changed, err := admin.PromoteUser(ctx, db, username, auditSource)
	if err != nil {
		if errors.Is(err, admin.ErrUserNotFound) {
			return fmt.Errorf("user %q not found", username)
		}
		return err
	}
	if !changed {
		fmt.Printf("user %q is already an administrator\n", user.Username)
		return nil
	}
	fmt.Printf("promoted user %q (id %d) to administrator\n", user.Username, user.ID)
	return nil
}
