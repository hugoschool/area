package connectors

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	"golang.org/x/oauth2"

	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/providers"
	"github.com/hugoschool/area/backend/workflow"
)

func TestDiscordHTTPHelpers(t *testing.T) {
	if got, err := (&Runtime{}).discordAPIBaseURL(); err != nil || got != defaultDiscordAPIBaseURL {
		t.Fatalf("default base URL = %q err=%v", got, err)
	}
	if got, err := (&Runtime{discordAPIBase: "http://example.com/api/"}).discordAPIBaseURL(); err != nil || got != "http://example.com/api" {
		t.Fatalf("custom base URL = %q err=%v", got, err)
	}
	if _, err := (&Runtime{discordAPIBase: "ftp://example.com"}).discordAPIBaseURL(); err == nil {
		t.Fatal("expected invalid API base URL error")
	}
	if _, err := (&Runtime{discordAPIBase: "http://bad host/"}).discordAPIBaseURL(); err == nil {
		t.Fatal("expected invalid API base URL error")
	}
	if token, err := (&Runtime{discordBot: "  bot-token "}).discordBotToken(); err != nil || token != "bot-token" {
		t.Fatalf("bot token = %q err=%v", token, err)
	}
	if _, err := (&Runtime{}).discordBotToken(); err == nil {
		t.Fatal("expected missing bot token error")
	}
	client := (&Runtime{}).discordRESTHTTPClient()
	if client == nil || client.Transport == nil {
		t.Fatal("expected REST HTTP client")
	}
	customTransport := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok")), Header: http.Header{}}, nil
	})
	custom := &Runtime{client: &http.Client{Timeout: time.Second, Transport: customTransport}}
	restClient := custom.discordRESTHTTPClient()
	if restClient.Timeout != time.Second {
		t.Fatalf("timeout not copied: %v", restClient.Timeout)
	}
	if _, err := (&discordLimitedTransport{base: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("transport down")
	}), limit: 10}).RoundTrip(httptest.NewRequest(http.MethodGet, "/", nil)); err == nil {
		t.Fatal("expected transport error")
	}
	if resp, err := (&discordLimitedTransport{base: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: nil}, nil
	}), limit: 10}).RoundTrip(httptest.NewRequest(http.MethodGet, "/", nil)); err != nil || resp.Body != nil {
		t.Fatalf("nil body transport resp=%+v err=%v", resp, err)
	}

	body := &discordLimitedBody{ReadCloser: io.NopCloser(strings.NewReader("abcdef")), remaining: 3}
	if n, err := body.Read(nil); n != 0 || err != nil {
		t.Fatalf("zero-length read = %d err=%v", n, err)
	}
	buf := make([]byte, 10)
	n, err := body.Read(buf)
	if n != 3 || err != nil || string(buf[:n]) != "abc" {
		t.Fatalf("limited read = %d %q err=%v", n, buf[:n], err)
	}
	if _, err := body.Read(buf); !errors.Is(err, errDiscordRESTResponseTooLarge) {
		t.Fatalf("expected response too large, got %v", err)
	}
	exact := &discordLimitedBody{ReadCloser: io.NopCloser(strings.NewReader("")), remaining: 0}
	if _, err := exact.Read(buf); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
	stuck := &discordLimitedBody{ReadCloser: zeroReader{}, remaining: 0}
	if _, err := stuck.Read(buf); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("expected unexpected EOF, got %v", err)
	}
	if got := discordSafeTextWithLimit("  secret value  ", 4, "secret"); !strings.HasPrefix(got, "[red") {
		t.Fatalf("safe text = %q", got)
	}
	if got := discordSafeText("a secret", "", "secret"); got != "a [redacted]" {
		t.Fatalf("safe text = %q", got)
	}
	if markDiscordTransient(nil) != nil {
		t.Fatal("nil transient error should be nil")
	}
	transient := markDiscordTransient(errors.New("boom"))
	var typed *discordTransientError
	if !errors.As(transient, &typed) || typed.Error() != "boom" || typed.Unwrap().Error() != "boom" {
		t.Fatalf("unexpected transient error: %v", transient)
	}
}

