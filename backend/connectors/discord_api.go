package connectors

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	"golang.org/x/oauth2"
	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/models"
)

const (
	defaultDiscordAPIBaseURL    = "https://discord.com/api/v10"
	discordRESTTimeout          = 30 * time.Second
	discordMaxContentRunes      = 2000
	discordMaxRESTResponseBytes = 1 << 20
	discordRefreshLockRetry     = 50 * time.Millisecond
	discordTokenSaveTimeout     = 5 * time.Second
)

var (
	discordSnowflakePattern        = regexp.MustCompile(`^[0-9]{1,20}$`)
	discordCustomEmojiNamePattern  = regexp.MustCompile(`^[A-Za-z0-9_]{1,32}$`)
	discordDiscardLogger           = slog.New(slog.NewTextHandler(io.Discard, nil))
	errDiscordRESTResponseTooLarge = errors.New("discord: REST response exceeded size limit")

	discordRESTMu      sync.Mutex
	discordRESTClients = map[string]rest.Rest{}
)

type discordLimitedTransport struct {
	base  http.RoundTripper
	limit int64
}

func (t *discordLimitedTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := t.base.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	if response.Body != nil && t.limit > 0 {
		response.Body = &discordLimitedBody{ReadCloser: response.Body, remaining: t.limit}
	}
	return response, nil
}

type discordLimitedBody struct {
	io.ReadCloser
	remaining int64
}

func (b *discordLimitedBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if b.remaining <= 0 {
		var probe [1]byte
		n, err := b.ReadCloser.Read(probe[:])
		if n > 0 {
			return 0, errDiscordRESTResponseTooLarge
		}
		if err != nil {
			return 0, err
		}
		return 0, io.ErrUnexpectedEOF
	}
	if int64(len(p)) > b.remaining {
		p = p[:b.remaining]
	}
	n, err := b.ReadCloser.Read(p)
	b.remaining -= int64(n)
	return n, err
}

func (r *Runtime) discordRESTHTTPClient() *http.Client {
	baseClient := r.client
	if baseClient == nil {
		baseClient = newOutboundClient(r.allowPrivateTargets)
	}
	base := baseClient.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	return &http.Client{
		Timeout: baseClient.Timeout,
		Transport: &discordLimitedTransport{
			base:  base,
			limit: discordMaxRESTResponseBytes,
		},
		CheckRedirect: baseClient.CheckRedirect,
	}
}

type discordChannelAccessFunc func(ctx context.Context, userID int64, channelID string) error

// discordChannelAccessValidator is an optional test/test-hook override. When
// nil, the runtime performs real Discord access validation.
var discordChannelAccessValidator discordChannelAccessFunc

func (r *Runtime) channelAccessValidator() discordChannelAccessFunc {
	if discordChannelAccessValidator != nil {
		return discordChannelAccessValidator
	}
	return r.validateDiscordChannelAccess
}

func (r *Runtime) discordAPIBaseURL() (string, error) {
	raw := strings.TrimSpace(r.discordAPIBase)
	if raw == "" {
		return defaultDiscordAPIBaseURL, nil
	}
	raw = strings.TrimRight(raw, "/")
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", errors.New("discord: invalid API base URL")
	}
	return raw, nil
}

func (r *Runtime) discordBotToken() (string, error) {
	token := strings.TrimSpace(r.discordBot)
	if token == "" {
		return "", errors.New("discord: DISCORD_BOT_TOKEN is not configured")
	}
	return token, nil
}

func (r *Runtime) discordBotREST() (rest.Rest, string, error) {
	client, token, _, err := r.discordBotRESTDetails()
	return client, token, err
}

func (r *Runtime) discordBotRESTDetails() (rest.Rest, string, string, error) {
	token, err := r.discordBotToken()
	if err != nil {
		return nil, "", "", err
	}
	baseURL, err := r.discordAPIBaseURL()
	if err != nil {
		return nil, "", "", err
	}
	key := baseURL + "\x00" + token
	discordRESTMu.Lock()
	defer discordRESTMu.Unlock()
	if client, ok := discordRESTClients[key]; ok {
		return client, token, baseURL, nil
	}
	client := rest.NewClient(token,
		rest.WithHTTPClient(r.discordRESTHTTPClient()),
		rest.WithURL(baseURL),
		rest.WithLogger(discordDiscardLogger),
		rest.WithRateLimiterConfigOpts(rest.WithRateLimiterLogger(discordDiscardLogger)),
	)
	wrapped := rest.New(client)
	discordRESTClients[key] = wrapped
	return wrapped, token, baseURL, nil
}

