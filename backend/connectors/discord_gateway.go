package connectors

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/gateway"
	"github.com/gorilla/websocket"

	"github.com/hugoschool/area/backend/workflow"
)

const (
	defaultDiscordGatewayURL = "wss://gateway.discord.gg"
	discordGatewayTimeout    = 15 * time.Second
)

type discordGatewaySource struct {
	runtime               *Runtime
	token                 string
	gatewayURL            string
	compression           gateway.CompressionType
	dialer                *websocket.Dialer
	outboxQueueSize       int
	outboxInsertTimeout   time.Duration
	outboxRetryDelay      time.Duration
	outboxMaxRetryDelay   time.Duration
	outboxShutdownTimeout time.Duration
	logf                  func(string, ...any)
}

func newDiscordEventSource(runtime *Runtime) *discordGatewaySource {
	return &discordGatewaySource{runtime: runtime, compression: gateway.CompressionNone}
}

func (s *discordGatewaySource) Provider() string {
	return discordService
}

func (s *discordGatewaySource) Configured() bool {
	return strings.TrimSpace(s.resolvedToken()) != ""
}

func (s *discordGatewaySource) resolvedToken() string {
	if value := strings.TrimSpace(s.token); value != "" {
		return value
	}
	if s.runtime != nil {
		if value := strings.TrimSpace(s.runtime.discordBot); value != "" {
			return value
		}
	}
	return strings.TrimSpace(os.Getenv("DISCORD_BOT_TOKEN"))
}

func (s *discordGatewaySource) resolvedGatewayURL() (string, error) {
	raw := strings.TrimSpace(s.gatewayURL)
	if raw == "" && s.runtime != nil {
		raw = strings.TrimSpace(s.runtime.discordGateway)
	}
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv("DISCORD_GATEWAY_URL"))
	}
	if raw == "" {
		raw = defaultDiscordGatewayURL
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "ws" && parsed.Scheme != "wss") {
		return "", errors.New("discord: invalid gateway URL")
	}
	return strings.TrimRight(raw, "/"), nil
}

func newDiscordGatewayDialer(allowPrivateTargets bool) *websocket.Dialer {
	return &websocket.Dialer{
		NetDialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			return guardDialContext(ctx, network, address, allowPrivateTargets)
		},
		HandshakeTimeout: discordGatewayTimeout,
	}
}

