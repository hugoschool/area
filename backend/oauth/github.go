package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

const (
	defaultGitHubAPIBaseURL = "https://api.github.com"
	githubRequestTimeout    = 10 * time.Second
	githubMaxResponseBytes  = 1 << 20
)

// GitHubFetcher retrieves GitHub user profiles through the REST API.
type GitHubFetcher struct {
	BaseURL string
}

// NewGitHubFetcher returns a GitHub profile fetcher. An empty base URL uses
// the public GitHub API.
func NewGitHubFetcher(baseURL string) *GitHubFetcher {
	baseURL = strings.TrimRight(baseURL, "/")
	if baseURL == "" {
		baseURL = defaultGitHubAPIBaseURL
	}
	return &GitHubFetcher{BaseURL: baseURL}
}

type githubUser struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// Fetch returns the GitHub profile of the token owner.
func (f *GitHubFetcher) Fetch(ctx context.Context, token *oauth2.Token) (Profile, error) {
	if token == nil || !token.Valid() {
		return Profile{}, errors.New("oauth: invalid GitHub access token")
	}

	ctx, cancel := context.WithTimeout(ctx, githubRequestTimeout)
	defer cancel()

	client := oauth2.NewClient(ctx, oauth2.StaticTokenSource(token))
	client.Timeout = githubRequestTimeout

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.BaseURL+"/user", nil)
	if err != nil {
		return Profile{}, fmt.Errorf("oauth: building GitHub profile request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "area-backend")

	resp, err := client.Do(req)
	if err != nil {
		return Profile{}, fmt.Errorf("oauth: fetching GitHub profile: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return Profile{}, fmt.Errorf("oauth: GitHub profile returned %s", resp.Status)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, githubMaxResponseBytes))
	if err != nil {
		return Profile{}, fmt.Errorf("oauth: reading GitHub profile: %w", err)
	}

	var user githubUser
	if err := json.Unmarshal(body, &user); err != nil {
		return Profile{}, fmt.Errorf("oauth: decoding GitHub profile: %w", err)
	}
	if user.ID == 0 || user.Login == "" {
		return Profile{}, errors.New("oauth: GitHub profile is missing an id or login")
	}

	return Profile{
		ID:       strconv.FormatInt(user.ID, 10),
		Username: user.Login,
		Email:    user.Email,
	}, nil
}
