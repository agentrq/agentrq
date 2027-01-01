// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/accountimport"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/skill"
)

func resetLimits(t *testing.T) {
	t.Cleanup(func() {
		mcp.MaxMemoryBytes = mcp.DefaultMaxMemoryBytes
		skill.MaxSkillFileBytes = skill.DefaultMaxSkillFileBytes
		skill.MaxFiles = skill.DefaultMaxFiles
		crud.PanoMaxTTLDays = crud.DefaultPanoMaxTTLDays
		crud.PanoDefaultTTLDays = crud.DefaultPanoMaxTTLDays
		crud.MachineMaxSessions = crud.DefaultMachineMaxSessions
		crud.AccountMaxExportsPerDay = crud.DefaultAccountMaxExportsPerDay
		accountimport.MaxPerDay = accountimport.DefaultMaxPerDay
		entity.AccountImportMaxMB = entity.DefaultAccountImportMaxMB
		entity.AttachmentMaxMB = entity.DefaultAttachmentMaxMB
		entity.ExportsOff = entity.ExportSwitches{}
		entity.AccountImportFileHosts = nil
		entity.AccountImportMaxFiles, entity.AccountImportFilesMaxMB = entity.DefaultAccountImportMaxFiles, entity.DefaultAccountImportFilesMaxMB
	})
}

// loadLimits reads the limits from the real base.yaml, as main does.
func loadLimits(t *testing.T) (Config, error) {
	t.Helper()
	t.Chdir("../../cmd/server")
	svc, err := config.New()
	if err != nil {
		t.Fatal(err)
	}
	var cfg Config
	if err := svc.Populate("memory", &cfg.Memory); err != nil {
		return cfg, err
	}
	if err := svc.Populate("skills", &cfg.Skills); err != nil {
		return cfg, err
	}
	if err := svc.Populate("machines", &cfg.Machines); err != nil {
		return cfg, err
	}
	if err := svc.Populate("storage", &cfg.Storage); err != nil {
		return cfg, err
	}
	if err := svc.Populate("account", &cfg.Account); err != nil {
		return cfg, err
	}
	return cfg, svc.Populate("pano", &cfg.Pano)
}

func TestLimitsDefaultWhenNoEnvIsSet(t *testing.T) {
	resetLimits(t)
	t.Setenv("ENV", "development")
	for _, env := range []string{"AGENTRQ_MEMORY_MAX_FILE_SIZE", "AGENTRQ_SKILLS_MAX_FILE_SIZE", "AGENTRQ_SKILLS_MAX_FILES", "AGENTRQ_PANO_MAX_TTL_DAYS", "AGENTRQ_PANO_DEFAULT_TTL_DAYS"} {
		t.Setenv(env, "")
	}
	// Unset, not empty: an empty value reads 0, which is no cap here.
	for _, env := range []string{"AGENTRQ_MACHINES_MAX_SESSIONS", "AGENTRQ_ACCOUNT_MAX_EXPORTS_PER_DAY", "AGENTRQ_ACCOUNT_MAX_IMPORTS_PER_DAY"} {
		t.Setenv(env, "")
		os.Unsetenv(env)
	}
	cfg, err := loadLimits(t)
	if err != nil {
		t.Fatal(err)
	}
	if err := applyLimits(cfg); err != nil {
		t.Fatal(err)
	}
	if mcp.MaxMemoryBytes != 16*1024 || skill.MaxSkillFileBytes != 96*1024 || skill.MaxFiles != 256 {
		t.Errorf("limits = %d, %d, %d; want 16 KiB, 96 KiB, 256", mcp.MaxMemoryBytes, skill.MaxSkillFileBytes, skill.MaxFiles)
	}
	if crud.PanoMaxTTLDays != 365 || crud.PanoDefaultTTLDays != 365 {
		t.Errorf("a Pano doc lives %d days and at most %d, want the default 365 for both", crud.PanoDefaultTTLDays, crud.PanoMaxTTLDays)
	}
	if crud.MachineMaxSessions != crud.DefaultMachineMaxSessions {
		t.Errorf("machines.maxSessions = %d, want the default %d", crud.MachineMaxSessions, crud.DefaultMachineMaxSessions)
	}
	if crud.AccountMaxExportsPerDay != 2 || accountimport.MaxPerDay != 2 {
		t.Errorf("account.maxExportsPerDay = %d and maxImportsPerDay = %d, want the default 2", crud.AccountMaxExportsPerDay, accountimport.MaxPerDay)
	}
}

