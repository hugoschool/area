package connectors

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"

	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/workflow"
)

const (
	discordService = "discord"

	discordActionMessageReceived = "message_received"
	discordActionReactionAdded   = "reaction_added"
	discordEventMessageCreate    = "MESSAGE_CREATE"
	discordEventReactionAdd      = "MESSAGE_REACTION_ADD"
)

func registerDiscord(catalog *workflow.Catalog, runtime *Runtime) error {
	channelParam := workflow.Param{
		Key:         "channel_id",
		Label:       "Channel ID",
		Type:        workflow.ParamString,
		Required:    true,
		Description: "Discord channel snowflake ID.",
	}
	emojiParam := workflow.Param{
		Key:         "emoji",
		Label:       "Emoji",
		Type:        workflow.ParamString,
		Required:    false,
		Description: "Optional Unicode emoji or custom name:id filter.",
	}
	messageIDParam := workflow.Param{
		Key:         "message_id",
		Label:       "Message ID",
		Type:        workflow.ParamString,
		Required:    false,
		Description: "Optional Discord message snowflake ID filter.",
	}

	if err := catalog.RegisterAction(workflow.ActionDefinition{
		Service:         discordService,
		Name:            discordActionMessageReceived,
		DisplayName:     "Message received",
		Description:     "Starts when a message is sent in a Discord channel.",
		Trigger:         workflow.TriggerEvent,
		RequiresAccount: true,
		Params:          []workflow.Param{channelParam},
		Publishes: []workflow.Publish{
			{Key: "message_id", Type: workflow.PublishString, Description: "Discord message snowflake ID."},
			{Key: "channel_id", Type: workflow.PublishString, Description: "Discord channel snowflake ID."},
			{Key: "guild_id", Type: workflow.PublishString, Description: "Discord guild snowflake ID."},
			{Key: "content", Type: workflow.PublishString, Description: "Message content."},
			{Key: "author_id", Type: workflow.PublishString, Description: "Author user snowflake ID."},
			{Key: "author", Type: workflow.PublishString, Description: "Author username."},
			{Key: "timestamp", Type: workflow.PublishString, Description: "Message timestamp in RFC3339 format."},
			{Key: "message", Type: workflow.PublishObject, Description: "Normalized message object."},
		},
	}); err != nil {
		return err
	}
	if err := catalog.RegisterAction(workflow.ActionDefinition{
		Service:         discordService,
		Name:            discordActionReactionAdded,
		DisplayName:     "Reaction added",
		Description:     "Starts when a reaction is added to a message in a Discord channel.",
		Trigger:         workflow.TriggerEvent,
		RequiresAccount: true,
		Params:          []workflow.Param{channelParam, emojiParam, messageIDParam},
		Publishes: []workflow.Publish{
			{Key: "message_id", Type: workflow.PublishString, Description: "Discord message snowflake ID."},
			{Key: "channel_id", Type: workflow.PublishString, Description: "Discord channel snowflake ID."},
			{Key: "guild_id", Type: workflow.PublishString, Description: "Discord guild snowflake ID."},
			{Key: "user_id", Type: workflow.PublishString, Description: "Reacting user snowflake ID."},
			{Key: "username", Type: workflow.PublishString, Description: "Reacting username."},
			{Key: "emoji", Type: workflow.PublishString, Description: "Unicode emoji or custom name:id."},
			{Key: "emoji_id", Type: workflow.PublishString, Description: "Custom emoji snowflake ID when applicable."},
			{Key: "emoji_name", Type: workflow.PublishString, Description: "Emoji name or Unicode emoji."},
			{Key: "reaction", Type: workflow.PublishObject, Description: "Normalized reaction object."},
		},
	}); err != nil {
		return err
	}

	if err := catalog.RegisterActionEventHandler(discordService, discordActionMessageReceived, workflow.ProviderEventHandlerFunc(handleDiscordMessageEvent)); err != nil {
		return err
	}
	if err := catalog.RegisterActionEventHandler(discordService, discordActionReactionAdded, workflow.ProviderEventHandlerFunc(handleDiscordReactionEvent)); err != nil {
		return err
	}

	if err := catalog.RegisterReaction(workflow.ReactionDefinition{
		Service:         discordService,
		Name:            "send_message",
		DisplayName:     "Send message",
		Description:     "Sends a message in a Discord channel.",
		RequiresAccount: true,
		Params: []workflow.Param{
			channelParam,
			{
				Key:         "content",
				Label:       "Content",
				Type:        workflow.ParamText,
				Required:    true,
				Description: "Message content, up to 2000 characters.",
			},
		},
		Publishes: []workflow.Publish{
			{Key: "channel_id", Type: workflow.PublishString, Description: "Discord channel snowflake ID."},
			{Key: "message_id", Type: workflow.PublishString, Description: "Created message snowflake ID."},
			{Key: "content", Type: workflow.PublishString, Description: "Sent message content."},
			{Key: "timestamp", Type: workflow.PublishString, Description: "Message timestamp in RFC3339 format."},
		},
	}, workflow.ReactionFunc(runtime.sendDiscordMessage)); err != nil {
		return err
	}
	if err := catalog.RegisterReaction(workflow.ReactionDefinition{
		Service:         discordService,
		Name:            "add_reaction",
		DisplayName:     "Add reaction",
		Description:     "Adds a reaction to a Discord message.",
		RequiresAccount: true,
		Params: []workflow.Param{
			channelParam,
			{
				Key:         "message_id",
				Label:       "Message ID",
				Type:        workflow.ParamString,
				Required:    true,
				Description: "Discord message snowflake ID.",
			},
			{
				Key:         "emoji",
				Label:       "Emoji",
				Type:        workflow.ParamString,
				Required:    true,
				Description: "Unicode emoji or custom name:id.",
			},
		},
		Publishes: []workflow.Publish{
			{Key: "channel_id", Type: workflow.PublishString, Description: "Discord channel snowflake ID."},
			{Key: "message_id", Type: workflow.PublishString, Description: "Reacted message snowflake ID."},
			{Key: "emoji", Type: workflow.PublishString, Description: "Unicode emoji or custom name:id."},
		},
	}, workflow.ReactionFunc(runtime.addDiscordReaction)); err != nil {
		return err
	}

	if err := catalog.RegisterProviderNodeValidator(discordService, discordNodeValidator{runtime: runtime}); err != nil {
		return err
	}
	if err := catalog.RegisterAccountTokenRefresher(discordService, discordAccountTokenRefresher{runtime: runtime}); err != nil {
		return err
	}
	if err := catalog.RegisterAccountUnlinkHook(discordService, workflow.AccountUnlinkHookFunc(func(userID int64) {
		invalidateDiscordUserCache(userID)
	})); err != nil {
		return err
	}
	return catalog.RegisterProviderEventSource(newDiscordEventSource(runtime))
}

