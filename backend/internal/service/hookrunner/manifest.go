// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hookrunner

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

type err string

func (e err) Error() string { return string(e) }

const (
	errVersionLength err = "version must be 1 to 32 characters"
	errNoSecretInput err = "must declare a required secret input, which the hook checks"
)

// ABIVersion is the contract between the server and a hook: a WASI preview1
// command that answers "manifest" and "handle" with JSON on stdout.
const ABIVersion = 1

const (
	maxInputs   = 32
	maxEvents   = 64
	maxTextSize = 512
	// MaxIconSize caps a manifest's icon, data: URI and all: it is sent with
	// every hook the API lists.
	MaxIconSize = 16 << 10
)

// The kinds of image an icon may be. The UI shows it in an <img>, where an
// SVG's scripts never run.
var iconPrefixes = []string{"data:image/svg+xml;base64,", "data:image/png;base64,"}

var (
	hookNameRe  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
	inputNameRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]{0,63}$`)
	eventNameRe = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)
)

// The types an input may take.
const (
	InputString  = "string"
	InputNumber  = "number"
	InputBoolean = "boolean"
	InputArray   = "array"
)

// Manifest is what a hook says about itself.
type Manifest struct {
	ABIVersion  int    `json:"abiVersion"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
	// Icon is an optional data: URI of an SVG or PNG image, base64 encoded.
	Icon   string  `json:"icon,omitempty"`
	Inputs []Input `json:"inputs"`
	Events []Event `json:"events"`
}

// Input is a value a registration of the hook provides, such as its webhook
// secret. A secret one is write-only once stored.
// Placeholder is an example value for the registration form. FromProvider
// marks a secret the provider issues, which the form never generates.
type Input struct {
	Name         string `json:"name"`
	Label        string `json:"label,omitempty"`
	Placeholder  string `json:"placeholder,omitempty"`
	Type         string `json:"type"`
	Items        string `json:"items,omitempty"`
	Secret       bool   `json:"secret,omitempty"`
	FromProvider bool   `json:"fromProvider,omitempty"`
	Required     bool   `json:"required,omitempty"`
}

// Event is one kind of event the hook writes.
type Event struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// Declares reports whether the hook declares the event name.
func (m Manifest) Declares(name string) bool {
	for _, e := range m.Events {
		if e.Name == name {
			return true
		}
	}
	return false
}

// parseManifest reads a hook's answer to "manifest" and checks it.
func parseManifest(out []byte) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(out, &m); err != nil {
		return Manifest{}, fmt.Errorf("manifest is not JSON: %w", err)
	}
	return m, m.validate()
}

func (m Manifest) validate() error {
	switch {
	case m.ABIVersion != ABIVersion:
		return fmt.Errorf("abiVersion %d is not supported; want %d", m.ABIVersion, ABIVersion)
	case !hookNameRe.MatchString(m.Name):
		return fmt.Errorf("name %q must be lowercase letters, digits and -, starting with a letter, at most 64", m.Name)
	case m.Version == "" || len(m.Version) > 32:
		return errVersionLength
	case len(m.Description) > maxTextSize:
		return fmt.Errorf("description is over %d bytes", maxTextSize)
	case m.Icon != "" && !validIcon(m.Icon):
		return fmt.Errorf("icon must be a base64 data: URI of an SVG or PNG image, at most %d bytes", MaxIconSize)
	case len(m.Inputs) > maxInputs:
		return fmt.Errorf("more than %d inputs", maxInputs)
	case len(m.Events) == 0 || len(m.Events) > maxEvents:
		return fmt.Errorf("must declare 1 to %d events", maxEvents)
	}
	seen := make(map[string]bool, len(m.Inputs)+len(m.Events))
	secret := false
	for _, in := range m.Inputs {
		if err := in.validate(); err != nil {
			return err
		}
		if seen[in.Name] {
			return fmt.Errorf("input %q is declared twice", in.Name)
		}
		seen[in.Name] = true
		secret = secret || (in.Secret && in.Required)
	}
	// The URL's id is guessable; a secret the hook checks is what keeps a
	// stranger from firing the account's events.
	if !secret {
		return errNoSecretInput
	}
	clear(seen)
	for _, e := range m.Events {
		switch {
		case !eventNameRe.MatchString(e.Name):
			return fmt.Errorf("event name %q must be lowercase letters, digits, '.', '_' and '-', starting with a letter, at most 64", e.Name)
		case seen[e.Name]:
			return fmt.Errorf("event %q is declared twice", e.Name)
		case len(e.Description) > maxTextSize:
			return fmt.Errorf("event %q: description is over %d bytes", e.Name, maxTextSize)
		}
		seen[e.Name] = true
	}
	return nil
}

func validIcon(icon string) bool {
	if len(icon) > MaxIconSize {
		return false
	}
	for _, prefix := range iconPrefixes {
		if data, ok := strings.CutPrefix(icon, prefix); ok {
			_, err := base64.StdEncoding.DecodeString(data)
			return data != "" && err == nil
		}
	}
	return false
}

func (in Input) validate() error {
	switch {
	case !inputNameRe.MatchString(in.Name):
		return fmt.Errorf("input name %q must be letters, digits and _, starting with a letter, at most 64", in.Name)
	case len(in.Label) > maxTextSize:
		return fmt.Errorf("input %q: label is over %d bytes", in.Name, maxTextSize)
	case len(in.Placeholder) > maxTextSize:
		return fmt.Errorf("input %q: placeholder is over %d bytes", in.Name, maxTextSize)
	}
	switch in.Type {
	case InputString:
	case InputNumber, InputBoolean, InputArray:
		if in.Secret {
			return fmt.Errorf("input %q: only a string can be secret", in.Name)
		}
	default:
		return fmt.Errorf("input %q: type %q is not string, number, boolean or array", in.Name, in.Type)
	}
	if in.FromProvider && !in.Secret {
		return fmt.Errorf("input %q: only a secret comes from the provider", in.Name)
	}
	if in.Type == InputArray && in.Items != InputString && in.Items != InputNumber {
		return fmt.Errorf("input %q: an array's items must be string or number", in.Name)
	}
	if in.Type != InputArray && in.Items != "" {
		return fmt.Errorf("input %q: items is for an array", in.Name)
	}
	return nil
}