// discordTransientError marks provider/DB failures that may succeed on retry.
// ProviderNodeValidator returns these unwrapped so the workflow dispatcher
// keeps the event in the outbox for a backoff retry instead of treating the
// failure as a permanent validation denial.
type discordTransientError struct {
	err error
}

func (e *discordTransientError) Error() string { return e.err.Error() }

func (e *discordTransientError) Unwrap() error { return e.err }

func markDiscordTransient(err error) error {
	if err == nil {
		return nil
	}
	return &discordTransientError{err: err}
}

func discordSafeText(text string, secrets ...string) string {
	return discordSafeTextWithLimit(text, 200, secrets...)
}

func discordSafeTextWithLimit(text string, limit int, secrets ...string) string {
	text = strings.TrimSpace(text)
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		text = strings.ReplaceAll(text, secret, "[redacted]")
	}
	runes := []rune(text)
	if limit > 0 && len(runes) > limit {
		text = string(runes[:limit]) + "…"
	}
	return text
}

func discordRESTErrorStatus(err error) (int, rest.JSONErrorCode) {
	var restErr *rest.Error
	if !errors.As(err, &restErr) {
		return 0, 0
	}
	status := 0
	if restErr.Response != nil {
		status = restErr.Response.StatusCode
	}
	return status, restErr.Code
}

func discordRESTErrorDetail(err error, secrets ...string) string {
	if err == nil {
		return ""
	}
	var restErr *rest.Error
	if errors.As(err, &restErr) {
		status := 0
		if restErr.Response != nil {
			status = restErr.Response.StatusCode
		}
		message := discordSafeText(restErr.Message, secrets...)
		switch {
		case status != 0 && restErr.Code != 0 && message != "":
			return fmt.Sprintf(" (HTTP %d, code %d: %s)", status, restErr.Code, message)
		case status != 0 && restErr.Code != 0:
			return fmt.Sprintf(" (HTTP %d, code %d)", status, restErr.Code)
		case status != 0 && message != "":
			return fmt.Sprintf(" (HTTP %d: %s)", status, message)
		case status != 0:
			return fmt.Sprintf(" (HTTP %d)", status)
		case message != "":
			return fmt.Sprintf(" (%s)", message)
		default:
			return " (request failed)"
		}
	}
	return fmt.Sprintf(" (%s)", discordSafeText(err.Error(), secrets...))
}

func parseDiscordSnowflakeString(raw string) (snowflake.ID, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, "", errors.New("snowflake is required")
	}
	if !discordSnowflakePattern.MatchString(raw) {
		return 0, "", errors.New("must be a numeric snowflake string")
	}
	if strings.HasPrefix(raw, "0") {
		return 0, "", errors.New("must be a valid snowflake string without leading zeros")
	}
	id, err := snowflake.Parse(raw)
	if err != nil || id == 0 {
		return 0, "", errors.New("must be a valid snowflake string")
	}
	return id, id.String(), nil
}

func discordSnowflakeParam(params map[string]any, key string) (snowflake.ID, string, error) {
	raw, present := params[key]
	if !present || raw == nil {
		return 0, "", fmt.Errorf("%s is required", key)
	}
	text, ok := raw.(string)
	if !ok {
		return 0, "", fmt.Errorf("%s must be a snowflake string", key)
	}
	id, normalized, err := parseDiscordSnowflakeString(text)
	if err != nil {
		return 0, "", fmt.Errorf("%s %v", key, err)
	}
	return id, normalized, nil
}

func optionalDiscordSnowflakeParam(params map[string]any, key string) (snowflake.ID, string, bool, error) {
	raw, present := params[key]
	if !present || raw == nil {
		return 0, "", false, nil
	}
	text, ok := raw.(string)
	if !ok {
		return 0, "", false, fmt.Errorf("%s must be a snowflake string", key)
	}
	if strings.TrimSpace(text) == "" {
		return 0, "", false, nil
	}
	id, normalized, err := parseDiscordSnowflakeString(text)
	if err != nil {
		return 0, "", false, fmt.Errorf("%s %v", key, err)
	}
	return id, normalized, true, nil
}