func requireDiscordAccount(node workflow.NodeContext) error {
	if node.Account == nil || strings.TrimSpace(node.Account.AccessToken) == "" {
		return errors.New("discord: a linked Discord account is required")
	}
	if node.Account.Provider != "" && node.Account.Provider != discordService {
		return errors.New("discord: linked account is not a Discord account")
	}
	return nil
}

func (r *Runtime) sendDiscordMessage(ctx context.Context, node workflow.NodeContext) (map[string]any, error) {
	return r.sendDiscordMessageWithAccess(ctx, node, r.channelAccessValidator())
}

func (r *Runtime) sendDiscordMessageWithAccess(ctx context.Context, node workflow.NodeContext, check discordChannelAccessFunc) (map[string]any, error) {
	channelSnowflake, channelID, err := discordSnowflakeParam(node.Node.Params, "channel_id")
	if err != nil {
		return nil, fmt.Errorf("discord: %w", err)
	}
	content, err := discordMessageContentParam(node.Node.Params)
	if err != nil {
		return nil, fmt.Errorf("discord: %w", err)
	}
	if err := requireDiscordAccount(node); err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, discordRESTTimeout)
	defer cancel()
	if err := check(callCtx, node.UserID, channelID); err != nil {
		return nil, err
	}
	client, botToken, err := r.discordBotREST()
	if err != nil {
		return nil, err
	}
	message, err := client.CreateMessage(channelSnowflake,
		discord.NewMessageCreate().WithContent(content), rest.WithCtx(callCtx))
	if err != nil {
		return nil, fmt.Errorf("discord: sending message failed%s", discordRESTErrorDetail(err, botToken, node.Account.AccessToken))
	}
	if message == nil {
		return nil, errors.New("discord: sending message returned no message")
	}
	sentContent := message.Content
	if sentContent == "" {
		sentContent = content
	}
	timestamp := time.Now().UTC().Format(time.RFC3339)
	if !message.CreatedAt.IsZero() {
		timestamp = message.CreatedAt.UTC().Format(time.RFC3339)
	}
	return map[string]any{
		"channel_id": channelID,
		"message_id": message.ID.String(),
		"content":    sentContent,
		"timestamp":  timestamp,
	}, nil
}

