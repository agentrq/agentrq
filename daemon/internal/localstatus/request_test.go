// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package localstatus

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestARequestIsTakenOnce(t *testing.T) {
	dir := t.TempDir()
	if _, ok, err := TakeRequest(dir); ok || err != nil {
		t.Fatalf("with nothing asked: %v, %v", ok, err)
	}
	if err := RequestUpdate(dir, "0.19.19"); err != nil {
		t.Fatal(err)
	}
	if !RequestPending(dir) {
		t.Error("the request is not pending")
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(filepath.Join(dir, RequestName)); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("request file: %v, %v; want 0600", info, err)
		}
	}
	r, ok, err := TakeRequest(dir)
	if !ok || err != nil || r.Version != "0.19.19" {
		t.Fatalf("TakeRequest = %+v, %v, %v", r, ok, err)
	}
	if RequestPending(dir) {
		t.Error("a request taken is still pending")
	}
}

func TestARequestClearsTheLastAnswer(t *testing.T) {
	dir := t.TempDir()
	if err := WriteResult(dir, "old news"); err != nil {
		t.Fatal(err)
	}
	if err := RequestUpdate(dir, ""); err != nil {
		t.Fatal(err)
	}
	if reason, ok := TakeResult(dir); ok {
		t.Errorf("a new request found the last answer %q", reason)
	}
}

func TestCancelRequest(t *testing.T) {
	dir := t.TempDir()
	if err := RequestUpdate(dir, ""); err != nil {
		t.Fatal(err)
	}
	CancelRequest(dir)
	if RequestPending(dir) {
		t.Error("a cancelled request is pending")
	}
}

func TestAnUnreadableRequestIsTakenAndReported(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, RequestName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := TakeRequest(dir); ok || err == nil {
		t.Errorf("TakeRequest = %v, %v; want an error", ok, err)
	}
	if RequestPending(dir) {
		t.Error("an unreadable request is left to be read again")
	}
}

func TestARequestThatCannotBeReadIsAnError(t *testing.T) {
	dir := t.TempDir()
	// A directory where the file should be.
	if err := os.Mkdir(filepath.Join(dir, RequestName), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := TakeRequest(dir); ok || err == nil {
		t.Errorf("TakeRequest = %v, %v; want an error", ok, err)
	}
}

func TestTheAnswerIsTakenOnce(t *testing.T) {
	dir := t.TempDir()
	if _, ok := TakeResult(dir); ok {
		t.Fatal("an answer with nothing written")
	}
	if err := WriteResult(dir, "not connected to the backend"); err != nil {
		t.Fatal(err)
	}
	if reason, ok := TakeResult(dir); !ok || reason != "not connected to the backend" {
		t.Errorf("TakeResult = %q, %v", reason, ok)
	}
	if _, ok := TakeResult(dir); ok {
		t.Error("the answer was taken twice")
	}
}

func TestAnUnreadableAnswerStillSaysTheUpdateFailed(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ResultName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if reason, ok := TakeResult(dir); !ok || reason == "" {
		t.Errorf("TakeResult = %q, %v", reason, ok)
	}
}

func TestARequestReportsADirectoryItCannotUse(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RequestUpdate(filepath.Join(blocker, "under"), ""); err == nil {
		t.Error("asked for an update in a file")
	}
}

func TestARequestReportsADirectoryItCannotWrite(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory this user cannot write")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if err := RequestUpdate(dir, ""); err == nil {
		t.Error("asked for an update in a folder nobody can write")
	}
}
