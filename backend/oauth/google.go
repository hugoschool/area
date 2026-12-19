package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

const (
	defaultGoogleAPIBaseURL = "https://openidconnect.googleapis.com"
	googleRequestTimeout    = 10 * time.Second
	googleMaxResponseBytes  = 1 << 20
)

// GoogleFetcher retrieves Google user profiles through the OpenID Connect
// userinfo endpoint.
type GoogleFetcher struct {
	BaseURL string
}

// NewGoogleFetcher returns a Google profile fetcher. An empty base URL uses
// the public Google OpenID Connect API.
func NewGoogleFetcher(baseURL string) *GoogleFetcher {
	baseURL = strings.TrimRight(baseURL, "/")
	if baseURL == "" {
		baseURL = defaultGoogleAPIBaseURL
	}
	return &GoogleFetcher{BaseURL: baseURL}
}

type googleUser struct {
	Sub   string `json:"sub"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

// Fetch returns the Google profile of the token owner.
func (f *GoogleFetcher) Fetch(ctx context.Context, token *oauth2.Token) (Profile, error) {
	if token == nil || !token.Valid() {
		return Profile{}, errors.New("oauth: invalid Google access token")
	}

	ctx, cancel := context.WithTimeout(ctx, googleRequestTimeout)
	defer cancel()

	client := oauth2.NewClient(ctx, oauth2.StaticTokenSource(token))
	client.Timeout = googleRequestTimeout

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.BaseURL+"/v1/userinfo", nil)
	if err != nil {
		return Profile{}, fmt.Errorf("oauth: building Google profile request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return Profile{}, fmt.Errorf("oauth: fetching Google profile: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return Profile{}, fmt.Errorf("oauth: Google profile returned %s", resp.Status)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, googleMaxResponseBytes))
	if err != nil {
		return Profile{}, fmt.Errorf("oauth: reading Google profile: %w", err)
	}

	var user googleUser
	if err := json.Unmarshal(body, &user); err != nil {
		return Profile{}, fmt.Errorf("oauth: decoding Google profile: %w", err)
	}
	if user.Sub == "" {
		return Profile{}, errors.New("oauth: Google profile is missing a sub")
	}

	return Profile{
		ID:       user.Sub,
		Username: user.Name,
		Email:    user.Email,
	}, nil
}
