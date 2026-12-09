package oauth

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/models"
)

// FindOrCreateUser returns the local user linked to the provider identity,
// creating the user and its link on first login.
func FindOrCreateUser(ctx context.Context, providerID string, profile Profile) (models.User, error) {
	db := database.DB().WithContext(ctx)

	account, err := findAccount(db, providerID, profile.ID)
	if err == nil {
		return findUser(db, account.UserID)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return models.User{}, err
	}

	user, err := createUserWithAccount(db, providerID, profile)
	if err == nil {
		return user, nil
	}

	// A concurrent callback may have linked the same identity first.
	if account, findErr := findAccount(db, providerID, profile.ID); findErr == nil {
		return findUser(db, account.UserID)
	}
	return models.User{}, err
}

func findAccount(db *gorm.DB, providerID, providerUserID string) (models.OAuthAccount, error) {
	var account models.OAuthAccount
	err := db.Where("provider = ? AND provider_user_id = ?", providerID, providerUserID).First(&account).Error
	return account, err
}

func findUser(db *gorm.DB, id int64) (models.User, error) {
	var user models.User
	if err := db.First(&user, id).Error; err != nil {
		return models.User{}, fmt.Errorf("oauth: loading linked user: %w", err)
	}
	return user, nil
}

func createUserWithAccount(db *gorm.DB, providerID string, profile Profile) (models.User, error) {
	var user models.User

	err := db.Transaction(func(tx *gorm.DB) error {
		username := profile.Username
		if username == "" {
			username = providerID + "-" + profile.ID
		}

		// Nested transactions use savepoints, so a duplicate username does not
		// abort the outer transaction before the fallback can be tried.
		user = models.User{Username: username, PasswordHash: ""}
		err := tx.Transaction(func(create *gorm.DB) error {
			return create.Create(&user).Error
		})
		if err != nil {
			if !errors.Is(err, gorm.ErrDuplicatedKey) {
				return err
			}

			user = models.User{
				Username:     fmt.Sprintf("%s-%s-%s", username, providerID, profile.ID),
				PasswordHash: "",
			}
			err = tx.Transaction(func(create *gorm.DB) error {
				return create.Create(&user).Error
			})
			if err != nil {
				return err
			}
		}

		return tx.Create(&models.OAuthAccount{
			UserID:         user.ID,
			Provider:       providerID,
			ProviderUserID: profile.ID,
		}).Error
	})
	if err != nil {
		return models.User{}, fmt.Errorf("oauth: creating local user: %w", err)
	}

	return user, nil
}
