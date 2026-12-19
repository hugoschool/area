package models

import "time"

type OAuthAccount struct {
	ID             int64      `gorm:"primaryKey" json:"id"`
	UserID         int64      `gorm:"not null;uniqueIndex:idx_oauth_accounts_user_provider" json:"user_id"`
	Provider       string     `gorm:"not null;uniqueIndex:idx_oauth_accounts_provider_user;uniqueIndex:idx_oauth_accounts_user_provider" json:"provider"`
	ProviderUserID string     `gorm:"not null;uniqueIndex:idx_oauth_accounts_provider_user" json:"provider_user_id"`
	AccessToken    string     `gorm:"not null;default:''" json:"-"`
	RefreshToken   string     `gorm:"not null;default:''" json:"-"`
	TokenExpiry    *time.Time `json:"-"`
	CreatedAt      time.Time  `json:"-"`
	User           User       `gorm:"constraint:OnDelete:CASCADE" json:"-"`
}

func (OAuthAccount) TableName() string {
	return "oauth_accounts"
}