func (s *discordGatewaySource) Run(ctx context.Context, dispatch workflow.ProviderEventDispatcher) error {
	token := strings.TrimSpace(s.resolvedToken())
	if token == "" {
		return errors.New("discord: DISCORD_BOT_TOKEN is not configured")
	}
	gatewayURL, err := s.resolvedGatewayURL()
	if err != nil {
		return err
	}
	dialer := s.dialer
	if dialer == nil {
		allowPrivateTargets := false
		if s.runtime != nil {
			allowPrivateTargets = s.runtime.allowPrivateTargets
		} else {
			allowPrivateTargets = strings.EqualFold(os.Getenv("WEBHOOK_ALLOW_PRIVATE_TARGETS"), "true")
		}
		dialer = newDiscordGatewayDialer(allowPrivateTargets)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	logf := s.logf
	if logf == nil {
		logf = log.Printf
	}
	writer := newDiscordOutboxWriter(dispatch, discordOutboxWriterConfig{
		queueSize:     s.outboxQueueSize,
		insertTimeout: s.outboxInsertTimeout,
		retryDelay:    s.outboxRetryDelay,
		maxRetryDelay: s.outboxMaxRetryDelay,
		logf:          logf,
	})
	defer writer.closeAndDrain(s.outboxShutdownTimeout)

	var botUserID atomic.Uint64
	closed := make(chan error, 1)
	eventHandler := func(gw gateway.Gateway, eventType gateway.EventType, sequence int, event gateway.EventData) {
		switch eventType {
		case gateway.EventTypeReady:
			if ready, ok := event.(gateway.EventReady); ok && ready.User.ID != 0 {
				botUserID.Store(uint64(ready.User.ID))
			}
		case gateway.EventTypeMessageCreate:
			messageEvent, ok := event.(gateway.EventMessageCreate)
			if !ok {
				return
			}
			providerEvent, ok := discordMessageProviderEvent(messageEvent.Message, botUserID.Load())
			if !ok {
				return
			}
			if err := writer.enqueue(runCtx, providerEvent); err != nil {
				logf("discord: queueing message event %s failed: %s", providerEvent.Occurrence, discordSafeText(err.Error(), token))
			}
		case gateway.EventTypeMessageReactionAdd:
			reactionEvent, ok := event.(gateway.EventMessageReactionAdd)
			if !ok {
				return
			}
			sessionID := ""
			if id := gw.SessionID(); id != nil {
				sessionID = *id
			}
			providerEvent, ok := discordReactionProviderEvent(sessionID, sequence, reactionEvent, botUserID.Load())
			if !ok {
				return
			}
			if err := writer.enqueue(runCtx, providerEvent); err != nil {
				logf("discord: queueing reaction event %s failed: %s", providerEvent.Occurrence, discordSafeText(err.Error(), token))
			}
		}
	}
	closeHandler := func(_ gateway.Gateway, err error) {
		select {
		case closed <- err:
		default:
		}
	}

	gw := gateway.New(token, eventHandler, closeHandler,
		gateway.WithURL(gatewayURL),
		gateway.WithCompression(s.compression),
		gateway.WithDialer(dialer),
		gateway.WithIntents(
			gateway.IntentGuilds,
			gateway.IntentGuildMessages,
			gateway.IntentGuildMessageReactions,
			gateway.IntentMessageContent,
		),
		gateway.WithLogger(discordDiscardLogger),
	)
	if err := gw.Open(runCtx); err != nil {
		closeDiscordGateway(gw)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("discord: gateway connection failed (%s)", discordSafeText(err.Error(), token))
	}

	select {
	case <-ctx.Done():
		closeDiscordGateway(gw)
		return ctx.Err()
	case err := <-closed:
		closeDiscordGateway(gw)
		if err != nil {
			return fmt.Errorf("discord: gateway closed (%s)", discordSafeText(err.Error(), token))
		}
		return errors.New("discord: gateway closed")
	}
}

func closeDiscordGateway(gw gateway.Gateway) {
	if gw == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	gw.Close(ctx)
}

func discordMessageProviderEvent(message discord.Message, botUserID uint64) (workflow.ProviderEvent, bool) {
	if message.ID == 0 || message.ChannelID == 0 {
		return workflow.ProviderEvent{}, false
	}
	guildID := ""
	if message.GuildID != nil && *message.GuildID != 0 {
		guildID = message.GuildID.String()
	}
	authorID := ""
	if message.Author.ID != 0 {
		authorID = message.Author.ID.String()
	}
	author := message.Author.Username
	if author == "" {
		author = message.Author.EffectiveName()
	}
	webhookID := ""
	if message.WebhookID != nil && *message.WebhookID != 0 {
		webhookID = message.WebhookID.String()
	}
	timestamp := ""
	if !message.CreatedAt.IsZero() {
		timestamp = message.CreatedAt.UTC().Format(time.RFC3339)
	} else {
		timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	authorBot := message.Author.Bot || message.Author.System
	self := botUserID != 0 && uint64(message.Author.ID) == botUserID
	authorObject := map[string]any{
		"id":       authorID,
		"username": author,
		"bot":      message.Author.Bot,
	}
	rawMessage := map[string]any{
		"id":         message.ID.String(),
		"channel_id": message.ChannelID.String(),
		"guild_id":   guildID,
		"content":    message.Content,
		"author":     authorObject,
		"timestamp":  timestamp,
	}
	if webhookID != "" {
		rawMessage["webhook_id"] = webhookID
	}
	payload := map[string]any{
		"message_id": message.ID.String(),
		"channel_id": message.ChannelID.String(),
		"guild_id":   guildID,
		"content":    message.Content,
		"author_id":  authorID,
		"author":     author,
		"timestamp":  timestamp,
		"author_bot": authorBot,
		"webhook_id": webhookID,
		"self":       self,
		"message":    rawMessage,
	}
	return workflow.ProviderEvent{
		Service:    discordService,
		Event:      discordEventMessageCreate,
		Occurrence: message.ID.String(),
		Payload:    payload,
		ReceivedAt: time.Now().UTC(),
	}, true
}

func discordReactionProviderEvent(sessionID string, sequence int, event gateway.EventMessageReactionAdd, botUserID uint64) (workflow.ProviderEvent, bool) {
	if event.MessageID == 0 || event.ChannelID == 0 || event.UserID == 0 {
		return workflow.ProviderEvent{}, false
	}
	guildID := ""
	if event.GuildID != nil && *event.GuildID != 0 {
		guildID = event.GuildID.String()
	}
	username := ""
	userBot := false
	if event.Member != nil {
		username = event.Member.User.Username
		if username == "" {
			username = event.Member.User.EffectiveName()
		}
		userBot = event.Member.User.Bot || event.Member.User.System
	}
	self := botUserID != 0 && uint64(event.UserID) == botUserID
	emojiRaw := discordEmojiFromPartial(event.Emoji)
	emojiID := ""
	if event.Emoji.ID != nil && *event.Emoji.ID != 0 {
		emojiID = event.Emoji.ID.String()
	}
	emojiName := ""
	if event.Emoji.Name != nil {
		emojiName = strings.TrimSpace(*event.Emoji.Name)
	}
	occurrence := ""
	if sequence > 0 {
		occurrence = strconv.Itoa(sequence)
		if strings.TrimSpace(sessionID) != "" {
			occurrence = strings.TrimSpace(sessionID) + ":" + occurrence
		}
	}
	payload := map[string]any{
		"message_id":        event.MessageID.String(),
		"channel_id":        event.ChannelID.String(),
		"guild_id":          guildID,
		"user_id":           event.UserID.String(),
		"username":          username,
		"user_bot":          userBot,
		"self":              self,
		"emoji":             emojiRaw,
		"emoji_id":          emojiID,
		"emoji_name":        emojiName,
		"message_author_id": "",
	}
	if event.MessageAuthorID != nil && *event.MessageAuthorID != 0 {
		payload["message_author_id"] = event.MessageAuthorID.String()
	}
	return workflow.ProviderEvent{
		Service:    discordService,
		Event:      discordEventReactionAdd,
		Occurrence: occurrence,
		Payload:    payload,
		ReceivedAt: time.Now().UTC(),
	}, true
}
