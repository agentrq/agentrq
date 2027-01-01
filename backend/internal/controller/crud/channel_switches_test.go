// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// A switch turns its own channel and no other, and whoever turned one leaves a
// list behind, even an empty one: no list at all reads as email.
func TestSwitchedChannels(t *testing.T) {
	for name, tc := range map[string]struct {
		stored, sent []string
		switches     map[string]bool
		want         []string
	}{
		"on beside another":           {stored: []string{"sms"}, switches: map[string]bool{"email": true}, want: []string{"sms", "email"}},
		"off beside another":          {stored: []string{"sms", "email"}, switches: map[string]bool{"email": false}, want: []string{"sms"}},
		"as it is":                    {stored: []string{"email"}, switches: map[string]bool{"email": true, "sms": false}, want: []string{"email"}},
		"the list sent is not stored": {stored: []string{"email"}, sent: []string{"sms"}, switches: map[string]bool{}, want: []string{"email"}},
		"none stored, the list sent":  {sent: []string{"email"}, switches: map[string]bool{"sms": true}, want: []string{"email", "sms"}},
		"none stored or sent, off":    {switches: map[string]bool{"email": false}, want: []string{}},
		"none stored or sent, on":     {switches: map[string]bool{"push": true, "email": true}, want: []string{"email", "push"}},
		"nothing named":               {switches: map[string]bool{}},
	} {
		t.Run(name, func(t *testing.T) {
			sent := append([]string(nil), tc.sent...)
			if got := switchedChannels(tc.stored, tc.sent, tc.switches); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %#v, want %#v", got, tc.want)
			}
			// The request is merged twice: with what was read, and with what is
			// stored at the write.
			if !reflect.DeepEqual(tc.sent, sent) {
				t.Errorf("the list sent was changed to %#v", tc.sent)
			}
		})
	}
}

// A save names few channels, each a short word: every switch is looked up in
// the stored list with the workspace's row locked. More is refused before
// anything is read.
func TestUpdateWorkspaceRefusesTooManyChannelSwitches(t *testing.T) {
	many := func(n int) map[string]bool {
		switches := map[string]bool{}
		for i := range n {
			switches[strconv.Itoa(i)] = true
		}
		return switches
	}
	for name, switches := range map[string]map[string]bool{
		"too many":        many(maxChannelSwitches + 1),
		"a name too long": {strings.Repeat("a", maxChannelName+1): true},
	} {
		t.Run(name, func(t *testing.T) {
			// No call of the repository is expected.
			e := newTestController(t)
			_, err := e.controller.UpdateWorkspace(context.Background(), entity.UpdateWorkspaceRequest{ChannelSwitches: switches})
			if !errors.Is(err, entity.ErrChannelSwitches) {
				t.Errorf("got %v", err)
			}
		})
	}
	longest := many(maxChannelSwitches - 1)
	longest[strings.Repeat("a", maxChannelName)] = false
	if err := checkChannelSwitches(longest); err != nil {
		t.Errorf("as many and as long as are allowed: %v", err)
	}
}
