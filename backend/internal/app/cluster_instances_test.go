// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/daemonaccount"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"github.com/agentrq/agentrq/backend/internal/service/clustermetrics"
)

const testDaemonToken = "cluster-test-machine-token"

// disabledMachine enrols a turned-off machine for testDaemonToken: a
// connect the daemon handler serves answers 403 "machine disabled", which
// tells it apart from the 401 of a connect refused before it.
func disabledMachine(t *testing.T, db dbconn.DBConn) {
	t.Helper()
	conn := db.Conn(context.Background())
	if err := conn.Create(&model.Machine{ID: 9001, UserID: 1, TokenHash: machine.HashSecret(testDaemonToken)}).Error; err != nil {
		t.Fatal(err)
	}
	if err := conn.Model(&model.Machine{}).Where("id = ?", 9001).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
}

// daemonConnect sends an agentrqd connect from the trusted proxy, with
// X-AgentRQ-User-Id set to account unless it is empty.
func daemonConnect(t *testing.T, a *App, account string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://localhost/api/v1/daemon/connect", nil)
	req.RemoteAddr = "127.0.0.1:40000"
	req.Header.Set("Authorization", "Bearer "+testDaemonToken)
	if account != "" {
		req.Header.Set(daemonaccount.Header, account)
	}
	rec := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

// scrapeMetrics reads /metrics.
func scrapeMetrics(a *App) string {
	rec := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://localhost/metrics?prometheus_token="+testMetricsToken, nil))
	return rec.Body.String()
}

// Cluster mode off, a connect without X-AgentRQ-User-Id is served as it
// always was.
func TestDaemonConnectWithoutAnAccountIsServedWithClusterModeOff(t *testing.T) {
	var db dbconn.DBConn
	a := newTestApp(t, func(cfg *Config) {
		var err error
		if db, err = openMigratedDatabase(cfg.ConfigSvc); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close(context.Background()) })
		cfg.DB = db
	})
	disabledMachine(t, db)
	if code, body := daemonConnect(t, a, ""); code != http.StatusForbidden || !strings.Contains(body, "machine disabled") {
		t.Errorf("a connect naming no account = %d %q, want it served (403 machine disabled)", code, body)
	}
}

// Cluster mode on: a connect naming no account is refused with 401 before
// the handler, and counted; one naming its account is served. An account
// the proxy routes here for the first time is checked for a failed git
// sync, and counted.
func TestClusterModeRefusesADaemonConnectNamingNoAccount(t *testing.T) {
	var db dbconn.DBConn
	on := clusterOn(t, "127.0.0.1:0")
	a := newTestApp(t, func(cfg *Config) {
		on(cfg)
		db = cfg.DB
	})
	disabledMachine(t, db)
	if code, body := daemonConnect(t, a, ""); code != http.StatusUnauthorized || body != "unauthorized\n" {
		t.Errorf("a connect naming no account = %d %q, want 401 unauthorized", code, body)
	}
	if code, body := daemonConnect(t, a, "1"); code != http.StatusForbidden || !strings.Contains(body, "machine disabled") {
		t.Errorf("a connect naming its account = %d %q, want it served (403 machine disabled)", code, body)
	}
	proxiedGet(t, a, "/api/v1/workspaces")

	refused := regexp.MustCompile(`(?m)^agentrq_cluster_daemon_refusals_total\{[^}]*\} 1$`)
	joined := regexp.MustCompile(`(?m)^agentrq_cluster_git_sync_joins_total\{[^}]*result="clean"\} 1$`)
	metrics := scrapeMetrics(a)
	for deadline := time.Now().Add(5 * time.Second); !joined.MatchString(metrics) && time.Now().Before(deadline); metrics = scrapeMetrics(a) {
		time.Sleep(20 * time.Millisecond)
	}
	if !refused.MatchString(metrics) {
		t.Error("the refusal is not counted as 1")
	}
	if !joined.MatchString(metrics) {
		t.Error("the account joining is not counted as a clean git sync")
	}
}

// With cluster mode off (no metrics) the daemon guard and the hook label
// reads are not there; on, even without prometheus, the guard refuses.
func TestTheDaemonGuardOnlyInClusterMode(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	rec := httptest.NewRecorder()
	requireDaemonAccount(nil, next).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/daemon/connect", nil))
	if rec.Code != http.StatusTeapot {
		t.Errorf("cluster mode off, a connect naming no account = %d, want it served", rec.Code)
	}
	var off *clustermetrics.Metrics
	if off.HookLabelReads() != nil {
		t.Error("cluster mode off reads hook labels")
	}
	rec = httptest.NewRecorder()
	requireDaemonAccount(newClusterMetrics(nil), next).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/daemon/connect", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("without prometheus a connect naming no account = %d, want 401", rec.Code)
	}
}