func discordMessageContentParam(params map[string]any) (string, error) {
	raw, present := params["content"]
	if !present || raw == nil {
		return "", errors.New("content is required")
	}
	content, ok := raw.(string)
	if !ok {
		return "", errors.New("content must be text")
	}
	if !utf8.ValidString(content) {
		return "", errors.New("content must be valid UTF-8")
	}
	if strings.TrimSpace(content) == "" {
		return "", errors.New("content is required")
	}
	if utf8.RuneCountInString(content) > discordMaxContentRunes {
		return "", fmt.Errorf("content must be at most %d characters", discordMaxContentRunes)
	}
	return content, nil
}

type discordEmoji struct {
	Raw    string
	Name   string
	ID     string
	Custom bool
}

func validDiscordEmojiName(name string) bool {
	return discordCustomEmojiNamePattern.MatchString(name)
}

func parseDiscordEmoji(raw string) (discordEmoji, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return discordEmoji{}, errors.New("emoji is required")
	}
	if strings.Contains(raw, ":") {
		parts := strings.Split(raw, ":")
		if len(parts) != 2 {
			return discordEmoji{}, errors.New("emoji must be Unicode or a custom name:id value")
		}
		name := strings.TrimSpace(parts[0])
		idText := strings.TrimSpace(parts[1])
		if name == "" || !validDiscordEmojiName(name) || idText == "" {
			return discordEmoji{}, errors.New("emoji must be Unicode or a custom name:id value")
		}
		_, normalized, err := parseDiscordSnowflakeString(idText)
		if err != nil {
			return discordEmoji{}, errors.New("custom emoji id must be a snowflake string")
		}
		return discordEmoji{
			Raw:    name + ":" + normalized,
			Name:   name,
			ID:     normalized,
			Custom: true,
		}, nil
	}
	if !utf8.ValidString(raw) {
		return discordEmoji{}, errors.New("emoji must be valid UTF-8")
	}
	if utf8.RuneCountInString(raw) > 32 {
		return discordEmoji{}, errors.New("emoji is too long")
	}
	for _, r := range raw {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return discordEmoji{}, errors.New("emoji must be Unicode or a custom name:id value")
		}
	}
	return discordEmoji{Raw: raw, Name: raw}, nil
}

func optionalDiscordEmojiParam(params map[string]any, key string) (*discordEmoji, error) {
	raw, present := params[key]
	if !present || raw == nil {
		return nil, nil
	}
	text, ok := raw.(string)
	if !ok {
		return nil, fmt.Errorf("%s must be a string", key)
	}
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	emoji, err := parseDiscordEmoji(text)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", key, err)
	}
	return &emoji, nil
}

func discordEmojiPath(emoji discordEmoji) string {
	if emoji.Custom {
		return url.PathEscape(emoji.Name) + "%3A" + url.PathEscape(emoji.ID)
	}
	return url.PathEscape(emoji.Raw)
}

func discordEmojiFromPartial(emoji discord.PartialEmoji) string {
	name := ""
	if emoji.Name != nil {
		name = strings.TrimSpace(*emoji.Name)
	}
	if emoji.ID != nil && *emoji.ID != 0 {
		if name != "" {
			return name + ":" + emoji.ID.String()
		}
		return emoji.ID.String()
	}
	return name
}

func discordEmojiFromEventPayload(payload map[string]any) (discordEmoji, error) {
	raw := strings.TrimSpace(payloadStringValue(payload, "emoji"))
	id := strings.TrimSpace(payloadStringValue(payload, "emoji_id"))
	name := strings.TrimSpace(payloadStringValue(payload, "emoji_name"))
	if emojiMap, ok := payload["emoji"].(map[string]any); ok {
		raw = ""
		if id == "" {
			id = payloadStringValue(emojiMap, "id")
		}
		if name == "" {
			name = payloadStringValue(emojiMap, "name")
		}
	}
	if id != "" {
		_, normalized, err := parseDiscordSnowflakeString(id)
		if err != nil {
			return discordEmoji{}, errors.New("custom emoji id must be a snowflake string")
		}
		if name == "" && strings.Contains(raw, ":") {
			parts := strings.SplitN(raw, ":", 2)
			candidate := strings.TrimSpace(parts[0])
			if validDiscordEmojiName(candidate) {
				name = candidate
			}
		}
		if name == "" {
			return discordEmoji{Raw: normalized, Name: "", ID: normalized, Custom: true}, nil
		}
		if !validDiscordEmojiName(name) {
			return discordEmoji{}, errors.New("custom emoji name must be 1-32 letters, digits or underscores")
		}
		return discordEmoji{Raw: name + ":" + normalized, Name: name, ID: normalized, Custom: true}, nil
	}
	if raw != "" {
		return parseDiscordEmoji(raw)
	}
	if name != "" {
		return parseDiscordEmoji(name)
	}
	return discordEmoji{}, errors.New("emoji is required")
}

