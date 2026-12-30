// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/agentrq/agentrq/daemon/internal/pty"
	"github.com/agentrq/agentrq/daemon/wire"
)

// SessionEnv names a session to the program it runs. The ACP gateway passes it
// on when it connects, so the server ends that connection when agentrqd says
// that the session has: a killed gateway cannot say so itself.
const SessionEnv = "AGENTRQ_MACHINE_SESSION"

// State is where a session is in its life.
type State string

const (
	StateStarting State = "starting"
	StateRunning  State = "running"
	StateExited   State = "exited"
	StateKilled   State = "killed"
	StateFailed   State = "failed"
)

// Terminal reports whether a state is final. Anything else may still change.
func (s State) Terminal() bool {
	return s == StateExited || s == StateKilled || s == StateFailed
}

// Request is what the backend asks for.
//
// A kind and validated parameters. Never an argv, never an environment, never
// a working directory the daemon has not checked.
type Request struct {
	ID     uint64
	Kind   Kind
	Params Params
	// Dir is the workspace's folder on this machine.
	Dir string
	// MCPURL points the agent at its workspace. The credential is inside it.
	MCPURL string
	// CoreMCPURL adds the account-wide server, for the workspace the backend
	// judged to be the supervisor. Empty for every other workspace, and that
	// emptiness is the whole decision: this daemon does not work out which
	// workspace is which.
	CoreMCPURL string
	// ReuseMCPConfig says this session is being restored after the daemon
	// replaced itself, and its config is already in the folder.
	//
	// The note that survives a restart carries no MCP URL on purpose — the
	// credential is inside it — so a restored agent reads the file that was
	// written when it was first launched. If that file is not there, the
	// session fails with a reason rather than starting an agent that cannot
	// reach its workspace and looks merely broken.
	ReuseMCPConfig bool
	// Fork runs a workspace fork in a folder of its own, made from Fork.From;
	// Dir is ignored then. Nil for every other workspace.
	Fork *wire.ForkSpec
	// Progress shows the launch's notices as they happen, and what making a
	// fork's folder prints, before the agent has a terminal. Nil keeps the
	// notices for [Session.Notices] only.
	Progress Progress
	// Reserved is called once the session is held, when a stop can find it and
	// before anything slow. Not called for a start refused earlier.
	Reserved func()
	// Resume picks a restored claude-code session's conversation back up,
	// when there is one saved.
	Resume bool
	// Restored is an agent that was running before agentrqd restarted, and
	// the caps do not refuse it. A cap stops new agents, never running ones,
	// and the restores run before the server's limit arrives: checked, an
	// update would lose every agent past the built-in 8 and 16.
	Restored bool

	Cols uint16
	Rows uint16
}

// Session is one running agent.
type Session struct {
	ID   uint64
	Kind Kind
	// Dir is the workspace folder this session runs in. Kept so the machine
	// can report the free space on the filesystem that actually matters.
	Dir string
	// Params are the validated arguments this session was started with, kept
	// so it can be started again after the daemon replaces itself.
	//
	// The MCP URL is deliberately *not* kept: the credential is inside it, and
	// holding it for the life of a session so it could be written to a file
	// later would turn a short-lived, scoped token into a long-lived one. The
	// backend issues a fresh one when it asks for the session again.
	Params Params
	Cols   uint16
	Rows   uint16

	mu       sync.RWMutex
	state    State
	exitCode int
	err      error
	// notices are things the person launching this needs told: how a fork's
	// folder was made, a folder whose .mcp.json already named one of our
	// servers and was kept as it was, and the command the agent runs as.
	//
	// Kept on the session rather than only logged because the daemon's log is
	// on the machine and the person is not: these are put into the terminal
	// the moment it is being streamed, which is the one surface the panel
	// already shows. A notice never carries a URL, since one of them holds a
	// token.
	notices []string
	// progress is where a notice is also shown as it is added; nil for none.
	// Set when the session is made and never changed.
	progress Progress
	// cancelPrepare stops a fork's folder being made, for a kill that
	// arrives meanwhile.
	cancelPrepare context.CancelFunc
	// spawning is the program being started: a stop from then on may be too
	// late to prevent it. settled closes once Start has returned.
	spawning bool
	settled  chan struct{}
	// began is when Start took the session on.
	began time.Time
	// stopAsked marks a session somebody asked to stop: its end counts as a
	// kill. It is not one until the program has ended.
	stopAsked bool
	// endedAt is when this session reached a terminal state, and is zero
	// until it does. Kept so a finished session can be dropped once nobody
	// is going to ask about it.
	endedAt time.Time
	// handedOver marks a session stopped by [Supervisor.HandOver], to be
	// started again by the next daemon. Its end is not news to the backend.
	handedOver bool

	// ended closes once the session has reached a terminal state *and* that
	// state has been recorded.
	//
	// Waiting on the pseudo-terminal is not enough, and that difference is the
	// whole reason this exists: two goroutines wake on the same exit, and a
	// reader that only waited for the process would race the writer that
	// records what happened — and report a dead session as running.
	ended chan struct{}

	tty pty.Session
}

// Starter opens a pseudo-terminal. Injected so the supervisor is testable
// without one; the real implementation is pty.Start.
type Starter func(ctx context.Context, spec pty.Spec) (pty.Session, error)

