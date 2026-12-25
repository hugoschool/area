// Package admin implements the persistent state used by the administration
// area: disabled users and services, role bootstrap helpers, and the audit log.
package admin

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/models"
)

var (
	ErrUserNotFound      = errors.New("admin: user not found")
	ErrCannotDisableSelf = errors.New("admin: cannot disable own account")
	ErrLastActiveAdmin   = errors.New("admin: cannot disable the last active administrator")
)

type ServiceStatus struct {
	Service    string
	Disabled   bool
	DisabledAt *time.Time
	Changed    bool
}

// ConfiguredAdminUsernames returns the usernames listed in ADMIN_USERNAMES.
func ConfiguredAdminUsernames() map[string]bool {
	raw := os.Getenv("ADMIN_USERNAMES")
	out := make(map[string]bool)
	for _, item := range strings.Split(raw, ",") {
		if name := strings.TrimSpace(item); name != "" {
			out[name] = true
		}
	}
	return out
}

// IsConfiguredAdmin reports whether username is listed in ADMIN_USERNAMES.
func IsConfiguredAdmin(username string) bool {
	return ConfiguredAdminUsernames()[username]
}

// PromoteConfiguredAdmins grants the administrator role to existing users named
// in ADMIN_USERNAMES. It returns how many users were promoted.
func PromoteConfiguredAdmins(ctx context.Context, names map[string]bool) (int64, error) {
	if len(names) == 0 {
		return 0, nil
	}
	list := make([]string, 0, len(names))
	for name := range names {
		list = append(list, name)
	}
	var users []models.User
	err := database.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "username", "role").
			Where("username IN ? AND role <> ?", list, models.RoleAdmin).
			Order("id").
			Find(&users).Error; err != nil {
			return err
		}
		now := time.Now().UTC()
		for _, user := range users {
			if err := tx.Model(&models.User{}).
				Where("id = ?", user.ID).
				Update("role", models.RoleAdmin).Error; err != nil {
				return err
			}
			if err := appendRoleGrantAudit(tx, user.ID, user.Username, "ADMIN_USERNAMES:startup", now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return int64(len(users)), nil
}

// AppendRoleGrantAudit records a system-attributed administrator role grant.
// It is exported so user registration can append the entry in its transaction.
func AppendRoleGrantAudit(tx *gorm.DB, targetID int64, username, source string) error {
	return appendRoleGrantAudit(tx, targetID, username, source, time.Now().UTC())
}

func appendRoleGrantAudit(tx *gorm.DB, targetID int64, username, source string, at time.Time) error {
	return appendAudit(tx, models.User{Username: "system"}, at, models.AuditActionUserRoleGrant, "user", strconv.FormatInt(targetID, 10), map[string]any{
		"username": username,
		"role":     models.RoleAdmin,
		"source":   source,
	})
}

// IsUserDisabled reports whether the user is disabled or no longer exists.
func IsUserDisabled(ctx context.Context, userID int64) (bool, error) {
	var user models.User
	err := database.DB().WithContext(ctx).
		Select("id", "disabled", "disabled_at").
		First(&user, userID).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return true, nil
		}
		return false, err
	}
	return user.IsDisabled(), nil
}

// IsServiceDisabled reports whether service is currently disabled.
func IsServiceDisabled(ctx context.Context, service string) (bool, error) {
	var count int64
	err := database.DB().WithContext(ctx).
		Model(&models.DisabledService{}).
		Where("service = ?", service).
		Count(&count).Error
	return count > 0, err
}

// LockService serializes service state changes with other transactions using
// the same service key.
func LockService(tx *gorm.DB, service string) error {
	return tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", "area:service:"+service).Error
}

// DisabledServicesIn returns the subset of services that are disabled.
func DisabledServicesIn(ctx context.Context, services []string) ([]string, error) {
	unique := make([]string, 0, len(services))
	seen := make(map[string]bool, len(services))
	for _, service := range services {
		if service == "" || seen[service] {
			continue
		}
		seen[service] = true
		unique = append(unique, service)
	}
	if len(unique) == 0 {
		return nil, nil
	}
	var disabled []string
	err := database.DB().WithContext(ctx).
		Model(&models.DisabledService{}).
		Where("service IN ?", unique).
		Order("service").
		Pluck("service", &disabled).Error
	return disabled, err
}

