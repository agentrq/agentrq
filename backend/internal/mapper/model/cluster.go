// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"encoding/json"
	"strconv"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/mustafaturan/monoflake"
)

// FromConnectionsByUserToClusterStreamCountModel is an instance's row: its
// streams by base62 user id, as mcp.Manager.ConnectionsByUser keys them,
// stored by decimal account key. A key that is no user id names no account,
// and is left out rather than stored as "0". UpdatedAt is left for the
// database's clock.
func FromConnectionsByUserToClusterStreamCountModel(instanceID string, byUser map[string]int) model.ClusterStreamCount {
	byAccount := make(map[string]int, len(byUser))
	for userID, n := range byUser {
		if account := monoflake.IDFromBase62(userID).Int64(); account > 0 {
			byAccount[strconv.FormatInt(account, 10)] += n
		}
	}
	b, _ := json.Marshal(byAccount)
	return model.ClusterStreamCount{InstanceID: instanceID, ByAccount: string(b)}
}

// FromClusterStreamCountModelToConnectionsByUser reads a row's streams back
// to base62 user ids. False if they cannot be read, or name an account that
// is not a positive decimal id.
func FromClusterStreamCountModelToConnectionsByUser(row model.ClusterStreamCount) (map[string]int, bool) {
	var byAccount map[string]int
	if err := json.Unmarshal([]byte(row.ByAccount), &byAccount); err != nil || byAccount == nil {
		return nil, false
	}
	byUser := make(map[string]int, len(byAccount))
	for key, n := range byAccount {
		account, err := strconv.ParseInt(key, 10, 64)
		if err != nil || account <= 0 || key[0] == '+' {
			return nil, false
		}
		byUser[monoflake.ID(account).String()] += n
	}
	return byUser, true
}
