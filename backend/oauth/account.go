package oauth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"golang.org/x/oauth2"
	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/models"
)

var (
	// ErrAccountLinked is returned when the provider identity is already linked
	// to another local user.
	ErrAccountLinked = errors.New("oauth: provider identity is already linked to another user")
	// ErrProviderAlreadyLinked is returned when the user already has a different
	// identity linked for the same provider.
	ErrProviderAlreadyLinked = errors.New("oauth: another account is already linked for this provider")
	// ErrInvalidProfile is returned when the provider profile has no stable ID.
	ErrInvalidProfile = errors.New("oauth: provider profile has no identifier")
)

// LinkAccount links a provider identity to an existing local user and stores
// the provider token. It never creates a user.
func LinkAccount(ctx context.Context, userID int64, providerID string, profile Profile, token *oauth2.Token) error {
	if profile.ID == "" {
		return ErrInvalidProfile
	}

	db := database.DB().WithContext(ctx)

	account, err := findAccount(db, providerID, profile.ID)
	switch {
	case err == nil:
		if account.UserID == userID {
			return SaveToken(ctx, account.ID, token)
		}
		return ErrAccountLinked
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return fmt.Errorf("oauth: looking up linked account: %w", err)
	}

	// A user links at most one account per provider. Reject a different
	// identity instead of creating a second link for the same service.
	existing, err := findAccountForProvider(db, userID, providerID)
	switch {
	case err == nil:
		if existing.ProviderUserID == profile.ID {
			return SaveToken(ctx, existing.ID, token)
		}
		return ErrProviderAlreadyLinked
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return fmt.Errorf("oauth: looking up linked provider: %w", err)
	}

	err = db.Create(&models.OAuthAccount{
		UserID:         userID,
		Provider:       providerID,
		ProviderUserID: profile.ID,
		AccessToken:    token.AccessToken,
		RefreshToken:   token.RefreshToken,
		TokenExpiry:    tokenExpiry(token),
	}).Error
	if err == nil {
		return nil
	}

	// A concurrent callback may have linked the same identity first. The unique
	// constraints on (provider, provider_user_id) and (user_id, provider) make
	// this safe.
	account, findErr := findAccount(db, providerID, profile.ID)
	if findErr == nil {
		if account.UserID == userID {
			return SaveToken(ctx, account.ID, token)
		}
		return ErrAccountLinked
	}
	existing, providerErr := findAccountForProvider(db, userID, providerID)
	if providerErr == nil {
		if existing.ProviderUserID == profile.ID {
			return SaveToken(ctx, existing.ID, token)
		}
		return ErrProviderAlreadyLinked
	}

	return fmt.Errorf("oauth: linking account: %w", err)
}

// SaveToken stores the provider token of an account. An empty refresh token
// keeps the stored one: Google only sends it on the first consent.
func SaveToken(ctx context.Context, accountID int64, token *oauth2.Token) error {
	// A map, not a struct: GORM skips zero struct fields, so a nil expiry would not be cleared.
	updates := map[string]any{
		"access_token": token.AccessToken,
		"token_expiry": tokenExpiry(token),
	}
	if token.RefreshToken != "" {
		updates["refresh_token"] = token.RefreshToken
	}

	err := database.DB().WithContext(ctx).
		Model(&models.OAuthAccount{}).
		Where("id = ?", accountID).
		Updates(updates).Error
	if err != nil {
		return fmt.Errorf("oauth: saving token: %w", err)
	}
	return nil
}

func tokenExpiry(token *oauth2.Token) *time.Time {
	if token.Expiry.IsZero() {
		return nil
	}
	expiry := token.Expiry
	return &expiry
}

func findAccount(db *gorm.DB, providerID, providerUserID string) (models.OAuthAccount, error) {
	var account models.OAuthAccount
	err := db.Where("provider = ? AND provider_user_id = ?", providerID, providerUserID).First(&account).Error
	return account, err
}

func findAccountForProvider(db *gorm.DB, userID int64, providerID string) (models.OAuthAccount, error) {
	var account models.OAuthAccount
	err := db.Where("user_id = ? AND provider = ?", userID, providerID).First(&account).Error
	return account, err
}
