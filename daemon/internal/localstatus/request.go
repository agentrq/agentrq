// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package localstatus

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// `agentrqd update` asks the running daemon to update itself through these
// files, the way `agentrqd status` reads it through status.json: the same on
// every platform, and Windows has no signal to send instead.
const (
	// RequestName holds the version asked for; empty is the newest.
	RequestName = "update-request.json"
	// ResultName holds why the daemon did not update. Success needs no file:
	// status.json names the new version.
	ResultName = "update-result.json"
)

// UpdateRequest is what `agentrqd update` asks for.
type UpdateRequest struct {
	Version string `json:"version,omitempty"`
}

type updateResult struct {
	Error string `json:"error"`
}

// RequestUpdate asks the running daemon to update, clearing an earlier answer.
func RequestUpdate(dir, version string) error {
	_ = os.Remove(filepath.Join(dir, ResultName))
	return writeJSON(dir, RequestName, UpdateRequest{Version: version})
}

// RequestPending reports whether a request is still waiting for the daemon.
func RequestPending(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, RequestName))
	return err == nil
}

// CancelRequest withdraws a request no daemon picked up.
func CancelRequest(dir string) { _ = os.Remove(filepath.Join(dir, RequestName)) }

// TakeRequest returns a waiting request and removes it, so it is acted on once.
func TakeRequest(dir string) (UpdateRequest, bool, error) {
	path := filepath.Join(dir, RequestName)
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return UpdateRequest{}, false, nil
	}
	if err != nil {
		return UpdateRequest{}, false, err
	}
	_ = os.Remove(path)
	var r UpdateRequest
	if err := json.Unmarshal(b, &r); err != nil {
		return UpdateRequest{}, false, fmt.Errorf("localstatus: unreadable update request: %w", err)
	}
	return r, true, nil
}

// WriteResult records why the daemon did not update.
func WriteResult(dir, reason string) error {
	return writeJSON(dir, ResultName, updateResult{Error: reason})
}

// TakeResult returns why the daemon did not update, if it has said, and
// removes the answer.
func TakeResult(dir string) (string, bool) {
	path := filepath.Join(dir, ResultName)
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	_ = os.Remove(path)
	var r updateResult
	if err := json.Unmarshal(b, &r); err != nil || strings.TrimSpace(r.Error) == "" {
		return "the daemon did not say why", true
	}
	return r.Error, true
}

// writeJSON writes one of the structs above, which always encode.
func writeJSON(dir, name string, v any) error {
	b, _ := json.Marshal(v)
	return writeFile(dir, name, b)
}