type zeroReader struct{}

func (zeroReader) Read([]byte) (int, error) { return 0, nil }
func (zeroReader) Close() error             { return nil }

func TestDiscordErrorFormatting(t *testing.T) {
	if status, code := discordRESTErrorStatus(nil); status != 0 || code != 0 {
		t.Fatal("nil error status should be zero")
	}
	if status, code := discordRESTErrorStatus(errors.New("x")); status != 0 || code != 0 {
		t.Fatal("non-rest error status should be zero")
	}
	restErr := &rest.Error{Response: &http.Response{StatusCode: 403}, Code: rest.JSONErrorCodeMissingAccess}
	if status, code := discordRESTErrorStatus(restErr); status != 403 || code != rest.JSONErrorCodeMissingAccess {
		t.Fatalf("rest status=%d code=%v", status, code)
	}
	if status, _ := discordRESTErrorStatus(&rest.Error{}); status != 0 {
		t.Fatal("rest error without response should have zero status")
	}
	if discordRESTErrorDetail(nil) != "" {
		t.Fatal("nil error detail should be empty")
	}
	details := []struct {
		err  error
		want string
	}{
		{&rest.Error{Response: &http.Response{StatusCode: 400}, Code: 123, Message: "msg"}, "HTTP 400, code 123: msg"},
		{&rest.Error{Response: &http.Response{StatusCode: 400}, Code: 123}, "HTTP 400, code 123"},
		{&rest.Error{Response: &http.Response{StatusCode: 400}, Message: "msg"}, "HTTP 400: msg"},
		{&rest.Error{Response: &http.Response{StatusCode: 400}}, "HTTP 400"},
		{&rest.Error{Message: "msg"}, "(msg)"},
		{&rest.Error{}, "request failed"},
		{errors.New("plain"), "(plain)"},
	}
	for _, tc := range details {
		if got := discordRESTErrorDetail(tc.err, "secret"); !strings.Contains(got, tc.want) {
			t.Fatalf("detail(%#v) = %q, want containing %q", tc.err, got, tc.want)
		}
	}
	if got := discordRESTErrorDetail(errors.New("secret failure"), "secret"); strings.Contains(got, "secret failure") || !strings.Contains(got, "[redacted]") {
		t.Fatalf("detail did not redact secret: %q", got)
	}

	// Channel lookup error branches.
	runtime := &Runtime{providers: providers.NewRegistry()}
	_ = runtime
	if err := (&Runtime{}).discordChannelLookupError("123", &rest.Error{Response: &http.Response{StatusCode: 401}}, "bot"); err == nil || !strings.Contains(err.Error(), "bot token was rejected") {
		t.Fatalf("401 lookup error = %v", err)
	}
	if err := (&Runtime{}).discordChannelLookupError("123", &rest.Error{Response: &http.Response{StatusCode: 404}}, "bot"); err == nil || !strings.Contains(err.Error(), "was not found") || strings.Contains(err.Error(), "bot") {
		t.Fatalf("404 lookup error = %v", err)
	}
	if err := (&Runtime{}).discordChannelLookupError("123", &rest.Error{Code: rest.JSONErrorCodeUnknownChannel}, "bot"); err == nil || !strings.Contains(err.Error(), "was not found") {
		t.Fatalf("unknown channel lookup error = %v", err)
	}
	if err := (&Runtime{}).discordChannelLookupError("123", &rest.Error{Response: &http.Response{StatusCode: 403}}, "bot"); err == nil || !strings.Contains(err.Error(), "lacks permission") {
		t.Fatalf("403 lookup error = %v", err)
	}
	if err := (&Runtime{}).discordChannelLookupError("123", &rest.Error{Response: &http.Response{StatusCode: 500}}, "bot"); err == nil || !strings.Contains(err.Error(), "looking up channel") {
		t.Fatalf("default lookup error = %v", err)
	}
	var transient *discordTransientError
	if !errors.As((&Runtime{}).discordChannelLookupError("123", errors.New("network"), "bot"), &transient) {
		t.Fatal("default lookup error should be transient")
	}
	for status, want := range map[int]string{401: "authorization failed", 403: "guilds scope", 500: "fetching linked account guilds failed"} {
		err := discordAccountGuildsError(&rest.Error{Response: &http.Response{StatusCode: status}}, "token")
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("guilds error %d = %v", status, err)
		}
	}
	if err := discordAccountGuildsError(errors.New("other"), "token"); err == nil || !errors.As(err, &transient) {
		t.Fatalf("default guilds error = %v", err)
	}

	// Token refresh error branches.
	response := &http.Response{Status: "400 Bad Request", StatusCode: 400}
	if err := discordTokenRefreshError(&oauth2.RetrieveError{Response: response, ErrorCode: "invalid_grant"}, "secret"); err == nil || strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatalf("refresh 400 error = %v", err)
	}
	if err := discordTokenRefreshError(&oauth2.RetrieveError{Response: response}); err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("refresh status-only error = %v", err)
	}
	if err := discordTokenRefreshError(&oauth2.RetrieveError{ErrorCode: "invalid_grant"}); err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatalf("refresh code-only error = %v", err)
	}
	if err := discordTokenRefreshError(errors.New("network")); err == nil || !errors.As(err, &transient) {
		t.Fatalf("generic refresh error = %v", err)
	}
	if err := discordTokenRefreshError(&oauth2.RetrieveError{Response: &http.Response{StatusCode: 500, Status: "500"}}); !errors.As(err, &transient) {
		t.Fatal("500 refresh error should be transient")
	}
	if err := discordTokenRefreshError(&oauth2.RetrieveError{Response: &http.Response{StatusCode: 429, Status: "429"}}); !errors.As(err, &transient) {
		t.Fatal("429 refresh error should be transient")
	}
}