func (r *Runtime) addDiscordReaction(ctx context.Context, node workflow.NodeContext) (map[string]any, error) {
	return r.addDiscordReactionWithAccess(ctx, node, r.channelAccessValidator())
}

func (r *Runtime) addDiscordReactionWithAccess(ctx context.Context, node workflow.NodeContext, check discordChannelAccessFunc) (map[string]any, error) {
	channelSnowflake, channelID, err := discordSnowflakeParam(node.Node.Params, "channel_id")
	if err != nil {
		return nil, fmt.Errorf("discord: %w", err)
	}
	messageSnowflake, messageID, err := discordSnowflakeParam(node.Node.Params, "message_id")
	if err != nil {
		return nil, fmt.Errorf("discord: %w", err)
	}
	rawEmoji, present := node.Node.Params["emoji"]
	if !present || rawEmoji == nil {
		return nil, errors.New("discord: emoji is required")
	}
	emojiText, ok := rawEmoji.(string)
	if !ok {
		return nil, errors.New("discord: emoji must be a string")
	}
	emoji, err := parseDiscordEmoji(emojiText)
	if err != nil {
		return nil, fmt.Errorf("discord: %w", err)
	}
	if err := requireDiscordAccount(node); err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, discordRESTTimeout)
	defer cancel()
	if err := check(callCtx, node.UserID, channelID); err != nil {
		return nil, err
	}
	client, botToken, err := r.discordBotREST()
	if err != nil {
		return nil, err
	}
	encodedEmoji := discordEmojiPath(emoji)
	if err := client.AddReaction(channelSnowflake, messageSnowflake, encodedEmoji, rest.WithCtx(callCtx)); err != nil {
		return nil, fmt.Errorf("discord: adding reaction failed%s", discordRESTErrorDetail(err, botToken, node.Account.AccessToken))
	}
	return map[string]any{
		"channel_id": channelID,
		"message_id": messageID,
		"emoji":      emoji.Raw,
	}, nil
}

type discordNodeValidator struct {
	runtime *Runtime
}

func (v discordNodeValidator) accessValidator() discordChannelAccessFunc {
	if discordChannelAccessValidator != nil {
		return discordChannelAccessValidator
	}
	if v.runtime != nil {
		return v.runtime.validateDiscordChannelAccess
	}
	return func(context.Context, int64, string) error {
		return errors.New("discord: channel access validation is not configured")
	}
}

func (v discordNodeValidator) ValidateNode(ctx context.Context, request workflow.ProviderNodeValidationRequest) error {
	node := request.Node
	if node.Service != discordService {
		return nil
	}
	switch node.Kind {
	case workflow.KindAction:
		return validateDiscordTriggerNode(ctx, request, node, v.accessValidator())
	case workflow.KindReaction:
		return validateDiscordReactionNode(ctx, request, node, v.accessValidator())
	default:
		return nil
	}
}

func validateDiscordTriggerNode(ctx context.Context, request workflow.ProviderNodeValidationRequest, node models.WorkflowNode, check discordChannelAccessFunc) error {
	params := node.Params
	switch node.Name {
	case discordActionMessageReceived:
		_, channelID, err := discordSnowflakeParam(params, "channel_id")
		if err != nil {
			return discordNodeValidationError(err)
		}
		if request.Enabled {
			if err := check(ctx, request.UserID, channelID); err != nil {
				return discordNodeValidationError(err)
			}
		}
		return nil
	case discordActionReactionAdded:
		_, channelID, err := discordSnowflakeParam(params, "channel_id")
		if err != nil {
			return discordNodeValidationError(err)
		}
		if _, _, _, err := optionalDiscordSnowflakeParam(params, "message_id"); err != nil {
			return discordNodeValidationError(err)
		}
		if _, err := optionalDiscordEmojiParam(params, "emoji"); err != nil {
			return discordNodeValidationError(err)
		}
		if request.Enabled {
			if err := check(ctx, request.UserID, channelID); err != nil {
				return discordNodeValidationError(err)
			}
		}
		return nil
	default:
		return nil
	}
}

