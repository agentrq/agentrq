// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package recovery

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// site says why a goroutine with no recover of its own is one: each unit of
// its work recovers in via, or stops says why a panic there is left to end the
// server, or there is nothing in it that could panic.
type site struct {
	via, stops, plain string // via is one function, or several by spaces
	n                 int
}

// sites are the goroutines that recover nothing themselves, by
// "<package dir> <function> <what it starts>".
//
// Function literals share one entry per function, so an entry counts its
// goroutines, n (one when not said): one more fails until it is looked at.
var sites = map[string]site{
	// Membership and fencing decide which accounts this instance serves: one
	// half changed could have two instances serve an account.
	"internal/controller/clustermembers Start func":             {stops: "cluster membership"},
	"internal/controller/clustermembers tick func":              {stops: "cluster membership"},
	"internal/controller/clustermembers ask func":               {stops: "cluster membership"},
	"internal/controller/clustermembers judge func":             {stops: "the switch of the list in force"},
	"internal/controller/clustermembers newMembership ms.lapse": {stops: "the fence of a silent database"},
	"internal/controller/clusteraccounts Fence func":            {stops: "letting go of every account when fenced"},
	"internal/controller/clusternotify claimedAway c.letGo":     {stops: "letting go of an account claimed away"},
	"internal/controller/clusternotify Start c.listen":          {stops: "the fences and claims of accounts arrive here"},
	// Going on could mint ids another instance mints.
	"internal/controller/nodelease Start func": {stops: "the lease of this instance's node number"},
	// Each holds, or is, state every request waits on.
	"internal/handler/api/middleware/ddos New func":      {stops: "holds the lock every request takes"},
	"internal/handler/api/middleware/ratelimit New func": {stops: "holds the lock every request takes"},
	"internal/controller/acpv1 registerLocked func":      {stops: "the hub's counts of connections"},

	// Each unit of work recovers in a function of its own.
	"internal/app events func":                                             {via: "readEvent", n: 2}, // the other only filters the bus into a buffer,
	"internal/app startMachineSweep func":                                  {via: "sweepMachines"},
	"internal/app startPanoSweep func":                                     {via: "sweepPano"},
	"internal/controller/acpv1 detachLocked func":                          {via: "expireGrace"},
	"internal/controller/acpv1 launch q.start":                             {via: "runTurn"},
	"internal/controller/acpv1 openIdleSession func":                       {via: "idleSession"},
	"internal/controller/clusternotify Start c.readCRUD":                   {via: "offerCRUD"},
	"internal/controller/clusternotify Start c.sweep":                      {via: "sweepOnce"},
	"internal/controller/clusternotify Start c.work":                       {via: "publish"},
	"internal/controller/crud StartAccountDeletions c.runAccountDeletions": {via: "finishAccountDeletion"},
	"internal/controller/crud StartAccountDeletions c.runFileRemovals":     {via: "removeDeletedFiles"},
	"internal/controller/crud StartGitSync c.runGitSync":                   {via: "handleGitSync"},
	"internal/controller/deletedaccounts publish func":                     {via: "closeOne"},
	"internal/controller/deletedaccounts Start func":                       {via: "Run refresh", n: 3}, // the third waits to stop the cron,
	"internal/controller/event Publish func":                               {via: "makeWork"},
	"internal/controller/hook Start func":                                  {via: "dispatch sweep", n: 2},
	"internal/controller/machine Load c.run":                               {via: "guardedFetch"},
	"internal/controller/acpregistry Load c.refresh":                       {via: "read"},
	"internal/controller/mcp StartPing func":                               {via: "pingSessions"},
	"internal/controller/mcp StartPoller func":                             {via: "pollOnce"},
	"internal/controller/notification Start func":                          {via: "processEvent"},
	"internal/controller/push Start func":                                  {via: "processEvent"},
	"internal/controller/slack Start func":                                 {via: "processEvent"},
	"internal/controller/slackevents Start func":                           {via: "sweep"},
	"internal/controller/taskagent Start c.worker":                         {via: "writePending"},
	"internal/controller/telemetry Start c.worker":                         {via: "write"},
	"internal/controller/telemetry Start func":                             {via: "recordCRUD recordMCP", n: 2},
	"internal/handler/coremcp serve l.run":                                 {via: "notify"},
	"internal/service/hookrunner acquire s.compile":                        {via: "load"},
	"internal/service/latencyaggregator Start func":                        {via: "run"},
	"internal/service/memq AddWorkers func":                                {via: "processTaskWithRecovery"},
	"internal/service/scheduler Start func":                                {via: "tick"},
	"internal/service/server Run s.manageCertificates":                     {via: "refreshCertificate"},
	"internal/service/telemetryaggregator Start func":                      {via: "runHourly"},

	// Nothing here that could panic, or net/http and Fiber recover under it.
	"internal/app New func":                    {plain: "starts every part of an event's fan-out under recovery.Go"},
	"internal/app serve n.listen":              {plain: "the internal listener's handlers recover"},
	"internal/controller/hook Stop func":       {plain: "waits"},
	"internal/handler/coremcp listen cancel":   {plain: "cancels a context"},
	"internal/service/cleanup Start func":      {plain: "stops the cron"},
	"internal/service/egress Tunnel func":      {plain: "sets a deadline"},
	"internal/service/mcp serveGET st.release": {plain: "releases a stream"},
	"internal/service/memq New s.printStats":   {plain: "logs counters"},
	"internal/service/pubsub publish func":     {plain: "sends on channels", n: 2},
	"internal/service/server Run func":         {plain: "net/http recovers its handlers"},
	"internal/service/server ServeHTTP cancel": {plain: "cancels a context"},
}