// 0 is no cap, not "use the default".
func TestAccountMaxImportsPerDayIsReadFromItsEnvVar(t *testing.T) {
	for _, n := range []string{"5", "0"} {
		resetLimits(t)
		t.Setenv("ENV", "development")
		t.Setenv("AGENTRQ_ACCOUNT_MAX_IMPORTS_PER_DAY", n)
		cfg, err := loadLimits(t)
		if err != nil {
			t.Fatal(err)
		}
		if err := applyLimits(cfg); err != nil {
			t.Fatal(err)
		}
		if got := strconv.Itoa(accountimport.MaxPerDay); got != n {
			t.Errorf("account.maxImportsPerDay = %s, want the %s set in AGENTRQ_ACCOUNT_MAX_IMPORTS_PER_DAY", got, n)
		}
	}
}

// 0 is no cap, not "use the default".
func TestTheFilesOfAnImportAreReadFromTheirEnvVars(t *testing.T) {
	resetLimits(t)
	t.Setenv("ENV", "development")
	load := func() {
		t.Helper()
		cfg, err := loadLimits(t)
		if err == nil {
			err = applyLimits(cfg)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	load()
	if len(entity.AccountImportFileHosts) != 0 || entity.AccountImportMaxFiles != 20_000 || entity.AccountImportFilesMaxMB != 1024 {
		t.Errorf("by default %q, %d files, %d MB", entity.AccountImportFileHosts, entity.AccountImportMaxFiles, entity.AccountImportFilesMaxMB)
	}
	t.Setenv("AGENTRQ_ACCOUNT_IMPORT_FILE_HOSTS", "Files.example.com, bucket.example.net")
	t.Setenv("AGENTRQ_ACCOUNT_IMPORT_MAX_FILES", "10")
	t.Setenv("AGENTRQ_ACCOUNT_IMPORT_FILES_MAX_MB", "20")
	load()
	if !slices.Equal(entity.AccountImportFileHosts, []string{"files.example.com", "bucket.example.net"}) || entity.AccountImportMaxFiles != 10 || entity.AccountImportFilesMaxMB != 20 {
		t.Errorf("set to %q, %d files, %d MB", entity.AccountImportFileHosts, entity.AccountImportMaxFiles, entity.AccountImportFilesMaxMB)
	}
}

func TestAccountMaxExportsPerDayIsReadFromItsEnvVar(t *testing.T) {
	for _, n := range []string{"5", "0"} {
		resetLimits(t)
		t.Setenv("ENV", "development")
		t.Setenv("AGENTRQ_ACCOUNT_MAX_EXPORTS_PER_DAY", n)
		cfg, err := loadLimits(t)
		if err != nil {
			t.Fatal(err)
		}
		if err := applyLimits(cfg); err != nil {
			t.Fatal(err)
		}
		if got := strconv.Itoa(crud.AccountMaxExportsPerDay); got != n {
			t.Errorf("account.maxExportsPerDay = %s, want the %s set in AGENTRQ_ACCOUNT_MAX_EXPORTS_PER_DAY", got, n)
		}
	}
}

// 0 is no cap, not "use the default".
func TestMachinesMaxSessionsIsReadFromItsEnvVar(t *testing.T) {
	for _, n := range []string{"3", "0"} {
		resetLimits(t)
		t.Setenv("ENV", "development")
		t.Setenv("AGENTRQ_MACHINES_MAX_SESSIONS", n)
		cfg, err := loadLimits(t)
		if err != nil {
			t.Fatal(err)
		}
		if err := applyLimits(cfg); err != nil {
			t.Fatal(err)
		}
		if got := strconv.Itoa(crud.MachineMaxSessions); got != n {
			t.Errorf("machines.maxSessions = %s, want the %s set in AGENTRQ_MACHINES_MAX_SESSIONS", got, n)
		}
	}
}

func TestPanoMaxTTLDaysIsReadFromItsEnvVar(t *testing.T) {
	resetLimits(t)
	t.Setenv("ENV", "development")
	t.Setenv("AGENTRQ_PANO_MAX_TTL_DAYS", "90")
	cfg, err := loadLimits(t)
	if err != nil {
		t.Fatal(err)
	}
	if err := applyLimits(cfg); err != nil {
		t.Fatal(err)
	}
	if crud.PanoMaxTTLDays != 90 {
		t.Errorf("the longest a Pano doc may live is %d days, want the 90 set in AGENTRQ_PANO_MAX_TTL_DAYS", crud.PanoMaxTTLDays)
	}
	// With no default of its own, a new doc lives as long as the maximum.
	if crud.PanoDefaultTTLDays != 90 {
		t.Errorf("a new Pano doc lives %d days, want the maximum, 90", crud.PanoDefaultTTLDays)
	}
}

func TestPanoDefaultTTLDaysIsReadFromItsEnvVar(t *testing.T) {
	resetLimits(t)
	t.Setenv("ENV", "development")
	t.Setenv("AGENTRQ_PANO_DEFAULT_TTL_DAYS", "30")
	t.Setenv("AGENTRQ_PANO_MAX_TTL_DAYS", "")
	cfg, err := loadLimits(t)
	if err != nil {
		t.Fatal(err)
	}
	if err := applyLimits(cfg); err != nil {
		t.Fatal(err)
	}
	if crud.PanoDefaultTTLDays != 30 || crud.PanoMaxTTLDays != 365 {
		t.Errorf("a new Pano doc lives %d days and at most %d, want the 30 set in AGENTRQ_PANO_DEFAULT_TTL_DAYS and 365", crud.PanoDefaultTTLDays, crud.PanoMaxTTLDays)
	}
}

func TestLimitsAreReadFromTheirThreeEnvVars(t *testing.T) {
	resetLimits(t)
	t.Setenv("ENV", "development")
	t.Setenv("AGENTRQ_MEMORY_MAX_FILE_SIZE", "32768")
	t.Setenv("AGENTRQ_SKILLS_MAX_FILE_SIZE", "131072")
	t.Setenv("AGENTRQ_SKILLS_MAX_FILES", "10")
	cfg, err := loadLimits(t)
	if err != nil {
		t.Fatal(err)
	}
	if err := applyLimits(cfg); err != nil {
		t.Fatal(err)
	}
	if mcp.MaxMemoryBytes != 32768 || skill.MaxSkillFileBytes != 131072 || skill.MaxFiles != 10 {
		t.Errorf("limits = %d, %d, %d; want 32768, 131072, 10", mcp.MaxMemoryBytes, skill.MaxSkillFileBytes, skill.MaxFiles)
	}
}

// A misspelt name is not an alias: it is ignored, and the default stays.
func TestLimitsIgnoreMisspeltEnvVars(t *testing.T) {
	resetLimits(t)
	t.Setenv("ENV", "development")
	t.Setenv("AGENTRQ_MEMORY_MAX_FILE_SIZE", "")
	t.Setenv("AGENTRQ_MAX_MEMORY_SIZE", "32768")
	t.Setenv("AGENTRQ_MEMORY_MAX_BYTES", "32768")
	t.Setenv("AGENTRQ_MEMORY_MAX_SIZE", "32768")
	cfg, err := loadLimits(t)
	if err != nil {
		t.Fatal(err)
	}
	if err := applyLimits(cfg); err != nil {
		t.Fatal(err)
	}
	if mcp.MaxMemoryBytes != mcp.DefaultMaxMemoryBytes {
		t.Errorf("MaxMemoryBytes = %d, want the default %d", mcp.MaxMemoryBytes, mcp.DefaultMaxMemoryBytes)
	}
}

func TestLimitsRefuseAValueThatIsNotANumber(t *testing.T) {
	t.Setenv("ENV", "development")
	t.Setenv("AGENTRQ_SKILLS_MAX_FILES", "lots")
	if _, err := loadLimits(t); err == nil {
		t.Error("expected skills.maxFiles: lots to be refused")
	}
}

func TestApplyLimitsRefusesValuesItCannotHonour(t *testing.T) {
	resetLimits(t)
	for name, tc := range map[string]struct {
		mem, size, files, ttl, defTTL, sessions, exports, imports, importMB, fileMB int
		want                                                                        string
	}{
		"memory over the database cap":      {mem: model.MaxMemoryContentBytes + 1, want: "memory.maxFileSize"},
		"negative memory":                   {mem: -1, want: "memory.maxFileSize"},
		"negative skill file size":          {size: -1, want: "skills.maxFileSize"},
		"negative skill file count":         {files: -1, want: "skills.maxFiles"},
		"negative Pano TTL":                 {ttl: -1, want: "pano.maxTtlDays"},
		"negative Pano default TTL":         {defTTL: -1, want: "pano.defaultTtlDays"},
		"Pano default over its max":         {ttl: 90, defTTL: 91, want: "pano.defaultTtlDays"},
		"Pano default over the default max": {defTTL: crud.DefaultPanoMaxTTLDays + 1, want: "pano.defaultTtlDays"},
		"negative machine cap":              {sessions: -1, want: "machines.maxSessions"},
		"negative export cap":               {exports: -1, want: "account.maxExportsPerDay"},
		"negative import cap":               {imports: -1, want: "account.maxImportsPerDay"},
		"negative import size":              {importMB: -1, want: "account.importMaxMb"},
		"negative attachment size":          {fileMB: -1, want: "storage.attachmentMaxMb"},
		"attachment size over the most":     {fileMB: entity.MostAttachmentMaxMB + 1, want: "storage.attachmentMaxMb"},
		"import size over what one takes":   {importMB: entity.MostAccountImportMaxMB + 1, want: "account.importMaxMb"},
	} {
		var cfg Config
		cfg.Memory.MaxFileSize, cfg.Skills.MaxFileSize, cfg.Skills.MaxFiles, cfg.Pano.MaxTTLDays = tc.mem, tc.size, tc.files, tc.ttl
		cfg.Pano.DefaultTTLDays = tc.defTTL
		cfg.Machines.MaxSessions = tc.sessions
		cfg.Account.MaxExportsPerDay, cfg.Account.MaxImportsPerDay = tc.exports, tc.imports
		cfg.Account.ImportMaxMB, cfg.Storage.AttachmentMaxMB = tc.importMB, tc.fileMB
		if err := applyLimits(cfg); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want one naming %s", name, err, tc.want)
		}
	}
	var cfg Config
	cfg.Pano.DefaultTTLDays, cfg.Pano.MaxTTLDays = 90, 90
	if err := applyLimits(cfg); err != nil || crud.PanoDefaultTTLDays != 90 {
		t.Errorf("a Pano default at its max: err = %v, PanoDefaultTTLDays = %d", err, crud.PanoDefaultTTLDays)
	}
	cfg = Config{}
	cfg.Memory.MaxFileSize = model.MaxMemoryContentBytes
	if err := applyLimits(cfg); err != nil || mcp.MaxMemoryBytes != model.MaxMemoryContentBytes {
		t.Errorf("memory at the database cap: err = %v, MaxMemoryBytes = %d", err, mcp.MaxMemoryBytes)
	}
}

func TestNewRefusesABadLimitBeforeInitialization(t *testing.T) {
	resetLimits(t)
	var cfg Config
	cfg.Auth.APIJWTSecret, cfg.Auth.MCPJWTSecret = testJWTSecret, testJWTSecret
	cfg.Memory.MaxFileSize = model.MaxMemoryContentBytes + 1
	if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "memory.maxFileSize") {
		t.Errorf("err = %v, want memory.maxFileSize refused", err)
	}
}

