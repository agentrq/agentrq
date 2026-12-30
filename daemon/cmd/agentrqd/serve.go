// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/agentrq/agentrq/daemon/internal/config"
	"github.com/agentrq/agentrq/daemon/internal/link"
	"github.com/agentrq/agentrq/daemon/internal/localstatus"
	"github.com/agentrq/agentrq/daemon/internal/metrics"
	"github.com/agentrq/agentrq/daemon/internal/proxy"
	"github.com/agentrq/agentrq/daemon/internal/pty"
	"github.com/agentrq/agentrq/daemon/internal/secret"
	"github.com/agentrq/agentrq/daemon/internal/supervisor"
	"github.com/agentrq/agentrq/daemon/internal/update"
	"github.com/agentrq/agentrq/daemon/wire"
)

// Capacity limits, per profile and for the machine as a whole.
//
// Two numbers rather than one because they answer different questions: the
// per-profile cap stops one account filling a shared machine, and the machine
// cap is what stops the machine falling over. Either alone leaves the other
// case open.
//
// The per-profile cap is the server's once it sends one; until then, or with
// a server too old to, --max-per-profile, then AGENTRQD_MAX_PER_PROFILE, then
// this default. The machine cap is --max-per-machine, then
// AGENTRQD_MAX_PER_MACHINE, and otherwise automatic: the largest per-profile
// cap in force, never below supervisor.AutoMachineFloor.
const sessionsPerProfile = 8

// The variables that set the caps when their flag is not given.
const (
	envMaxPerProfile = "AGENTRQD_MAX_PER_PROFILE"
	envMaxPerMachine = "AGENTRQD_MAX_PER_MACHINE"
)

// envACPGateway names the acp-gateway program run in place of npx.
const envACPGateway = "AGENTRQD_ACP_GATEWAY"

// capFlags adds --max-per-profile and --max-per-machine to a command. What it
// returns is called after Parse: the caps from the flags given, then the
// environment, then the default.
//
// A flag counts only when it was given, so --max-per-profile 8 still beats
// the variable. Zero is allowed and means no cap: a real answer for a machine
// somebody owns outright. A negative, or a variable that is not a whole
// number, refuses to start rather than silently reading as something else,
// even beside the flag that would win over it.
func capFlags(fs *flag.FlagSet) func(getenv func(string) string) (supervisor.Caps, error) {
	perProfile := fs.Int("max-per-profile", sessionsPerProfile, "most agents one account may run here until its server sends its limit, which then wins (0 for no limit; default $"+envMaxPerProfile+", else 8). To cap one machine lower, set its own cap on the machine's page")
	perMachine := fs.Int("max-per-machine", 0, "most agents this machine will run at once, all accounts together (0 for no limit; default $"+envMaxPerMachine+", else the largest per-account cap, at least 16)")
	return func(getenv func(string) string) (supervisor.Caps, error) {
		given := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
		pick := func(name, env string, value int) (*supervisor.Cap, error) {
			// The variable is read even when its flag wins: a bad one is
			// refused now, not on the day the flag is dropped.
			var fromEnv *supervisor.Cap
			if raw, ok := lookupEnv(getenv, env); ok {
				n, err := strconv.Atoi(raw)
				if err != nil || strings.Trim(raw, "0123456789") != "" {
					return nil, fmt.Errorf("%s must be a whole number, 0 or more: %q", env, raw)
				}
				fromEnv = &supervisor.Cap{Limit: n, From: wire.CapFromEnv}
			}
			if given[name] {
				if value < 0 {
					return nil, fmt.Errorf("--%s cannot be negative: %d", name, value)
				}
				return &supervisor.Cap{Limit: value, From: wire.CapFromFlag}, nil
			}
			return fromEnv, nil
		}

		own, err := pick("max-per-profile", envMaxPerProfile, *perProfile)
		if err != nil {
			return supervisor.Caps{}, err
		}
		whole, err := pick("max-per-machine", envMaxPerMachine, *perMachine)
		if err != nil {
			return supervisor.Caps{}, err
		}
		caps := supervisor.Caps{PerProfile: supervisor.Cap{Limit: sessionsPerProfile, From: wire.CapFromDefault}, PerMachine: whole}
		if own != nil {
			caps.PerProfile = *own
		}
		return caps, nil
	}
}

