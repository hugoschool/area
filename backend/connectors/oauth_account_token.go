package connectors

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/models"
)

const (
	providerRefreshLockRetry = 50 * time.Millisecond
	providerTokenSaveTimeout = 5 * time.Second
)

var providerTokenRefreshGate = make(chan struct{}, 4)

func withProviderRefreshSlot(ctx context.Context, fn func() error) error {
	select {
	case providerTokenRefreshGate <- struct{}{}:
		defer func() { <-providerTokenRefreshGate }()
		return fn()
	case <-ctx.Done():
		return ctx.Err()
	}
}

type providerTransientError struct {
	err error
}

func (e *providerTransientError) Error() string { return e.err.Error() }

func (e *providerTransientError) Unwrap() error { return e.err }

func markProviderTransient(err error) error {
	if err == nil {
		return nil
	}
	return &providerTransientError{err: err}
}

func providerTokenNeedsRefresh(token *oauth2.Token) bool {
	if token == nil {
		return true
	}
	return strings.TrimSpace(token.AccessToken) == "" || !token.Valid()
}

func providerDisplayName(provider string) string {
	switch provider {
	case "google":
		return "Google"
	case "discord":
		return "Discord"
	case "github":
		return "GitHub"
	default:
		return provider
	}
}

// accountTokenForProvider returns a usable OAuth access token for one linked
// account. Expired tokens are refreshed once under a per-account PostgreSQL
// advisory lock; refreshed tokens are persisted without overwriting a newer
// concurrent refresh or relink. forceToken requests a refresh only when the
// stored access token still equals the token rejected by the provider.
func (r *Runtime) accountTokenForProvider(ctx context.Context, userID, accountID int64, provider, forceToken string) (string, error) {
	if r == nil || r.db == nil {
		return "", fmt.Errorf("%s: database is not configured", provider)
	}
	if userID <= 0 || accountID <= 0 {
		return "", fmt.Errorf("%s: a linked %s account is required", provider, providerDisplayName(provider))
	}
	var account models.OAuthAccount
	if err := r.db.WithContext(ctx).
		Where("id = ? AND user_id = ? AND provider = ?", accountID, userID, provider).
		First(&account).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", fmt.Errorf("%s: a linked %s account is required", provider, providerDisplayName(provider))
		}
		return "", markProviderTransient(fmt.Errorf("%s: loading linked %s account failed", provider, providerDisplayName(provider)))
	}
	stored := &oauth2.Token{AccessToken: account.AccessToken, RefreshToken: account.RefreshToken, TokenType: account.TokenType}
	if account.TokenExpiry != nil {
		stored.Expiry = *account.TokenExpiry
	}
	if !providerTokenNeedsRefresh(stored) && (forceToken == "" || stored.AccessToken != forceToken) {
		return stored.AccessToken, nil
	}

	sqlDB, err := r.db.DB()
	if err != nil {
		return "", markProviderTransient(fmt.Errorf("%s: accessing database failed", provider))
	}
	key := fmt.Sprintf("oauth:%s:refresh:%d", provider, accountID)
	for {
		conn, err := sqlDB.Conn(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", markProviderTransient(fmt.Errorf("%s: reserving refresh lock connection failed", provider))
		}
		var acquired bool
		if err := conn.QueryRowContext(ctx,
			"SELECT pg_try_advisory_lock(hashtextextended($1, 0))", key,
		).Scan(&acquired); err != nil {
			discardProviderConn(conn)
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", markProviderTransient(fmt.Errorf("%s: acquiring refresh lock failed", provider))
		}
		if !acquired {
			_ = conn.Close()
			timer := time.NewTimer(providerRefreshLockRetry)
			select {
			case <-ctx.Done():
				timer.Stop()
				return "", ctx.Err()
			case <-timer.C:
			}
			continue
		}
		token, runErr := r.accountTokenLocked(ctx, conn, userID, accountID, provider, forceToken)
		releaseCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		var unlocked bool
		releaseErr := conn.QueryRowContext(releaseCtx,
			"SELECT pg_advisory_unlock(hashtextextended($1, 0))", key,
		).Scan(&unlocked)
		cancel()
		if releaseErr != nil || !unlocked {
			discardProviderConn(conn)
		} else if err := conn.Close(); err != nil {
			discardProviderConn(conn)
		}
		return token, runErr
	}
}