// Errors from supervising sessions.
var (
	ErrAtCapacity    = errors.New("supervisor: too many sessions running")
	ErrNoSuchSession = errors.New("supervisor: no such session")
	ErrAlreadyExists = errors.New("supervisor: session already exists")
	// ErrNoMCPConfig means a restored session's folder no longer has the
	// config it was going to read. Relaunching it from the panel writes a
	// fresh one; this cannot, because it has no credential to write.
	ErrNoMCPConfig = errors.New("supervisor: the config a restored session needs is not there")
	// ErrStoppedWhileStarting means a kill arrived while a fork's folder was
	// still being made, so the agent was never started.
	ErrStoppedWhileStarting = errors.New("supervisor: the session was stopped before it started")
	// ErrRestarting refuses what a restart under way can no longer take in: a
	// start, a second restart, or a stop once its note is closed.
	ErrRestarting = errors.New("agentrqd is restarting; try again in a moment")
	// ErrStarting refuses a restart while an agent is starting.
	ErrStarting = errors.New("an agent is just starting; try again in a moment")
	// ErrStillRunning means a stop did not end the program. The session stays.
	ErrStillRunning = errors.New("the agent is still running")

	errDidNotEnd = errors.New("it did not end when killed")
)

// KillGrace is how long a process gets to leave politely, and then how long a
// kill is given to end it.
//
// Long enough for an agent to finish writing a file it had open; short enough
// that a person killing a runaway session sees something happen.
const KillGrace = 5 * time.Second

// FinishedRetention is how long a finished session can still be asked about.
//
// It stays in the map after it exits so that "what happened to it" has an
// answer — but nothing in the daemon calls Forget, so without a window the
// map is where every session a machine has ever run accumulates for the life
// of the process. Long enough to cover the exit report and a viewer still
// looking at the terminal it happened in.
const FinishedRetention = 5 * time.Minute

// Supervisor owns every session on this machine.
type Supervisor struct {
	start Starter
	// killGrace is [KillGrace], or a test's shorter one; zero means KillGrace.
	killGrace time.Duration

	// Log is where this reports what it decided but was not asked about —
	// notably a folder whose .mcp.json already named a server, which is left
	// as it was. A field rather than a constructor argument because every
	// caller but one is a test that does not care, and nil is the daemon's
	// default logger.
	Log *slog.Logger

	// caps hold one account and the box; see [Caps].
	//
	// The machine cap is the one that protects anything. CPU and memory are
	// physical and shared, and two accounts that cannot see each other will
	// otherwise exhaust a machine neither believes it is overloading.
	caps Caps
	// serverLimits are the limits each profile's server sent, under mu.
	serverLimits map[string]int

	// Home is the user's home folder, for ~; empty means os.UserHomeDir.
	Home string
	// ForksDir is the folder forks' folders are made in; empty means
	// <Home>/.agentrq/forks. Making and removing a fork's folder both read
	// it, so the two agree; a fork made before it changed stays where it is.
	ForksDir string
	// RemoveDir deletes a fork's folder; nil is [RemoveForkDir]. A field so
	// a test can hold a removal open.
	RemoveDir func(forks, forkID string) error
	// PrepareDir makes a fork's folder; nil is [PrepareForkDir]. A field for
	// the same reason.
	PrepareDir func(ctx context.Context, forks, from, forkID string, out Progress) (dir string, err error)
	// ClaudeDir is where claude-code keeps its conversations; empty means
	// $CLAUDE_CONFIG_DIR, or ~/.claude.
	ClaudeDir string

	// finishedRetention is how long a finished session stays answerable.
	// A field rather than a constant so a test need not wait out the window.
	finishedRetention time.Duration

	mu       sync.Mutex
	sessions map[uint64]*Session
	profiles map[uint64]string // session id → profile
	// returning are the sessions a handover stopped and a restart will start
	// again, with their profiles. [Supervisor.Running] still names them, or a
	// heartbeat between the stop and the restart would have the backend
	// delete their rows.
	returning map[uint64]string
	// The restart under way: restarting from its claim until it is given up,
	// sealed once its note takes no more stops, and then run once it is given
	// up. restoring is when each link now starting agents again began, and
	// dropped the agents somebody stopped that a restart meant to start again.
	restarting, sealed bool
	then               []func()
	restoring          map[*time.Time]bool
	dropped            map[profileSession]bool
	// startLimit is how long a start may hold restarts back; zero is
	// startLimit's default. Set by tests.
	startLimit time.Duration
}

// New makes a supervisor with both caps set, as flags would.
func New(start Starter, perProfile, wholeMachine int) *Supervisor {
	return NewWithCaps(start, Caps{
		PerProfile: Cap{Limit: perProfile, From: wire.CapFromFlag},
		PerMachine: &Cap{Limit: wholeMachine, From: wire.CapFromFlag},
	})
}

// NewWithCaps makes a supervisor.
func NewWithCaps(start Starter, caps Caps) *Supervisor {
	return &Supervisor{
		start:             start,
		caps:              caps,
		serverLimits:      map[string]int{},
		finishedRetention: FinishedRetention,
		sessions:          map[uint64]*Session{},
		profiles:          map[uint64]string{},
		returning:         map[uint64]string{},
		restoring:         map[*time.Time]bool{},
		dropped:           map[profileSession]bool{},
	}
}

// log is the supervisor's logger, or the daemon's default one.
func (s *Supervisor) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// home is the user's home folder.
func (s *Supervisor) home() (string, error) {
	if s.Home != "" {
		return s.Home, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("supervisor: no home folder for the fork: %w", err)
	}
	return home, nil
}

