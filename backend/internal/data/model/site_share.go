// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// SiteShare is a website shared from the Chrome extension into a workspace,
// with the WebMCP tools its page last registered. One origin is shared into
// at most one workspace per account.
type SiteShare struct {
	ID          int64 `gorm:"primaryKey;autoIncrement:false"`
	UserID      int64 `gorm:"not null;uniqueIndex:idx_site_shares_user_origin"`
	WorkspaceID int64 `gorm:"not null;index"`
	// ForkWorkspaceID is the fork the site was shared into, filed under its
	// parent in WorkspaceID; zero when it was shared into WorkspaceID.
	ForkWorkspaceID int64 `gorm:"not null;default:0"`
	// Holders are the browsers that have had the share accepted, each as
	// ",id,": only they, and BrowserID, may end it.
	Holders     string `gorm:"type:text;not null;default:''"`
	Origin      string `gorm:"type:varchar(255);not null;uniqueIndex:idx_site_shares_user_origin"`
	BrowserID   string `gorm:"type:varchar(64);not null"`
	InstanceID  string `gorm:"type:varchar(128)"`
	LastURL     string `gorm:"type:text"`
	Tools       string `gorm:"type:text;not null;default:'[]'"` // JSON []sitetools.Tool
	AlwaysAllow string `gorm:"type:text;not null;default:'[]'"` // JSON []string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// SiteShareEnd is what a browser has not been told yet: the share of Origin
// it had, into WorkspaceID, was ended or moved in another browser. An announce
// that still names it is out of date, and brings nothing back.
type SiteShareEnd struct {
	UserID    int64  `gorm:"primaryKey;autoIncrement:false"`
	Origin    string `gorm:"type:varchar(255);primaryKey"`
	BrowserID string `gorm:"type:varchar(64);primaryKey"`
	// WorkspaceID is the one the browser announces: a fork's own.
	WorkspaceID int64     `gorm:"primaryKey;autoIncrement:false;index"`
	CreatedAt   time.Time `gorm:"not null"`
}

// SiteBrowser is a browser that shares sites, with its latest connection. An
// earlier one that a server has not seen drop yet writes nothing.
type SiteBrowser struct {
	UserID       int64     `gorm:"primaryKey;autoIncrement:false"`
	BrowserID    string    `gorm:"type:varchar(64);primaryKey"`
	ConnectionID int64     `gorm:"not null"`
	UpdatedAt    time.Time `gorm:"not null"`
}
