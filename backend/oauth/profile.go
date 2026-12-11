package oauth

import (
	"context"

	"golang.org/x/oauth2"
)

// Profile is the identity returned by an OAuth 2.0 provider.
type Profile struct {
	ID       string
	Username string
	Email    string
}

// Fetcher retrieves the identity of the user owning an access token.
type Fetcher interface {
	Fetch(ctx context.Context, token *oauth2.Token) (Profile, error)
}