// forks is the folder forks' folders are made in.
func (s *Supervisor) forks() (string, error) {
	if s.ForksDir != "" {
		return s.ForksDir, nil
	}
	home, err := s.home()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".agentrq", "forks"), nil
}

// workspaceDir decides whether a folder is one this daemon will write into,
// and returns the path it will use.
//
// Checked here rather than left to the pty layer because by the time the
// process starts, three files have already been written into that folder. The
// backend names it, so this is the boundary where a name becomes a path:
//
//   - Absolute only. A relative path resolves against the daemon's own
//     working directory, so "projects/app" would put a workspace's config
//     next to the daemon rather than in the folder somebody chose, and never
//     say so. It is refused rather than resolved, because guessing which of
//     the two was meant is exactly the kind of guess that goes unnoticed.
//   - Cleaned, so one folder has one spelling however the path was typed.
//   - No "..", even as part of a name: every file written below is joined
//     onto this path, and refusing it here bounds them all.
//   - It has to exist and be a directory by now: [Supervisor.prepareDir] has
//     already made a missing one, and expanded a leading ~.
//
// The pty layer checks the folder too, and still should: it is the one that
// has to be right about the directory the process actually starts in.
func workspaceDir(dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", fmt.Errorf("%w: dir", ErrMissingParam)
	}
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("%w: dir=%q is not an absolute path", ErrBadParameter, dir)
	}
	clean := filepath.Clean(dir)
	if err := refuseDotDot(clean); err != nil {
		return "", err
	}

	info, err := os.Stat(clean)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("%w: %s", pty.ErrDirMissing, clean)
	}
	if err != nil {
		return "", fmt.Errorf("supervisor: working directory %s: %w", clean, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%w: %s", pty.ErrDirNotDir, clean)
	}
	return clean, nil
}

// refuseDotDot refuses a folder whose path holds "..", even inside a name. A
// clean absolute path cannot climb with one, but every function that joins a
// file onto a folder the server named checks for itself, so none of them
// depends on its caller having cleaned the path first.
func refuseDotDot(dir string) error {
	if strings.Contains(dir, "..") {
		return fmt.Errorf("%w: dir=%q contains \"..\"", ErrBadParameter, dir)
	}
	return nil
}

