// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"errors"
	"fmt"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	zlog "github.com/rs/zerolog/log"
)

type err string

func (e err) Error() string { return string(e) }

// errStorageTooSlow is why an id reset that skips files left one untried.
const errStorageTooSlow err = "not tried: the storage took too long on the files before it"

// notReadError is a read that failed, so nothing is known of what it was for.
// Agents are shown an error's text, so it leaves out the cause, which may name
// the server's insides.
type notReadError struct {
	what  string
	cause error
}

func (e *notReadError) Error() string { return e.what + " could not be read, try again" }

func (e *notReadError) Unwrap() error { return e.cause }

// notFoundAs names what a read did not find, as a request may carry several
// ids: "event not found". It stays an entity.ErrNotFound, the same for a thing
// that is not there and one that is not the caller's. Any other error is a
// notReadError, its cause in the log.
func notFoundAs(what string, cause error) error {
	if errors.Is(cause, entity.ErrNotFound) {
		return fmt.Errorf("%s %w", what, entity.ErrNotFound)
	}
	zlog.Error().Err(cause).Str("what", what).Msg("could not read what a request names")
	return &notReadError{what: what, cause: cause}
}
