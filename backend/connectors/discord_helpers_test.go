package connectors

import (
	"context"
	"net"
	"os"

	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	"github.com/gorilla/websocket"
	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/config"
	"github.com/hugoschool/area/backend/providers"
	"github.com/hugoschool/area/backend/workflow"
)

func newTestDiscordRuntime() *Runtime {
	cfg := config.Load(os.Getenv)
	registry, err := providers.Load(cfg.OAuthProviders)
	if err != nil {
		panic(err)
	}
	var db *gorm.DB
	if discordTestDB != nil {
		db = discordTestDB
	}
	return NewRuntime(Dependencies{
		DB:                  db,
		Providers:           registry,
		DiscordAPIBaseURL:   cfg.Connectors.DiscordAPIBaseURL,
		DiscordGatewayURL:   cfg.Connectors.DiscordGatewayURL,
		DiscordBotToken:     cfg.Connectors.DiscordBotToken,
		AllowPrivateTargets: cfg.Connectors.AllowPrivateTargets,
	})
}

func validateDiscordChannelAccess(ctx context.Context, userID int64, channelID string) error {
	return newTestDiscordRuntime().validateDiscordChannelAccess(ctx, userID, channelID)
}

func discordBotRESTDetails() (rest.Rest, string, string, error) {
	return newTestDiscordRuntime().discordBotRESTDetails()
}

func sendDiscordMessageWithAccess(ctx context.Context, node workflow.NodeContext, check discordChannelAccessFunc) (map[string]any, error) {
	return newTestDiscordRuntime().sendDiscordMessageWithAccess(ctx, node, check)
}

func addDiscordReactionWithAccess(ctx context.Context, node workflow.NodeContext, check discordChannelAccessFunc) (map[string]any, error) {
	return newTestDiscordRuntime().addDiscordReactionWithAccess(ctx, node, check)
}

func discordChannelGuildID(ctx context.Context, client rest.Rest, baseURL, botToken string, id snowflake.ID, normalized string) (string, error) {
	return newTestDiscordRuntime().discordChannelGuildID(ctx, client, baseURL, botToken, id, normalized)
}

func discordCheckGuildAccess(ctx context.Context, client rest.Rest, baseURL string, userID int64, channelID, guildID, userToken string) error {
	return newTestDiscordRuntime().discordCheckGuildAccess(ctx, client, baseURL, userID, channelID, guildID, userToken)
}

func discordGatewayDialer() *websocket.Dialer {
	return &websocket.Dialer{
		NetDialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			cfg := config.Load(os.Getenv)
			return guardDialContext(ctx, network, address, cfg.Connectors.AllowPrivateTargets)
		},
		HandshakeTimeout: discordGatewayTimeout,
	}
}