// Start launches an agent.
//
// The order matters and is deliberate: resolve the command, check the caps,
// write the MCP config, then spawn. Everything that can be refused is refused
// before a process exists, so a rejected request leaves nothing behind.
func (s *Supervisor) Start(ctx context.Context, profile string, req Request) (*Session, error) {
	req.Params.Profile = profile
	// An agent with a kept key starts with it in its environment, signed in
	// with that key's method unless the start names another.
	var keyEnv []string
	if req.Kind == KindACPGateway {
		var method string
		if keyEnv, method = keySignIn(profile, req.Params.Agent); req.Params.AuthMethod == "" {
			req.Params.AuthMethod = method
		}
	}
	cmd, err := Resolve(req.Kind, req.Params)
	if err != nil {
		return nil, err
	}
	// A fork's folder is made after the reservation below, not before: it can
	// take a minute, and a kill that arrives meanwhile has to find the session.
	var forks string
	if req.Fork != nil {
		if forks, err = s.forks(); err != nil {
			return nil, err
		}
		from, err := s.prepareDir(req.Fork.From)
		if err != nil {
			return nil, err
		}
		fork := *req.Fork
		fork.From = from
		req.Fork = &fork
	} else {
		if req.Dir, err = s.prepareDir(req.Dir); err != nil {
			return nil, err
		}
		dir, err := workspaceDir(req.Dir)
		if err != nil {
			return nil, err
		}
		req.Dir = dir
	}

	s.mu.Lock()
	if s.restarting {
		s.mu.Unlock()
		return nil, ErrRestarting
	}
	if !req.Restored {
		delete(s.dropped, profileSession{profile, req.ID}) // another launch of an id is another agent
	} else if s.dropped[profileSession{profile, req.ID}] {
		s.mu.Unlock()
		return nil, ErrStoppedWhileStarting
	}
	s.pruneFinishedLocked(time.Now())
	if _, taken := s.sessions[req.ID]; taken {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w: %d", ErrAlreadyExists, req.ID)
	}
	// Another profile's session coming back after a handover keeps its id.
	if owner, back := s.returning[req.ID]; back && owner != profile {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w: %d", ErrAlreadyExists, req.ID)
	}
	// A login is no agent: it never counts against the cap on agents.
	if !req.Restored && req.Kind != KindACPLogin {
		if err := s.checkCapacityLocked(profile); err != nil {
			s.mu.Unlock()
			return nil, err
		}
	}
	// Reserved before the slow work below, so two concurrent starts cannot
	// both pass the capacity check.
	//
	// The folder outlives the socket that asked for it, as the agent does.
	prepCtx, cancelPrepare := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelPrepare()
	sess := &Session{
		ID: req.ID, Kind: req.Kind, Dir: req.Dir,
		Params: req.Params, Cols: req.Cols, Rows: req.Rows,
		state: StateStarting, ended: make(chan struct{}), settled: make(chan struct{}),
		progress: req.Progress, cancelPrepare: cancelPrepare, began: time.Now(),
	}
	s.sessions[req.ID] = sess
	s.profiles[req.ID] = profile
	delete(s.returning, req.ID)
	s.mu.Unlock()
	defer close(sess.settled)

	// From here, any failure has to release the reservation.
	release := func() {
		s.mu.Lock()
		delete(s.sessions, req.ID)
		delete(s.profiles, req.ID)
		s.mu.Unlock()
	}

	if req.Reserved != nil {
		req.Reserved()
	}

	// A configured gateway can bring its own runtime; only npx needs Node on
	// the launch PATH. Checked before anything is written, so a fork is
	// checked in its parent's folder: refused later, it would leave a checkout
	// the server never heard of. A restored agent has passed already, and is
	// started on the link's frame loop, which must not wait for this.
	env := gitEnv()
	if cmd.Argv[0] == gatewayNpx[0] && !req.Restored {
		dir := req.Dir
		if req.Fork != nil {
			dir = req.Fork.From
		}
		if err := checkGatewayNode(prepCtx, dir, env); err != nil {
			release()
			return nil, err
		}
	}

	if req.Fork != nil {
		prepare := s.PrepareDir
		if prepare == nil {
			prepare = PrepareForkDir
		}
		dir, err := prepare(prepCtx, forks, req.Fork.From, req.Fork.ID, launchProgress{sess})
		if err == nil {
			dir, err = workspaceDir(dir)
		}
		// Asked first: the kill cancels the checkout, and the git it kills
		// fails, which would otherwise be reported as the reason.
		if state, _, _ := sess.State(); state == StateKilled {
			release()
			return nil, ErrStoppedWhileStarting
		}
		if err != nil {
			release()
			return nil, err
		}
		s.mu.Lock()
		sess.Dir = dir
		s.mu.Unlock()
		req.Dir = dir
	}

	// A login waits on a person's code; one left behind, by a closed tab, is
	// stopped once no sign-in page would still take its code.
	if req.Kind == KindACPLogin {
		go func(deadline <-chan time.Time) {
			select {
			case <-sess.ended:
			case <-deadline:
				_ = s.Kill(sess.ID)
			}
		}(time.After(loginDeadline))
	}

	servers := []MCPEntry{{Name: req.Params.ServerName, URL: req.MCPURL}}
	if req.CoreMCPURL != "" {
		servers = append(servers, MCPEntry{Name: wire.CoreMCPServerName, URL: req.CoreMCPURL})
	}

	if cmd.NeedsMCPConfig {
		switch {
		case req.ReuseMCPConfig:
			if !HasMCPConfig(req.Dir, req.Params.ServerName) {
				release()
				return nil, fmt.Errorf("%w: %s has no %s entry for %q", ErrNoMCPConfig,
					req.Dir, MCPConfigName, req.Params.ServerName)
			}
		default:
			// Excluded before it is written, never after. A folder that is a
			// git checkout would otherwise hold a file with a live token in it
			// for as long as it takes to get to the next line — and a commit
			// made in that window cannot be unmade once it is pushed.
			//
			// This file only. The permissions file written below carries no
			// credential, and whether it is checked in is the repository's
			// decision.
			if _, err := EnsureGitIgnored(req.Dir, MCPConfigName); err != nil {
				release()
				return nil, err
			}
			var path string
			var replaced []string
			var hidden bool
			var err error
			if req.Fork != nil {
				// Before the token is written too, for the same reason: a
				// repository that commits its .mcp.json tracks the file, and
				// no .gitignore keeps a tracked file's change out of a commit.
				hidden, err = KeepOutOfCommits(req.Dir, MCPConfigName)
			}
			if err == nil {
				path, replaced, err = WriteMCPConfig(req.Dir, servers...)
			}
			if err != nil {
				release()
				return nil, err
			}
			if len(replaced) > 0 {
				// Said out loud rather than done quietly: the folder pointed
				// the agent somewhere else, and somebody may have meant it.
				//
				// Both places on purpose. The log is for whoever is on the
				// machine; the notice reaches the person who pressed the
				// button, who can see only the terminal.
				notice := fmt.Sprintf("%s named %s for another workspace or server — replaced, so the agent connects as this workspace.",
					MCPConfigName, strings.Join(replaced, " and "))
				if req.Fork != nil {
					notice = fmt.Sprintf("%s named %s for another workspace or server — replaced in this fork's folder, so the agent connects as this fork.",
						MCPConfigName, strings.Join(replaced, " and "))
				}
				if hidden {
					notice += " git leaves the change out of this fork's commits."
				}
				s.log().Info("replaced the MCP servers this folder pointed elsewhere",
					"session", req.ID, "file", path, "servers", strings.Join(replaced, ", "))
				sess.addNotice(notice)
			}
		}
	}

	// The permissions file is written for a fresh launch only. A restored
	// session's folder already has the one written when it was first launched,
	// and it holds no credential to go stale — unlike the MCP config, there is
	// nothing here a restart could invalidate.
	if cmd.NeedsClaudeSettings && !req.ReuseMCPConfig {
		names := make([]string, 0, len(servers))
		for _, srv := range servers {
			names = append(names, srv.Name)
		}
		if _, err := WriteClaudeSettings(req.Dir, names...); err != nil {
			release()
			return nil, err
		}
	}

	// Claude Code asks about a folder in the terminal; a gateway's agent cannot.
	if req.Kind == KindACPGateway {
		if req.Fork != nil {
			// The parent's first: it may never have been started itself.
			s.trustOwnFolder(sess, req.Fork.From, req.Params.Agent)
			s.passOnTrust(sess, req.Fork, forks)
		} else {
			s.trustOwnFolder(sess, req.Dir, req.Params.Agent)
		}
	}

	// The agent outlives the request that asked for it, so the context that
	// asked must not own it.
	//
	// `ctx` here is the daemon's *connection* to the backend, cancelled every
	// time that socket drops — a backend deploy, a network blink, a machine
	// disabled and re-enabled. The pty layer binds the process to the context
	// it is given, so passing this one straight through meant every agent on
	// the machine was killed whenever the daemon reconnected, which is the
	// opposite of what reconnecting is for. Measured, not theorised: an agent
	// started from the panel died the moment its daemon's socket was closed,
	// while the daemon itself carried on retrying.
	//
	// WithoutCancel rather than Background so anything carried in the context
	// — a logger, a trace — survives; only the cancellation is dropped. What
	// ends a session is Kill, the process itself, or StopAll at shutdown.
	argv := slices.Concat(cmd.Argv, s.conversationArgs(req))
	// The command itself, last, so the terminal says what is about to run in
	// it. No argument carries a credential: the token is in the MCP config.
	sess.addNotice(CommandLine(req.Dir, argv))
	// npx may be on the login shell's PATH only: it is looked up there.
	// The kept key last, so it wins over one the daemon was started with.
	env = append(env, keyEnv...)
	env = append(env, fmt.Sprintf("%s=%d", SessionEnv, req.ID))
	sess.mu.Lock()
	stopped := sess.state == StateKilled
	sess.spawning = !stopped
	sess.mu.Unlock()
	if stopped {
		release()
		return nil, ErrStoppedWhileStarting
	}
	tty, err := s.start(context.WithoutCancel(ctx), pty.Spec{
		Argv: slices.Concat([]string{commandIn(env, argv[0])}, argv[1:]),
		Dir:  req.Dir,
		Env:  env,
		Cols: req.Cols,
		Rows: req.Rows,
	})
	if err != nil {
		release()
		return nil, err
	}

	sess.mu.Lock()
	sess.tty = tty
	// Stopped while it was being spawned, when there was no program to end.
	asked := sess.state == StateKilled
	sess.state = StateRunning
	sess.mu.Unlock()

	go s.reap(sess)
	// One that will not go is kept as running, like any other.
	if asked && s.Kill(req.ID) == nil {
		release()
		return nil, ErrStoppedWhileStarting
	}
	return sess, nil
}

