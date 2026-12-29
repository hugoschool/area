package connectors

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/workflow"
)

func discordTestNode(kind, name string, params map[string]any) models.WorkflowNode {
	return models.WorkflowNode{Kind: kind, Service: discordService, Name: name, Params: params}
}

func TestDiscordValidationAndAccountBranches(t *testing.T) {
	if err := requireDiscordAccount(workflow.NodeContext{}); err == nil {
		t.Fatal("expected missing account error")
	}
	if err := requireDiscordAccount(workflow.NodeContext{Account: &workflow.AccountCredentials{Provider: "google", AccessToken: "x"}}); err == nil {
		t.Fatal("expected wrong provider error")
	}
	if err := requireDiscordAccount(workflow.NodeContext{Account: &workflow.AccountCredentials{Provider: discordService, AccessToken: " "}}); err == nil {
		t.Fatal("expected blank token error")
	}
	if err := requireDiscordAccount(workflow.NodeContext{Account: &workflow.AccountCredentials{Provider: discordService, AccessToken: "x"}}); err != nil {
		t.Fatalf("valid account: %v", err)
	}

	previous := discordChannelAccessValidator
	discordChannelAccessValidator = nil
	t.Cleanup(func() { discordChannelAccessValidator = previous })
	if err := (discordNodeValidator{}).accessValidator()(context.Background(), 1, "123"); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("no validator error = %v", err)
	}
	runtime := NewRuntime(Dependencies{AllowPrivateTargets: true})
	if fn := (discordNodeValidator{runtime: runtime}).accessValidator(); fn == nil {
		t.Fatal("expected runtime validator")
	}
	overrideCalled := false
	discordChannelAccessValidator = func(context.Context, int64, string) error { overrideCalled = true; return nil }
	if err := (discordNodeValidator{runtime: runtime}).accessValidator()(context.Background(), 1, "123"); err != nil || !overrideCalled {
		t.Fatalf("override validator err=%v called=%v", err, overrideCalled)
	}
	discordChannelAccessValidator = nil

	ctx := context.Background()
	checkOK := func(context.Context, int64, string) error { return nil }
	checkErr := func(context.Context, int64, string) error { return errors.New("check failed") }
	nodeReq := func(kind, name string, params map[string]any, enabled bool) workflow.ProviderNodeValidationRequest {
		return workflow.ProviderNodeValidationRequest{UserID: 1, Enabled: enabled, Node: discordTestNode(kind, name, params)}
	}
	// Trigger validation error and success branches.
	if err := validateDiscordTriggerNode(ctx, nodeReq(workflow.KindAction, discordActionMessageReceived, map[string]any{"channel_id": "bad"}, false), discordTestNode(workflow.KindAction, discordActionMessageReceived, map[string]any{"channel_id": "bad"}), checkOK); err == nil {
		t.Fatal("expected invalid channel error")
	}
	if err := validateDiscordTriggerNode(ctx, nodeReq(workflow.KindAction, discordActionMessageReceived, map[string]any{"channel_id": "123"}, false), discordTestNode(workflow.KindAction, discordActionMessageReceived, map[string]any{"channel_id": "123"}), checkOK); err != nil {
		t.Fatalf("disabled trigger validation: %v", err)
	}
	if err := validateDiscordTriggerNode(ctx, nodeReq(workflow.KindAction, discordActionMessageReceived, map[string]any{"channel_id": "123"}, true), discordTestNode(workflow.KindAction, discordActionMessageReceived, map[string]any{"channel_id": "123"}), checkErr); err == nil {
		t.Fatal("expected trigger access check error")
	}
	reactionNode := func(params map[string]any, enabled bool) (workflow.ProviderNodeValidationRequest, models.WorkflowNode) {
		node := discordTestNode(workflow.KindAction, discordActionReactionAdded, params)
		return workflow.ProviderNodeValidationRequest{UserID: 1, Enabled: enabled, Node: node}, node
	}
	req, node := reactionNode(map[string]any{"channel_id": "bad"}, false)
	if err := validateDiscordTriggerNode(ctx, req, node, checkOK); err == nil {
		t.Fatal("expected reaction trigger invalid channel error")
	}
	req, node = reactionNode(map[string]any{"channel_id": "123", "message_id": 5}, false)
	if err := validateDiscordTriggerNode(ctx, req, node, checkOK); err == nil {
		t.Fatal("expected reaction trigger invalid message id error")
	}
	req, node = reactionNode(map[string]any{"channel_id": "123", "emoji": "bad emoji"}, false)
	if err := validateDiscordTriggerNode(ctx, req, node, checkOK); err == nil {
		t.Fatal("expected reaction trigger invalid emoji error")
	}
	req, node = reactionNode(map[string]any{"channel_id": "123", "message_id": "456", "emoji": "👍"}, false)
	if err := validateDiscordTriggerNode(ctx, req, node, checkOK); err != nil {
		t.Fatalf("disabled reaction trigger validation: %v", err)
	}
	req, node = reactionNode(map[string]any{"channel_id": "123"}, true)
	if err := validateDiscordTriggerNode(ctx, req, node, checkErr); err == nil {
		t.Fatal("expected reaction trigger access error")
	}

	// Reaction validation branches.
	reactionReq := func(name string, params map[string]any, enabled bool) (workflow.ProviderNodeValidationRequest, models.WorkflowNode) {
		n := discordTestNode(workflow.KindReaction, name, params)
		return workflow.ProviderNodeValidationRequest{UserID: 1, Enabled: enabled, Node: n}, n
	}
	req, node = reactionReq("send_message", map[string]any{"channel_id": "bad"}, false)
	if err := validateDiscordReactionNode(ctx, req, node, checkOK); err == nil {
		t.Fatal("expected send message invalid channel error")
	}
	req, node = reactionReq("send_message", map[string]any{"channel_id": "123"}, false)
	if err := validateDiscordReactionNode(ctx, req, node, checkOK); err == nil {
		t.Fatal("expected send message missing content error")
	}
	req, node = reactionReq("send_message", map[string]any{"channel_id": "123", "content": "hello"}, false)
	if err := validateDiscordReactionNode(ctx, req, node, checkOK); err != nil {
		t.Fatalf("disabled send message validation: %v", err)
	}
	req, node = reactionReq("send_message", map[string]any{"channel_id": "123", "content": "hello"}, true)
	if err := validateDiscordReactionNode(ctx, req, node, checkErr); err == nil {
		t.Fatal("expected send message access error")
	}
	req, node = reactionReq("add_reaction", map[string]any{"channel_id": "bad"}, false)
	if err := validateDiscordReactionNode(ctx, req, node, checkOK); err == nil {
		t.Fatal("expected add reaction invalid channel error")
	}
	req, node = reactionReq("add_reaction", map[string]any{"channel_id": "123", "message_id": "bad"}, false)
	if err := validateDiscordReactionNode(ctx, req, node, checkOK); err == nil {
		t.Fatal("expected add reaction invalid message error")
	}
	req, node = reactionReq("add_reaction", map[string]any{"channel_id": "123", "message_id": "456", "emoji": 5}, false)
	if err := validateDiscordReactionNode(ctx, req, node, checkOK); err == nil {
		t.Fatal("expected add reaction missing emoji error")
	}
	req, node = reactionReq("add_reaction", map[string]any{"channel_id": "123", "message_id": "456", "emoji": "bad emoji"}, false)
	if err := validateDiscordReactionNode(ctx, req, node, checkOK); err == nil {
		t.Fatal("expected add reaction invalid emoji error")
	}
	req, node = reactionReq("add_reaction", map[string]any{"channel_id": "123", "message_id": "456", "emoji": "👍"}, true)
	if err := validateDiscordReactionNode(ctx, req, node, checkErr); err == nil {
		t.Fatal("expected add reaction access error")
	}

	// Reaction send errors.
	account := &workflow.AccountCredentials{ID: 1, Provider: discordService, AccessToken: "token"}
	sendNode := func(params map[string]any) workflow.NodeContext {
		return workflow.NodeContext{UserID: 1, Account: account, Node: models.WorkflowNode{Params: params}}
	}
	if _, err := runtime.sendDiscordMessageWithAccess(ctx, sendNode(map[string]any{}), checkOK); err == nil {
		t.Fatal("expected missing channel send error")
	}
	if _, err := runtime.sendDiscordMessageWithAccess(ctx, sendNode(map[string]any{"channel_id": "123"}), checkOK); err == nil {
		t.Fatal("expected missing content send error")
	}
	noAccount := sendNode(map[string]any{"channel_id": "123", "content": "hi"})
	noAccount.Account = nil
	if _, err := runtime.sendDiscordMessageWithAccess(ctx, noAccount, checkOK); err == nil {
		t.Fatal("expected missing account send error")
	}
	if _, err := runtime.sendDiscordMessageWithAccess(ctx, sendNode(map[string]any{"channel_id": "123", "content": "hi"}), checkErr); err == nil {
		t.Fatal("expected send access error")
	}
	if _, err := runtime.sendDiscordMessageWithAccess(ctx, sendNode(map[string]any{"channel_id": "123", "content": "hi"}), checkOK); err == nil {
		t.Fatal("expected missing bot token send error")
	}

	reactionParams := func(extra map[string]any) map[string]any {
		params := map[string]any{"channel_id": "123", "message_id": "456", "emoji": "👍"}
		for k, v := range extra {
			params[k] = v
		}
		return params
	}
	if _, err := runtime.addDiscordReactionWithAccess(ctx, sendNode(map[string]any{}), checkOK); err == nil {
		t.Fatal("expected missing channel reaction error")
	}
	if _, err := runtime.addDiscordReactionWithAccess(ctx, sendNode(map[string]any{"channel_id": "123"}), checkOK); err == nil {
		t.Fatal("expected missing message reaction error")
	}
	if _, err := runtime.addDiscordReactionWithAccess(ctx, sendNode(map[string]any{"channel_id": "123", "message_id": "456"}), checkOK); err == nil {
		t.Fatal("expected missing emoji reaction error")
	}
	if _, err := runtime.addDiscordReactionWithAccess(ctx, sendNode(reactionParams(map[string]any{"emoji": 5})), checkOK); err == nil {
		t.Fatal("expected non-string emoji error")
	}
	if _, err := runtime.addDiscordReactionWithAccess(ctx, sendNode(reactionParams(map[string]any{"emoji": "bad emoji"})), checkOK); err == nil {
		t.Fatal("expected invalid emoji error")
	}
	noAccountReaction := sendNode(reactionParams(nil))
	noAccountReaction.Account = nil
	if _, err := runtime.addDiscordReactionWithAccess(ctx, noAccountReaction, checkOK); err == nil {
		t.Fatal("expected missing account reaction error")
	}
	if _, err := runtime.addDiscordReactionWithAccess(ctx, sendNode(reactionParams(nil)), checkErr); err == nil {
		t.Fatal("expected reaction access error")
	}
	if _, err := runtime.addDiscordReactionWithAccess(ctx, sendNode(reactionParams(nil)), checkOK); err == nil {
		t.Fatal("expected missing bot token reaction error")
	}
}