func TestAttachmentMaxMBIsReadFromItsEnvVar(t *testing.T) {
	for set, want := range map[string]int{"16": 16, "": entity.DefaultAttachmentMaxMB} {
		resetLimits(t)
		t.Setenv("ENV", "development")
		t.Setenv("AGENTRQ_STORAGE_ATTACHMENT_MAX_MB", set)
		cfg, err := loadLimits(t)
		if err != nil {
			t.Fatal(err)
		}
		if err := applyLimits(cfg); err != nil || entity.AttachmentMaxMB != want {
			t.Errorf("%q takes %d MB, %v", set, entity.AttachmentMaxMB, err)
		}
	}
}

func TestAccountImportMaxMBIsReadFromItsEnvVar(t *testing.T) {
	for set, want := range map[string]int{"64": 64, "": entity.DefaultAccountImportMaxMB} {
		resetLimits(t)
		t.Setenv("ENV", "development")
		t.Setenv("AGENTRQ_ACCOUNT_IMPORT_MAX_MB", set)
		cfg, err := loadLimits(t)
		if err != nil {
			t.Fatal(err)
		}
		if err := applyLimits(cfg); err != nil || entity.AccountImportMaxMB != want {
			t.Errorf("%q takes %d MB, %v", set, entity.AccountImportMaxMB, err)
		}
	}
}

func TestExportsAreSwitchedOffByTheirEnvVars(t *testing.T) {
	for env, want := range map[string]entity.ExportSwitches{
		"":                            {},
		"AGENTRQ_ACCOUNT_EXPORTS_OFF": {Accounts: true}, "AGENTRQ_TEAM_EXPORTS_OFF": {Teams: true}, "AGENTRQ_PROJECT_EXPORTS_OFF": {Projects: true},
	} {
		t.Run(env, func(t *testing.T) {
			resetLimits(t)
			t.Setenv("ENV", "development")
			if env != "" {
				t.Setenv(env, "true")
			}
			cfg, err := loadLimits(t)
			if err != nil {
				t.Fatal(err)
			}
			if err := applyLimits(cfg); err != nil || entity.ExportsOff != want {
				t.Errorf("switched off %+v, %v", entity.ExportsOff, err)
			}
		})
	}
}