// checkCapacityLocked refuses a start that would exceed either cap.
//
// Only live sessions count, and that is the whole point of the loop. A
// finished session stays in the map so its exit can still be reported, and
// counting those meant every agent a machine had ever run held a slot until
// the daemon restarted: four that had exited, and the next launch was refused
// as "4 running". Running, Live and Dirs already skip them for the same reason.
func (s *Supervisor) checkCapacityLocked(profile string) error {
	machine, forProfile := 0, 0
	for id, sess := range s.sessions {
		// A login is no agent, and holds no agent's slot.
		if state, _, _ := sess.State(); state.Terminal() || sess.Kind == KindACPLogin {
			continue
		}
		machine++
		if s.profiles[id] == profile {
			forProfile++
		}
	}
	// The limit is named as well as the count. The reason reaches a person, in
	// a toast that is the only place they will see it, and "8 running" without
	// "the limit is 8" reads as a fact rather than as something to act on.
	if whole := s.machineCapLocked().Limit; whole > 0 && machine >= whole {
		return fmt.Errorf("%w: %d already running on this machine, and the limit is %d",
			ErrAtCapacity, machine, whole)
	}
	if own := s.profileCapLocked(profile).Limit; own > 0 && forProfile >= own {
		return fmt.Errorf("%w: %d already running for profile %q, and the limit is %d",
			ErrAtCapacity, forProfile, profile, own)
	}
	return nil
}

// pruneFinishedLocked drops finished sessions nobody is going to ask about.
func (s *Supervisor) pruneFinishedLocked(now time.Time) {
	cutoff := now.Add(-s.finishedRetention)
	for id, sess := range s.sessions {
		if sess.finishedBefore(cutoff) {
			delete(s.sessions, id)
			delete(s.profiles, id)
		}
	}
}

// finishedBefore reports whether this session ended before t. A session that
// has not ended is never before anything.
func (sess *Session) finishedBefore(t time.Time) bool {
	sess.mu.RLock()
	defer sess.mu.RUnlock()
	return !sess.endedAt.IsZero() && sess.endedAt.Before(t)
}

// reap waits for a session to end and records how.
//
// The session stays in the map after it exits, for FinishedRetention. A caller
// asking about a session that has just died should be told it died and with
// what code, not that it never existed — "no such session" for something
// somebody was watching a moment ago is a confusing answer.
func (s *Supervisor) reap(sess *Session) {
	code, err := sess.tty.Wait()

	sess.mu.Lock()
	if sess.stopAsked {
		// The exit a stop caused is the consequence, not news.
		sess.state = StateKilled
	} else {
		sess.exitCode = code
		sess.err = err
		if err != nil {
			sess.state = StateFailed
		} else {
			sess.state = StateExited
		}
	}
	sess.endedAt = time.Now()
	sess.mu.Unlock()

	// Announced only now, with the state written. Anyone waiting on the end of
	// this session sees the answer rather than racing for it.
	close(sess.ended)
}

// startLimit is past what any start should take, a fork's checkout included.
// One still going after it no longer holds restarts back.
var startLimit = checkoutTimeout + 5*time.Minute

type profileSession struct {
	profile string
	id      uint64
}