func validateDiscordReactionNode(ctx context.Context, request workflow.ProviderNodeValidationRequest, node models.WorkflowNode, check discordChannelAccessFunc) error {
	params := node.Params
	switch node.Name {
	case "send_message":
		_, channelID, err := discordSnowflakeParam(params, "channel_id")
		if err != nil {
			return discordNodeValidationError(err)
		}
		if _, err := discordMessageContentParam(params); err != nil {
			return discordNodeValidationError(err)
		}
		if request.Enabled {
			if err := check(ctx, request.UserID, channelID); err != nil {
				return discordNodeValidationError(err)
			}
		}
		return nil
	case "add_reaction":
		_, channelID, err := discordSnowflakeParam(params, "channel_id")
		if err != nil {
			return discordNodeValidationError(err)
		}
		if _, _, err := discordSnowflakeParam(params, "message_id"); err != nil {
			return discordNodeValidationError(err)
		}
		rawEmoji, present := params["emoji"]
		emojiText, ok := rawEmoji.(string)
		if !present || rawEmoji == nil || !ok || strings.TrimSpace(emojiText) == "" {
			return discordNodeValidationError(errors.New("emoji is required"))
		}
		if _, err := parseDiscordEmoji(emojiText); err != nil {
			return discordNodeValidationError(err)
		}
		if request.Enabled {
			if err := check(ctx, request.UserID, channelID); err != nil {
				return discordNodeValidationError(err)
			}
		}
		return nil
	default:
		return nil
	}
}

func discordNodeValidationError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var transient *discordTransientError
	if errors.As(err, &transient) {
		return err
	}
	text := strings.TrimSpace(err.Error())
	if !strings.HasPrefix(text, "discord:") {
		text = "discord: " + text
	}
	return workflow.ValidationErrorf("%s", text)
}

func payloadStringValue(payload map[string]any, key string) string {
	value, _ := payload[key].(string)
	return strings.TrimSpace(value)
}

func payloadBoolValue(payload map[string]any, key string) bool {
	value, _ := payload[key].(bool)
	return value
}

func payloadSnowflake(payload map[string]any, key string, required bool) (string, error) {
	raw := payloadStringValue(payload, key)
	if raw == "" {
		if required {
			return "", fmt.Errorf("discord: event is missing %s", key)
		}
		return "", nil
	}
	_, normalized, err := parseDiscordSnowflakeString(raw)
	if err != nil {
		return "", fmt.Errorf("discord: event %s %v", key, err)
	}
	return normalized, nil
}

func handleDiscordMessageEvent(_ context.Context, request workflow.ProviderEventRequest) ([]workflow.ProviderEventMatch, error) {
	switch request.Event {
	case "", discordEventMessageCreate, discordActionMessageReceived:
	default:
		return nil, nil
	}
	_, expectedChannel, err := discordSnowflakeParam(request.Node.Params, "channel_id")
	if err != nil {
		return nil, fmt.Errorf("discord: %w", err)
	}
	payload := request.Payload
	channelID, err := payloadSnowflake(payload, "channel_id", true)
	if err != nil {
		return nil, err
	}
	if channelID != expectedChannel {
		return nil, nil
	}

	messageIDRaw := payloadStringValue(payload, "message_id")
	if messageIDRaw == "" {
		messageIDRaw = payloadStringValue(payload, "id")
	}
	messageID, err := payloadSnowflake(map[string]any{"id": messageIDRaw}, "id", true)
	if err != nil {
		return nil, errors.New("discord: message event has no valid message id")
	}
	guildID, err := payloadSnowflake(payload, "guild_id", false)
	if err != nil {
		return nil, err
	}

	authorValue := payload["author"]
	authorIDRaw := payloadStringValue(payload, "author_id")
	author := ""
	authorBot := payloadBoolValue(payload, "author_bot")
	if authorMap, ok := authorValue.(map[string]any); ok {
		if author == "" {
			author = payloadStringValue(authorMap, "username")
		}
		if authorIDRaw == "" {
			authorIDRaw = payloadStringValue(authorMap, "id")
		}
		if !authorBot {
			authorBot = payloadBoolValue(authorMap, "bot")
		}
	} else if text, ok := authorValue.(string); ok {
		author = strings.TrimSpace(text)
	}
	webhookIDRaw := payloadStringValue(payload, "webhook_id")
	webhookID := ""
	if webhookIDRaw != "" {
		webhookID, err = payloadSnowflake(map[string]any{"webhook_id": webhookIDRaw}, "webhook_id", false)
		if err != nil {
			return nil, err
		}
	}
	if authorBot || webhookID != "" || payloadBoolValue(payload, "self") {
		return nil, nil
	}
	authorID := ""
	if authorIDRaw != "" {
		authorID, err = payloadSnowflake(map[string]any{"author_id": authorIDRaw}, "author_id", true)
		if err != nil {
			return nil, err
		}
	}

	content := payloadStringValueFromRaw(payload, "content")
	timestamp := payloadStringValue(payload, "timestamp")
	message := map[string]any{}
	if rawMessage, ok := payload["message"].(map[string]any); ok {
		for key, value := range rawMessage {
			message[key] = value
		}
	}
	message["id"] = messageID
	message["channel_id"] = channelID
	message["guild_id"] = guildID
	message["content"] = content
	message["timestamp"] = timestamp
	message["author"] = map[string]any{
		"id":       authorID,
		"username": author,
		"bot":      authorBot,
	}
	if webhookID != "" {
		message["webhook_id"] = webhookID
	}

	return []workflow.ProviderEventMatch{{
		EventKey: "discord:message:" + messageID,
		Payload: map[string]any{
			"message_id": messageID,
			"channel_id": channelID,
			"guild_id":   guildID,
			"content":    content,
			"author_id":  authorID,
			"author":     author,
			"timestamp":  timestamp,
			"message":    message,
		},
	}}, nil
}

