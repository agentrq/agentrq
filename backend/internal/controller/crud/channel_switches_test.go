// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"reflect"
	"testing"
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