// inMotion reports whether Start has yet to return for a session, and for how
// long.
func (sess *Session) inMotion() (bool, time.Duration) {
	return !closed(sess.settled), time.Since(sess.began)
}

// BeginRestart claims the daemon's one restart, which takes in only agents
// that are standing still: none starting or being started again, on any
// profile. done gives the claim up when the restart did not happen.
func (s *Supervisor) BeginRestart() (done func(), err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.restarting {
		return nil, ErrRestarting
	}
	limit := cmp.Or(s.startLimit, startLimit)
	for since := range s.restoring {
		if time.Since(*since) < limit {
			return nil, ErrStarting
		}
	}
	for _, sess := range s.sessions {
		if moving, since := sess.inMotion(); moving && since < limit {
			return nil, ErrStarting
		}
	}
	s.restarting = true
	return func() {
		s.mu.Lock()
		then := s.then
		s.restarting, s.sealed, s.then = false, false, nil
		s.mu.Unlock()
		for _, f := range then {
			go f()
		}
	}, nil
}

// AfterRestart runs f once the restart under way is given up, or now with none
// under way. One that happens takes f with it.
func (s *Supervisor) AfterRestart(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.restarting {
		go f()
		return
	}
	s.then = append(s.then, f)
}

// RestoringUnlessRestarting is Restoring, refused while a restart is claimed:
// its note is made of what waits to be started.
func (s *Supervisor) RestoringUnlessRestarting() (done func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.restarting {
		return nil, false
	}
	return s.restoringLocked(), true
}

// Restoring marks that agents are being started again, until done.
func (s *Supervisor) Restoring() (done func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.restoringLocked()
}

func (s *Supervisor) restoringLocked() (done func()) {
	since := new(time.Time)
	*since = time.Now()
	s.restoring[since] = true
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.restoring, since)
	}
}

// Drop records that somebody stopped a profile's session, so that no restart
// starts it again. It answers [ErrRestarting] once the restart under way has
// closed its note, when the stop can no longer be kept.
func (s *Supervisor) Drop(profile string, id uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	owner, back := s.returning[id]
	sess, held := s.sessions[id]
	if held && s.profiles[id] == profile {
		sess.mu.Lock()
		defer sess.mu.Unlock()
		if sess.handedOver {
			owner, back = profile, true
		}
	}
	if (back && owner != profile) || (!back && (!held || s.profiles[id] != profile)) {
		return nil // nothing of this profile's
	}
	if s.sealed {
		return ErrRestarting
	}
	if held {
		// Said here, under the same lock: a hand-over that begins before the
		// kill does must leave this one out.
		sess.handedOver = false
		if !sess.state.Terminal() {
			sess.stopAsked = true
		}
	}
	if back {
		delete(s.returning, id)
		s.dropped[profileSession{profile, id}] = true
	}
	return nil
}

// Dropped reports whether somebody stopped a session a restart meant to start
// again.
func (s *Supervisor) Dropped(profile string, id uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dropped[profileSession{profile, id}]
}

// Seal closes the restart's note to stops: one made from now on is refused.
func (s *Supervisor) Seal() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sealed = true
}

// Unstarted are the sessions named to come back that nothing has started yet.
func (s *Supervisor) Unstarted() []uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []uint64
	for id := range s.returning {
		if _, held := s.sessions[id]; !held {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// Kill ends a session, and returns only once its program has ended or with
// [ErrStillRunning] and why.
//
// The program is asked first, by a hang-up to its process group, and killed
// after [KillGrace]. The terminal is closed only once it has gone: until then
// the session stays listed, watched and able to be typed into, because closing
// the terminal of a program that stays leaves it running out of everyone's
// reach.
func (s *Supervisor) Kill(id uint64) error {
	return s.kill(id, cmp.Or(s.killGrace, KillGrace))
}

func (s *Supervisor) kill(id uint64, grace time.Duration) error {
	s.mu.Lock()
	sess, ok := s.sessions[id]
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("%w: %d", ErrNoSuchSession, id)
	}

	sess.mu.Lock()
	// One still being spawned is not gone, though an earlier stop has marked it:
	// its program may yet appear, and stay.
	spawningStill := sess.spawning && sess.tty == nil && !closed(sess.settled)
	if sess.state.Terminal() && !spawningStill {
		sess.mu.Unlock()
		return nil // already gone; killing it again is not an error
	}
	tty := sess.tty
	sess.stopAsked = true
	if tty == nil {
		// No program yet: [Supervisor.Start] sees this and keeps none.
		sess.state = StateKilled
	}
	cancelPrepare, spawning := sess.cancelPrepare, sess.spawning
	sess.mu.Unlock()

	if cancelPrepare != nil {
		cancelPrepare()
	}
	if tty == nil && !spawning {
		return nil // and none will be started
	}
	if tty == nil {
		// One being spawned may still appear, and not go: the answer waits
		// for what Start makes of it.
		select {
		case <-sess.settled:
		case <-time.After(grace):
			return fmt.Errorf("%w: it is still starting", ErrStillRunning)
		}
		sess.mu.RLock()
		tty, state := sess.tty, sess.state
		sess.mu.RUnlock()
		if tty == nil || state.Terminal() {
			return nil
		}
		return s.kill(id, grace)
	}

	asked := tty.Terminate(false)
	// A refused hang-up ends nothing, so there is nothing to wait for.
	if asked != nil || !sess.endsWithin(grace) {
		forced := tty.Terminate(true)
		if !sess.endsWithin(grace) {
			return fmt.Errorf("%w: %w", ErrStillRunning, cmp.Or(forced, asked, errDidNotEnd))
		}
	}
	// What it started and left behind goes too, then the terminal. Neither
	// failing makes the stop a failure: the program has ended.
	_ = tty.Terminate(true)
	_ = tty.Close()
	return nil
}

// closed reports whether c is.
func closed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

func (sess *Session) endsWithin(d time.Duration) bool {
	select {
	case <-sess.ended:
		return true
	case <-time.After(d):
		return false
	}
}

// killAll stops sessions side by side within about wait, and answers with why
// for each it could not stop.
func (s *Supervisor) killAll(ctx context.Context, live []*Session, wait time.Duration) map[uint64]error {
	type result struct {
		id  uint64
		err error
	}
	results := make(chan result, len(live))
	failed := make(map[uint64]error, len(live))
	for _, sess := range live {
		failed[sess.ID] = ErrStillRunning
		// Half the wait to leave when asked, half to be killed.
		go func() { results <- result{sess.ID, s.kill(sess.ID, wait/2)} }()
	}
	for range live {
		select {
		case r := <-results:
			if r.err == nil || errors.Is(r.err, ErrNoSuchSession) {
				delete(failed, r.id)
			} else {
				failed[r.id] = r.err
			}
		case <-ctx.Done():
			return failed
		}
	}
	return failed
}

// Get returns a session, running or finished.
func (s *Supervisor) Get(id uint64) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[id]
	if !ok {
		return nil, fmt.Errorf("%w: %d", ErrNoSuchSession, id)
	}
	return sess, nil
}