func payloadStringValueFromRaw(payload map[string]any, key string) string {
	value, _ := payload[key].(string)
	return value
}

func handleDiscordReactionEvent(_ context.Context, request workflow.ProviderEventRequest) ([]workflow.ProviderEventMatch, error) {
	switch request.Event {
	case "", discordEventReactionAdd, discordActionReactionAdded:
	default:
		return nil, nil
	}
	_, expectedChannel, err := discordSnowflakeParam(request.Node.Params, "channel_id")
	if err != nil {
		return nil, fmt.Errorf("discord: %w", err)
	}
	_, filterMessageID, hasMessageFilter, err := optionalDiscordSnowflakeParam(request.Node.Params, "message_id")
	if err != nil {
		return nil, fmt.Errorf("discord: %w", err)
	}
	emojiFilter, err := optionalDiscordEmojiParam(request.Node.Params, "emoji")
	if err != nil {
		return nil, fmt.Errorf("discord: %w", err)
	}

	payload := request.Payload
	channelID, err := payloadSnowflake(payload, "channel_id", true)
	if err != nil {
		return nil, err
	}
	if channelID != expectedChannel {
		return nil, nil
	}
	messageID, err := payloadSnowflake(payload, "message_id", true)
	if err != nil {
		return nil, err
	}
	if hasMessageFilter && messageID != filterMessageID {
		return nil, nil
	}
	guildID, err := payloadSnowflake(payload, "guild_id", false)
	if err != nil {
		return nil, err
	}
	userID, err := payloadSnowflake(payload, "user_id", true)
	if err != nil {
		return nil, err
	}

	username := payloadStringValue(payload, "username")
	userBot := payloadBoolValue(payload, "user_bot")
	if member, ok := payload["member"].(map[string]any); ok {
		if user, ok := member["user"].(map[string]any); ok {
			if username == "" {
				username = payloadStringValue(user, "username")
			}
			if !userBot {
				userBot = payloadBoolValue(user, "bot")
			}
		}
	}
	if userBot || payloadBoolValue(payload, "self") || payloadBoolValue(payload, "bot") {
		return nil, nil
	}
	emoji, err := discordEmojiFromEventPayload(payload)
	if err != nil {
		return nil, fmt.Errorf("discord: %w", err)
	}
	if emojiFilter != nil && emojiFilter.Raw != emoji.Raw {
		return nil, nil
	}

	occurrence := strings.TrimSpace(request.Occurrence)
	if occurrence == "" {
		occurrence = "static"
	}
	eventKey := fmt.Sprintf("discord:reaction:%s:%s:%s:%s:%s", channelID, messageID, userID, emoji.Raw, occurrence)
	reaction := map[string]any{
		"message_id": messageID,
		"channel_id": channelID,
		"guild_id":   guildID,
		"user_id":    userID,
		"username":   username,
		"emoji":      emoji.Raw,
		"emoji_id":   emoji.ID,
		"emoji_name": emoji.Name,
	}
	return []workflow.ProviderEventMatch{{
		EventKey: eventKey,
		Payload: map[string]any{
			"message_id": messageID,
			"channel_id": channelID,
			"guild_id":   guildID,
			"user_id":    userID,
			"username":   username,
			"emoji":      emoji.Raw,
			"emoji_id":   emoji.ID,
			"emoji_name": emoji.Name,
			"reaction":   reaction,
		},
	}}, nil
}