func discordTokenNeedsRefresh(token *oauth2.Token) bool {
	if token == nil {
		return true
	}
	return strings.TrimSpace(token.AccessToken) == "" || !token.Valid()
}

type discordAccountTokenRefresher struct {
	runtime *Runtime
}

func (refresher discordAccountTokenRefresher) RefreshAccountToken(ctx context.Context, userID, accountID int64, provider string) (string, error) {
	if provider != discordService {
		return "", errors.New("discord: unexpected account provider")
	}
	if userID <= 0 || accountID <= 0 {
		return "", errors.New("discord: a linked Discord account is required")
	}
	r := refresher.runtime
	if r == nil || r.db == nil {
		return "", errors.New("discord: database is not configured")
	}
	var account models.OAuthAccount
	if err := r.db.WithContext(ctx).
		Where("id = ? AND user_id = ? AND provider = ?", accountID, userID, discordService).
		First(&account).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", errors.New("discord: a linked Discord account is required")
		}
		return "", markDiscordTransient(errors.New("discord: loading linked Discord account failed"))
	}
	stored := &oauth2.Token{
		AccessToken:  account.AccessToken,
		RefreshToken: account.RefreshToken,
		TokenType:    account.TokenType,
	}
	if account.TokenExpiry != nil {
		stored.Expiry = *account.TokenExpiry
	}
	if !discordTokenNeedsRefresh(stored) {
		return stored.AccessToken, nil
	}
	return r.discordAccessTokenForAccount(ctx, userID, accountID)
}

func (r *Runtime) discordUserAccessToken(ctx context.Context, userID int64) (string, error) {
	if userID <= 0 {
		return "", errors.New("discord: a linked Discord account is required")
	}
	if r.db == nil {
		return "", errors.New("discord: database is not configured")
	}
	var account models.OAuthAccount
	if err := r.db.WithContext(ctx).Where("user_id = ? AND provider = ?", userID, discordService).First(&account).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", errors.New("discord: a linked Discord account is required")
		}
		return "", markDiscordTransient(errors.New("discord: loading linked Discord account failed"))
	}
	stored := &oauth2.Token{
		AccessToken:  account.AccessToken,
		RefreshToken: account.RefreshToken,
		TokenType:    account.TokenType,
	}
	if account.TokenExpiry != nil {
		stored.Expiry = *account.TokenExpiry
	}
	if !discordTokenNeedsRefresh(stored) {
		return stored.AccessToken, nil
	}
	return r.discordAccessTokenForAccount(ctx, userID, account.ID)
}

// discordAccessTokenForAccount holds one dedicated connection for the
// per-account advisory lock, the account read and the token update so a refresh
// never needs an extra pool connection while the lock is held.
func (r *Runtime) discordAccessTokenForAccount(ctx context.Context, userID, accountID int64) (string, error) {
	if userID <= 0 || accountID <= 0 {
		return "", errors.New("discord: a linked Discord account is required")
	}
	if r.db == nil {
		return "", errors.New("discord: database is not configured")
	}
	sqlDB, err := r.db.DB()
	if err != nil {
		return "", markDiscordTransient(errors.New("discord: accessing database failed"))
	}
	key := fmt.Sprintf("oauth:discord:refresh:%d", accountID)
	for {
		conn, err := sqlDB.Conn(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", markDiscordTransient(errors.New("discord: reserving refresh lock connection failed"))
		}
		var acquired bool
		if err := conn.QueryRowContext(ctx,
			"SELECT pg_try_advisory_lock(hashtextextended($1, 0))", key,
		).Scan(&acquired); err != nil {
			discardDiscordConn(conn)
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", markDiscordTransient(errors.New("discord: acquiring refresh lock failed"))
		}
		if !acquired {
			_ = conn.Close()
			timer := time.NewTimer(discordRefreshLockRetry)
			select {
			case <-ctx.Done():
				timer.Stop()
				return "", ctx.Err()
			case <-timer.C:
			}
			continue
		}
		token, runErr := r.discordAccessTokenLocked(ctx, conn, userID, accountID)
		releaseCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		var unlocked bool
		releaseErr := conn.QueryRowContext(releaseCtx,
			"SELECT pg_advisory_unlock(hashtextextended($1, 0))", key,
		).Scan(&unlocked)
		cancel()
		if releaseErr != nil || !unlocked {
			discardDiscordConn(conn)
		} else if err := conn.Close(); err != nil {
			discardDiscordConn(conn)
		}
		return token, runErr
	}
}

