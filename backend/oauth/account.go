package oauth

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/models"
)

var (
	// ErrAccountLinked is returned when the provider identity is already linked
	// to another local user.
	ErrAccountLinked = errors.New("oauth: provider identity is already linked to another user")
	// ErrInvalidProfile is returned when the provider profile has no stable ID.
	ErrInvalidProfile = errors.New("oauth: provider profile has no identifier")
)

// LinkAccount links a provider identity to an existing local user. It never
// creates a user.
func LinkAccount(ctx context.Context, userID int64, providerID string, profile Profile) error {
	if profile.ID == "" {
		return ErrInvalidProfile
	}

	db := database.DB().WithContext(ctx)

	account, err := findAccount(db, providerID, profile.ID)
	switch {
	case err == nil:
		if account.UserID == userID {
			return nil
		}
		return ErrAccountLinked
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return fmt.Errorf("oauth: looking up linked account: %w", err)
	}

	err = db.Create(&models.OAuthAccount{
		UserID:         userID,
		Provider:       providerID,
		ProviderUserID: profile.ID,
	}).Error
	if err == nil {
		return nil
	}

	// A concurrent callback may have linked the same identity first. The unique
	// constraint on (provider, provider_user_id) makes this safe.
	account, findErr := findAccount(db, providerID, profile.ID)
	if findErr == nil {
		if account.UserID == userID {
			return nil
		}
		return ErrAccountLinked
	}

	return fmt.Errorf("oauth: linking account: %w", err)
}

func findAccount(db *gorm.DB, providerID, providerUserID string) (models.OAuthAccount, error) {
	var account models.OAuthAccount
	err := db.Where("provider = ? AND provider_user_id = ?", providerID, providerUserID).First(&account).Error
	return account, err
}