// lookupEnv reads a variable, set only when it is not empty: an empty one is
// how a service file leaves a setting out.
func lookupEnv(getenv func(string) string, name string) (string, bool) {
	v := getenv(name)
	return v, v != ""
}

// indexFlags adds --npm-registry, --pypi-index and --acp-gateway to a
// command, serve's or the enrolment's that starts it, and returns what
// applies them.
func indexFlags(fs *flag.FlagSet) func(setenv func(k, v string) error) error {
	npm := fs.String("npm-registry", "", "the npm registry npx installs acp-gateway and its agents from (default npm's own setting)")
	pypi := fs.String("pypi-index", "", "the Python package index uvx installs agents from (default uv's own setting)")
	gateway := fs.String("acp-gateway", "", "the acp-gateway program to run, by full path, instead of npx fetching it (default $"+envACPGateway+", else npx)")
	return func(setenv func(k, v string) error) error {
		if err := packageIndexes(*npm, *pypi, setenv); err != nil {
			return err
		}
		return gatewayEnv(*gateway, setenv)
	}
}

// gatewayEnv keeps --acp-gateway in the environment, as packageIndexes does
// the indexes, so the serve an enrolment starts, and every restart or update
// from the panel, runs the same program. Empty keeps what the environment
// already says.
func gatewayEnv(path string, setenv func(k, v string) error) error {
	if path == "" {
		return nil
	}
	if err := supervisor.CheckGatewayProgram(path); err != nil {
		return fmt.Errorf("--acp-gateway: %w", err)
	}
	return setenv(envACPGateway, path)
}

// useGateway makes the acp-gateway named in the environment the one every
// launch and lookup runs, and says why when it names one it could not run,
// which is then left unused.
func useGateway(getenv func(string) string) error {
	path, ok := lookupEnv(getenv, envACPGateway)
	if !ok {
		return nil
	}
	if err := supervisor.CheckGatewayProgram(path); err != nil {
		return fmt.Errorf("%s: %w", envACPGateway, err)
	}
	supervisor.SetGatewayProgram(path)
	return nil
}

// useProfileDirs names where the machine page's per-account settings sit:
// custom ACP agents, the acp-gateway program and agents' keys, beside the
// config.
func useProfileDirs(dir string) {
	supervisor.SetCustomAgentsDir(filepath.Join(dir, "agents"))
	supervisor.SetGatewayDir(filepath.Join(dir, "gateway"))
	supervisor.SetAgentKeysDir(filepath.Join(dir, "agent-keys"))
}

// applyGateway is [useGateway] for serve, which never stops on it: a program
// it could not run is reported to w and npx runs instead.
func applyGateway(getenv func(string) string, w io.Writer) {
	if err := useGateway(getenv); err != nil {
		fmt.Fprintf(w, "agentrqd: %v; running acp-gateway with npx\n", err)
	}
}

// packageIndexes hands --npm-registry and --pypi-index to every process the
// daemon starts, through the variables npm and uv read themselves: an
// argument on the daemon's npx reached the gateway alone, and the npx or uvx
// the gateway runs to install an agent still went to the public index. Left
// in the environment, they also survive a restart or update from the panel.
// Empty keeps the tool's own setting. Both of uv's names are set: uv reads
// UV_DEFAULT_INDEX, and one older than 0.4.23 only UV_INDEX_URL.
//
// Credentials stay in ~/.npmrc and ~/.netrc: on the command line, kept for
// every re-exec, a token would be in every `ps`.
func packageIndexes(npmRegistry, pypiIndex string, setenv func(k, v string) error) error {
	for _, ix := range []struct {
		flag, url string
		vars      []string
	}{
		{"--npm-registry", npmRegistry, []string{"npm_config_registry"}},
		{"--pypi-index", pypiIndex, []string{"UV_DEFAULT_INDEX", "UV_INDEX_URL"}},
	} {
		if ix.url == "" {
			continue
		}
		u, err := url.Parse(ix.url)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return fmt.Errorf("%s must be an http or https URL: %q", ix.flag, ix.url)
		}
		if u.User != nil {
			return fmt.Errorf("%s must not carry credentials, which every `ps` would show: put them in ~/.npmrc or ~/.netrc", ix.flag)
		}
		for _, k := range ix.vars {
			if err := setenv(k, ix.url); err != nil {
				return err
			}
		}
	}
	return nil
}