func (r *Runtime) discordAccessTokenLocked(ctx context.Context, conn *sql.Conn, userID, accountID int64) (string, error) {
	for attempt := 0; attempt < 2; attempt++ {
		var accessToken, refreshToken, tokenType string
		var expiry sql.NullTime
		err := conn.QueryRowContext(ctx,
			"SELECT access_token, refresh_token, token_type, token_expiry FROM oauth_accounts WHERE id = $1 AND user_id = $2 AND provider = $3",
			accountID, userID, discordService,
		).Scan(&accessToken, &refreshToken, &tokenType, &expiry)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", errors.New("discord: a linked Discord account is required")
			}
			return "", markDiscordTransient(errors.New("discord: loading linked Discord account failed"))
		}
		stored := &oauth2.Token{
			AccessToken:  accessToken,
			RefreshToken: refreshToken,
			TokenType:    tokenType,
		}
		if expiry.Valid {
			stored.Expiry = expiry.Time
		}
		if !discordTokenNeedsRefresh(stored) {
			return stored.AccessToken, nil
		}
		fresh, err := r.discordRefreshOAuthToken(ctx, stored, accessToken, refreshToken)
		if err != nil {
			return "", err
		}
		var expiryArg any
		if !fresh.Expiry.IsZero() {
			expiryArg = fresh.Expiry.UTC()
		}
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), discordTokenSaveTimeout)
		result, err := conn.ExecContext(saveCtx,
			`UPDATE oauth_accounts
			 SET access_token = $1::text,
			     refresh_token = CASE WHEN $2::text <> '' THEN $2::text ELSE refresh_token END,
			     token_type = CASE WHEN $3::text <> '' THEN $3::text ELSE token_type END,
			     token_expiry = $4::timestamptz
			 WHERE id = $5 AND user_id = $6 AND provider = $7
			   AND access_token = $8::text AND refresh_token = $9::text`,
			fresh.AccessToken, fresh.RefreshToken, fresh.TokenType, expiryArg,
			accountID, userID, discordService, accessToken, refreshToken,
		)
		cancel()
		if err != nil {
			discardDiscordConn(conn)
			return "", markDiscordTransient(errors.New("discord: saving refreshed linked account token failed"))
		}
		affected, err := result.RowsAffected()
		if err != nil {
			discardDiscordConn(conn)
			return "", markDiscordTransient(errors.New("discord: checking refreshed linked account token update failed"))
		}
		if affected == 0 {
			// A concurrent re-link or token save changed the row. Re-read it so
			// the newer token is preserved instead of overwriting it.
			invalidateDiscordUserCache(userID)
			continue
		}
		invalidateDiscordUserCache(userID)
		return fresh.AccessToken, nil
	}
	return "", markDiscordTransient(errors.New("discord: linked account token changed during refresh; retry"))
}