func TestDiscordParamAndEmojiHelpers(t *testing.T) {
	for _, valid := range []string{"1", "1234567890123456789"} {
		if id, normalized, err := parseDiscordSnowflakeString(valid); err != nil || id == 0 || normalized != valid {
			t.Fatalf("parse snowflake %q = %d %q %v", valid, id, normalized, err)
		}
	}
	for _, invalid := range []string{"", "abc", "0123", "0", "123456789012345678901"} {
		if _, _, err := parseDiscordSnowflakeString(invalid); err == nil {
			t.Fatalf("expected invalid snowflake %q", invalid)
		}
	}
	if _, _, err := discordSnowflakeParam(map[string]any{}, "channel_id"); err == nil {
		t.Fatal("expected missing snowflake error")
	}
	if _, _, err := discordSnowflakeParam(map[string]any{"channel_id": nil}, "channel_id"); err == nil {
		t.Fatal("expected nil snowflake error")
	}
	if _, _, err := discordSnowflakeParam(map[string]any{"channel_id": 123}, "channel_id"); err == nil {
		t.Fatal("expected non-string snowflake error")
	}
	if _, _, err := discordSnowflakeParam(map[string]any{"channel_id": "bad"}, "channel_id"); err == nil {
		t.Fatal("expected malformed snowflake error")
	}
	if id, normalized, err := discordSnowflakeParam(map[string]any{"channel_id": " 123 "}, "channel_id"); err != nil || id == 0 || normalized != "123" {
		t.Fatalf("valid snowflake param = %d %q %v", id, normalized, err)
	}
	if _, _, ok, err := optionalDiscordSnowflakeParam(map[string]any{}, "message_id"); ok || err != nil {
		t.Fatal("missing optional snowflake should be empty")
	}
	if _, _, ok, err := optionalDiscordSnowflakeParam(map[string]any{"message_id": "  "}, "message_id"); ok || err != nil {
		t.Fatal("blank optional snowflake should be empty")
	}
	if _, _, _, err := optionalDiscordSnowflakeParam(map[string]any{"message_id": 1}, "message_id"); err == nil {
		t.Fatal("expected optional non-string error")
	}
	if _, _, _, err := optionalDiscordSnowflakeParam(map[string]any{"message_id": "bad"}, "message_id"); err == nil {
		t.Fatal("expected optional malformed error")
	}
	if id, normalized, ok, err := optionalDiscordSnowflakeParam(map[string]any{"message_id": "123"}, "message_id"); err != nil || !ok || id == 0 || normalized != "123" {
		t.Fatalf("optional snowflake = %d %q %v %v", id, normalized, ok, err)
	}
	for _, tc := range []struct {
		params map[string]any
		want   string
	}{
		{map[string]any{}, "content is required"},
		{map[string]any{"content": nil}, "content is required"},
		{map[string]any{"content": 5}, "content must be text"},
		{map[string]any{"content": string([]byte{0xff})}, "valid UTF-8"},
		{map[string]any{"content": "   "}, "content is required"},
		{map[string]any{"content": strings.Repeat("a", discordMaxContentRunes+1)}, "at most"},
	} {
		if _, err := discordMessageContentParam(tc.params); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("content params %+v err=%v want %q", tc.params, err, tc.want)
		}
	}
	if content, err := discordMessageContentParam(map[string]any{"content": "hello"}); err != nil || content != "hello" {
		t.Fatalf("valid content = %q err=%v", content, err)
	}
	if !validDiscordEmojiName("valid_Name1") || validDiscordEmojiName("bad-name") || validDiscordEmojiName("") {
		t.Fatal("emoji name validation failed")
	}
	emojiCases := []struct {
		raw     string
		errWant string
		rawWant string
	}{
		{"", "emoji is required", ""},
		{":", "Unicode or a custom", ""},
		{"a:b:c", "Unicode or a custom", ""},
		{":123", "Unicode or a custom", ""},
		{"bad-name:123", "Unicode or a custom", ""},
		{"name:", "Unicode or a custom", ""},
		{"name:bad", "snowflake", ""},
		{"name:0123", "snowflake", ""},
		{"name:123", "", "name:123"},
		{"👍", "", "👍"},
		{string([]byte{0xff}), "valid UTF-8", ""},
		{strings.Repeat("😀", 33), "too long", ""},
		{"a b", "Unicode or a custom", ""},
	}
	for _, tc := range emojiCases {
		emoji, err := parseDiscordEmoji(tc.raw)
		if tc.errWant != "" {
			if err == nil || !strings.Contains(err.Error(), tc.errWant) {
				t.Fatalf("parse emoji %q err=%v want %q", tc.raw, err, tc.errWant)
			}
			continue
		}
		if err != nil || emoji.Raw != tc.rawWant {
			t.Fatalf("parse emoji %q = %+v err=%v", tc.raw, emoji, err)
		}
	}
	if emoji, err := parseDiscordEmoji("name:123"); err != nil || !emoji.Custom || emoji.ID != "123" {
		t.Fatalf("custom emoji = %+v err=%v", emoji, err)
	}
	if emoji, err := optionalDiscordEmojiParam(map[string]any{}, "emoji"); err != nil || emoji != nil {
		t.Fatalf("missing optional emoji = %+v err=%v", emoji, err)
	}
	if emoji, err := optionalDiscordEmojiParam(map[string]any{"emoji": " "}, "emoji"); err != nil || emoji != nil {
		t.Fatalf("blank optional emoji = %+v err=%v", emoji, err)
	}
	if _, err := optionalDiscordEmojiParam(map[string]any{"emoji": 1}, "emoji"); err == nil {
		t.Fatal("expected non-string optional emoji error")
	}
	if _, err := optionalDiscordEmojiParam(map[string]any{"emoji": "bad emoji"}, "emoji"); err == nil {
		t.Fatal("expected invalid optional emoji error")
	}
	if emoji, err := optionalDiscordEmojiParam(map[string]any{"emoji": "👍"}, "emoji"); err != nil || emoji == nil {
		t.Fatalf("valid optional emoji = %+v err=%v", emoji, err)
	}
	if got := discordEmojiPath(discordEmoji{Name: "n", ID: "1", Custom: true}); got != "n%3A1" {
		t.Fatalf("custom emoji path = %q", got)
	}
	name := "name"
	id := snowflake.ID(123)
	if got := discordEmojiFromPartial(discord.PartialEmoji{ID: &id}); got != "123" {
		t.Fatalf("partial emoji id only = %q", got)
	}
	if got := discordEmojiFromPartial(discord.PartialEmoji{Name: &name, ID: &id}); got != "name:123" {
		t.Fatalf("partial emoji name+id = %q", got)
	}
	if got := discordEmojiFromPartial(discord.PartialEmoji{Name: &name}); got != "name" {
		t.Fatalf("partial emoji name = %q", got)
	}
	if got := discordEmojiFromPartial(discord.PartialEmoji{}); got != "" {
		t.Fatalf("empty partial emoji = %q", got)
	}
}