// started are the functions a statement or call hands to a goroutine of its
// own: go, a timer's or a context's AfterFunc, a cron job, WaitGroup.Go and
// fasthttp's stream writer.
func started(n ast.Node) ast.Expr {
	switch n := n.(type) {
	case *ast.GoStmt:
		return n.Call.Fun
	case *ast.CallExpr:
		s, ok := n.Fun.(*ast.SelectorExpr)
		if !ok {
			return nil
		}
		switch {
		case s.Sel.Name == "AfterFunc" && len(n.Args) == 2,
			s.Sel.Name == "AddFunc" && len(n.Args) == 2:
			return n.Args[1]
		case s.Sel.Name == "SetBodyStreamWriter" && len(n.Args) == 1:
			return n.Args[0]
		case s.Sel.Name == "Go" && len(n.Args) == 1 && types.ExprString(s.X) != "recovery":
			return n.Args[0]
		}
	}
	return nil
}

// recovers reports whether body defers a recover of its own, before any path
// that could return without it.
func recovers(body *ast.BlockStmt) bool {
	at := slices.IndexFunc(body.List, func(s ast.Stmt) bool {
		d, ok := s.(*ast.DeferStmt)
		if !ok {
			return false
		}
		if f, ok := d.Call.Fun.(*ast.FuncLit); ok {
			return callsRecover(f.Body)
		}
		name := types.ExprString(d.Call.Fun)
		return name == "recovery.Log" || name == "recovery.Into" ||
			// Package recovery's own, and the ones that predate it.
			name == "Log"
	})
	return at >= 0 && !slices.ContainsFunc(body.List[:at], returns)
}

// returns reports whether s can leave the function it is in.
func returns(s ast.Stmt) (found bool) {
	ast.Inspect(s, func(n ast.Node) bool {
		switch n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ReturnStmt:
			found = true
		}
		return true
	})
	return found
}

func callsRecover(n ast.Node) (found bool) {
	ast.Inspect(n, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok && types.ExprString(c.Fun) == "recover" {
			found = true
		}
		return true
	})
	return found
}

// TestEveryGoroutineRecoversOrSaysWhyNot fails for a goroutine a panic in
// which would end the server without anybody having chosen that.
func TestEveryGoroutineRecoversOrSaysWhyNot(t *testing.T) {
	fset := token.NewFileSet()
	packages := map[string][]*ast.File{}
	root := filepath.Join("..", "..", "..")
	for _, dir := range []string{"internal", "addon"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				// Mocks, and the kits add-ons test with.
				if slices.Contains([]string{"mocks", "testdata", "addontest", "apitest", "servertest"}, d.Name()) {
					return fs.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(fset, p, nil, 0)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, filepath.Dir(p))
			packages[filepath.ToSlash(rel)] = append(packages[filepath.ToSlash(rel)], f)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	used := map[string]int{}
	total := 0
	for dir, files := range packages {
		decls := map[string][]*ast.FuncDecl{}
		for _, f := range files {
			for _, d := range f.Decls {
				if fn, ok := d.(*ast.FuncDecl); ok && fn.Body != nil {
					decls[fn.Name.Name] = append(decls[fn.Name.Name], fn)
				}
			}
		}
		// named is whether every function of that name here recovers.
		named := func(name string) bool {
			return len(decls[name]) > 0 && !slices.ContainsFunc(decls[name], func(fn *ast.FuncDecl) bool { return !recovers(fn.Body) })
		}
		for _, f := range files {
			for _, d := range f.Decls {
				fn, ok := d.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					run := started(n)
					if run == nil {
						return true
					}
					total++
					what := "func"
					switch run := run.(type) {
					case *ast.FuncLit:
						if recovers(run.Body) {
							return true
						}
					case *ast.SelectorExpr:
						what = types.ExprString(run)
						if named(run.Sel.Name) {
							return true
						}
					case *ast.Ident:
						what = run.Name
						if named(run.Name) {
							return true
						}
					default:
						what = types.ExprString(run)
					}
					key := dir + " " + fn.Name.Name + " " + what
					s, ok := sites[key]
					switch {
					case !ok:
						t.Errorf("%s: a panic here ends the server. Recover it (recovery.Go, or defer recovery.Log), or add %q to sites and say why not", fset.Position(n.Pos()), key)
					case slices.ContainsFunc(strings.Fields(s.via), func(f string) bool { return !named(f) }):
						t.Errorf("%q: one of %s recovers nothing", key, s.via)
					}
					used[key]++
					return true
				})
			}
		}
	}
	for key, s := range sites {
		if want := max(s.n, 1); used[key] != want {
			t.Errorf("sites: %q stands for %d goroutines here, not %d", key, used[key], want)
		}
	}
	if total < 60 {
		t.Fatalf("found %d goroutines: the search is broken", total)
	}
}