func (r *Runtime) discordRefreshOAuthToken(ctx context.Context, stored *oauth2.Token, oldAccess, oldRefresh string) (*oauth2.Token, error) {
	if stored == nil || strings.TrimSpace(stored.RefreshToken) == "" {
		return nil, errors.New("discord: linked Discord account has no refresh token; relink Discord")
	}
	if r.providers == nil {
		return nil, errors.New("discord: provider is not registered")
	}
	provider, ok := r.providers.Get(discordService)
	if !ok {
		return nil, errors.New("discord: provider is not registered")
	}
	cfg, err := provider.OAuth2Config("")
	if err != nil {
		return nil, errors.New("discord: OAuth provider is not configured for token refresh; relink Discord")
	}
	cfg.Endpoint.AuthStyle = oauth2.AuthStyleInParams
	if base, err := r.discordAPIBaseURL(); err == nil && base != defaultDiscordAPIBaseURL {
		cfg.Endpoint.TokenURL = strings.TrimSuffix(base, "/v10") + "/oauth2/token"
	}
	client := r.client
	if client == nil {
		client = newOutboundClient(r.allowPrivateTargets)
	}
	refreshCtx := context.WithValue(ctx, oauth2.HTTPClient, client)
	var fresh *oauth2.Token
	err = withDiscordRemoteSlot(ctx, func() error {
		var tokenErr error
		fresh, tokenErr = cfg.TokenSource(refreshCtx, stored).Token()
		return tokenErr
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, discordTokenRefreshError(err, oldAccess, oldRefresh)
	}
	if strings.TrimSpace(fresh.AccessToken) == "" {
		return nil, errors.New("discord: refreshing linked account token returned no token; relink Discord")
	}
	return fresh, nil
}

func discardDiscordConn(conn *sql.Conn) {
	if conn == nil {
		return
	}
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
}

func discordTokenRefreshError(err error, secrets ...string) error {
	var retrieveErr *oauth2.RetrieveError
	if errors.As(err, &retrieveErr) {
		status := ""
		statusCode := 0
		if retrieveErr.Response != nil {
			status = retrieveErr.Response.Status
			statusCode = retrieveErr.Response.StatusCode
		}
		code := discordSafeText(retrieveErr.ErrorCode, secrets...)
		var failure error
		switch {
		case status != "" && code != "":
			failure = fmt.Errorf("discord: refreshing linked account token failed (%s: %s); relink Discord", status, code)
		case status != "":
			failure = fmt.Errorf("discord: refreshing linked account token failed (%s); relink Discord", status)
		case code != "":
			failure = fmt.Errorf("discord: refreshing linked account token failed (%s); relink Discord", code)
		}
		if failure != nil {
			if statusCode == 0 || statusCode == http.StatusTooManyRequests || statusCode >= http.StatusInternalServerError {
				return markDiscordTransient(failure)
			}
			return failure
		}
	}
	return markDiscordTransient(errors.New("discord: refreshing linked account token failed; relink Discord"))
}

const discordChannelLookupErrorLimit = 512

func (r *Runtime) discordBotInstallURL() string {
	if r == nil || r.providers == nil {
		return ""
	}
	provider, ok := r.providers.Get(discordService)
	if !ok || !provider.Installable() {
		return ""
	}
	installURL, err := provider.InstallURL()
	if err != nil {
		return ""
	}
	return installURL
}

func (r *Runtime) discordBotInviteGuidance() string {
	guidance := "invite the bot to the server with View Channel, Send Messages, Read Message History and Add Reactions permissions"
	if installURL := r.discordBotInstallURL(); installURL != "" {
		return guidance + " (" + installURL + ")"
	}
	return guidance
}

func (r *Runtime) discordChannelLookupError(channelID string, err error, botToken string) error {
	status, code := discordRESTErrorStatus(err)
	switch {
	case status == 401:
		return errors.New("discord: bot token was rejected; check DISCORD_BOT_TOKEN")
	case status == 404 || code == rest.JSONErrorCodeUnknownChannel:
		message := fmt.Sprintf("discord: channel %s was not found or the bot cannot access it; %s", channelID, r.discordBotInviteGuidance())
		return errors.New(discordSafeTextWithLimit(message, discordChannelLookupErrorLimit, botToken))
	case status == 403:
		message := fmt.Sprintf("discord: bot lacks permission to access channel %s; %s", channelID, r.discordBotInviteGuidance())
		return errors.New(discordSafeTextWithLimit(message, discordChannelLookupErrorLimit, botToken))
	default:
		return markDiscordTransient(fmt.Errorf("discord: looking up channel %s failed%s", channelID, discordRESTErrorDetail(err, botToken)))
	}
}

func discordAccountGuildsError(err error, userToken string) error {
	status, _ := discordRESTErrorStatus(err)
	switch status {
	case 401:
		return errors.New("discord: linked Discord account authorization failed; relink Discord")
	case 403:
		return errors.New("discord: linked Discord account is missing the guilds scope; relink Discord")
	default:
		return markDiscordTransient(fmt.Errorf("discord: fetching linked account guilds failed%s", discordRESTErrorDetail(err, userToken)))
	}
}

func (r *Runtime) validateDiscordChannelAccess(ctx context.Context, userID int64, channelID string) error {
	id, normalized, err := parseDiscordSnowflakeString(channelID)
	if err != nil {
		return fmt.Errorf("discord: channel_id %v", err)
	}
	client, botToken, baseURL, err := r.discordBotRESTDetails()
	if err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, discordRESTTimeout)
	defer cancel()

	guildID, err := r.discordChannelGuildID(callCtx, client, baseURL, botToken, id, normalized)
	if err != nil {
		return err
	}
	userToken, err := r.discordUserAccessToken(callCtx, userID)
	if err != nil {
		return err
	}
	return r.discordCheckGuildAccess(callCtx, client, baseURL, userID, normalized, guildID, userToken)
}

