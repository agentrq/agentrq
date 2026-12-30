// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package storage

import (
	"errors"
	"io/fs"
	"strings"
)

// keyless is a store's error with the file's key left out: the key is the
// file's public link, and a disk's or a bucket's error can carry it. The row in
// deleted_files holds it.
type keyless struct {
	err error
	key string
}

// Keyless is err for a log: it drops a disk's path whole, as it need not spell
// the key with slashes, and takes the key out of any other error's text.
func Keyless(err error, key string) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return keyless{err, key}
}

func (k keyless) Error() string { return strings.ReplaceAll(k.err.Error(), k.key, "<key>") }

func (k keyless) Unwrap() error { return k.err }