func TestDiscordEventEmojiAndPayloadHelpers(t *testing.T) {
	for _, tc := range []struct {
		name    string
		payload map[string]any
		want    string
	}{
		{name: "raw unicode", payload: map[string]any{"emoji": "👍"}, want: "👍"},
		{name: "raw custom", payload: map[string]any{"emoji": "name:123"}, want: "name:123"},
		{name: "map id and name", payload: map[string]any{"emoji": map[string]any{"id": "123", "name": "name"}}, want: "name:123"},
		{name: "top-level id and name", payload: map[string]any{"emoji_id": "123", "emoji_name": "name"}, want: "name:123"},
		{name: "id with raw name", payload: map[string]any{"emoji_id": "123", "emoji": "name:123"}, want: "name:123"},
		{name: "id only", payload: map[string]any{"emoji_id": "123"}, want: "123"},
		{name: "name with colon not valid custom", payload: map[string]any{"emoji_id": "123", "emoji": "bad-name:123"}, want: "123"},
		{name: "name only", payload: map[string]any{"emoji_name": "👍"}, want: "👍"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := discordEmojiFromEventPayload(tc.payload)
			if err != nil || got.Raw != tc.want {
				t.Fatalf("emoji = %+v err=%v, want raw %q", got, err, tc.want)
			}
		})
	}
	for _, payload := range []map[string]any{
		{},
		{"emoji_id": "bad"},
		{"emoji_id": "123", "emoji_name": "bad-name"},
	} {
		if _, err := discordEmojiFromEventPayload(payload); err == nil {
			t.Fatalf("expected emoji payload error for %v", payload)
		}
	}

	if _, err := payloadSnowflake(map[string]any{}, "id", true); err == nil {
		t.Fatal("expected missing required snowflake error")
	}
	if got, err := payloadSnowflake(map[string]any{}, "id", false); err != nil || got != "" {
		t.Fatalf("missing optional snowflake = %q err=%v", got, err)
	}
	if _, err := payloadSnowflake(map[string]any{"id": "bad"}, "id", true); err == nil {
		t.Fatal("expected invalid payload snowflake error")
	}
	if got, err := payloadSnowflake(map[string]any{"id": " 123 "}, "id", true); err != nil || got != "123" {
		t.Fatalf("valid payload snowflake = %q err=%v", got, err)
	}
	if payloadStringValue(map[string]any{"k": 1}, "k") != "" || payloadBoolValue(map[string]any{"k": "true"}, "k") {
		t.Fatal("payload helpers type checks failed")
	}
	if payloadStringValueFromRaw(map[string]any{"k": " v "}, "k") != " v " {
		t.Fatal("raw payload string should not trim")
	}

}