func (r *Runtime) discordChannelGuildID(ctx context.Context, client rest.Rest, baseURL, botToken string, id snowflake.ID, normalized string) (string, error) {
	key := discordChannelCacheKey{
		baseURL:          baseURL,
		tokenFingerprint: discordTokenFingerprint(botToken),
		channelID:        normalized,
	}
	if guildID, ok := lookupDiscordChannelCache(key, time.Now()); ok {
		return guildID, nil
	}
	return singleflightDiscordChannel(ctx, key, func() (string, error) {
		var guildID string
		err := withDiscordRemoteSlot(ctx, func() error {
			channel, err := client.GetChannel(id, rest.WithCtx(ctx))
			if err != nil {
				status, _ := discordRESTErrorStatus(err)
				if status == http.StatusUnauthorized || status == http.StatusForbidden {
					invalidateDiscordChannelCache()
				}
				return r.discordChannelLookupError(normalized, err, botToken)
			}
			guildChannel, ok := channel.(discord.GuildChannel)
			if !ok || guildChannel.GuildID() == 0 {
				return fmt.Errorf("discord: channel %s is not a guild channel", normalized)
			}
			if !discordMessageCapableChannel(channel) {
				return fmt.Errorf("discord: channel %s is not a message-capable channel (type %d)", normalized, channel.Type())
			}
			guildID = guildChannel.GuildID().String()
			return nil
		})
		if err != nil {
			return "", err
		}
		storeDiscordChannelCache(key, guildID, time.Now())
		return guildID, nil
	})
}

func (r *Runtime) discordCheckGuildAccess(ctx context.Context, client rest.Rest, baseURL string, userID int64, channelID, guildID, userToken string) error {
	key := discordGuildCacheKey{
		baseURL:          baseURL,
		userID:           userID,
		channelID:        channelID,
		tokenFingerprint: discordTokenFingerprint(userToken),
	}
	if lookupDiscordGuildCache(key, time.Now()) {
		return nil
	}
	return singleflightDiscordGuild(ctx, key, func() error {
		guilds, err := discordUserGuilds(ctx, client, userToken)
		if err != nil {
			status, _ := discordRESTErrorStatus(err)
			if status == http.StatusUnauthorized || status == http.StatusForbidden {
				invalidateDiscordUserCache(userID)
			}
			return discordAccountGuildsError(err, userToken)
		}
		for _, guild := range guilds {
			if guild.ID.String() == guildID {
				storeDiscordGuildCache(key, time.Now())
				return nil
			}
		}
		return fmt.Errorf("discord: linked Discord account cannot access guild %s containing channel %s", guildID, channelID)
	})
}

func discordMessageCapableChannel(channel discord.Channel) bool {
	switch channel.Type() {
	case discord.ChannelTypeGuildText,
		discord.ChannelTypeGuildNews,
		discord.ChannelTypeGuildNewsThread,
		discord.ChannelTypeGuildPublicThread,
		discord.ChannelTypeGuildPrivateThread:
		return true
	default:
		return false
	}
}

func discordUserGuilds(ctx context.Context, client rest.Rest, userToken string) ([]discord.OAuth2Guild, error) {
	var all []discord.OAuth2Guild
	var after snowflake.ID
	for {
		var page []discord.OAuth2Guild
		err := withDiscordRemoteSlot(ctx, func() error {
			var err error
			page, err = client.GetCurrentUserGuilds(userToken, 0, after, 200, 0, false, rest.WithCtx(ctx))
			return err
		})
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < 200 {
			return all, nil
		}
		next := page[len(page)-1].ID
		if next == 0 || next == after {
			return all, nil
		}
		after = next
		if len(all) >= 10000 {
			return all, nil
		}
	}
}