// forksDir validates --forks-dir. Empty keeps the default, ~/.agentrq/forks.
//
// Absolute only: a relative one would move with whatever folder the daemon
// was started from, and a merge would then look for a fork somewhere else.
func forksDir(dir string) (string, error) {
	if dir == "" {
		return "", nil
	}
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("--forks-dir must be an absolute path: %q", dir)
	}
	return filepath.Clean(dir), nil
}

// dialTimeout bounds one connection attempt.
const dialTimeout = 30 * time.Second

// shutdownGrace is how long the daemon waits for its agents to go.
//
// Long enough for a process that handles the hang-up to write out whatever it
// was doing, short enough that stopping the service does not feel broken.
const shutdownGrace = 5 * time.Second

// reportGrace is how long the connections are held open afterwards, so the
// backend hears that the sessions ended rather than only that the machine went.
const reportGrace = 300 * time.Millisecond

// cmdServe connects every enrolled profile and stays connected.
//
// One supervisor across all of them, deliberately: the machine-wide cap is a
// property of the machine, and a supervisor per profile could not enforce it.
func cmdServe(ctx context.Context, args []string) error {
	fs := newFlags("serve")
	only := fs.String("profile", "", "connect only this profile (default: all of them)")
	verbose := fs.Bool("verbose", false, "log every frame decision")
	foreground := fs.Bool("foreground", false, "stay attached to this terminal instead of running in the background")
	manifestURL := fs.String("release-feed", DefaultManifestURL, "where to look for newer releases")
	sessionCaps := capFlags(fs)
	forksFlag := fs.String("forks-dir", "", "the folder workspace forks are made in (default ~/.agentrq/forks)")
	indexes := indexFlags(fs)
	proxySettings := proxyFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	via, err := proxySettings()
	if err != nil {
		return err
	}

	caps, err := sessionCaps(os.Getenv)
	if err != nil {
		return err
	}
	forks, err := forksDir(*forksFlag)
	if err != nil {
		return err
	}
	if err := indexes(os.Setenv); err != nil {
		return err
	}
	// Only --acp-gateway, checked above, refuses to start. The variable is
	// also what a restart or update from the panel re-execs with: refusing
	// then, when the program has since moved, would leave the machine
	// offline with nothing on the panel to bring it back.
	applyGateway(os.Getenv, os.Stderr)

	st, err := stores()
	if err != nil {
		return err
	}
	useProfileDirs(st.dir)
	file, err := st.load()
	if err != nil {
		return err
	}

	profiles := file.Profiles
	if *only != "" {
		p, err := file.Find(*only)
		if err != nil {
			return err
		}
		profiles = []config.Profile{p}
	}
	if len(profiles) == 0 {
		return fmt.Errorf("no profiles are enrolled — run `agentrqd enroll` first")
	}

	if shouldDetach(*foreground, os.Getenv, runtime.GOOS) {
		return startBackground(st.dir, args, time.Now())
	}

	level := slog.LevelInfo
	if *verbose {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	supervisor.LoadProfileEnv(log)
	for _, p := range profiles {
		caps.Profiles = append(caps.Profiles, p.ID)
	}
	sup := supervisor.NewWithCaps(pty.Start, caps)
	sup.Log = log
	sup.ForksDir = forks

	// One collector for the machine, shared by every profile. The numbers are
	// the same hardware whichever account is asking, and measuring once per
	// profile would make the measurement itself part of the load.
	//
	// It leaks nothing new: each account already knows this machine exists,
	// having enrolled it.
	collector := metrics.New(func() []string { return sup.Dirs() })
	go collector.Run(ctx)

	// What an update stopped, if anything. Read once, at start, and removed as
	// it is read: a note left behind would start somebody's agents again on
	// every subsequent start, forever.
	pending := link.Restored(ctx, st.dir, sup, log)

	// The connections get a context of their own so the sessions can be
	// stopped, and their exits reported, while the sockets are still up. Using
	// the signal's context for both would close the connections first and the
	// backend would never hear what happened to the agents.
	linkCtx, stopLinks := context.WithCancel(context.Background())
	defer stopLinks()

	var wg sync.WaitGroup
	links := make([]*link.Link, 0, len(profiles))
	// They share the sessions, so a called-off restart is each one's to undo.
	siblings := &link.Siblings{}
	started := 0
	for _, p := range profiles {
		token, err := st.tokens.Get(p.ID)
		if err != nil {
			// One unreadable token must not stop the other profiles. A machine
			// enrolled with two accounts, one of whose credential has been
			// removed, should still serve the other.
			log.Error("cannot read the token for a profile; skipping it",
				"profile", p.ID, "error", err, "tokens", st.tokens.Describe())
			continue
		}
		url, err := link.SocketURL(p.ServerURL)
		if err != nil {
			log.Error("unusable server url; skipping this profile", "profile", p.ID, "error", err)
			continue
		}
		if w := config.InsecureWarning(p); w != "" {
			// Every start, not just enrolment. A warning printed once, months
			// ago, is not a safeguard.
			fmt.Fprintf(os.Stderr, "%s\n", w)
		}
		logProxy(log, p.ID, via, url)

		l := link.New(p.ID, url, link.Identity{
			MachineID: p.MachineID,
			UserID:    p.UserID,
			Token:     token,
			Version:   version,
		}, &dialer{proxy: via}, sup, log.With("profile", p.ID))
		l.KeepToken = func(token string) error { return keepToken(st, p.ID, l.Identity.Token, token) }
		l.Metrics = collector.Snapshot
		l.Pending = pending
		l.Restarter, l.Updater = remoteControl(st.dir, log.With("profile", p.ID), sup, *manifestURL, via)
		if l.Restarter != nil {
			l.Restarter.Life = ctx
			l.Restarter.Waiting = siblings.Waiting
		}

		siblings.Join(l)
		links = append(links, l)
		started++
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = l.Run(linkCtx)
		}()
	}

	if started == 0 {
		return fmt.Errorf("no profile could be connected")
	}
	log.Info("agentrqd running", "profiles", started, "version", version)

	// The machine's own record of what is running on it, for whoever is
	// sitting at it. `agentrqd status` reads this.
	go reportStatus(ctx, st.dir, sup, links, log)
	go watchUpdateRequests(ctx, st.dir, links, log)

	<-ctx.Done()

	// Said before any of the work below, because the work below can take
	// seconds. Until this line existed the daemon went out in silence, so a
	// stop it was asked for and a process destroyed outright left identical
	// logs — and "who stopped this" is the first question asked of a daemon
	// that is no longer running. SIGKILL still leaves nothing, and that
	// absence is now an answer rather than an ambiguity.
	log.Info("shutting down", "reason", stopReason(ctx))

	// The agents go with the daemon, on purpose.
	//
	// They would mostly go anyway: closing a pseudo-terminal hangs up on the
	// process using it. But "mostly" is not a design, and an agent that
	// survives is one nothing can reach afterwards — it is not listed, it
	// cannot be stopped, and the next daemon does not adopt it, so the panel
	// shows an idle machine while a process keeps working against the
	// workspace with the credential still in its folder.
	//
	// Done before the connections close, so the backend hears about each of
	// them and the sessions do not linger in the panel as running.
	if stopped := sup.StopAll(context.Background(), shutdownGrace); len(stopped) > 0 {
		log.Warn("stopped the agents running on this machine", "count", len(stopped))
		// A moment for the state reports to reach the backend. They are on
		// their way already; this is only the difference between the panel
		// being right immediately and being right when the daemon next
		// connects.
		time.Sleep(reportGrace)
	}

	stopLinks()
	wg.Wait()
	log.Info("agentrqd stopped")
	return nil
}

