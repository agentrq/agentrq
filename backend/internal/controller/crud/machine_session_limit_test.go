// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"testing"
	"time"

	"github.com/golang/mock/gomock"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// Of a daemon's caps, only its own can hold the machine below the server's
// limit: the lowest of them is kept, with which one it is. One from the
// server is the server's, read fresh from the row, and the automatic machine
// cap is never below the per-profile caps it is worked out from.
func TestDaemonLimit(t *testing.T) {
	for _, tc := range []struct {
		name string
		caps *entity.DaemonCaps
		want *int
		from entity.SessionLimitSource
	}{
		{"an older daemon reports nothing", nil, nil, entity.SessionLimitFromOlderDaemon},
		{"the server's and automatic", &entity.DaemonCaps{PerProfile: 24, PerProfileFrom: entity.DaemonCapServer, PerMachine: 24, PerMachineFrom: entity.DaemonCapAuto}, nil, entity.SessionLimitFromServer},
		{"a daemon with no caps of its own", &entity.DaemonCaps{PerProfile: 24, PerProfileFrom: entity.DaemonCapServer}, nil, entity.SessionLimitFromServer},
		{"that daemon before the limit arrived", &entity.DaemonCaps{PerProfileFrom: entity.DaemonCapDefault}, nil, entity.SessionLimitFromServer},
		{"an explicit --max-per-machine", &entity.DaemonCaps{PerProfile: 24, PerProfileFrom: entity.DaemonCapServer, PerMachine: 16, PerMachineFrom: entity.DaemonCapFlag}, intPtr(16), entity.SessionLimitFromMachineFlag},
		{"AGENTRQD_MAX_PER_MACHINE", &entity.DaemonCaps{PerProfile: 24, PerProfileFrom: entity.DaemonCapServer, PerMachine: 12, PerMachineFrom: entity.DaemonCapEnv}, intPtr(12), entity.SessionLimitFromMachineEnv},
		{"a machine cap of 0 is none", &entity.DaemonCaps{PerProfile: 24, PerProfileFrom: entity.DaemonCapServer, PerMachine: 0, PerMachineFrom: entity.DaemonCapFlag}, nil, entity.SessionLimitFromServer},
		{"the flag, before the server's limit", &entity.DaemonCaps{PerProfile: 8, PerProfileFrom: entity.DaemonCapFlag, PerMachine: 16, PerMachineFrom: entity.DaemonCapAuto}, intPtr(8), entity.SessionLimitFromProfileFlag},
		{"the variable", &entity.DaemonCaps{PerProfile: 6, PerProfileFrom: entity.DaemonCapEnv, PerMachine: 16, PerMachineFrom: entity.DaemonCapAuto}, intPtr(6), entity.SessionLimitFromProfileEnv},
		{"the default", &entity.DaemonCaps{PerProfile: 8, PerProfileFrom: entity.DaemonCapDefault, PerMachine: 16, PerMachineFrom: entity.DaemonCapAuto}, intPtr(8), entity.SessionLimitFromProfileDefault},
		{"the lower of the two", &entity.DaemonCaps{PerProfile: 8, PerProfileFrom: entity.DaemonCapFlag, PerMachine: 4, PerMachineFrom: entity.DaemonCapEnv}, intPtr(4), entity.SessionLimitFromMachineEnv},
		{"the lower of the two, the other way", &entity.DaemonCaps{PerProfile: 3, PerProfileFrom: entity.DaemonCapEnv, PerMachine: 4, PerMachineFrom: entity.DaemonCapFlag}, intPtr(3), entity.SessionLimitFromProfileEnv},
		{"a source this server does not know", &entity.DaemonCaps{PerProfile: 3, PerProfileFrom: entity.DaemonCapUnknown, PerMachine: 4, PerMachineFrom: entity.DaemonCapUnknown}, nil, entity.SessionLimitFromServer},
	} {
		got, from := daemonLimit(tc.caps)
		if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) || from != tc.from {
			t.Errorf("%s: %v from %q, want %v from %q", tc.name, deref(got), from, deref(tc.want), tc.from)
		}
	}
}

func deref(n *int) any {
	if n == nil {
		return "none"
	}
	return *n
}

// The limit that applies is the server's, or the daemon's own when lower, and
// says where it comes from only then.
func TestTheLimitThatApplies(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ceiling int
		own     *int
		daemon  *int
		from    entity.SessionLimitSource
		want    int
		wantSrc string
	}{
		{"the server's, the daemon reporting nothing", 24, nil, nil, 0, 24, ""},
		{"a lower --max-per-machine", 24, nil, intPtr(16), entity.SessionLimitFromMachineFlag, 16, "machineFlag"},
		{"a machine cap above the server's", 24, nil, intPtr(30), entity.SessionLimitFromMachineFlag, 24, ""},
		{"a machine cap equal to the server's", 24, nil, intPtr(24), entity.SessionLimitFromMachineEnv, 24, ""},
		{"the machine page's own cap, lower still", 24, intPtr(10), intPtr(16), entity.SessionLimitFromMachineFlag, 10, ""},
		{"no cap from the server", 0, nil, intPtr(16), entity.SessionLimitFromMachineEnv, 16, "machineEnv"},
		{"a stored 0 holds nothing", 24, nil, intPtr(0), entity.SessionLimitFromMachineFlag, 24, ""},
		{"an older agentrqd is named", 24, nil, nil, entity.SessionLimitFromOlderDaemon, 24, "olderDaemon"},
		{"a machine never heard from is not", 24, nil, nil, entity.SessionLimitFromServer, 24, ""},
	} {
		setCeiling(t, tc.ceiling)
		v := toMachineView(model.Machine{MaxSessions: tc.own, DaemonLimit: tc.daemon, DaemonLimitFrom: uint8(tc.from)}, time.Now(), 0, 0)
		if v.SessionLimit != tc.want || v.SessionLimitFrom != tc.wantSrc {
			t.Errorf("%s: %d from %q, want %d from %q", tc.name, v.SessionLimit, v.SessionLimitFrom, tc.want, tc.wantSrc)
		}
	}
}