func (r *Runtime) accountTokenLocked(ctx context.Context, conn *sql.Conn, userID, accountID int64, provider, forceToken string) (string, error) {
	display := providerDisplayName(provider)
	for attempt := 0; attempt < 2; attempt++ {
		var accessToken, refreshToken, tokenType string
		var expiry sql.NullTime
		err := conn.QueryRowContext(ctx,
			"SELECT access_token, refresh_token, token_type, token_expiry FROM oauth_accounts WHERE id = $1 AND user_id = $2 AND provider = $3",
			accountID, userID, provider,
		).Scan(&accessToken, &refreshToken, &tokenType, &expiry)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", fmt.Errorf("%s: a linked %s account is required", provider, display)
			}
			return "", markProviderTransient(fmt.Errorf("%s: loading linked %s account failed", provider, display))
		}
		stored := &oauth2.Token{
			AccessToken:  accessToken,
			RefreshToken: refreshToken,
			TokenType:    tokenType,
		}
		if expiry.Valid {
			stored.Expiry = expiry.Time
		}
		if !providerTokenNeedsRefresh(stored) && (forceToken == "" || stored.AccessToken != forceToken) {
			return stored.AccessToken, nil
		}
		fresh, err := r.refreshProviderOAuthToken(ctx, provider, stored, accessToken, refreshToken)
		if err != nil {
			return "", err
		}
		var expiryArg any
		if !fresh.Expiry.IsZero() {
			expiryArg = fresh.Expiry.UTC()
		}
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), providerTokenSaveTimeout)
		result, err := conn.ExecContext(saveCtx,
			`UPDATE oauth_accounts
			 SET access_token = $1::text,
			     refresh_token = CASE WHEN $2::text <> '' THEN $2::text ELSE refresh_token END,
			     token_type = CASE WHEN $3::text <> '' THEN $3::text ELSE token_type END,
			     token_expiry = $4::timestamptz
			 WHERE id = $5 AND user_id = $6 AND provider = $7
			   AND access_token = $8::text AND refresh_token = $9::text`,
			fresh.AccessToken, fresh.RefreshToken, fresh.TokenType, expiryArg,
			accountID, userID, provider, accessToken, refreshToken,
		)
		cancel()
		if err != nil {
			discardProviderConn(conn)
			return "", markProviderTransient(fmt.Errorf("%s: saving refreshed linked account token failed", provider))
		}
		affected, err := result.RowsAffected()
		if err != nil {
			discardProviderConn(conn)
			return "", markProviderTransient(fmt.Errorf("%s: checking refreshed linked account token update failed", provider))
		}
		if affected == 0 {
			continue
		}
		return fresh.AccessToken, nil
	}
	return "", markProviderTransient(fmt.Errorf("%s: linked account token changed during refresh; retry", provider))
}

func (r *Runtime) refreshProviderOAuthToken(ctx context.Context, provider string, stored *oauth2.Token, oldAccess, oldRefresh string) (*oauth2.Token, error) {
	display := providerDisplayName(provider)
	if stored == nil || strings.TrimSpace(stored.RefreshToken) == "" {
		return nil, fmt.Errorf("%s: linked %s account has no refresh token; relink %s", provider, display, display)
	}
	if r.providers == nil {
		return nil, fmt.Errorf("%s: provider is not registered", provider)
	}
	declaration, ok := r.providers.Get(provider)
	if !ok {
		return nil, fmt.Errorf("%s: provider is not registered", provider)
	}
	cfg, err := declaration.OAuth2Config("")
	if err != nil {
		return nil, fmt.Errorf("%s: OAuth provider is not configured for token refresh; relink %s", provider, display)
	}
	client := r.client
	if client == nil {
		client = newOutboundClient(r.allowPrivateTargets)
	}
	refreshCtx := context.WithValue(ctx, oauth2.HTTPClient, client)
	// Always give TokenSource a token that looks expired: accountTokenLocked
	// may force a refresh after a provider rejected an access token whose local
	// expiry is still in the future. Passing stored unchanged lets oauth2's
	// reuseTokenSource return the rejected token without calling the endpoint.
	toRefresh := *stored
	toRefresh.AccessToken = ""
	toRefresh.Expiry = time.Unix(0, 0)
	var fresh *oauth2.Token
	err = withProviderRefreshSlot(ctx, func() error {
		var tokenErr error
		fresh, tokenErr = cfg.TokenSource(refreshCtx, &toRefresh).Token()
		return tokenErr
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, providerTokenRefreshError(provider, err, oldAccess, oldRefresh)
	}
	if strings.TrimSpace(fresh.AccessToken) == "" {
		return nil, fmt.Errorf("%s: refreshing linked account token returned no token; relink %s", provider, display)
	}
	return fresh, nil
}

func providerTokenRefreshError(provider string, err error, secrets ...string) error {
	display := providerDisplayName(provider)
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
			failure = fmt.Errorf("%s: refreshing linked account token failed (%s: %s); relink %s", provider, status, code, display)
		case status != "":
			failure = fmt.Errorf("%s: refreshing linked account token failed (%s); relink %s", provider, status, display)
		case code != "":
			failure = fmt.Errorf("%s: refreshing linked account token failed (%s); relink %s", provider, code, display)
		}
		if failure != nil {
			if statusCode == 0 || statusCode == http.StatusTooManyRequests || statusCode >= http.StatusInternalServerError {
				return markProviderTransient(failure)
			}
			return failure
		}
	}
	return markProviderTransient(fmt.Errorf("%s: refreshing linked account token failed; relink %s", provider, display))
}

func discardProviderConn(conn *sql.Conn) {
	if conn == nil {
		return
	}
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
}

type googleAccountTokenRefresher struct {
	runtime *Runtime
}

func (refresher googleAccountTokenRefresher) RefreshAccountToken(ctx context.Context, userID, accountID int64, provider string) (string, error) {
	if provider != "google" {
		return "", errors.New("google: unexpected account provider")
	}
	if refresher.runtime == nil {
		return "", errors.New("google: connector runtime is not configured")
	}
	return refresher.runtime.accountTokenForProvider(ctx, userID, accountID, "google", "")
}