func TestDiscordEventHandlersExtraBranches(t *testing.T) {
	ctx := context.Background()
	req := func(event string, params map[string]any, payload map[string]any) workflow.ProviderEventRequest {
		return workflow.ProviderEventRequest{
			Event:      event,
			Occurrence: "occ",
			Node:       discordTestNode(workflow.KindAction, discordActionMessageReceived, params),
			Payload:    payload,
		}
	}
	if matches, err := handleDiscordMessageEvent(ctx, req("unknown", nil, nil)); err != nil || matches != nil {
		t.Fatalf("unknown message event = %v %v", matches, err)
	}
	if _, err := handleDiscordMessageEvent(ctx, req("", map[string]any{}, map[string]any{})); err == nil {
		t.Fatal("expected missing node channel error")
	}
	if _, err := handleDiscordMessageEvent(ctx, req("", map[string]any{"channel_id": "123"}, map[string]any{})); err == nil {
		t.Fatal("expected payload missing channel error")
	}
	if matches, err := handleDiscordMessageEvent(ctx, req("", map[string]any{"channel_id": "123"}, map[string]any{"channel_id": "999"})); err != nil || matches != nil {
		t.Fatalf("mismatched channel = %v %v", matches, err)
	}
	basePayload := func() map[string]any {
		return map[string]any{
			"channel_id": "123",
			"id":         "456",
			"guild_id":   "789",
			"content":    "hello",
			"timestamp":  "2026-01-01T00:00:00Z",
			"author":     map[string]any{"id": "111", "username": "alice"},
		}
	}
	payload := basePayload()
	delete(payload, "id")
	if _, err := handleDiscordMessageEvent(ctx, req("", map[string]any{"channel_id": "123"}, payload)); err == nil {
		t.Fatal("expected missing message id error")
	}
	payload = basePayload()
	payload["guild_id"] = "bad"
	if _, err := handleDiscordMessageEvent(ctx, req("", map[string]any{"channel_id": "123"}, payload)); err == nil {
		t.Fatal("expected invalid guild id error")
	}
	payload = basePayload()
	payload["webhook_id"] = "bad"
	if _, err := handleDiscordMessageEvent(ctx, req("", map[string]any{"channel_id": "123"}, payload)); err == nil {
		t.Fatal("expected invalid webhook id error")
	}
	payload = basePayload()
	payload["author_id"] = "bad"
	if _, err := handleDiscordMessageEvent(ctx, req("", map[string]any{"channel_id": "123"}, payload)); err == nil {
		t.Fatal("expected invalid author id error")
	}
	for _, mutate := range []func(map[string]any){
		func(p map[string]any) { p["author"] = map[string]any{"id": "111", "username": "bot", "bot": true} },
		func(p map[string]any) { p["self"] = true },
		func(p map[string]any) { p["webhook_id"] = "222" },
	} {
		payload = basePayload()
		mutate(payload)
		if matches, err := handleDiscordMessageEvent(ctx, req("", map[string]any{"channel_id": "123"}, payload)); err != nil || matches != nil {
			t.Fatalf("ignored message payload = %v %v", matches, err)
		}
	}
	payload = basePayload()
	payload["author"] = " Bob "
	payload["author_id"] = "111"
	matches, err := handleDiscordMessageEvent(ctx, req("", map[string]any{"channel_id": "123"}, payload))
	if err != nil || len(matches) != 1 || matches[0].EventKey != "discord:message:456" {
		t.Fatalf("valid message event = %+v err=%v", matches, err)
	}
	payload = basePayload()
	payload["author"] = map[string]any{}
	delete(payload, "id")
	payload["message_id"] = "456"
	matches, err = handleDiscordMessageEvent(ctx, req("", map[string]any{"channel_id": "123"}, payload))
	if err != nil || len(matches) != 1 {
		t.Fatalf("message without author id = %+v err=%v", matches, err)
	}

	// Reaction event branches.
	rreq := func(event string, params, payload map[string]any) workflow.ProviderEventRequest {
		return workflow.ProviderEventRequest{
			Event:      event,
			Occurrence: "",
			Node:       discordTestNode(workflow.KindAction, discordActionReactionAdded, params),
			Payload:    payload,
		}
	}
	if matches, err := handleDiscordReactionEvent(ctx, rreq("unknown", nil, nil)); err != nil || matches != nil {
		t.Fatalf("unknown reaction event = %v %v", matches, err)
	}
	if _, err := handleDiscordReactionEvent(ctx, rreq("", map[string]any{}, nil)); err == nil {
		t.Fatal("expected missing reaction channel param error")
	}
	if _, err := handleDiscordReactionEvent(ctx, rreq("", map[string]any{"channel_id": "123", "message_id": 5}, nil)); err == nil {
		t.Fatal("expected invalid message filter error")
	}
	if _, err := handleDiscordReactionEvent(ctx, rreq("", map[string]any{"channel_id": "123", "emoji": 5}, nil)); err == nil {
		t.Fatal("expected invalid emoji filter error")
	}
	reactionBase := func() map[string]any {
		return map[string]any{
			"channel_id": "123",
			"message_id": "456",
			"user_id":    "111",
			"guild_id":   "789",
			"emoji":      "👍",
			"username":   "alice",
		}
	}
	if _, err := handleDiscordReactionEvent(ctx, rreq("", map[string]any{"channel_id": "123"}, map[string]any{})); err == nil {
		t.Fatal("expected missing payload channel error")
	}
	if matches, err := handleDiscordReactionEvent(ctx, rreq("", map[string]any{"channel_id": "123"}, map[string]any{"channel_id": "999"})); err != nil || matches != nil {
		t.Fatalf("reaction channel mismatch = %v %v", matches, err)
	}
	payload = reactionBase()
	payload["channel_id"] = "123"
	if _, err := handleDiscordReactionEvent(ctx, rreq("", map[string]any{"channel_id": "123"}, map[string]any{"channel_id": "123"})); err == nil {
		t.Fatal("expected missing reaction message id error")
	}
	if matches, err := handleDiscordReactionEvent(ctx, rreq("", map[string]any{"channel_id": "123", "message_id": "999"}, reactionBase())); err != nil || matches != nil {
		t.Fatalf("reaction message filter mismatch = %v %v", matches, err)
	}
	payload = reactionBase()
	payload["guild_id"] = "bad"
	if _, err := handleDiscordReactionEvent(ctx, rreq("", map[string]any{"channel_id": "123"}, payload)); err == nil {
		t.Fatal("expected invalid reaction guild id error")
	}
	payload = reactionBase()
	payload["user_id"] = "bad"
	if _, err := handleDiscordReactionEvent(ctx, rreq("", map[string]any{"channel_id": "123"}, payload)); err == nil {
		t.Fatal("expected invalid reaction user id error")
	}
	for _, mutate := range []func(map[string]any){
		func(p map[string]any) {
			p["member"] = map[string]any{"user": map[string]any{"username": "bot", "bot": true}}
		},
		func(p map[string]any) { p["self"] = true },
		func(p map[string]any) { p["bot"] = true },
		func(p map[string]any) { p["emoji"] = "👎" },
	} {
		payload = reactionBase()
		mutate(payload)
		params := map[string]any{"channel_id": "123"}
		if _, isFilter := payload["emoji"]; isFilter && payload["emoji"] == "👎" {
			params["emoji"] = "👍"
		}
		if matches, err := handleDiscordReactionEvent(ctx, rreq("", params, payload)); err != nil || matches != nil {
			t.Fatalf("ignored reaction payload = %v %v", matches, err)
		}
	}
	// Missing emoji payload error.
	payload = reactionBase()
	delete(payload, "emoji")
	if _, err := handleDiscordReactionEvent(ctx, rreq("", map[string]any{"channel_id": "123"}, payload)); err == nil {
		t.Fatal("expected missing emoji payload error")
	}
	// Member username and valid event with static occurrence.
	payload = reactionBase()
	payload["member"] = map[string]any{"user": map[string]any{"username": "member-name"}}
	delete(payload, "username")
	matches, err = handleDiscordReactionEvent(ctx, rreq("", map[string]any{"channel_id": "123", "message_id": "456", "emoji": "👍"}, payload))
	if err != nil || len(matches) != 1 || !strings.Contains(matches[0].EventKey, ":static") {
		t.Fatalf("valid reaction event = %+v err=%v", matches, err)
	}
	if matches[0].Payload["username"] != "member-name" {
		t.Fatalf("reaction username = %v", matches[0].Payload["username"])
	}
}
