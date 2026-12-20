// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teams

import (
	"cmp"
	"fmt"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamskill"
)

// Block is the config block Teams reads.
const Block = "teams"

// Defaults seed the teams block. Teams is off until an admin turns it on. A
// team may create at most maxInvitesPerDay invitations in any 24 hours,
// revoked ones included; 0 turns invitations off. One account may create at
// most maxInvitesPerUserPerDay across all its teams in the same window; 0 is
// no per-account cap. One account may be in at most maxTeamsPerUser teams;
// past it, creating or joining a team is refused, and an account already past
// it keeps its teams; 0 is no cap. emailInvites emails each invitation when
// the server sends email; off, the inviter shares the link by hand. A team
// workspace holds at most maxSkillsPerWorkspace skills; 0 is the default,
// 100.
const Defaults = `enabled: ${AGENTRQ_TEAMS_ENABLED:false}
maxInvitesPerDay: ${AGENTRQ_TEAMS_MAX_INVITES_PER_DAY:10}
maxInvitesPerUserPerDay: ${AGENTRQ_TEAMS_MAX_INVITES_PER_USER_PER_DAY:20}
maxTeamsPerUser: ${AGENTRQ_TEAMS_MAX_TEAMS_PER_USER:0}
emailInvites: ${AGENTRQ_TEAMS_EMAIL_INVITES:true}
maxSkillsPerWorkspace: ${AGENTRQ_TEAMS_MAX_SKILLS_PER_WORKSPACE:100}
`

// Config is the teams block.
type Config struct {
	// MaxInvitesPerDay is how many invitations one team may create in any 24
	// hours; 0 turns invitations off.
	MaxInvitesPerDay int `yaml:"maxInvitesPerDay"`
	// MaxInvitesPerUserPerDay is how many invitations one account may create
	// in any 24 hours, across all its teams; 0 is no such cap.
	MaxInvitesPerUserPerDay int `yaml:"maxInvitesPerUserPerDay"`
	// MaxTeamsPerUser is how many teams one account may be in; 0 is no cap.
	// Accounts already past it keep their teams.
	MaxTeamsPerUser int `yaml:"maxTeamsPerUser"`
	// MaxSkillsPerWorkspace is the most skills one team workspace may hold;
	// 0 is teamskill.DefaultSkillsPerWorkspace.
	MaxSkillsPerWorkspace int `yaml:"maxSkillsPerWorkspace"`
	// EmailInvites is whether invitations are emailed when the server sends
	// email; off, the inviter shares the link by hand.
	EmailInvites bool `yaml:"emailInvites"`
}

// load reads the teams block, refusing a negative limit.
func load(c addon.Config) (Config, error) {
	var cfg Config
	if err := c.Populate(Block, &cfg); err != nil {
		return Config{}, fmt.Errorf("%s: %w", Block, err)
	}
	if err := checkLimits(cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// check refuses a teams block the add-on would not start with. The server
// runs it on every save and at every start, on or off.
func check(c addon.Config) error {
	_, err := load(c)
	return err
}

// checkLimits refuses a negative limit, naming its key.
func checkLimits(c Config) error {
	for _, n := range []struct {
		key string
		v   int
	}{
		{"teams.maxInvitesPerDay", c.MaxInvitesPerDay},
		{"teams.maxInvitesPerUserPerDay", c.MaxInvitesPerUserPerDay},
		{"teams.maxTeamsPerUser", c.MaxTeamsPerUser},
		{"teams.maxSkillsPerWorkspace", c.MaxSkillsPerWorkspace},
	} {
		if n.v < 0 {
			return fmt.Errorf("%s: %d is negative", n.key, n.v)
		}
	}
	return nil
}

// maxSkills is the most skills one team workspace may hold: 0 is the
// default.
func (c Config) maxSkills() int {
	return cmp.Or(c.MaxSkillsPerWorkspace, teamskill.DefaultSkillsPerWorkspace)
}