// shouldDetach reports whether `agentrqd serve` should spawn a background
// child and return the terminal to the caller.
//
// Service managers (systemd, launchd) expect the process they started to stay
// in the foreground so they can track its lifetime, and `--foreground` asks
// for the same thing at a terminal (including the detached child itself).
func shouldDetach(foreground bool, env func(string) string, goos string) bool {
	if foreground {
		return false
	}
	return update.DetectMode(env, goos) != update.ModeSupervisor
}

// backgroundArgs builds the command line for the detached daemon.
//
// `--foreground` goes in `os.Args` of the child so that a later restart or
// update from the control panel (`restartArgs`) replaces the background
// process in place rather than detaching a second time or re-running `enroll`.
func backgroundArgs(args []string) []string {
	out := make([]string, 0, 2+len(args))
	out = append(out, "serve", "--foreground")
	return append(out, args...)
}

// startDetached spawns the background daemon process, swapped out by a test.
var startDetached = runDetached

func runDetached(bin string, args []string, logFile *os.File) (int, error) {
	cmd := exec.Command(bin, args...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = detachAttr()
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	return pid, nil
}

// startBackground launches the daemon detached from this terminal, writing its
// logs to `agentrqd.log` inside the config folder.
func startBackground(dir string, args []string, now time.Time) error {
	// A fresh report is not enough: a daemon killed a minute ago left one
	// behind, and trusting it refused every start until it went stale.
	if f, err := localstatus.Read(dir, now); err == nil && processAlive(f.PID) {
		fmt.Printf("agentrqd is already running (pid %d).\n", f.PID)
		return nil
	}

	self, err := selfPath()
	if err != nil {
		return err
	}

	logPath := filepath.Join(dir, "agentrqd.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open %s: %w", logPath, err)
	}
	defer logFile.Close()

	pid, err := startDetached(self, backgroundArgs(args), logFile)
	if err != nil {
		return fmt.Errorf("cannot start in the background: %w", err)
	}
	fmt.Printf("agentrqd started in the background (pid %d, log: %s)\n", pid, logPath)
	return nil
}

