package models

import (
	"fmt"
	"time"
)

// UserIdentity links an external authentication identity (issuer and subject)
// to a local user. The identity key is (issuer, subject); a local user has at
// most one identity per provider. It is deliberately separate from
// OAuthAccount, which stores delegated access for calling provider APIs.
type UserIdentity struct {
	ID        int64     `gorm:"primaryKey" json:"id"`
	UserID    int64     `gorm:"not null;uniqueIndex:idx_user_identities_user_provider" json:"user_id"`
	Provider  string    `gorm:"not null;uniqueIndex:idx_user_identities_user_provider" json:"provider"`
	Subject   string    `gorm:"not null;uniqueIndex:idx_user_identities_issuer_subject" json:"subject"`
	Issuer    string    `gorm:"not null;default:'';uniqueIndex:idx_user_identities_issuer_subject" json:"issuer"`
	Email     string    `gorm:"not null;default:''" json:"email"`
	Username  string    `gorm:"not null;default:''" json:"username"`
	CreatedAt time.Time `json:"-"`
}

func (UserIdentity) TableName() string {
	return "user_identities"
}

// String keeps external identity metadata out of logs.
func (i UserIdentity) String() string {
	return fmt.Sprintf("UserIdentity{ID:%d UserID:%d Provider:%s Subject:%s}",
		i.ID, i.UserID, i.Provider, i.Subject)
}

// LoginCode is a short-lived, single-use code exchanged for an application
// token after an external authentication callback. Only its hash is stored.
type LoginCode struct {
	ID        int64     `gorm:"primaryKey"`
	CodeHash  string    `gorm:"not null;uniqueIndex"`
	UserID    int64     `gorm:"not null"`
	ExpiresAt time.Time `gorm:"not null"`
	CreatedAt time.Time
}

func (LoginCode) TableName() string {
	return "login_codes"
}
