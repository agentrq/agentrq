// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package rekey

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/sealed"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

// newKey is a key nobody else has, made for one test.
func newKey(t *testing.T) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// probeHook is an add-on's table holding what Seal answered.
type probeHook struct {
	ID         int64 `gorm:"primaryKey;autoIncrement:false"`
	Secret     string
	PrevSecret string
}

func (probeHook) TableName() string { return "addon_probe_hooks" }

// columns are the server's and the probe add-on's.
func columns() []sealed.Column {
	out := CoreColumns()
	for _, name := range []string{"secret", "prev_secret"} {
		out = append(out, sealed.Column{Table: "addon_probe_hooks", Keys: []string{"id"}, Name: name, Format: sealed.NonceInFront})
	}
	return out
}

type gormConn struct{ db *gorm.DB }

func (c gormConn) Conn(context.Context) *gorm.DB { return c.db }
func (c gormConn) Close(context.Context)         {}

// database is one kind of database: at is where a second process opens it.
type database struct {
	kind, at string
}

func (d database) open(t testing.TB) *gorm.DB {
	t.Helper()
	dialector := postgres.Open(d.at)
	if d.kind == "sqlite" {
		// As the server opens one.
		dialector = sqlite.Open("file:" + d.at + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate")
	}
	db, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func migrate(t *testing.T, db *gorm.DB) *gorm.DB {
	t.Helper()
	if err := db.AutoMigrate(&model.AppConfiguration{}, &model.AppConfigurationHistory{}, &model.AppAdminOIDC{},
		&model.SlackWorkspaceLink{}, &model.GitLabConnection{}, &model.HookRegistration{}, &probeHook{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// A database from before August 2026 has the workspaces' old columns.
	if err := db.Exec("CREATE TABLE workspaces (id bigint PRIMARY KEY, token_encrypted text, token_nonce varchar(64))").Error; err != nil {
		t.Fatalf("workspaces: %v", err)
	}
	return db
}

// onBoth runs test on a new SQLite database, and on a new Postgres one when
// AGENTRQ_TEST_POSTGRES_DSN names a server.
func onBoth(t *testing.T, test func(t *testing.T, d database, db *gorm.DB)) {
	t.Run("sqlite", func(t *testing.T) {
		d := database{"sqlite", filepath.Join(t.TempDir(), "rekey.db")}
		test(t, d, migrate(t, d.open(t)))
	})
	t.Run("postgres", func(t *testing.T) {
		server := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
		if server == "" {
			t.Skip("AGENTRQ_TEST_POSTGRES_DSN is not set")
		}
		admin := database{"postgres", server}.open(t)
		name := fmt.Sprintf("rekey_%d", time.Now().UnixNano())
		if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
			t.Fatalf("create database: %v", err)
		}
		t.Cleanup(func() { admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
		d := database{"postgres", server + " dbname=" + name}
		test(t, d, migrate(t, d.open(t)))
	})
}

// seal is plain as a column and its nonce column hold it.
func seal(t *testing.T, key, plain string) (string, string) {
	t.Helper()
	val, nonce, err := security.Encrypt(plain, key)
	if err != nil {
		t.Fatal(err)
	}
	return val, nonce
}

// front is plain as an add-on's Seal and a hook's inputs hold it.
func front(t *testing.T, key, plain string) string {
	val, nonce := seal(t, key, plain)
	return nonce + ":" + val
}

// seed stores, sealed with key, one of everything: n is how many rows each
// table gets.
func seed(t *testing.T, db *gorm.DB, key string, n int) {
	t.Helper()
	create := func(row any) {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	blocks := map[string]model.AppConfigurationHistoryBlock{}
	for i := 1; i <= n; i++ {
		c := model.AppConfiguration{ConfigKey: fmt.Sprintf("block%d", i)}
		c.Val, c.Nonce = seal(t, key, "config "+c.ConfigKey)
		create(&c)
		b := model.AppConfigurationHistoryBlock{}
		b.Val, b.Nonce = seal(t, key, "old "+c.ConfigKey)
		blocks[c.ConfigKey] = b

		l := model.SlackWorkspaceLink{WorkspaceID: int64(i), SlackChannelID: "C1"}
		l.AccessToken, l.TokenNonce = seal(t, key, fmt.Sprintf("slack %d", i))
		create(&l)
		g := model.GitLabConnection{ID: int64(i), UserID: int64(i)}
		g.AccessToken, g.AccessNonce = seal(t, key, fmt.Sprintf("access %d", i))
		g.RefreshToken, g.RefreshNonce = seal(t, key, fmt.Sprintf("refresh %d", i))
		create(&g)
		create(&model.HookRegistration{ID: int64(i), Name: "hook", Inputs: front(t, key, fmt.Sprintf("inputs %d", i)), Routes: "{}"})
		p := probeHook{ID: int64(i), Secret: front(t, key, fmt.Sprintf("secret %d", i))}
		if i == 1 {
			p.PrevSecret = front(t, key, "previous 1")
		}
		create(&p)
	}
	val, _ := json.Marshal(blocks)
	for range 2 {
		create(&model.AppConfigurationHistory{Val: val, OverriddenAt: time.Now().UTC(), OverriddenBy: 1, OverrideReason: "r"})
	}
	oidc := model.AppAdminOIDC{ID: 1}
	oidc.ClientSecret, oidc.Nonce = seal(t, key, "oidc")
	create(&oidc)
	// A link and a provider without a token or a secret.
	create(&model.SlackWorkspaceLink{WorkspaceID: 1000})
	if err := db.Exec("UPDATE slack_workspace_links SET access_token = NULL, token_nonce = NULL WHERE workspace_id = 1000").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO workspaces (id, token_encrypted, token_nonce) VALUES (1, 'abc', 'def'), (2, NULL, NULL)").Error; err != nil {
		t.Fatal(err)
	}
}

// stored is every row the database keeps, as it is.
func stored(t *testing.T, db *gorm.DB) map[string]string {
	t.Helper()
	out := map[string]string{}
	for table, order := range map[string]string{
		"_app_configurations": "config_key", "_app_configuration_histories": "version", "_app_admin_oidc": "id",
		"slack_workspace_links": "workspace_id", "gitlab_connections": "id", "hook_registrations": "id",
		"addon_probe_hooks": "id", "workspaces": "id",
	} {
		var rows []map[string]any
		if err := db.Table(table).Order(order).Find(&rows).Error; err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		out[table] = fmt.Sprint(rows)
	}
	return out
}

// plain opens every sealed value with key alone, as a release with one key
// does, and fails the test on one it does not open.
func plain(t *testing.T, db *gorm.DB, key string) []string {
	t.Helper()
	var out []string
	open := func(val, nonce string) {
		p, err := security.Decrypt(val, key, nonce)
		if err != nil {
			t.Fatalf("a value does not open with the key: %v", err)
		}
		out = append(out, p)
	}
	joined := func(v string) {
		if v != "" {
			nonce, val, _ := strings.Cut(v, ":")
			open(val, nonce)
		}
	}
	find := func(rows any, order string) {
		if err := db.Order(order).Find(rows).Error; err != nil {
			t.Fatal(err)
		}
	}
	var configs []model.AppConfiguration
	find(&configs, "config_key")
	for _, c := range configs {
		open(c.Val, c.Nonce)
	}
	var versions []model.AppConfigurationHistory
	find(&versions, "version")
	for _, v := range versions {
		var blocks map[string]model.AppConfigurationHistoryBlock
		if err := json.Unmarshal(v.Val, &blocks); err != nil {
			t.Fatal(err)
		}
		for _, k := range slices.Sorted(maps.Keys(blocks)) {
			open(blocks[k].Val, blocks[k].Nonce)
		}
	}
	var oidc []model.AppAdminOIDC
	find(&oidc, "id")
	for _, o := range oidc {
		open(o.ClientSecret, o.Nonce)
	}
	var links []model.SlackWorkspaceLink
	if err := db.Where("access_token IS NOT NULL").Order("workspace_id").Find(&links).Error; err != nil {
		t.Fatal(err)
	}
	for _, l := range links {
		open(l.AccessToken, l.TokenNonce)
	}
	var conns []model.GitLabConnection
	find(&conns, "id")
	for _, g := range conns {
		open(g.AccessToken, g.AccessNonce)
		open(g.RefreshToken, g.RefreshNonce)
	}
	var regs []model.HookRegistration
	find(&regs, "id")
	for _, r := range regs {
		joined(r.Inputs)
	}
	var probes []probeHook
	find(&probes, "id")
	for _, p := range probes {
		joined(p.Secret)
		joined(p.PrevSecret)
	}
	return out
}

func with(db *gorm.DB, current, other string) Params {
	return Params{Repository: sealed.New(gormConn{db}), Keys: security.Keys{Current: current, Other: other}, Columns: columns(), AddOns: []string{"probe"}}
}

func totals(res Result) (current, other, unreadable int) {
	for _, c := range res.Tables {
		current, other, unreadable = current+c.Current, other+c.Other, unreadable+c.Unreadable
	}
	return
}

// Seeding two of everything: 2 configs, 2 versions of 2 blocks, 1 provider,
// 2 links, 2 connections of 2 tokens, 2 hooks, 2 secrets and 1 previous.
const sealedOfTwo = 2 + 4 + 1 + 2 + 4 + 2 + 3

func TestChangeEncryptsEverythingAgain(t *testing.T) {
	ctx := context.Background()
	onBoth(t, func(t *testing.T, _ database, db *gorm.DB) {
		old, next := newKey(t), newKey(t)
		seed(t, db, old, 2)
		was := plain(t, db, old)
		if len(was) != sealedOfTwo {
			t.Fatalf("seeded %d values, want %d", len(was), sealedOfTwo)
		}

		c := New(with(db, next, old))
		before := stored(t, db)
		res, err := c.Check(ctx)
		if current, other, unreadable := totals(res); err != nil || current != 0 || other != sealedOfTwo || unreadable != 0 {
			t.Fatalf("Check = %d, %d, %d, %v", current, other, unreadable, err)
		}
		if !maps.Equal(before, stored(t, db)) {
			t.Fatal("Check wrote")
		}

		res, err = c.Change(ctx, false)
		if _, other, unreadable := totals(res); err != nil || other != sealedOfTwo || unreadable != 0 || res.Left != 0 || res.Cleared != 1 {
			t.Fatalf("Change = %+v, %v", res, err)
		}
		if got := plain(t, db, next); !slices.Equal(got, was) {
			t.Errorf("the values changed:\n%q\n%q", was, got)
		}
		var left int
		if err := db.Raw("SELECT count(*) FROM workspaces WHERE token_encrypted IS NOT NULL OR token_nonce IS NOT NULL").Scan(&left).Error; err != nil || left != 0 {
			t.Errorf("old columns left in %d rows, %v", left, err)
		}
		// Old versions of the config and the provider's secret are no longer
		// the old key's.
		var h model.AppConfigurationHistory
		var blocks map[string]model.AppConfigurationHistoryBlock
		if err := db.First(&h).Error; err != nil || json.Unmarshal(h.Val, &blocks) != nil {
			t.Fatal(err)
		}
		if _, err := security.Decrypt(blocks["block1"].Val, old, blocks["block1"].Nonce); err == nil {
			t.Error("a version still opens with the old key")
		}

		// Again, nothing is left to do and nothing is written.
		after := stored(t, db)
		res, err = c.Change(ctx, false)
		if current, other, _ := totals(res); err != nil || current != sealedOfTwo || other != 0 || res.Cleared != 0 {
			t.Fatalf("second Change = %+v, %v", res, err)
		}
		if !maps.Equal(after, stored(t, db)) {
			t.Error("a second Change wrote")
		}
		// And back, to undo it.
		if _, err := New(with(db, old, next)).Change(ctx, false); err != nil {
			t.Fatal(err)
		}
		if got := plain(t, db, old); !slices.Equal(got, was) {
			t.Error("the change back lost a value")
		}
	})
}

func TestAValueNeitherKeyOpensStopsTheChange(t *testing.T) {
	ctx := context.Background()
	onBoth(t, func(t *testing.T, _ database, db *gorm.DB) {
		old, next := newKey(t), newKey(t)
		seed(t, db, old, 2)
		val, nonce := seal(t, newKey(t), "lost")
		if err := db.Model(&model.GitLabConnection{}).Where("id = ?", 2).Updates(map[string]any{"access_token": val, "access_nonce": nonce}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Model(&model.HookRegistration{}).Where("id = ?", 2).Update("inputs", "no nonce").Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Model(&model.AppConfigurationHistory{}).Where("version = ?", 2).Update("val", []byte("not json")).Error; err != nil {
			t.Fatal(err)
		}
		before := stored(t, db)

		res, err := New(with(db, next, old)).Change(ctx, false)
		if !errors.Is(err, ErrUnreadable) || res.Cleared != 0 {
			t.Fatalf("Change = %+v, %v", res, err)
		}
		for _, name := range []string{"gitlab_connections [2], column access_token", "hook_registrations [2], column inputs", "_app_configuration_histories [2], column val"} {
			if !strings.Contains(err.Error(), name) {
				t.Errorf("%q does not name %q", err, name)
			}
		}
		for _, secret := range []string{val, nonce, old, next} {
			if strings.Contains(err.Error(), secret) {
				t.Error("the error gives away a value")
			}
		}
		if !maps.Equal(before, stored(t, db)) {
			t.Fatal("a refused change wrote")
		}

		res, err = New(with(db, next, old)).Change(ctx, true)
		if _, other, unreadable := totals(res); err != nil || unreadable != 3 || other != sealedOfTwo-4 {
			t.Fatalf("Change skipping = %+v, %v", res, err)
		}
		var g model.GitLabConnection
		if err := db.First(&g, 2).Error; err != nil || g.AccessToken != val || g.AccessNonce != nonce {
			t.Errorf("the unreadable value changed: %v", err)
		}
		if _, err := security.Decrypt(g.RefreshToken, next, g.RefreshNonce); err != nil {
			t.Errorf("its neighbour was not changed: %v", err)
		}
	})
}

// hooked runs before each write of a change, and after its last.
type hooked struct {
	sealed.Repository
	write func(tx sealed.Tx, n int, c sealed.Column, old sealed.Row)
	end   func()
	done  func()
	read  error
	list  error
}

func (r *hooked) Read(ctx context.Context, fn func(sealed.Tx) error) error {
	if r.read != nil {
		return r.read
	}
	return r.Repository.Read(ctx, func(tx sealed.Tx) error { return fn(&hookedTx{Tx: tx, r: r}) })
}

func (h *hookedTx) Tables() ([]string, error) {
	if h.r.list != nil {
		return nil, h.r.list
	}
	return h.Tx.Tables()
}

type hookedTx struct {
	sealed.Tx
	r *hooked
	n int
}

func (h *hookedTx) Replace(c sealed.Column, old sealed.Row, value, nonce string) (bool, error) {
	h.n++
	if h.r.write != nil {
		h.r.write(h.Tx, h.n, c, old)
	}
	return h.Tx.Replace(c, old, value, nonce)
}

func (h *hookedTx) ClearUnused() (int64, error) {
	n, err := h.Tx.ClearUnused()
	if h.r.end != nil {
		h.r.end()
	}
	return n, err
}

func (r *hooked) Change(ctx context.Context, fn func(sealed.Tx) error) error {
	err := r.Repository.Change(ctx, func(tx sealed.Tx) error { return fn(&hookedTx{Tx: tx, r: r}) })
	if err == nil && r.done != nil {
		r.done()
	}
	return err
}

// writes is how many values a change of seed(2) replaces: one a row, the
// hook's previous secret, and one for each whole version of the config.
const writes = 2 + 2 + 1 + 2 + 4 + 2 + 3

const (
	envAt   = "REKEY_TEST_KILL_AT"
	envKind = "REKEY_TEST_KIND"
	envDB   = "REKEY_TEST_DB"
	envOld  = "REKEY_TEST_OLD"
	envNew  = "REKEY_TEST_NEW"
)

// TestKilledChild is the process TestKilledAtAnyMoment kills.
func TestKilledChild(t *testing.T) {
	at, err := strconv.Atoi(os.Getenv(envAt))
	if err != nil {
		t.Skip("run by TestKilledAtAnyMoment")
	}
	db := database{os.Getenv(envKind), os.Getenv(envDB)}.open(t)
	die := func() {
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
		select {} // until the signal lands
	}
	p := with(db, os.Getenv(envNew), os.Getenv(envOld))
	p.Repository = &hooked{
		Repository: p.Repository,
		write: func(_ sealed.Tx, n int, _ sealed.Column, _ sealed.Row) {
			if n == at {
				die()
			}
		},
		end: func() {
			if at == writes+1 { // everything written, nothing committed
				die()
			}
		},
		done: func() {
			if at == writes+2 { // committed
				die()
			}
		},
	}
	_, err = New(p).Change(context.Background(), false)
	t.Fatalf("not killed: %v", err)
}

// A kill at any moment of a change leaves every value under the old key or
// every value under the new one, and the change can be run again.
func TestKilledAtAnyMoment(t *testing.T) {
	onBoth(t, func(t *testing.T, d database, db *gorm.DB) {
		old, next := newKey(t), newKey(t)
		seed(t, db, old, 2)
		was := plain(t, db, old)
		before := stored(t, db)
		for at := 1; at <= writes+2; at++ {
			cmd := exec.Command(os.Args[0], "-test.run=^TestKilledChild$")
			cmd.Env = append(os.Environ(), envAt+"="+strconv.Itoa(at), envKind+"="+d.kind, envDB+"="+d.at, envOld+"="+old, envNew+"="+next)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatalf("at %d the child was not killed: %v\n%s", at, err, out)
			}
			if at <= writes+1 {
				if !maps.Equal(before, stored(t, db)) {
					t.Fatalf("killed at %d, something changed", at)
				}
				continue
			}
			if got := plain(t, db, next); !slices.Equal(got, was) {
				t.Fatalf("killed after the commit, the values differ: %q", got)
			}
		}
	})
}

// A server that runs while the key changes loses none of its writes: one to a
// row the change holds waits for it, and, on Postgres, one to a table the
// change has not read goes through at once and is kept.
func TestWritesDuringAChange(t *testing.T) {
	ctx := context.Background()
	onBoth(t, func(t *testing.T, d database, db *gorm.DB) {
		old, next := newKey(t), newKey(t)
		seed(t, db, old, 2)
		server := d.open(t) // another process's connections
		written := front(t, next, "saved by the server")
		added := front(t, next, "made by the server")
		early := front(t, next, "saved before it was read")
		var finished chan error
		p := with(db, next, old)
		p.Repository = &hooked{
			Repository: p.Repository,
			write: func(_ sealed.Tx, n int, c sealed.Column, _ sealed.Row) {
				// SQLite holds the whole database from the start, so there
				// everything waits.
				if n == 1 && d.kind == "postgres" {
					if err := server.Model(&probeHook{}).Where("id = ?", 2).Update("secret", early).Error; err != nil {
						t.Errorf("a write to a table not yet read: %v", err)
					}
				}
				if c.Table != "hook_registrations" || finished != nil {
					return
				}
				finished = make(chan error, 1)
				go func() {
					err := server.Model(&model.HookRegistration{}).Where("id = ?", 2).Update("inputs", written).Error
					if err == nil {
						err = server.Create(&model.HookRegistration{ID: 3, Name: "new", Inputs: added, Routes: "{}"}).Error
					}
					finished <- err
				}()
				select {
				case err := <-finished:
					t.Errorf("the server wrote a held row while the change ran: %v", err)
					finished <- err
				case <-time.After(300 * time.Millisecond):
				}
			},
		}
		if _, err := New(p).Change(ctx, false); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-finished:
			if err != nil {
				t.Fatalf("the server's write failed: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the server's write never finished")
		}
		var regs []model.HookRegistration
		if err := db.Order("id").Find(&regs).Error; err != nil {
			t.Fatal(err)
		}
		if len(regs) != 3 || regs[1].Inputs != written || regs[2].Inputs != added {
			t.Errorf("the server's writes were lost")
		}
		if d.kind == "postgres" {
			var probe probeHook
			if err := db.First(&probe, 2).Error; err != nil || probe.Secret != early {
				t.Errorf("a write made before its row was read was lost: %v", err)
			}
		}
		plain(t, db, next)
	})
}

// A row that is no longer as it was read is not written over.
func TestAChangedRowIsNotOverwritten(t *testing.T) {
	onBoth(t, func(t *testing.T, _ database, db *gorm.DB) {
		old, next := newKey(t), newKey(t)
		seed(t, db, old, 1)
		before := stored(t, db)
		p := with(db, next, old)
		p.Repository = &hooked{
			Repository: p.Repository,
			write: func(tx sealed.Tx, n int, c sealed.Column, row sealed.Row) {
				if n == 1 {
					if ok, err := tx.Replace(c, row, "another", "value"); !ok || err != nil {
						t.Errorf("Replace = %v, %v", ok, err)
					}
				}
			},
		}
		if _, err := New(p).Change(context.Background(), false); !errors.Is(err, ErrChanged) {
			t.Fatalf("Change = %v", err)
		}
		if !maps.Equal(before, stored(t, db)) {
			t.Error("something changed")
		}
	})
}

// A value written under the other key while the change ran, as an instance
// still on the old one would, is told.
func TestAValueWrittenMeanwhileIsLeft(t *testing.T) {
	onBoth(t, func(t *testing.T, d database, db *gorm.DB) {
		old, next := newKey(t), newKey(t)
		seed(t, db, old, 1)
		p := with(db, next, old)
		late := front(t, old, "late")
		p.Repository = &hooked{Repository: p.Repository, done: func() {
			if err := db.Create(&model.HookRegistration{ID: 9, Name: "late", Inputs: late, Routes: "{}"}).Error; err != nil {
				t.Error(err)
			}
		}}
		res, err := New(p).Change(context.Background(), false)
		if err != nil || res.Left != 1 {
			t.Fatalf("Change = %+v, %v", res, err)
		}
	})
}

// Every statement that fails leaves the database as it was.
func TestAFailedStatementChangesNothing(t *testing.T) {
	ctx := context.Background()
	onBoth(t, func(t *testing.T, _ database, db *gorm.DB) {
		old, next := newKey(t), newKey(t)
		seed(t, db, old, 1)
		if err := db.Exec("CREATE TABLE addon_gone_things (id bigint PRIMARY KEY, note text)").Error; err != nil {
			t.Fatal(err)
		}
		before := stored(t, db)
		boom := errors.New("boom")
		n, failAt := 0, 0
		fail := func(tx *gorm.DB) {
			if n++; n == failAt {
				_ = tx.AddError(boom)
			}
		}
		// The migrator's own Row reads come with their SQL, and their callers
		// cannot take an error before the row: only the reads of values fail.
		failRead := func(tx *gorm.DB) {
			if tx.Statement.SQL.Len() == 0 {
				fail(tx)
			}
		}
		for name, register := range map[string]func() error{
			"query": func() error { return db.Callback().Query().Before("gorm:query").Register("fail", fail) },
			"row":   func() error { return db.Callback().Row().Before("gorm:row").Register("fail", failRead) },
			"write": func() error { return db.Callback().Update().Before("gorm:update").Register("fail", fail) },
			"raw":   func() error { return db.Callback().Raw().Before("gorm:raw").Register("fail", fail) },
		} {
			if err := register(); err != nil {
				t.Fatal(name, err)
			}
		}
		c := New(with(db, next, old))
		failed := 0
		for failAt = 1; ; failAt++ {
			n = 0
			_, err := c.Change(ctx, false)
			if n < failAt {
				break // every statement has failed once
			}
			if err != nil {
				failed++
			}
			// Either nothing changed, or all of it did: the check after the
			// commit failing is the latter.
			if !maps.Equal(before, stored(t, db)) {
				plain(t, db, next)
				failAt = 0
				if _, err := New(with(db, old, next)).Change(ctx, false); err != nil {
					t.Fatal(err)
				}
				break
			}
		}
		if failed == 0 {
			t.Error("no failing statement was reported")
		}
	})
}

func TestChangeRefuses(t *testing.T) {
	ctx := context.Background()
	d := database{"sqlite", filepath.Join(t.TempDir(), "rekey.db")}
	db := migrate(t, d.open(t))
	old, next := newKey(t), newKey(t)
	empty := database{"sqlite", filepath.Join(t.TempDir(), "empty.db")}.open(t)
	seed(t, db, old, 1)
	before := stored(t, db)
	bare := migrate(t, database{"sqlite", filepath.Join(t.TempDir(), "bare.db")}.open(t))

	for name, tc := range map[string]struct {
		db             *gorm.DB
		current, other string
		want           error
	}{
		"the built-in key":   {db, "agentrq-token-key-change-me-32by", old, ErrPublishedKey},
		"a guide's example":  {db, "CHANGE-ME-EXACTLY-32-BYTES-LONG!", old, ErrPublishedKey},
		"a test's value":     {db, "0123456789abcdef0123456789abcdef", old, ErrPublishedKey},
		"no new key":         {db, "", old, ErrNewKey},
		"a short new key":    {db, "short", old, ErrNewKey},
		"no old key":         {db, next, "", ErrNoOtherKey},
		"a short old key":    {db, next, "short", ErrNoOtherKey},
		"the same twice":     {db, old, old, ErrSameKeys},
		"no database's":      {empty, next, old, ErrNoConfig},
		"no stored settings": {bare, next, old, ErrNoConfig},
	} {
		if _, err := New(with(tc.db, tc.current, tc.other)).Change(ctx, false); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The new key is told apart from a wrong one by nothing but the values.
	if _, err := New(with(db, next, newKey(t))).Change(ctx, false); !errors.Is(err, ErrUnreadableSettings) {
		t.Errorf("a wrong old key: %v", err)
	}
	// Leaving everything as it is would read as a change that was made.
	if _, err := New(with(db, next, newKey(t))).Change(ctx, true); !errors.Is(err, ErrUnreadableSettings) {
		t.Errorf("a wrong old key, skipping: %v", err)
	}
	if !maps.Equal(before, stored(t, db)) {
		t.Error("a refused change wrote")
	}
	// Counting needs one key only.
	res, err := New(with(db, old, "")).Check(ctx)
	if _, _, unreadable := totals(res); err != nil || unreadable != 0 {
		t.Errorf("Check with one key = %+v, %v", res, err)
	}
	for name, p := range map[string]Params{"no key": with(db, "", ""), "empty database": with(empty, old, "")} {
		if _, err := New(p).Check(ctx); err == nil {
			t.Errorf("Check: %s passed", name)
		}
	}
}

func TestTheUnreadableNamedAreFew(t *testing.T) {
	var all []string
	for i := range maxNamed + 3 {
		all = append(all, strconv.Itoa(i))
	}
	if got := named(all); !strings.HasSuffix(got, "9; and 3 more") {
		t.Errorf("named = %q", got)
	}
}

// A sealed value of an add-on the server is built without would be left under
// the old key, so the change is refused.
func TestAForeignAddOnStopsTheChange(t *testing.T) {
	ctx := context.Background()
	onBoth(t, func(t *testing.T, _ database, db *gorm.DB) {
		old, next := newKey(t), newKey(t)
		seed(t, db, old, 1)
		if err := db.Exec("CREATE TABLE addon_gone_things (id bigint PRIMARY KEY, note text, size bigint)").Error; err != nil {
			t.Fatal(err)
		}
		// What is not sealed with the old key stops nothing.
		insert := func(id int, note string) {
			if err := db.Exec("INSERT INTO addon_gone_things (id, note, size) VALUES (?, ?, 3)", id, note).Error; err != nil {
				t.Fatal(err)
			}
		}
		insert(1, "a:b")
		insert(2, front(t, newKey(t), "someone else's"))
		if _, err := New(with(db, next, old)).Check(ctx); err != nil {
			t.Fatalf("Check = %v", err)
		}
		insert(3, front(t, old, "left behind"))
		before := stored(t, db)
		for _, run := range []func() error{
			func() error { _, err := New(with(db, next, old)).Check(ctx); return err },
			func() error { _, err := New(with(db, next, old)).Change(ctx, true); return err },
		} {
			err := run()
			if !errors.Is(err, ErrForeignAddOn) || !strings.Contains(err.Error(), "addon_gone_things, column note") {
				t.Errorf("err = %v", err)
			}
		}
		if !maps.Equal(before, stored(t, db)) {
			t.Error("something changed")
		}
		// The server that has the add-on declares its column itself.
		p := with(db, next, old)
		p.AddOns = append(p.AddOns, "gone")
		p.Columns = append(p.Columns, sealed.Column{Table: "addon_gone_things", Keys: []string{"id"}, Name: "note", Format: sealed.NonceInFront})
		if _, err := New(p).Change(ctx, true); err != nil {
			t.Fatal(err)
		}
	})
}

// A sealed value in a column an add-on of the server forgot to declare would
// be left under the old key without a word, so the change is refused.
func TestAnUndeclaredColumnStopsTheChange(t *testing.T) {
	ctx := context.Background()
	onBoth(t, func(t *testing.T, _ database, db *gorm.DB) {
		old, next := newKey(t), newKey(t)
		seed(t, db, old, 1)
		before := stored(t, db)
		p := with(db, next, old)
		p.Columns = p.Columns[:len(p.Columns)-1] // all but prev_secret
		_, checked := New(p).Check(ctx)
		_, changed := New(p).Change(ctx, true)
		for _, err := range []error{checked, changed} {
			if !errors.Is(err, ErrUndeclaredColumn) || !strings.Contains(err.Error(), "addon_probe_hooks, column prev_secret") {
				t.Errorf("err = %v", err)
			}
		}
		if !maps.Equal(before, stored(t, db)) {
			t.Error("something changed")
		}
		// Empty, the column stops nothing.
		if err := db.Model(&probeHook{}).Where("id = ?", 1).Update("prev_secret", "").Error; err != nil {
			t.Fatal(err)
		}
		if _, err := New(p).Change(ctx, false); err != nil {
			t.Errorf("Change = %v", err)
		}
	})
}

// A database without one of the tables, or without a column of a release since,
// has nothing there to change.
func TestMissingTablesAndColumnsAreNothing(t *testing.T) {
	db := database{"sqlite", filepath.Join(t.TempDir(), "old.db")}.open(t)
	if err := db.AutoMigrate(&model.AppConfiguration{}); err != nil {
		t.Fatal(err)
	}
	old, next := newKey(t), newKey(t)
	c := model.AppConfiguration{ConfigKey: "app"}
	c.Val, c.Nonce = seal(t, old, "app")
	if err := db.Create(&c).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE gitlab_connections (id bigint PRIMARY KEY)").Error; err != nil {
		t.Fatal(err)
	}
	res, err := New(with(db, next, old)).Change(context.Background(), false)
	if _, other, _ := totals(res); err != nil || other != 1 || res.Cleared != 0 {
		t.Fatalf("Change = %+v, %v", res, err)
	}
}

// A table made by hand has its columns all the same: one taken for missing
// would be left under the old key without a word.
func TestAColumnIsFoundHoweverItsTableWasMade(t *testing.T) {
	onBoth(t, func(t *testing.T, _ database, db *gorm.DB) {
		old, next := newKey(t), newKey(t)
		seed(t, db, old, 1)
		for _, stmt := range []string{
			"DROP TABLE slack_workspace_links",
			"CREATE TABLE slack_workspace_links (\nworkspace_id bigint PRIMARY KEY,\naccess_token\ntext,\ntoken_nonce\ntext)",
		} {
			if err := db.Exec(stmt).Error; err != nil {
				t.Fatal(err)
			}
		}
		val, nonce := seal(t, old, "slack")
		if err := db.Exec("INSERT INTO slack_workspace_links VALUES (1, ?, ?)", val, nonce).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := New(with(db, next, old)).Change(context.Background(), false); err != nil {
			t.Fatal(err)
		}
		var link model.SlackWorkspaceLink
		if err := db.Select("access_token", "token_nonce").Take(&link).Error; err != nil {
			t.Fatal(err)
		}
		if got, err := security.Decrypt(link.AccessToken, next, link.TokenNonce); err != nil || got != "slack" {
			t.Errorf("the value was left under the old key: %v", err)
		}
	})
}

// A change is audited once, with how many values and never one of them; a
// run that changes nothing writes no line.
func TestAChangeIsAudited(t *testing.T) {
	d := database{"sqlite", filepath.Join(t.TempDir(), "audit.db")}
	db := migrate(t, d.open(t))
	old, next := newKey(t), newKey(t)
	seed(t, db, old, 1)
	var lines bytes.Buffer
	was := log.Logger
	log.Logger = zerolog.New(&lines)
	t.Cleanup(func() { log.Logger = was })
	c := New(with(db, next, old))
	for range 2 {
		if _, err := c.Change(context.Background(), false); err != nil {
			t.Fatal(err)
		}
	}
	var audited []string
	for _, line := range strings.Split(lines.String(), "\n") {
		if strings.Contains(line, `"audit":1`) {
			audited = append(audited, line)
		}
	}
	if len(audited) != 1 || !strings.Contains(audited[0], `"action":"admin.encryption_key.rotate"`) || !strings.Contains(audited[0], `"values":10`) {
		t.Errorf("audit lines = %q", audited)
	}
	for _, secret := range []string{old, next} {
		if strings.Contains(lines.String(), secret) {
			t.Error("a key was logged")
		}
	}
}

// A change that was made and whose leftovers cannot be counted says it was
// made.
func TestAChangeThatCannotBeCounted(t *testing.T) {
	d := database{"sqlite", filepath.Join(t.TempDir(), "uncounted.db")}
	db := migrate(t, d.open(t))
	old, next := newKey(t), newKey(t)
	seed(t, db, old, 1)
	gone := errors.New("the connection dropped")
	p := with(db, next, old)
	p.Repository = &hooked{Repository: p.Repository, read: gone}
	res, err := New(p).Change(context.Background(), false)
	if !errors.Is(err, ErrUncounted) || !errors.Is(err, gone) || len(res.Tables) == 0 {
		t.Fatalf("change = %+v, %v", res, err)
	}
	plain(t, db, next)
}

// A database that cannot be read is not one that holds no settings.
func TestADatabaseThatCannotBeReadSaysSo(t *testing.T) {
	d := database{"sqlite", filepath.Join(t.TempDir(), "gone.db")}
	db := migrate(t, d.open(t))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := New(with(db, newKey(t), newKey(t))).Check(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("check = %v", err)
	}
}

// Tables that cannot be listed or read stop the run: a value in them might be
// left behind.
func TestTablesThatCannotBeReadStopTheRun(t *testing.T) {
	d := database{"sqlite", filepath.Join(t.TempDir(), "unlisted.db")}
	db := migrate(t, d.open(t))
	old, next := newKey(t), newKey(t)
	seed(t, db, old, 1)
	boom := errors.New("boom")
	p := with(db, next, old)
	p.Repository = &hooked{Repository: p.Repository, list: boom}
	for name, run := range map[string]func() error{
		"check":  func() error { _, err := New(p).Check(context.Background()); return err },
		"change": func() error { _, err := New(p).Change(context.Background(), false); return err },
	} {
		if err := run(); !errors.Is(err, boom) {
			t.Errorf("%s = %v", name, err)
		}
	}
	err := sealed.New(gormConn{db}).Read(context.Background(), func(tx sealed.Tx) error {
		return tx.Strings("addon_gone_items", func(string, string) bool { return true })
	})
	if err == nil || !strings.Contains(err.Error(), "addon_gone_items") {
		t.Errorf("a missing table = %v", err)
	}
}

// Another add-on's value held as bytes is seen too.
func TestAForeignValueHeldAsBytesStopsTheChange(t *testing.T) {
	d := database{"sqlite", filepath.Join(t.TempDir(), "bytes.db")}
	db := migrate(t, d.open(t))
	old, next := newKey(t), newKey(t)
	seed(t, db, old, 1)
	if err := db.Exec("CREATE TABLE addon_gone_items (id integer primary key, secret blob)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO addon_gone_items VALUES (1, ?)", []byte(front(t, old, "left behind"))).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := New(with(db, next, old)).Change(context.Background(), false); !errors.Is(err, ErrForeignAddOn) {
		t.Errorf("change = %v", err)
	}
}
