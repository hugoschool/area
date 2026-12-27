package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

const (
	defaultDiscordAPIBaseURL = "https://discord.com/api/v10"
	discordRequestTimeout    = 10 * time.Second
	discordMaxResponseBytes  = 1 << 20
)

var discordSnowflakePattern = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)

// DiscordFetcher retrieves Discord user profiles through the REST API.
type DiscordFetcher struct {
	BaseURL string
}

// NewDiscordFetcher returns a Discord profile fetcher. An empty base URL uses
// the public Discord API.
func NewDiscordFetcher(baseURL string) *DiscordFetcher {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = defaultDiscordAPIBaseURL
	}
	return &DiscordFetcher{BaseURL: baseURL}
}

type discordUser struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Email    string `json:"email"`
}

// Fetch returns the Discord profile of the token owner.
func (f *DiscordFetcher) Fetch(ctx context.Context, token *oauth2.Token) (Profile, error) {
	if token == nil || !token.Valid() {
		return Profile{}, errors.New("oauth: invalid Discord access token")
	}

	ctx, cancel := context.WithTimeout(ctx, discordRequestTimeout)
	defer cancel()

	client := oauth2.NewClient(ctx, oauth2.StaticTokenSource(token))
	client.Timeout = discordRequestTimeout

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.BaseURL+"/users/@me", nil)
	if err != nil {
		return Profile{}, fmt.Errorf("oauth: building Discord profile request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "area-backend")

	resp, err := client.Do(req)
	if err != nil {
		return Profile{}, fmt.Errorf("oauth: fetching Discord profile: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return Profile{}, fmt.Errorf("oauth: Discord profile returned %s", resp.Status)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, discordMaxResponseBytes+1))
	if err != nil {
		return Profile{}, fmt.Errorf("oauth: reading Discord profile: %w", err)
	}
	if len(body) > discordMaxResponseBytes {
		return Profile{}, errors.New("oauth: Discord profile response exceeded size limit")
	}

	var user discordUser
	if err := json.Unmarshal(body, &user); err != nil {
		return Profile{}, fmt.Errorf("oauth: decoding Discord profile: %w", err)
	}
	user.ID = strings.TrimSpace(user.ID)
	user.Username = strings.TrimSpace(user.Username)
	if !discordSnowflakePattern.MatchString(user.ID) {
		return Profile{}, errors.New("oauth: Discord profile is missing a valid id")
	}
	if parsed, err := strconv.ParseUint(user.ID, 10, 64); err != nil || parsed == 0 {
		return Profile{}, errors.New("oauth: Discord profile is missing a valid id")
	}
	if user.Username == "" {
		return Profile{}, errors.New("oauth: Discord profile is missing a username")
	}

	return Profile{
		ID:       user.ID,
		Username: user.Username,
		Email:    strings.TrimSpace(user.Email),
	}, nil
}
