// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func TestRecordAvailableVersion(t *testing.T) {
	env := newTestController(t)
	env.repo.EXPECT().RecordAvailableVersion(gomock.Any(), int64(11), "0.7.1").Return(nil)

	if err := env.controller.RecordAvailableVersion(t.Context(), entity.RecordAvailableVersionRequest{
		MachineID: 11, Version: "0.7.1",
	}); err != nil {
		t.Fatal(err)
	}
}

// An empty version clears the offer, rather than leaving a machine advertising
// an update it has already installed.
func TestRecordingAnEmptyVersionClearsTheOffer(t *testing.T) {
	env := newTestController(t)
	env.repo.EXPECT().RecordAvailableVersion(gomock.Any(), int64(11), "").Return(nil)

	if err := env.controller.RecordAvailableVersion(t.Context(), entity.RecordAvailableVersionRequest{
		MachineID: 11,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRecordAvailableVersionRefusesAnEmptyMachine(t *testing.T) {
	env := newTestController(t)
	if err := env.controller.RecordAvailableVersion(t.Context(), entity.RecordAvailableVersionRequest{}); err == nil {
		t.Error("a version was recorded against no machine at all")
	}
}

func TestApproveMachineUpdate(t *testing.T) {
	env := newTestController(t)
	uid := monoflake.IDFromBase62(testUserBase62).Int64()
	env.repo.EXPECT().GetMachine(gomock.Any(), int64(5), uid).
		Return(model.Machine{ID: 5, UserID: uid, Version: "0.7.0", AvailableVersion: "0.7.1"}, nil)

	rs, err := env.controller.ApproveMachineUpdate(t.Context(), entity.ApproveMachineUpdateRequest{
		UserID: testUserBase62, MachineID: monoflake.ID(5).String(), Version: "0.7.1",
	})
	if err != nil {
		t.Fatalf("ApproveMachineUpdate: %v", err)
	}
	if rs.MachineID != 5 || rs.Version != "0.7.1" || rs.RunningVersion != "0.7.0" {
		t.Errorf("approved %+v", rs)
	}
}

// Somebody agreeing to lose their sessions agreed to lose them for a
// particular release.
func TestApprovingSomethingTheMachineNeverOfferedIsRefused(t *testing.T) {
	uid := monoflake.IDFromBase62(testUserBase62).Int64()

	t.Run("a different version", func(t *testing.T) {
		env := newTestController(t)
		env.repo.EXPECT().GetMachine(gomock.Any(), int64(5), uid).
			Return(model.Machine{ID: 5, UserID: uid, AvailableVersion: "0.7.1"}, nil)

		_, err := env.controller.ApproveMachineUpdate(t.Context(), entity.ApproveMachineUpdateRequest{
			UserID: testUserBase62, MachineID: monoflake.ID(5).String(), Version: "9.9.9",
		})
		if !errors.Is(err, ErrNoUpdateOffered) {
			t.Errorf("error = %v, want ErrNoUpdateOffered", err)
		}
	})

	t.Run("nothing offered at all", func(t *testing.T) {
		env := newTestController(t)
		env.repo.EXPECT().GetMachine(gomock.Any(), int64(5), uid).
			Return(model.Machine{ID: 5, UserID: uid}, nil)

		_, err := env.controller.ApproveMachineUpdate(t.Context(), entity.ApproveMachineUpdateRequest{
			UserID: testUserBase62, MachineID: monoflake.ID(5).String(), Version: "0.7.1",
		})
		if !errors.Is(err, ErrNoUpdateOffered) {
			t.Errorf("error = %v, want ErrNoUpdateOffered", err)
		}
	})
}

func TestApproveMachineUpdateRefusesAnUnusableID(t *testing.T) {
	env := newTestController(t)
	if _, err := env.controller.ApproveMachineUpdate(t.Context(), entity.ApproveMachineUpdateRequest{}); err == nil {
		t.Error("an approval with no machine was accepted")
	}
}

// A machine belonging to somebody else is not found, which is both the right
// answer and the one that says least.
func TestApprovingAnotherAccountsMachineIsNotFound(t *testing.T) {
	env := newTestController(t)
	uid := monoflake.IDFromBase62(testUserBase62).Int64()
	env.repo.EXPECT().GetMachine(gomock.Any(), int64(5), uid).
		Return(model.Machine{}, errors.New("not found"))

	if _, err := env.controller.ApproveMachineUpdate(t.Context(), entity.ApproveMachineUpdateRequest{
		UserID: testUserBase62, MachineID: monoflake.ID(5).String(), Version: "0.7.1",
	}); err == nil {
		t.Error("an approval for another account's machine succeeded")
	}
}

func TestRestartDaemon(t *testing.T) {
	uid := monoflake.IDFromBase62(testUserBase62).Int64()

	t.Run("reads the owner's machine", func(t *testing.T) {
		env := newTestController(t)
		env.repo.EXPECT().GetMachine(gomock.Any(), int64(5), uid).
			Return(model.Machine{ID: 5, UserID: uid, Version: "0.9.3"}, nil)

		rs, err := env.controller.RestartDaemon(t.Context(), entity.RestartDaemonRequest{
			UserID: testUserBase62, MachineID: monoflake.ID(5).String(),
		})
		if err != nil {
			t.Fatalf("RestartDaemon: %v", err)
		}
		if rs.MachineID != 5 || rs.RunningVersion != "0.9.3" {
			t.Errorf("got %+v", rs)
		}
	})

	t.Run("another account's machine is not found", func(t *testing.T) {
		env := newTestController(t)
		env.repo.EXPECT().GetMachine(gomock.Any(), int64(5), uid).
			Return(model.Machine{}, errors.New("not found"))

		if _, err := env.controller.RestartDaemon(t.Context(), entity.RestartDaemonRequest{
			UserID: testUserBase62, MachineID: monoflake.ID(5).String(),
		}); err == nil {
			t.Error("restarted another account's machine")
		}
	})

	t.Run("an unusable id", func(t *testing.T) {
		env := newTestController(t)
		if _, err := env.controller.RestartDaemon(t.Context(), entity.RestartDaemonRequest{}); err == nil {
			t.Error("a restart with no machine was accepted")
		}
	})
}

func TestRecordMachineVersion(t *testing.T) {
	env := newTestController(t)
	env.repo.EXPECT().RecordMachineVersion(gomock.Any(), int64(11), "0.7.1").Return(nil)

	if err := env.controller.RecordMachineVersion(t.Context(), entity.RecordMachineVersionRequest{
		MachineID: 11, Version: "0.7.1",
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRecordMachineVersionRefusesAnEmptyMachine(t *testing.T) {
	env := newTestController(t)
	if err := env.controller.RecordMachineVersion(t.Context(), entity.RecordMachineVersionRequest{}); err == nil {
		t.Error("a version was recorded against no machine at all")
	}
}

// Set, never cleared: a restored session goes on to report running and then
// exiting, and those later reports say nothing about how it started.
func TestRestoredIsStickyAcrossLaterReports(t *testing.T) {
	env := newTestController(t)
	id := monoflake.ID(9).String()

	env.repo.EXPECT().UpdateSessionState(gomock.Any(), int64(9), int64(7), "running", gomock.Any(), gomock.Any(), true).Return(nil)
	env.repo.EXPECT().UpdateSessionState(gomock.Any(), int64(9), int64(7), "exited", gomock.Any(), gomock.Any(), false).Return(nil)
	// The exit is written and then the row is removed: what is running here is
	// the question the row answers, and a finished session is not an answer.
	env.repo.EXPECT().DeleteFinishedSession(gomock.Any(), int64(9)).Return(nil)

	if err := env.controller.UpdateSessionState(t.Context(), entity.UpdateSessionStateRequest{
		SessionID: id, Status: "running", Restored: true,
		MachineID: 7,
	}); err != nil {
		t.Fatal(err)
	}
	// The repository is what refuses to clear it; the controller passes on
	// what it was told, and the later report says nothing about restoration.
	if err := env.controller.UpdateSessionState(t.Context(), entity.UpdateSessionStateRequest{
		SessionID: id, Status: "exited",
		MachineID: 7,
	}); err != nil {
		t.Fatal(err)
	}
}

// A daemon's version reports over their column are refused, not cut: a cut
// version names some other release, which an approved update would install.
func TestRecordedVersionsTooLongAreRefused(t *testing.T) {
	env := newTestController(t)
	for _, v := range []string{strings.Repeat("9", 65), "1.0\xff"} {
		if err := env.controller.RecordAvailableVersion(t.Context(), entity.RecordAvailableVersionRequest{MachineID: 11, Version: v}); !errors.Is(err, errVersionTooLong) {
			t.Errorf("available version %q: err = %v, want errVersionTooLong", v, err)
		}
		if err := env.controller.RecordMachineVersion(t.Context(), entity.RecordMachineVersionRequest{MachineID: 11, Version: v}); !errors.Is(err, errVersionTooLong) {
			t.Errorf("machine version %q: err = %v, want errVersionTooLong", v, err)
		}
	}
	env.repo.EXPECT().RecordMachineVersion(gomock.Any(), int64(11), strings.Repeat("9", 64)).Return(nil)
	if err := env.controller.RecordMachineVersion(t.Context(), entity.RecordMachineVersionRequest{MachineID: 11, Version: strings.Repeat("9", 64)}); err != nil {
		t.Fatal(err)
	}
}

// A machine's name is cut by characters: a byte cut split a CJK name, and
// Postgres refused the rename.
func TestTrimCutsByCharacters(t *testing.T) {
	got := trim("  "+strings.Repeat("機", 130)+"  ", 128)
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != 128 {
		t.Errorf("trim gave %d characters (valid UTF-8: %v), want 128", utf8.RuneCountInString(got), utf8.ValidString(got))
	}
	if got := trim("  host  ", 128); got != "host" {
		t.Errorf("trim = %q, want host", got)
	}
}

// A git sync error is cut by characters to its column.
func TestGitSyncErrorFits(t *testing.T) {
	got := gitSyncError(errors.New(strings.Repeat("é", 600)))
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != maxGitSyncError {
		t.Errorf("error kept %d characters (valid UTF-8: %v), want %d", utf8.RuneCountInString(got), utf8.ValidString(got), maxGitSyncError)
	}
}
