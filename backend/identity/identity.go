// Package identity maps external authentication identities to local users and
// manages short-lived login exchange codes.
package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/models"
)

const (
	loginCodeTTL        = time.Minute
	maxUsernameRunes    = 32
	usernameMaxAttempts = 10
)

var (
	// ErrInvalidProfile is returned when an external profile has no stable id.
	ErrInvalidProfile = errors.New("identity: external profile has no identifier")
	// ErrIdentityLinked is returned when the external identity is already
	// linked to another local user.
	ErrIdentityLinked = errors.New("identity: external identity is already linked to another user")
	// ErrProviderAlreadyLinked is returned when the local user already has a
	// different external identity for the same provider.
	ErrProviderAlreadyLinked = errors.New("identity: another external identity is already linked for this provider")
	// ErrInvalidLoginCode is returned for unknown, expired or already used codes.
	ErrInvalidLoginCode = errors.New("identity: invalid or expired login code")
)

// Profile is the identity asserted by an external authentication provider.
type Profile struct {
	ID       string
	Username string
	Email    string
}

// ResolveOrCreate returns the user linked to the external identity, creating a
// new local user when this identity logs in for the first time. It never links
// to an existing user by email or username.
func ResolveOrCreate(ctx context.Context, providerID, issuer string, profile Profile) (models.User, error) {
	return ResolveOrCreateInTx(database.DB().WithContext(ctx), providerID, issuer, profile)
}

// ResolveOrCreateInTx resolves or creates the user linked to an external
// identity using db. When db is already a transaction, each attempt uses a
// savepoint so a uniqueness conflict does not abort the caller's transaction.
func ResolveOrCreateInTx(db *gorm.DB, providerID, issuer string, profile Profile) (models.User, error) {
	providerID = strings.TrimSpace(providerID)
	profile.ID = strings.TrimSpace(profile.ID)
	if profile.ID == "" {
		return models.User{}, ErrInvalidProfile
	}
	if providerID == "" {
		return models.User{}, errors.New("identity: provider is empty")
	}
	issuer = normalizeIssuer(issuer, providerID)

	for attempt := 0; attempt < usernameMaxAttempts; attempt++ {
		var user models.User
		err := db.Transaction(func(tx *gorm.DB) error {
			existing, err := findIdentity(tx, issuer, profile.ID)
			switch {
			case err == nil:
				if err := updateIdentityMetadata(tx, existing.ID, profile); err != nil {
					return err
				}
				return tx.First(&user, existing.UserID).Error
			case !errors.Is(err, gorm.ErrRecordNotFound):
				return err
			}

			user = models.User{
				Username:     usernameCandidate(profile, attempt),
				PasswordHash: "",
			}
			if err := tx.Create(&user).Error; err != nil {
				return err
			}
			identity := models.UserIdentity{
				UserID:   user.ID,
				Provider: providerID,
				Subject:  profile.ID,
				Issuer:   issuer,
				Email:    profile.Email,
				Username: profile.Username,
			}
			return tx.Create(&identity).Error
		})
		if err == nil {
			return user, nil
		}
		if !errors.Is(err, gorm.ErrDuplicatedKey) {
			return models.User{}, fmt.Errorf("identity: resolving user: %w", err)
		}

		// A concurrent first login may have created the identity. If it did,
		// use that user; otherwise retry with another username candidate.
		existing, findErr := findIdentity(db, issuer, profile.ID)
		if findErr == nil {
			var linked models.User
			if err := db.First(&linked, existing.UserID).Error; err != nil {
				return models.User{}, fmt.Errorf("identity: loading linked user: %w", err)
			}
			return linked, nil
		}
		if !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return models.User{}, fmt.Errorf("identity: looking up identity after conflict: %w", findErr)
		}
	}

	return models.User{}, errors.New("identity: could not allocate a unique username")
}

// LinkAccount links an external identity to an existing local user.
func LinkAccount(ctx context.Context, userID int64, providerID, issuer string, profile Profile) error {
	return database.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return LinkAccountInTx(tx, userID, providerID, issuer, profile)
	})
}