// signalStop sends the stop signal to a running daemon, swapped out by a test.
var signalStop = stopProcess

// stopWait bounds how long `agentrqd stop` waits for the daemon to clear its
// status file after being signalled.
var stopWait = 6 * time.Second

// stopPoll is how often `agentrqd stop` checks whether the status file is gone.
var stopPoll = 50 * time.Millisecond

func cmdStop() error {
	dir, err := configDir()
	if err != nil {
		return err
	}
	return stopDaemon(dir, time.Now())
}

// stopDaemon stops the daemon recorded in `status.json` and waits for it to
// finish shutting down its agents.
func stopDaemon(dir string, now time.Time) error {
	f, err := localstatus.Read(dir, now)
	if errors.Is(err, localstatus.ErrNoDaemon) || errors.Is(err, localstatus.ErrStale) {
		localstatus.Clear(dir)
		fmt.Println("agentrqd is not running.")
		return nil
	}
	if err != nil {
		return err
	}
	if !processAlive(f.PID) {
		// Killed before the report went stale; signalling it fails, and the
		// report it left behind is what blocks the next start.
		localstatus.Clear(dir)
		fmt.Printf("agentrqd is not running (pid %d has exited).\n", f.PID)
		return nil
	}

	if err := signalStop(f.PID); err != nil {
		return fmt.Errorf("cannot stop agentrqd (pid %d): %w", f.PID, err)
	}

	deadline := time.Now().Add(stopWait)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(localstatus.Path(dir)); errors.Is(err, os.ErrNotExist) {
			break
		}
		time.Sleep(stopPoll)
	}
	localstatus.Clear(dir)
	fmt.Printf("Stopped agentrqd (pid %d).\n", f.PID)
	return nil
}

