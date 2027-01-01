// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// AccountLeaver records that MemberUserID no longer works on the account
// UserID: what is still made for them there, by an agent on a task of theirs,
// is paused as it is made. It goes once they work there again. MemberUserID 0
// is somebody who left and then deleted their account.
type AccountLeaver struct {
	UserID       int64     `gorm:"primaryKey;autoIncrement:false"`
	MemberUserID int64     `gorm:"primaryKey;autoIncrement:false;index:idx_account_leavers_member_user_id"`
	LeftAt       time.Time `gorm:"not null"`
}