// LinkAccountInTx links an external identity to an existing local user using
// db. When db is already a transaction, uniqueness conflicts are handled in a
// savepoint so the caller's transaction stays usable.
func LinkAccountInTx(db *gorm.DB, userID int64, providerID, issuer string, profile Profile) error {
	providerID = strings.TrimSpace(providerID)
	profile.ID = strings.TrimSpace(profile.ID)
	if profile.ID == "" {
		return ErrInvalidProfile
	}
	if userID <= 0 {
		return errors.New("identity: user is missing")
	}
	if providerID == "" {
		return errors.New("identity: provider is empty")
	}
	issuer = normalizeIssuer(issuer, providerID)

	existing, err := findIdentity(db, issuer, profile.ID)
	switch {
	case err == nil:
		if existing.UserID != userID {
			return ErrIdentityLinked
		}
		return updateIdentityMetadata(db, existing.ID, profile)
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return err
	}

	userIdentity, err := findIdentityForProvider(db, userID, providerID)
	switch {
	case err == nil:
		if userIdentity.Issuer == issuer && userIdentity.Subject == profile.ID {
			return updateIdentityMetadata(db, userIdentity.ID, profile)
		}
		return ErrProviderAlreadyLinked
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return err
	}

	identity := models.UserIdentity{
		UserID:   userID,
		Provider: providerID,
		Subject:  profile.ID,
		Issuer:   issuer,
		Email:    profile.Email,
		Username: profile.Username,
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		return tx.Create(&identity).Error
	})
	if err == nil {
		return nil
	}
	if !errors.Is(err, gorm.ErrDuplicatedKey) {
		return fmt.Errorf("identity: linking account: %w", err)
	}

	// Resolve a concurrent link attempt through the unique constraints.
	existing, findErr := findIdentity(db, issuer, profile.ID)
	if findErr == nil {
		if existing.UserID != userID {
			return ErrIdentityLinked
		}
		return updateIdentityMetadata(db, existing.ID, profile)
	}
	if !errors.Is(findErr, gorm.ErrRecordNotFound) {
		return fmt.Errorf("identity: looking up identity after conflict: %w", findErr)
	}
	userIdentity, findErr = findIdentityForProvider(db, userID, providerID)
	if findErr == nil {
		if userIdentity.Issuer == issuer && userIdentity.Subject == profile.ID {
			return updateIdentityMetadata(db, userIdentity.ID, profile)
		}
		return ErrProviderAlreadyLinked
	}
	if !errors.Is(findErr, gorm.ErrRecordNotFound) {
		return fmt.Errorf("identity: looking up linked provider after conflict: %w", findErr)
	}
	return fmt.Errorf("identity: linking account: %w", err)
}

// IssueLoginCode creates a short-lived single-use code for the user. Only its
// hash is persisted.
func IssueLoginCode(ctx context.Context, userID int64) (string, error) {
	if userID <= 0 {
		return "", errors.New("identity: user is missing")
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("identity: generating login code: %w", err)
	}
	code := base64.RawURLEncoding.EncodeToString(raw[:])
	now := time.Now().UTC()

	err := database.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("expires_at <= ?", now).Delete(&models.LoginCode{}).Error; err != nil {
			return err
		}
		return tx.Create(&models.LoginCode{
			CodeHash:  hashLoginCode(code),
			UserID:    userID,
			ExpiresAt: now.Add(loginCodeTTL),
		}).Error
	})
	if err != nil {
		return "", fmt.Errorf("identity: storing login code: %w", err)
	}
	return code, nil
}

// ConsumeLoginCode atomically validates and deletes a login code, returning
// the user it belongs to. A code cannot be used twice, including across
// concurrent requests or backend replicas.
func ConsumeLoginCode(ctx context.Context, code string) (int64, error) {
	if code == "" {
		return 0, ErrInvalidLoginCode
	}
	hash := hashLoginCode(code)
	var userID int64
	err := database.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row := tx.Raw(
			"DELETE FROM login_codes WHERE code_hash = ? AND expires_at > ? RETURNING user_id",
			hash, time.Now().UTC(),
		).Row()
		if err := row.Scan(&userID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrInvalidLoginCode
			}
			return err
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrInvalidLoginCode) {
			return 0, ErrInvalidLoginCode
		}
		return 0, fmt.Errorf("identity: consuming login code: %w", err)
	}
	return userID, nil
}

func hashLoginCode(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

func normalizeIssuer(issuer, providerID string) string {
	issuer = strings.TrimSpace(issuer)
	if issuer == "" {
		return providerID
	}
	return issuer
}

func findIdentity(db *gorm.DB, issuer, subject string) (models.UserIdentity, error) {
	var identity models.UserIdentity
	err := db.Where("issuer = ? AND subject = ?", issuer, subject).First(&identity).Error
	return identity, err
}

func findIdentityForProvider(db *gorm.DB, userID int64, providerID string) (models.UserIdentity, error) {
	var identity models.UserIdentity
	err := db.Where("user_id = ? AND provider = ?", userID, providerID).First(&identity).Error
	return identity, err
}

// updateIdentityMetadata refreshes mutable profile fields without rewriting
// the identity key or migrating an identity to another issuer.
func updateIdentityMetadata(db *gorm.DB, identityID int64, profile Profile) error {
	updates := map[string]any{}
	if profile.Email != "" {
		updates["email"] = profile.Email
	}
	if profile.Username != "" {
		updates["username"] = profile.Username
	}
	if len(updates) == 0 {
		return nil
	}
	return db.Model(&models.UserIdentity{}).Where("id = ?", identityID).Updates(updates).Error
}

func usernameCandidate(profile Profile, attempt int) string {
	base := usernameBase(profile)
	if attempt == 0 {
		return base
	}
	return fmt.Sprintf("%s-%d", base, attempt+1)
}

func usernameBase(profile Profile) string {
	raw := strings.TrimSpace(profile.Username)
	if raw == "" {
		if at := strings.Index(profile.Email, "@"); at > 0 {
			raw = profile.Email[:at]
		} else {
			raw = profile.Email
		}
	}
	if strings.TrimSpace(raw) == "" {
		raw = "oidc-user"
	}

	var builder strings.Builder
	for _, r := range raw {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			builder.WriteRune(r)
		case r == '.', r == '_', r == '-':
			builder.WriteRune(r)
		default:
			builder.WriteRune('_')
		}
		if builder.Len() >= maxUsernameRunes {
			break
		}
	}
	base := strings.Trim(builder.String(), "._-")
	if base == "" {
		base = "oidc-user"
	}
	return truncateRunes(base, maxUsernameRunes)
}

func truncateRunes(value string, max int) string {
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	return string(runes[:max])
}