// Forget drops a finished session from the map.
//
// Only a finished one: forgetting a running session would leave a process
// nothing is watching and nothing can kill.
func (s *Supervisor) Forget(id uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[id]
	if !ok {
		return fmt.Errorf("%w: %d", ErrNoSuchSession, id)
	}
	sess.mu.RLock()
	terminal := sess.state.Terminal()
	sess.mu.RUnlock()
	if !terminal {
		return fmt.Errorf("supervisor: session %d is still running", id)
	}
	delete(s.sessions, id)
	delete(s.profiles, id)
	return nil
}

// Count is how many sessions exist, finished ones included.
func (s *Supervisor) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

// Running lists one profile's sessions that are still alive.
//
// Finished ones are excluded on purpose: this answers "what is this daemon
// actually supervising", which is what a reconnecting backend needs in order
// to correct rows it believes are running.
//
// Only the profile's own: every profile reports to its own server, perhaps of
// another account, which has no business learning another profile's agents.
func (s *Supervisor) Running(profile string) []uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]uint64, 0, len(s.sessions)+len(s.returning))
	for id, sess := range s.sessions {
		if s.profiles[id] != profile {
			continue
		}
		if state, _, _ := sess.State(); !state.Terminal() {
			ids = append(ids, id)
		}
	}
	for id, p := range s.returning {
		if p != profile {
			continue
		}
		if sess, ok := s.sessions[id]; ok {
			if state, _, _ := sess.State(); !state.Terminal() {
				continue // a process that outlived the wait, listed above
			}
		}
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// Owns reports whether a session belongs to profile. A session it does not
// know is nobody's.
func (s *Supervisor) Owns(profile string, id uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sessions[id]; !ok {
		return false
	}
	return s.profiles[id] == profile
}

// Ended closes once the session has finished and its outcome is recorded.
func (sess *Session) Ended() <-chan struct{} { return sess.ended }

// StopAll ends every running session and waits for them to go.
//
// Called when the daemon is shutting down. Leaving them is not an option, and
// the reason is not that they would keep running — closing a pseudo-terminal
// hangs up on its foreground process group, so most of them die anyway. The
// reason is that "most" and "anyway" are not a design: a process that ignores
// SIGHUP, or a grandchild in its own process group, survives. And a surviving
// agent cannot be reached by anything afterwards — nothing lists it, nothing
// can stop it, and the next daemon does not adopt it. It starts believing
// nothing is running, says so, and the row disappears while the process keeps
// working against the workspace with the credential still in its folder.
//
// An agent nobody can see and nobody can stop is the outcome this design
// exists to prevent, so shutdown stops them on purpose rather than hoping.
//
// Bounded, because a shutdown that waits for ever is a machine somebody has to
// go and find. It answers with those it stopped; whatever has not gone by then
// is left to the hang-up that follows when this process exits.
func (s *Supervisor) StopAll(ctx context.Context, wait time.Duration) []uint64 {
	live := s.Live()
	failed := s.killAll(ctx, live, wait)
	stopped := make([]uint64, 0, len(live))
	for _, sess := range live {
		if err, still := failed[sess.ID]; still {
			s.log().Warn("an agent could not be stopped and may go on running", "session", sess.ID, "dir", sess.Dir, "error", err)
			continue
		}
		stopped = append(stopped, sess.ID)
	}
	return stopped
}

// HandOver stops every running session for a restart that will start them
// again, and returns them.
//
// Unlike [Supervisor.StopAll] their ends are not reported, and [Running] keeps
// naming them until they are started again or [Supervisor.Abandon] gives up:
// the backend deletes the row of a session that ends, and a restored agent
// with no row is one nothing can list or stop. Finished, they are dropped from
// the map so the same ids can be started again.
//
// A login is stopped too, but it is not coming back: its end is reported as
// any other's, or the dialog waiting on it is never told. Nor is one somebody
// had already asked to stop.
//
// A session that could not be stopped is answered with why, keeps its row and
// its terminal, and must not be started again.
func (s *Supervisor) HandOver(ctx context.Context, wait time.Duration) ([]*Session, map[uint64]error) {
	var live []*Session
	for _, sess := range s.Live() {
		// Only one past every limit is still starting here: it is stopped, and
		// there is nothing to start it again from.
		if moving, _ := sess.inMotion(); moving {
			s.log().Warn("an agent that never finished starting is not started again", "session", sess.ID)
			go func() { _ = s.kill(sess.ID, wait) }()
			continue
		}
		live = append(live, sess)
	}
	s.mu.Lock()
	asked := make(map[uint64]bool, len(live))
	for _, sess := range live {
		sess.mu.Lock()
		asked[sess.ID] = sess.stopAsked
		// One that ended by itself meanwhile has had its end reported.
		back := sess.Kind != KindACPLogin && !sess.stopAsked && !sess.state.Terminal()
		sess.handedOver = back
		sess.mu.Unlock()
		if back {
			s.returning[sess.ID] = s.profiles[sess.ID]
		}
	}
	s.mu.Unlock()

	failed := s.killAll(ctx, live, wait)

	stuck := map[uint64]error{}
	s.mu.Lock()
	for _, sess := range live {
		// Ended, not asked: dropping a process that is still there would
		// leave it unlisted.
		select {
		case <-sess.Ended():
			delete(s.sessions, sess.ID)
			delete(s.profiles, sess.ID)
			continue
		default:
		}
		if err, still := failed[sess.ID]; still {
			sess.mu.Lock()
			// The hand-over's own stop is no person's: a later end is
			// reported as what it was.
			sess.handedOver, sess.stopAsked = false, asked[sess.ID] || s.dropped[profileSession{s.profiles[sess.ID], sess.ID}]
			sess.mu.Unlock()
			delete(s.returning, sess.ID)
			stuck[sess.ID] = err
		}
	}
	s.mu.Unlock()
	return live, stuck
}

// Expect names a profile's sessions a previous daemon handed over, from its
// note, until they are started again: the profile's first hello must list
// them or the backend deletes the rows they come back to.
func (s *Supervisor) Expect(profile string, ids ...uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		s.returning[id] = profile
	}
}

