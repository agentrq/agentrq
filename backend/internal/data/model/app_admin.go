// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// AppAdmin is a person who may sign in to the admin pages with the admins'
// OIDC provider. A row is never removed: deleting an admin sets DeletedAt and
// prefixes Email with deleted_<base62 id>_, which frees the address while the
// audit trail's ids still name a row. The superadmin, who signs in with the
// root access token, has no row; its id is 1.
type AppAdmin struct {
	ID int64 `gorm:"primaryKey;autoIncrement:false"`
	// Email is in lower case. At most 254 characters, plus the prefix.
	Email          string `gorm:"type:varchar(320);not null;uniqueIndex"`
	LastSignedInAt *time.Time
	CreatedAt      time.Time `gorm:"<-:create;not null"`
	// DeletedAt is null until the admin is deleted, and never changes after.
	DeletedAt *time.Time
}

// TableName names the table with a leading underscore, as the stored
// config's.
func (AppAdmin) TableName() string { return "_app_admins" }

// AppAdminOIDC is the one OIDC provider admins sign in with, in one row. It
// is apart from the stored config, which every admin may change: whoever
// changes this one can sign in as any admin.
type AppAdminOIDC struct {
	ID       int64  `gorm:"primaryKey;autoIncrement:false"`
	Enabled  bool   `gorm:"not null"`
	Name     string `gorm:"type:text;not null"`
	Issuer   string `gorm:"type:text;not null"`
	ClientID string `gorm:"type:text;not null"`
	// ClientSecret is encrypted with AES-256-GCM under
	// auth.secretsEncryptionKey, hex encoded; Nonce is its nonce.
	ClientSecret string `gorm:"type:text;not null"`
	Nonce        string `gorm:"type:varchar(64);not null"`
	// Scopes are separated by spaces.
	Scopes string `gorm:"type:text;not null"`
	// The endpoints the issuer named when the provider was saved.
	AuthURL     string `gorm:"type:text;not null"`
	TokenURL    string `gorm:"type:text;not null"`
	UserInfoURL string `gorm:"type:text;not null"`
	// Icon is a PNG in base64, "" for none.
	Icon string `gorm:"type:text;not null"`
	// SignInID is a new id whenever the provider is turned on or off or
	// replaced. A session keeps the one it was opened under, and ends with it.
	SignInID int64 `gorm:"not null"`
}

// TableName names the table beside _app_admins.
func (AppAdminOIDC) TableName() string { return "_app_admin_oidc" }