// DisabledServices returns every disabled service record keyed by service ID.
func DisabledServices(ctx context.Context) (map[string]models.DisabledService, error) {
	var records []models.DisabledService
	if err := database.DB().WithContext(ctx).Find(&records).Error; err != nil {
		return nil, err
	}
	out := make(map[string]models.DisabledService, len(records))
	for _, record := range records {
		out[record.Service] = record
	}
	return out, nil
}

// SetUserDisabled enables or disables a user and records an audit entry in the
// same transaction. It reports whether the user's state actually changed.
func SetUserDisabled(ctx context.Context, actor models.User, targetID int64, disabled bool) (models.User, bool, error) {
	var updated models.User
	changed := false

	err := database.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user models.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "username", "role", "disabled", "disabled_at", "created_at").
			First(&user, targetID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrUserNotFound
			}
			return err
		}
		updated = user
		if user.IsDisabled() == disabled {
			return nil
		}
		if disabled {
			if targetID == actor.ID {
				return ErrCannotDisableSelf
			}
			if user.Role == models.RoleAdmin {
				var activeAdmins []models.User
				if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
					Select("id").
					Where("role = ? AND disabled = ? AND disabled_at IS NULL", models.RoleAdmin, false).
					Find(&activeAdmins).Error; err != nil {
					return err
				}
				remaining := 0
				for _, active := range activeAdmins {
					if active.ID != targetID {
						remaining++
					}
				}
				if remaining == 0 {
					return ErrLastActiveAdmin
				}
			}
		}

		now := time.Now().UTC()
		updates := map[string]any{
			"disabled":    disabled,
			"disabled_at": nil,
		}
		action := models.AuditActionUserEnable
		if disabled {
			updates["disabled_at"] = now
			action = models.AuditActionUserDisable
		}
		if err := tx.Model(&models.User{}).Where("id = ?", targetID).Updates(updates).Error; err != nil {
			return err
		}

		updated.Disabled = disabled
		if disabled {
			updated.DisabledAt = &now
		} else {
			updated.DisabledAt = nil
		}
		changed = true

		return appendAudit(tx, actor, now, action, "user", strconv.FormatInt(targetID, 10), map[string]any{
			"username": user.Username,
		})
	})
	if err != nil {
		return models.User{}, false, err
	}
	return updated, changed, nil
}

// SetServiceDisabled enables or disables a provider service and records an
// audit entry in the same transaction when the state changes.
func SetServiceDisabled(ctx context.Context, actor models.User, service string, disabled bool) (ServiceStatus, error) {
	status := ServiceStatus{Service: service, Disabled: disabled}

	err := database.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := LockService(tx, service); err != nil {
			return err
		}
		now := time.Now().UTC()

		if disabled {
			var existing models.DisabledService
			err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("service = ?", service).
				First(&existing).Error
			if err == nil {
				disabledAt := existing.DisabledAt
				status.DisabledAt = &disabledAt
				return nil
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}

			record := models.DisabledService{
				Service:    service,
				DisabledAt: now,
				DisabledBy: &actor.ID,
			}
			result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&record)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				// Another transaction disabled the service first.
				var existing models.DisabledService
				if err := tx.Where("service = ?", service).First(&existing).Error; err != nil {
					return err
				}
				disabledAt := existing.DisabledAt
				status.DisabledAt = &disabledAt
				return nil
			}

			status.DisabledAt = &now
			status.Changed = true
			return appendAudit(tx, actor, now, models.AuditActionServiceDisable, "service", service, map[string]any{})
		}

		result := tx.Where("service = ?", service).Delete(&models.DisabledService{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return nil
		}
		status.Changed = true
		return appendAudit(tx, actor, now, models.AuditActionServiceEnable, "service", service, map[string]any{})
	})
	if err != nil {
		return ServiceStatus{}, err
	}
	return status, nil
}

func appendAudit(tx *gorm.DB, actor models.User, at time.Time, action, targetType, targetID string, details map[string]any) error {
	if details == nil {
		details = map[string]any{}
	}
	entry := models.AdminAuditLog{
		ActorUserID:   actor.ID,
		ActorUsername: actor.Username,
		Action:        action,
		TargetType:    targetType,
		TargetID:      targetID,
		Details:       details,
		CreatedAt:     at,
	}
	return tx.Create(&entry).Error
}