// DefaultManifestURL is the release feed: the signed manifest attached to the
// newest release. agentrq.com/releases/agentrqd.json, the feed before this,
// answers with the website's page, so no daemon reading it ever saw an update.
const DefaultManifestURL = "https://github.com/agentrq/agentrq/releases/latest/download/agentrqd.json"

// remoteControl builds what restarts and updates this daemon from the panel.
func remoteControl(stateDir string, log *slog.Logger, sup *supervisor.Supervisor, manifestURL string, via proxy.Settings) (*link.Restarter, *link.Updater) {
	r := newRestarter(stateDir, log, sup)
	return r, newUpdater(r, log, manifestURL, via)
}

// executable is os.Executable, swapped out by a test.
var executable = os.Executable

// newRestarter builds what restarts this daemon from the panel, or nothing
// when the binary's own path cannot be resolved — said out loud rather than
// discovered as a silent no-op later.
func newRestarter(stateDir string, log *slog.Logger, sup *supervisor.Supervisor) *link.Restarter {
	self, err := selfPath()
	if err != nil {
		log.Warn("cannot locate this binary, so it cannot be restarted or updated from the panel", "error", err)
		return nil
	}
	return &link.Restarter{
		BinaryPath: self,
		Version:    version,
		StateDir:   stateDir,
		Supervisor: sup,
		Log:        log,
		Mode:       update.DetectMode(os.Getenv, runtime.GOOS),
		Restart:    update.Restart,
	}
}

// newUpdater builds the self-update machinery, or nothing when there is no
// restarter or this build has no release key: a verification step with
// nothing to verify against is worse than none.
func newUpdater(r *link.Restarter, log *slog.Logger, manifestURL string, via proxy.Settings) *link.Updater {
	if r == nil {
		return nil
	}
	if update.ReleaseKey == "" {
		log.Info("this build has no release key, so it will not update itself; update it by hand")
		return nil
	}
	return &link.Updater{
		ManifestURL: manifestURL,
		Client:      &httpClient{timeout: dialTimeout, transport: proxied(via)},
		Log:         log,
		GOOS:        runtime.GOOS,
		GOARCH:      runtime.GOARCH,
		Restarter:   r,
	}
}

// dialer is the real WebSocket dialer.
//
// Certificate verification is never disabled here, and there is no flag that
// would. --insecure permits plain HTTP to a host that asked for it, which the
// URL already records; it does not mean "and stop checking certificates".
//
// Every attempt, the first and each reconnect, dials through proxy.Dialer:
// websocket.Dialer's own proxy support is off unless set, and left off it
// started TLS with the proxy, which answers in plain HTTP.
type dialer struct {
	proxy proxy.Settings
}

func (d dialer) Dial(url string, h http.Header) (*websocket.Conn, *http.Response, error) {
	pd := &proxy.Dialer{Settings: d.proxy}
	wd := &websocket.Dialer{
		HandshakeTimeout:  dialTimeout,
		ReadBufferSize:    4096,
		WriteBufferSize:   4096,
		NetDialContext:    pd.DialContext,
		NetDialTLSContext: pd.DialTLSContext,
	}
	ws, resp, err := wd.Dial(url, h)
	var pe *proxy.Error
	if err != nil && !errors.As(err, &pe) && !errors.Is(err, proxy.ErrBadProxy) {
		// Connected, and the backend's answer was not a WebSocket.
		err = fmt.Errorf("backend handshake: %w", err)
	}
	return ws, resp, err
}