// A heartbeat's caps are stored as the cap that holds the machine, and one
// with none clears it.
func TestRecordMachineMetricsStoresTheDaemonsLimit(t *testing.T) {
	for _, tc := range []struct {
		caps *entity.DaemonCaps
		want *int
		from entity.SessionLimitSource
	}{
		{&entity.DaemonCaps{PerProfile: 24, PerProfileFrom: entity.DaemonCapServer, PerMachine: 16, PerMachineFrom: entity.DaemonCapFlag}, intPtr(16), entity.SessionLimitFromMachineFlag},
		{nil, nil, entity.SessionLimitFromOlderDaemon},
		{&entity.DaemonCaps{PerProfileFrom: entity.DaemonCapDefault}, nil, entity.SessionLimitFromServer},
		{&entity.DaemonCaps{PerProfile: 24, PerProfileFrom: entity.DaemonCapServer, PerMachine: 24, PerMachineFrom: entity.DaemonCapAuto}, nil, entity.SessionLimitFromServer},
	} {
		env := newTestController(t)
		env.repo.EXPECT().RecordMachineMetrics(gomock.Any(), gomock.Any()).DoAndReturn(func(_ any, m model.Machine) error {
			if (m.DaemonLimit == nil) != (tc.want == nil) || (m.DaemonLimit != nil && *m.DaemonLimit != *tc.want) || m.DaemonLimitFrom != uint8(tc.from) {
				t.Errorf("caps %+v stored %v from %d, want %v from %d", tc.caps, deref(m.DaemonLimit), m.DaemonLimitFrom, deref(tc.want), tc.from)
			}
			return nil
		})
		if err := env.controller.RecordMachineMetrics(t.Context(), entity.RecordMachineMetricsRequest{MachineID: 11, Caps: tc.caps}); err != nil {
			t.Fatal(err)
		}
	}
}

// What a daemon is sent is the account's cap on the machine, never the
// daemon's own lower one, which would only echo back to it.
func TestMachineSessionLimit(t *testing.T) {
	setCeiling(t, 24)
	env := newTestController(t)
	env.repo.EXPECT().GetMachine(gomock.Any(), int64(11), int64(3)).
		Return(model.Machine{ID: 11, MaxSessions: intPtr(20), DaemonLimit: intPtr(16), DaemonLimitFrom: uint8(entity.SessionLimitFromMachineFlag)}, nil)
	got, err := env.controller.MachineSessionLimit(t.Context(), entity.MachineSessionLimitRequest{MachineID: 11, UserID: 3})
	if err != nil {
		t.Fatal(err)
	}
	if want := (entity.MachineSessionLimitResponse{Limit: 20, Applied: 16, From: "machineFlag"}); *got != want {
		t.Errorf("limits = %+v, want %+v", *got, want)
	}

	env.repo.EXPECT().GetMachine(gomock.Any(), int64(11), int64(3)).Return(model.Machine{}, base.ErrNotFound)
	if _, err := env.controller.MachineSessionLimit(t.Context(), entity.MachineSessionLimitRequest{MachineID: 11, UserID: 3}); err != base.ErrNotFound {
		t.Errorf("a machine that is gone: %v, want ErrNotFound", err)
	}
	for _, req := range []entity.MachineSessionLimitRequest{{UserID: 3}, {MachineID: 11}} {
		if _, err := env.controller.MachineSessionLimit(t.Context(), req); err == nil {
			t.Errorf("%+v was answered, want refused", req)
		}
	}
}

// The source names are the API's, and the daemon's are read the way it
// writes them; an unknown one is unknown, never another.
func TestLimitSourceNames(t *testing.T) {
	for i, want := range []string{"", "profileFlag", "profileEnv", "profileDefault", "machineFlag", "machineEnv", "olderDaemon"} {
		if got := entity.SessionLimitSource(i).String(); got != want {
			t.Errorf("SessionLimitSource(%d) = %q, want %q", i, got, want)
		}
	}
	if got := entity.SessionLimitSource(99).String(); got != "" {
		t.Errorf("an unknown source reads %q, want empty", got)
	}
	for name, want := range map[string]entity.DaemonCapSource{
		"server": entity.DaemonCapServer, "flag": entity.DaemonCapFlag, "env": entity.DaemonCapEnv,
		"default": entity.DaemonCapDefault, "auto": entity.DaemonCapAuto, "": entity.DaemonCapUnknown, "cli": entity.DaemonCapUnknown,
	} {
		if got := entity.ParseDaemonCapSource(name); got != want {
			t.Errorf("ParseDaemonCapSource(%q) = %d, want %d", name, got, want)
		}
	}
}