// Abandon stops naming sessions that are not coming back — the ones given,
// or with none given all of them.
func (s *Supervisor) Abandon(ids ...uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(ids) == 0 {
		clear(s.returning)
		return
	}
	for _, id := range ids {
		delete(s.returning, id)
	}
}

// HandedOver reports whether this session was stopped to be started again.
func (sess *Session) HandedOver() bool {
	sess.mu.RLock()
	defer sess.mu.RUnlock()
	return sess.handedOver
}

// Live lists the sessions still running, with what they were started with.
//
// Used to write the note that survives a restart. It carries intent — kind,
// folder, arguments — and nothing about the state of the terminal, because
// none of that survives a new process anyway.
func (s *Supervisor) Live() []*Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Session, 0, len(s.sessions))
	for _, sess := range s.sessions {
		if state, _, _ := sess.State(); !state.Terminal() {
			out = append(out, sess)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Profile is the profile a session belongs to.
func (s *Supervisor) Profile(id uint64) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.profiles[id]
}

// Dirs are the working directories of the sessions still running.
//
// Used to decide which filesystems are worth reporting: the mount a workspace
// sits on is the one that fills up, and it is not always the root one.
func (s *Supervisor) Dirs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	out := make([]string, 0, len(s.sessions))
	for _, sess := range s.sessions {
		if state, _, _ := sess.State(); state.Terminal() {
			continue
		}
		if sess.Dir == "" || seen[sess.Dir] {
			continue
		}
		seen[sess.Dir] = true
		out = append(out, sess.Dir)
	}
	sort.Strings(out)
	return out
}

// State reports a session's current state and exit code.
func (sess *Session) State() (State, int, error) {
	sess.mu.RLock()
	defer sess.mu.RUnlock()
	return sess.state, sess.exitCode, sess.err
}

// PTY is the terminal, for the streaming layer to read and write.
func (sess *Session) PTY() pty.Session {
	sess.mu.RLock()
	defer sess.mu.RUnlock()
	return sess.tty
}

// addNotice records something the person needs told about this launch.
func (sess *Session) addNotice(text string) {
	sess.mu.Lock()
	sess.notices = append(sess.notices, text)
	sess.mu.Unlock()
	if sess.progress != nil {
		sess.progress.Notice(text)
	}
}

// launchProgress is what a fork's folder is made with: its steps are the
// session's notices, and what git prints goes wherever the launch is watched.
type launchProgress struct{ sess *Session }

func (p launchProgress) Notice(text string) { p.sess.addNotice(text) }

func (p launchProgress) Write(b []byte) (int, error) {
	if p.sess.progress == nil {
		return len(b), nil
	}
	return p.sess.progress.Write(b)
}

// Notices are what the launch did and decided, for the streaming layer to put at the top of the terminal.
//
// The terminal rather than the log, because the log is on the machine and the
// person is in a browser. Written into the stream, so the agent's own process
// never sees them: they are for the human reading the scrollback, and a line
// injected into an agent's input would be a line it might act on.
func (sess *Session) Notices() []string {
	sess.mu.RLock()
	defer sess.mu.RUnlock()
	return append([]string(nil), sess.notices...)
}