func TestDiscordTokenRefreshAndAccessHelpers(t *testing.T) {
	tokenFailure := discordTokenRefreshError(errors.New("x"))
	_ = tokenFailure
	if discordTokenNeedsRefresh(nil) != true || discordTokenNeedsRefresh(&oauth2.Token{}) != true {
		t.Fatal("empty token should need refresh")
	}
	if discordTokenNeedsRefresh(&oauth2.Token{AccessToken: "x", Expiry: time.Now().Add(-time.Minute)}) != true {
		t.Fatal("expired token should need refresh")
	}
	if discordTokenNeedsRefresh(&oauth2.Token{AccessToken: "x", Expiry: time.Now().Add(time.Hour)}) != false {
		t.Fatal("valid token should not need refresh")
	}
	refresher := discordAccountTokenRefresher{}
	if _, err := refresher.RefreshAccountToken(context.Background(), 1, 2, "google"); err == nil {
		t.Fatal("expected unexpected provider error")
	}
	if _, err := refresher.RefreshAccountToken(context.Background(), 0, 2, discordService); err == nil {
		t.Fatal("expected invalid user error")
	}
	if _, err := refresher.RefreshAccountToken(context.Background(), 1, 0, discordService); err == nil {
		t.Fatal("expected invalid account error")
	}
	if _, err := refresher.RefreshAccountToken(context.Background(), 1, 2, discordService); err == nil {
		t.Fatal("expected unconfigured runtime error")
	}
	refresher.runtime = NewRuntime(Dependencies{})
	if _, err := refresher.RefreshAccountToken(context.Background(), 1, 2, discordService); err == nil {
		t.Fatal("expected missing db error")
	}

	db := setupDiscordTestDB(t)
	user := createDiscordTestUser(t, db)
	account := createDiscordTestAccount(t, db, user.ID, "access", "refresh", nil)
	runtime := NewRuntime(Dependencies{DB: db, AllowPrivateTargets: true})
	if token, err := runtime.discordUserAccessToken(context.Background(), user.ID); err != nil || token != "access" {
		t.Fatalf("user access token = %q err=%v", token, err)
	}
	if _, err := runtime.discordUserAccessToken(context.Background(), 0); err == nil {
		t.Fatal("expected invalid user id error")
	}
	if _, err := (&Runtime{}).discordUserAccessToken(context.Background(), 1); err == nil {
		t.Fatal("expected missing db error")
	}
	if _, err := runtime.discordUserAccessToken(context.Background(), 9999999); err == nil {
		t.Fatal("expected missing account error")
	}
	if token, err := runtime.discordAccessTokenForAccount(context.Background(), user.ID, account.ID); err != nil || token != "access" {
		t.Fatalf("account access token = %q err=%v", token, err)
	}
	if _, err := runtime.discordAccessTokenForAccount(context.Background(), 0, account.ID); err == nil {
		t.Fatal("expected invalid ids error")
	}
	if _, err := runtime.discordAccessTokenForAccount(context.Background(), user.ID, 0); err == nil {
		t.Fatal("expected invalid ids error")
	}
	if _, err := (&Runtime{}).discordAccessTokenForAccount(context.Background(), user.ID, account.ID); err == nil {
		t.Fatal("expected missing db error")
	}
	if _, err := refresherWithRuntime(runtime).RefreshAccountToken(context.Background(), user.ID, account.ID, discordService); err != nil {
		t.Fatalf("valid refresh account token: %v", err)
	}
	discardDiscordConn(nil)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := sqlDB.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	discardDiscordConn(conn)

	refreshRuntime := NewRuntime(Dependencies{AllowPrivateTargets: true})
	if _, err := refreshRuntime.discordRefreshOAuthToken(context.Background(), nil, "", ""); err == nil {
		t.Fatal("expected nil token error")
	}
	if _, err := refreshRuntime.discordRefreshOAuthToken(context.Background(), &oauth2.Token{}, "", ""); err == nil {
		t.Fatal("expected refresh token required error")
	}
	if _, err := refreshRuntime.discordRefreshOAuthToken(context.Background(), &oauth2.Token{RefreshToken: "r"}, "", ""); err == nil {
		t.Fatal("expected provider registry required error")
	}
	registry := providers.NewRegistry()
	if err := registry.Register(providers.Provider{
		ID: discordService, Name: "Discord", Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{AuthURL: "https://example.com/auth", TokenURL: "https://example.com/token"},
	}); err != nil {
		t.Fatal(err)
	}
	refreshRuntime.providers = registry
	if _, err := refreshRuntime.discordRefreshOAuthToken(context.Background(), &oauth2.Token{RefreshToken: "r"}, "", ""); err == nil {
		t.Fatal("expected provider unconfigured error")
	}
	if err := registry.Register(providers.Provider{
		ID: discordService, Name: "Discord", Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			ClientID: "client", ClientSecret: "secret",
			AuthURL: "https://example.com/auth", TokenURL: "https://example.com/token",
		},
	}); err == nil {
		t.Fatal("expected duplicate provider registration error")
	}

	// Bot install URL branches.
	if got := (*Runtime)(nil).discordBotInstallURL(); got != "" {
		t.Fatalf("nil runtime install URL = %q", got)
	}
	if got := (&Runtime{}).discordBotInstallURL(); got != "" {
		t.Fatalf("nil providers install URL = %q", got)
	}
	if got := (&Runtime{providers: providers.NewRegistry()}).discordBotInstallURL(); got != "" {
		t.Fatalf("missing provider install URL = %q", got)
	}
	installRegistry := providers.NewRegistry()
	if err := installRegistry.Register(providers.Provider{
		ID: discordService, Name: "Discord", Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			ClientID: "client", ClientSecret: "secret",
			AuthURL: "https://discord.com/oauth2/authorize", TokenURL: "https://discord.com/api/oauth2/token",
			Install: &providers.InstallConfig{Scopes: []string{"bot"}, AuthParams: map[string]string{"permissions": "8"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if got := (&Runtime{providers: installRegistry}).discordBotInstallURL(); !strings.Contains(got, "https://discord.com/oauth2/authorize") {
		t.Fatalf("install URL = %q", got)
	}
	if got := (&Runtime{}).discordBotInviteGuidance(); !strings.Contains(got, "invite the bot") {
		t.Fatalf("guidance = %q", got)
	}
}

func refresherWithRuntime(runtime *Runtime) discordAccountTokenRefresher {
	return discordAccountTokenRefresher{runtime: runtime}
}

func TestDiscordUserGuildsPaginationAndErrors(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Query().Get("after") == "" {
			items := make([]string, 200)
			for i := range items {
				items[i] = fmt.Sprintf(`{"id":"%d","name":"g%d","owner":false,"permissions":"0"}`, i+1, i)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("[" + strings.Join(items, ",") + "]"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":"999","name":"last","owner":false,"permissions":"0"}]`))
	}))
	defer server.Close()
	client := rest.New(rest.NewClient("bot", rest.WithURL(server.URL), rest.WithLogger(discordDiscardLogger)))
	guilds, err := discordUserGuilds(context.Background(), client, "token")
	if err != nil || len(guilds) != 201 || calls != 2 {
		t.Fatalf("guilds = %d err=%v calls=%d", len(guilds), err, calls)
	}
	errorServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"failed"}`))
	}))
	defer errorServer.Close()
	errorClient := rest.New(rest.NewClient("bot", rest.WithURL(errorServer.URL), rest.WithLogger(discordDiscardLogger)))
	if _, err := discordUserGuilds(context.Background(), errorClient, "token"); err == nil {
		t.Fatal("expected guilds error")
	}
}

func TestDiscordUserValidationAndRefreshErrors(t *testing.T) {
	// validateDiscordChannelAccess invalid channel.
	runtime := &Runtime{}
	if err := runtime.validateDiscordChannelAccess(context.Background(), 1, "bad"); err == nil {
		t.Fatal("expected invalid channel error")
	}
	// Missing bot token.
	if err := runtime.validateDiscordChannelAccess(context.Background(), 1, "123"); err == nil {
		t.Fatal("expected missing bot token error")
	}
	// Node validators.
	validator := discordNodeValidator{runtime: runtime}
	if err := validator.ValidateNode(context.Background(), workflowProviderValidationRequest("other", "send_message")); err != nil {
		t.Fatalf("unrelated service validation: %v", err)
	}
	unknownKindReq := workflowProviderValidationRequest(discordService, "send_message")
	unknownKindReq.Node.Kind = "condition"
	if err := validator.ValidateNode(context.Background(), unknownKindReq); err != nil {
		t.Fatalf("unknown kind validation: %v", err)
	}
	validationReq := workflow.ProviderNodeValidationRequest{UserID: 1, Node: models.WorkflowNode{Kind: workflow.KindReaction, Service: discordService, Name: "unknown", Params: map[string]any{}}}
	if err := validateDiscordReactionNode(context.Background(), validationReq, validationReq.Node, nil); err != nil {
		t.Fatalf("unknown reaction validation: %v", err)
	}
	validationReq.Node.Kind = workflow.KindAction
	if err := validateDiscordTriggerNode(context.Background(), validationReq, validationReq.Node, nil); err != nil {
		t.Fatalf("unknown trigger validation: %v", err)
	}
	// Validation error classification.
	if discordNodeValidationError(nil) != nil {
		t.Fatal("nil validation error should be nil")
	}
	if err := discordNodeValidationError(context.Canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("context error should be preserved: %v", err)
	}
	transientErr := markDiscordTransient(errors.New("transient"))
	if err := discordNodeValidationError(transientErr); err != transientErr {
		t.Fatalf("transient should be preserved: %v", err)
	}
	if err := discordNodeValidationError(errors.New("bad")); err == nil || !strings.Contains(err.Error(), "discord: bad") {
		t.Fatalf("validation error = %v", err)
	}
	if err := discordNodeValidationError(errors.New("discord: already")); err == nil || strings.Count(err.Error(), "discord:") != 1 {
		t.Fatalf("prefixed validation error = %v", err)
	}
}

func workflowProviderValidationRequest(service, name string) workflow.ProviderNodeValidationRequest {
	return workflow.ProviderNodeValidationRequest{
		UserID: 1,
		Node:   models.WorkflowNode{Kind: workflow.KindReaction, Service: service, Name: name, Params: map[string]any{}},
	}
}

func TestDiscordAccountRefreshAndTokenErrorHelpers(t *testing.T) {
	// Account refresh error branches with linked expired account are covered by
	// integration tests; here cover the simple validation branches and token saving.
	db := setupDiscordTestDB(t)
	user := createDiscordTestUser(t, db)
	expired := time.Now().Add(-time.Hour)
	account := createDiscordTestAccount(t, db, user.ID, "expired", "", &expired)
	refresher := discordAccountTokenRefresher{runtime: NewRuntime(Dependencies{DB: db, AllowPrivateTargets: true})}
	if _, err := refresher.RefreshAccountToken(context.Background(), user.ID, account.ID, discordService); err == nil || !strings.Contains(err.Error(), "no refresh token") {
		t.Fatalf("expected no refresh token error, got %v", err)
	}
	otherUser := createDiscordTestUser(t, db)
	missing := models.OAuthAccount{UserID: otherUser.ID, Provider: discordService, ProviderUserID: fmt.Sprintf("missing-%d", time.Now().UnixNano()), AccessToken: "x"}
	if err := db.Create(&missing).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Where("id = ?", missing.ID).Delete(&models.OAuthAccount{}) })
	if token, err := refresher.RefreshAccountToken(context.Background(), otherUser.ID, missing.ID, discordService); err != nil || token != "x" {
		t.Fatalf("valid token refresh = %q err=%v", token, err)
	}
	// Context cancellation while waiting for token refresh lock.
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := sqlDB.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	key := fmt.Sprintf("oauth:discord:refresh:%d", account.ID)
	var locked bool
	if err := conn.QueryRowContext(context.Background(), "SELECT pg_try_advisory_lock(hashtextextended($1, 0))", key).Scan(&locked); err != nil || !locked {
		t.Fatalf("lock advisory key: locked=%v err=%v", locked, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	runtime := NewRuntime(Dependencies{DB: db, AllowPrivateTargets: true})
	if _, err := runtime.discordAccessTokenForAccount(ctx, user.ID, account.ID); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded waiting for lock, got %v", err)
	}
}
