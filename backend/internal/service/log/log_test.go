// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package log

import (
	"bytes"
	"encoding/json"
	stdlog "log"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/service/config"
	configmocks "github.com/agentrq/agentrq/backend/internal/service/mocks/config"
)

func TestSetupStampsEveryLine(t *testing.T) {
	oldLogger, oldTime, oldFlags := log.Logger, zerolog.TimestampFunc, stdlog.Flags()
	t.Cleanup(func() {
		log.Logger, zerolog.TimestampFunc = oldLogger, oldTime
		stdlog.SetOutput(os.Stderr)
		stdlog.SetFlags(oldFlags)
	})
	cfg := configmocks.NewMockService(gomock.NewController(t))
	cfg.EXPECT().AppShortName().Return("agentrq").AnyTimes()
	cfg.EXPECT().Version().Return("v0.13.2").AnyTimes()
	cfg.EXPECT().Env().Return("production").AnyTimes()

	Setup(cfg, true)
	Setup(cfg, true)
	var buf bytes.Buffer
	log.Logger = log.Logger.Output(&buf)
	stdlog.Print("http: TLS handshake error")

	line := strings.TrimSpace(buf.String())
	for _, field := range []string{`"service":{"name":"agentrq","version":"v0.13.2"}`, `"deployment":{"environment":{"name":"production"}}`} {
		if strings.Count(line, field) != 1 {
			t.Errorf("log %s should carry %s once", line, field)
		}
	}
	// A line's own name or version is its own: the service's are nested.
	buf.Reset()
	log.Info().Str("name", "queue").Int64("version", 3).Msg("saved")
	var own map[string]any
	if err := json.Unmarshal(buf.Bytes(), &own); err != nil || own["name"] != "queue" || own["version"] != float64(3) ||
		own["service"].(map[string]any)["version"] != "v0.13.2" {
		t.Errorf("a line's own fields collide with the service's: %s (%v)", buf.String(), err)
	}
	var entry struct{ Time string }
	if err := json.Unmarshal([]byte(line), &entry); err != nil {
		t.Fatalf("log %s: %v", line, err)
	}
	if ts, err := time.Parse(time.RFC3339, entry.Time); err != nil || ts.Location() != time.UTC {
		t.Errorf("time %q is not UTC (%v)", entry.Time, err)
	}

	config.ProVersion = "v0.3.5"
	t.Cleanup(func() { config.ProVersion, config.Commit = "", "" })
	// service.version is pro's release when licensed under it, agentrq's
	// version and its commit, each left out when there is none.
	for _, tc := range []struct {
		licensed bool
		commit   string
		want     string
	}{
		{true, "", "v0.3.5-0.13.2"},
		{false, "", "v0.13.2"},
		{true, "1a2b3c4d5e6f7a8b9c0d", "v0.3.5-0.13.2-1a2b3c4"},
		{false, "1a2b3c4d5e6f7a8b9c0d", "v0.13.2-1a2b3c4"},
		{false, "1a2b", "v0.13.2-1a2b"},
	} {
		config.Commit = tc.commit
		Setup(cfg, tc.licensed)
		buf.Reset()
		log.Logger = log.Logger.Output(&buf)
		log.Info().Msg("started")
		if want := `"service":{"name":"agentrq","version":"` + tc.want + `"}`; strings.Count(buf.String(), want) != 1 || strings.Contains(buf.String(), "pro_version") {
			t.Errorf("licensed %v, commit %q: log %s, want %s once and no pro_version", tc.licensed, tc.commit, buf.String(), want)
		}
	}
}
