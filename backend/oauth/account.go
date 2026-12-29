package oauth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"gorm.io/gorm"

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

// LinkAccount links a provider identity to an existing local user using db and
// stores the exchanged OAuth token when one is provided. It never creates a
// user.
func LinkAccount(ctx context.Context, db *gorm.DB, userID int64, providerID string, profile Profile, token *oauth2.Token) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return LinkAccountInTx(tx, userID, providerID, profile, token)
	})
}

// LinkAccountInTx links a provider identity using db. When db is already a
// transaction, uniqueness conflicts are resolved in a savepoint so the
// caller's transaction stays usable.
func LinkAccountInTx(db *gorm.DB, userID int64, providerID string, profile Profile, token *oauth2.Token) error {
	if profile.ID == "" {
		return ErrInvalidProfile
	}

	account, err := findAccount(db, providerID, profile.ID)
	switch {
	case err == nil:
		if account.UserID != userID {
			return ErrAccountLinked
		}
		if err := saveProfile(db, account.ID, profile); err != nil {
			return err
		}
		return saveToken(db, account.ID, token)
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return fmt.Errorf("oauth: looking up linked account: %w", err)
	}

	// A user links at most one account per provider. Reject a different
	// identity instead of creating a second link for the same service.
	existing, err := findAccountForProvider(db, userID, providerID)
	switch {
	case err == nil:
		if existing.ProviderUserID == profile.ID {
			if err := saveProfile(db, existing.ID, profile); err != nil {
				return err
			}
			return saveToken(db, existing.ID, token)
		}
		return ErrProviderAlreadyLinked
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return fmt.Errorf("oauth: looking up linked provider: %w", err)
	}

	newAccount := models.OAuthAccount{
		UserID:         userID,
		Provider:       providerID,
		ProviderUserID: profile.ID,
		Username:       strings.TrimSpace(profile.Username),
		Email:          strings.TrimSpace(profile.Email),
	}
	applyToken(&newAccount, token)
	err = db.Transaction(func(tx *gorm.DB) error {
		return tx.Create(&newAccount).Error
	})
	if err == nil {
		return nil
	}
	if !errors.Is(err, gorm.ErrDuplicatedKey) {
		return fmt.Errorf("oauth: linking account: %w", err)
	}

	// A concurrent callback may have linked the same identity first. The unique
	// constraints on (provider, provider_user_id) and (user_id, provider) make
	// this safe.
	account, findErr := findAccount(db, providerID, profile.ID)
	if findErr == nil {
		if account.UserID != userID {
			return ErrAccountLinked
		}
		if err := saveProfile(db, account.ID, profile); err != nil {
			return err
		}
		return saveToken(db, account.ID, token)
	}
	if !errors.Is(findErr, gorm.ErrRecordNotFound) {
		return fmt.Errorf("oauth: looking up linked account after conflict: %w", findErr)
	}
	existing, providerErr := findAccountForProvider(db, userID, providerID)
	if providerErr == nil {
		if existing.ProviderUserID == profile.ID {
			if err := saveProfile(db, existing.ID, profile); err != nil {
				return err
			}
			return saveToken(db, existing.ID, token)
		}
		return ErrProviderAlreadyLinked
	}
	if !errors.Is(providerErr, gorm.ErrRecordNotFound) {
		return fmt.Errorf("oauth: looking up linked provider after conflict: %w", providerErr)
	}

	return fmt.Errorf("oauth: linking account: %w", err)
}

// SaveToken stores the provider token of an account using db. An empty refresh
// token keeps the stored one: Google only sends it on the first consent.
func SaveToken(ctx context.Context, db *gorm.DB, accountID int64, token *oauth2.Token) error {
	return saveToken(db.WithContext(ctx), accountID, token)
}

func saveProfile(db *gorm.DB, accountID int64, profile Profile) error {
	updates := map[string]any{}
	if username := strings.TrimSpace(profile.Username); username != "" {
		updates["username"] = username
	}
	if email := strings.TrimSpace(profile.Email); email != "" {
		updates["email"] = email
	}
	if len(updates) == 0 {
		return nil
	}
	err := db.Model(&models.OAuthAccount{}).
		Where("id = ?", accountID).
		Updates(updates).Error
	if err != nil {
		return fmt.Errorf("oauth: saving profile: %w", err)
	}
	return nil
}

func saveToken(db *gorm.DB, accountID int64, token *oauth2.Token) error {
	if token == nil {
		return nil
	}
	// A map, not a struct: GORM skips zero struct fields, so a nil expiry would not be cleared.
	updates := map[string]any{
		"access_token": token.AccessToken,
		"token_expiry": tokenExpiry(token),
	}
	if token.TokenType != "" {
		updates["token_type"] = token.TokenType
	}
	if token.RefreshToken != "" {
		updates["refresh_token"] = token.RefreshToken
	}

	err := db.Model(&models.OAuthAccount{}).
		Where("id = ?", accountID).
		Updates(updates).Error
	if err != nil {
		return fmt.Errorf("oauth: saving token: %w", err)
	}
	return nil
}

func tokenExpiry(token *oauth2.Token) *time.Time {
	if token == nil || token.Expiry.IsZero() {
		return nil
	}
	expiry := token.Expiry.UTC()
	return &expiry
}

func applyToken(account *models.OAuthAccount, token *oauth2.Token) {
	if token == nil {
		return
	}
	account.AccessToken = token.AccessToken
	account.RefreshToken = token.RefreshToken
	account.TokenType = token.TokenType
	account.TokenExpiry = tokenExpiry(token)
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