// proxyFlags adds --proxy and --no-proxy to a command. What it returns is
// called after Parse: the environment's settings, with a flag that was given
// in place of its variable, even an empty one, which turns the proxy off.
//
// A flag that cannot be used stops the command. A variable that cannot is
// skipped with a warning: a socks5 ALL_PROXY set for other tools must not
// stop a daemon that connected directly before it learned about proxies.
func proxyFlags(fs *flag.FlagSet) func() (proxy.Settings, error) {
	p := fs.String("proxy", "", "HTTP proxy to the server, http://[user:pass@]host:port (default $HTTPS_PROXY, or $HTTP_PROXY for an http server, then $ALL_PROXY)")
	np := fs.String("no-proxy", "", "hosts reached without the proxy, comma-separated (default $NO_PROXY)")
	return func() (proxy.Settings, error) {
		s := proxy.FromEnv(os.Getenv)
		for _, v := range []*string{&s.HTTPSProxy, &s.HTTPProxy} {
			if err := (proxy.Settings{HTTPSProxy: *v}).Validate(); err != nil {
				fmt.Fprintf(os.Stderr, "agentrqd: ignoring the proxy in the environment (%v); connecting directly\n", err)
				*v = ""
			}
		}
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "proxy":
				s.HTTPSProxy, s.HTTPProxy = *p, *p
			case "no-proxy":
				s.NoProxy = *np
			}
		})
		return s, s.Validate()
	}
}

// proxyEnvNames are the variables proxy.FromEnv reads, in both cases.
var proxyEnvNames = map[string][]string{
	"proxy":    {"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"},
	"no-proxy": {"NO_PROXY", "no_proxy"},
}

// proxyEnv hands the proxy flags a command was given to the serve an
// enrolment starts, through its environment: on its command line a proxy's
// password would be in every `ps` for as long as the daemon ran.
func proxyEnv(fs *flag.FlagSet) {
	fs.Visit(func(f *flag.Flag) {
		for _, name := range proxyEnvNames[f.Name] {
			_ = os.Setenv(name, f.Value.String())
		}
	})
}

// logProxy says, once per profile, when its connection goes through a proxy.
// Never the credentials: the proxy is named by scheme, host and port.
func logProxy(log *slog.Logger, profile string, s proxy.Settings, socketURL string) {
	u, _ := url.Parse(socketURL) // link.SocketURL built it
	if p, _ := s.For(u.Scheme, u.Host); p != nil {
		log.Info("connecting through a proxy", "profile", profile, "proxy", proxy.Redact(p))
	}
}

// cmdRollback puts the previous binary back.
//
// The manual half of "never auto-update on a failed start". The daemon refuses
// to install a binary that does not run here, but nothing inside a process can
// undo an update that installed cleanly and then misbehaved — so this exists
// for the person who has to fix that, and it needs no working daemon to run.
func cmdRollback() error {
	self, err := selfPath()
	if err != nil {
		return err
	}
	if err := update.Rollback(self); err != nil {
		return err
	}
	fmt.Printf("Rolled back to the previous agentrqd at %s\n", self)
	fmt.Printf("The version that was replaced is kept at %s.failed\n", self)
	fmt.Println("Restart the daemon to run it.")
	return nil
}

// keepToken is replaceToken while no other command writes this folder.
func keepToken(st *store, profile, was, token string) error {
	unlock, err := lockState(st.dir)
	if err != nil {
		return err
	}
	defer unlock()
	return replaceToken(st.tokens, profile, was, token)
}

// replaceToken stores token for profile in place of was. Enrolled again
// meanwhile, the stored one is that enrolment's, and stays. A token that could
// not be stored safely is a failure, after which was is what is stored, also
// after a power cut: the server gives the new one up. Where that cannot be
// said, [link.ErrKeptUnknown].
func replaceToken(tokens secret.Store, profile, was, token string) error {
	held, err := tokens.Get(profile)
	if err != nil {
		return err
	}
	if held != was {
		return fmt.Errorf("%w: this profile was enrolled again; restart to use that", link.ErrKeptUnknown)
	}
	failed := tokens.Set(profile, token)
	// Short of a sync, a failed Set has changed nothing.
	if !errors.Is(failed, secret.ErrNotSynced) {
		return failed
	}
	if back := tokens.Set(profile, was); back != nil {
		return fmt.Errorf("%w: %w", link.ErrKeptUnknown, errors.Join(failed, back))
	}
	return failed
}
