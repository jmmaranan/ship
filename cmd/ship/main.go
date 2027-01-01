// Command ship launches the ship v2 terminal workspace multiplexer.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/cli"
	"github.com/jmmaranan/ship/control"
	"github.com/jmmaranan/ship/hc"
	"github.com/jmmaranan/ship/termbrowser"
	"github.com/jmmaranan/ship/toml"
	"github.com/jmmaranan/ship/tui"
)

var (
	version              = "v2.0.0-dev"
	commit               = "none"
	buildDate            = "unknown"
	takeoverTimeout      = 3 * time.Second
	takeoverPoll         = 50 * time.Millisecond
	standbyPoll          = 1 * time.Second
	releaseHandoverDelay = 500 * time.Millisecond
)

type cliFlags struct {
	session       string
	socket        string
	controlSocket string
	config        string
	theme         string
	doc           string
	jsonFlag      bool
	textFlag      bool
	takeover      bool
	skill         bool
	version       bool
	help          bool
	rest          []string
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, os.Getenv))
}

func parseFlags(args []string, stderr io.Writer) (cliFlags, error) {
	var f cliFlags
	fs := flag.NewFlagSet("ship", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&f.session, "session", "", "target herdr-core session name")
	fs.StringVar(&f.session, "s", "", "target herdr-core session name (shorthand)")
	fs.StringVar(&f.socket, "socket", "", "explicit herdr-core Unix socket path")
	fs.StringVar(&f.controlSocket, "control-socket", "", "explicit ship control Unix socket path")
	fs.StringVar(&f.config, "config", "", "path to ship config.toml")
	fs.StringVar(&f.config, "c", "", "path to ship config.toml (shorthand)")
	fs.StringVar(&f.theme, "theme", "", "override theme palette")
	fs.StringVar(&f.doc, "doc", ship.DocHerdrApp, "layout document name")
	fs.BoolVar(&f.jsonFlag, "json", false, "force JSON output")
	fs.BoolVar(&f.textFlag, "text", false, "force human-readable text output")
	fs.BoolVar(&f.takeover, "takeover", false, "take over primary control socket from a running TUI")
	fs.BoolVar(&f.skill, "skill", false, "print embedded agent skill guide and exit")
	fs.BoolVar(&f.version, "version", false, "print version and exit")
	fs.BoolVar(&f.version, "v", false, "print version and exit (shorthand)")
	fs.Usage = func() {}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			f.help = true
			return f, nil
		}
		return cliFlags{}, err
	}
	f.rest = fs.Args()
	return f, nil
}

// resolveCaller returns $HC_TERMINAL_ID only when it belongs to the target
// herdr-core daemon (matching $HC_TERMINAL_SOCKET when present, or the ambient
// default/named session when $HC_TERMINAL_SOCKET is unset).
func resolveCaller(flagSession, flagSocket string, getenv func(string) string) string {
	termID := getenv("HC_TERMINAL_ID")
	if termID == "" {
		return ""
	}
	if termSock := getenv("HC_TERMINAL_SOCKET"); termSock != "" {
		cleanTerm := filepath.Clean(termSock)
		var targetSock string
		switch {
		case flagSocket != "":
			targetSock = filepath.Clean(flagSocket)
		case flagSession != "":
			targetSock = filepath.Join(filepath.Dir(cleanTerm), flagSession+".sock")
		case getenv("HC_SOCKET") != "":
			targetSock = filepath.Clean(getenv("HC_SOCKET"))
		case getenv("HC_SESSION") != "":
			targetSock = filepath.Join(filepath.Dir(cleanTerm), getenv("HC_SESSION")+".sock")
		default:
			targetSock = cleanTerm
		}
		if targetSock == cleanTerm {
			return termID
		}
		return ""
	}
	if flagSocket != "" || getenv("HC_SOCKET") != "" {
		return ""
	}
	if flagSession != "" && flagSession != "default" {
		return ""
	}
	if envSession := getenv("HC_SESSION"); envSession != "" && envSession != "default" {
		return ""
	}
	return termID
}

func verifyCaller(ctx context.Context, client ship.CoreClient, candidate string) string {
	if candidate == "" {
		return ""
	}
	if _, err := client.GetTerminal(ctx, candidate); err != nil {
		return ""
	}
	return candidate
}

func loadConfigAndPalette(f *cliFlags) (cfgPath string, cfg ship.Config, pal ship.Palette, err error) {
	cfgPath = f.config
	if cfgPath == "" {
		cfgPath, err = toml.DefaultPath()
		if err != nil {
			return "", ship.Config{}, ship.Palette{}, err
		}
	}
	cfg, err = toml.Load(cfgPath)
	if err != nil {
		return "", ship.Config{}, ship.Palette{}, err
	}
	theme := cfg.Theme
	if f.theme != "" {
		theme = f.theme
	}
	pal, err = toml.ResolvePalette(theme)
	if err != nil {
		return "", ship.Config{}, ship.Palette{}, err
	}
	return cfgPath, cfg, pal, nil
}

func run(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	f, err := parseFlags(args, stderr)
	if err != nil {
		return 2
	}
	if f.help {
		cli.PrintUsage(stdout)
		return 0
	}
	if f.version {
		v, c, d := resolveVersionInfo(version, commit, buildDate, debug.ReadBuildInfo)
		if c != "none" {
			_, _ = fmt.Fprintf(stdout, "ship %s (%s, %s)\n", v, c, d)
		} else {
			_, _ = fmt.Fprintf(stdout, "ship %s\n", v)
		}
		return 0
	}
	if f.skill {
		return cli.Run(context.Background(), []string{"skill"}, newCLIOptions(&f, stdout, getenv), stdout, stderr)
	}
	if len(f.rest) > 0 {
		if f.rest[0] == "help" {
			cli.PrintUsage(stdout)
			return 0
		}
		if cli.IsSubcommand(f.rest[0]) {
			return cli.Run(context.Background(), f.rest, newCLIOptions(&f, stdout, getenv), stdout, stderr)
		}
		_, _ = fmt.Fprintf(stderr, "ship: unknown subcommand %q\n", f.rest[0])
		_, _ = fmt.Fprintln(stderr, "hint: run ship help to list available subcommands")
		return 2
	}
	cfgPath, cfg, pal, err := loadConfigAndPalette(&f)
	if err != nil {
		printError(stderr, err)
		return 2
	}
	effSession, effSocket := control.ResolveTarget(f.session, f.socket, getenv)
	caller := resolveCaller(f.session, f.socket, getenv)
	ctlSock := control.SocketPath(effSession, effSocket, f.controlSocket)
	if nErr := control.CheckNested(context.Background(), ctlSock, caller); nErr != nil {
		printError(stderr, nErr)
		return 1
	}
	return launchTUI(&launchParams{
		f: &f, effSession: effSession, effSocket: effSocket,
		cfg: &cfg, pal: &pal, cfgPath: cfgPath, caller: caller, ctlSock: ctlSock, stderr: stderr,
	})
}

type launchParams struct {
	f          *cliFlags
	effSession string
	effSocket  string
	cfg        *ship.Config
	pal        *ship.Palette
	cfgPath    string
	caller     string
	ctlSock    string
	stderr     io.Writer
}

type primaryControl struct {
	version      string
	ctlSock      string
	tbSock       string
	mu           sync.Mutex
	app          *tui.App
	ctl          *control.Server
	tb           *termbrowser.Server
	releaseTimer *time.Timer
	standbyStop  context.CancelFunc
	standbyWG    sync.WaitGroup
}

func (p *primaryControl) setApp(app *tui.App) {
	p.mu.Lock()
	p.app = app
	p.mu.Unlock()
}

func (p *primaryControl) setServers(ctl *control.Server, tb *termbrowser.Server) {
	p.mu.Lock()
	p.ctl = ctl
	p.tb = tb
	p.mu.Unlock()
}

func (p *primaryControl) startStandby(delay time.Duration) {
	p.mu.Lock()
	if p.ctl != nil || p.standbyStop != nil {
		p.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.standbyStop = cancel
	p.standbyWG.Add(1)
	ctlSock, tbSock := p.ctlSock, p.tbSock
	p.mu.Unlock()
	go p.standbyLoop(ctx, delay, ctlSock, tbSock)
}

func (p *primaryControl) standbyLoop(ctx context.Context, delay time.Duration, ctlSock, tbSock string) {
	defer p.standbyWG.Done()
	if !sleepCtx(ctx, delay) {
		return
	}
	for ctx.Err() == nil {
		if p.tryPromote(ctlSock, tbSock) { //nolint:contextcheck // promoted IPC servers own their own lifecycle until closeServers
			p.mu.Lock()
			p.standbyStop = nil
			p.mu.Unlock()
			return
		}
		if !sleepCtx(ctx, standbyPoll) {
			return
		}
	}
}

func (p *primaryControl) tryPromote(ctlSock, tbSock string) bool {
	if ctlSock == "" {
		return false
	}
	ctlSrv, err := control.Listen(ctlSock, p)
	if err != nil {
		return false
	}
	tbSrv, tbErr := termbrowser.Listen(tbSock, p)
	if tbErr != nil {
		_ = ctlSrv.Close()
		return false
	}
	p.setServers(ctlSrv, tbSrv)
	return true
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (p *primaryControl) closeServers() {
	// Cancel and wait for standby loop BEFORE closing ctl/tb so a racing
	// promotion cannot leak newly bound sockets after shutdown returns.
	p.mu.Lock()
	stop := p.standbyStop
	p.standbyStop = nil
	if p.releaseTimer != nil {
		p.releaseTimer.Stop()
		p.releaseTimer = nil
	}
	p.mu.Unlock()
	if stop != nil {
		stop()
	}
	p.standbyWG.Wait()
	p.mu.Lock()
	ctl, tb := p.ctl, p.tb
	p.ctl, p.tb = nil, nil
	p.mu.Unlock()
	if tb != nil {
		_ = tb.Close()
	}
	if ctl != nil {
		_ = ctl.Close()
	}
}

func (p *primaryControl) stepDown() {
	p.mu.Lock()
	p.releaseTimer = nil
	ctl, tb := p.ctl, p.tb
	p.ctl, p.tb = nil, nil
	p.mu.Unlock()
	if tb != nil {
		_ = tb.Close()
	}
	if ctl != nil {
		_ = ctl.Close()
	}
	p.startStandby(releaseHandoverDelay)
}

func (p *primaryControl) Execute(ctx context.Context, req ship.ControlRequest) (any, error) {
	if req.Op == "release" {
		// Defer close slightly so serveConn flushes the {ok, pid, version} reply
		// before closeAllConns tears down the connection and releases the flock.
		p.mu.Lock()
		if p.releaseTimer == nil && (p.ctl != nil || p.tb != nil) {
			p.releaseTimer = time.AfterFunc(30*time.Millisecond, p.stepDown)
		}
		p.mu.Unlock()
		return map[string]any{"ok": true, "pid": os.Getpid(), "version": p.version}, nil
	}
	p.mu.Lock()
	app := p.app
	p.mu.Unlock()
	if app == nil {
		return nil, &ship.Error{Kind: ship.ErrUnavailable, Op: "ship.primary", Message: "TUI is starting"}
	}
	return app.Execute(ctx, req)
}

func acquirePrimary(ctlSock, tbSock string, takeover bool, pc *primaryControl) (isPrimary bool, tookFrom int, takeoverFailed bool, err error) {
	pc.ctlSock = ctlSock
	pc.tbSock = tbSock
	ctlSrv, lErr := control.Listen(ctlSock, pc)
	if lErr != nil {
		if !ship.IsErrorKind(lErr, ship.ErrConflict) {
			return false, 0, false, lErr
		}
		if !takeover {
			// Multi-viewer safe: attach as secondary viewer without touching primary sockets.
			return false, 0, false, nil
		}
		ctlSrv, tookFrom, lErr = takeoverPrimary(ctlSock, pc)
		if lErr != nil {
			// Fall back to secondary if takeover could not acquire the lock.
			return false, 0, true, nil //nolint:nilerr // intentional graceful fallback to secondary viewer
		}
	}
	tbSrv, tbErr := termbrowser.Listen(tbSock, pc)
	if tbErr != nil {
		_ = ctlSrv.Close()
		return false, 0, false, tbErr
	}
	pc.setServers(ctlSrv, tbSrv)
	return true, tookFrom, false, nil
}

func takeoverPrimary(ctlSock string, pc *primaryControl) (*control.Server, int, error) {
	const maxReleaseAttempts = 5
	prevPID := 0
	deadline := time.Now().Add(takeoverTimeout)
	var lastErr error
	for attempt := 0; attempt < maxReleaseAttempts && time.Now().Before(deadline); attempt++ {
		if pid := sendRelease(ctlSock); pid > 0 && prevPID == 0 {
			prevPID = pid
		}
		roundEnd := time.Now().Add(500 * time.Millisecond)
		if roundEnd.After(deadline) {
			roundEnd = deadline
		}
		for {
			srv, err := control.Listen(ctlSock, pc)
			if err == nil {
				return srv, prevPID, nil
			}
			lastErr = err
			if !ship.IsErrorKind(err, ship.ErrConflict) || time.Now().After(roundEnd) {
				break
			}
			time.Sleep(takeoverPoll)
		}
		if !ship.IsErrorKind(lastErr, ship.ErrConflict) {
			return nil, 0, lastErr
		}
	}
	if lastErr == nil {
		lastErr = control.ErrAlreadyServing
	}
	return nil, 0, lastErr
}

func sendRelease(ctlSock string) int {
	rCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res, err := control.NewClient(ctlSock).Execute(rCtx, ship.ControlRequest{Op: "release"})
	if err != nil {
		return 0
	}
	m, ok := res.(map[string]any)
	if !ok {
		return 0
	}
	if pidF, okP := m["pid"].(float64); okP {
		return int(pidF)
	}
	return 0
}

func launchTUI(lp *launchParams) int {
	f, cfg, pal, cfgPath, caller, ctlSock, stderr := lp.f, lp.cfg, lp.pal, lp.cfgPath, lp.caller, lp.ctlSock, lp.stderr
	connCtx, connCancel := context.WithTimeout(context.Background(), 10*time.Second)
	client, err := hc.Connect(connCtx, hc.ConnectOptions{
		Socket:  lp.effSocket,
		Session: lp.effSession,
	})
	if err == nil && caller != "" {
		caller = verifyCaller(connCtx, client, caller)
	}
	connCancel()
	if err != nil {
		printError(stderr, err)
		return 1
	}
	defer func() { _ = client.Close() }()

	tbSock := termbrowser.SocketPathForControl(f.controlSocket, lp.effSession, lp.effSocket)
	pc := &primaryControl{version: version, ctlSock: ctlSock, tbSock: tbSock}
	isPrimary, tookFrom, takeoverFailed, err := acquirePrimary(ctlSock, tbSock, f.takeover, pc)
	if err != nil {
		printError(stderr, err)
		return 1
	}
	defer pc.closeServers()

	opts := newTUIOptions(client, lp, cfg, pal, cfgPath, caller)
	configureViewerRole(&opts, ctlSock, tbSock, isPrimary, pc)
	app, err := tui.New(opts)
	if err != nil {
		printError(stderr, err)
		return 1
	}
	pc.setApp(app)
	if tookFrom > 0 {
		app.ShowToast(fmt.Sprintf("Took over control socket from pid %d", tookFrom), false)
	} else if takeoverFailed {
		app.ShowToast("Control socket takeover timed out; running as secondary viewer", true)
	}
	return runAppWithWatch(app.Run, app, f, cfgPath, stderr)
}

func configureViewerRole(opts *tui.Options, ctlSock, tbSock string, isPrimary bool, pc *primaryControl) {
	opts.ControlSocket = ctlSock
	opts.TerminalBrowserSocket = tbSock
	if !isPrimary && pc != nil {
		pc.startStandby(standbyPoll)
	}
}

func newCLIOptions(f *cliFlags, stdout io.Writer, getenv func(string) string) *cli.GlobalOptions {
	effSession, effSocket := control.ResolveTarget(f.session, f.socket, getenv)
	ctlSock := control.SocketPath(effSession, effSocket, f.controlSocket)
	isTTY := false
	if outFile, ok := stdout.(*os.File); ok {
		if fi, err := outFile.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
			isTTY = true
		}
	}
	opts := &cli.GlobalOptions{
		Session:          effSession,
		Socket:           effSocket,
		RawSession:       f.session,
		RawSocket:        f.socket,
		RawControlSocket: f.controlSocket,
		Caller:           resolveCaller(f.session, f.socket, getenv),
		ControlSocket:    ctlSock,
		JSONFlag:         f.jsonFlag,
		TextFlag:         f.textFlag,
		StdoutIsTTY:      isTTY,
		Controller:       control.NewClient(ctlSock),
		ConnectCore: func(ctx context.Context) (ship.CoreClient, error) {
			return hc.Connect(ctx, hc.ConnectOptions{
				Socket:  effSocket,
				Session: effSession,
			})
		},
	}
	opts.Reconfigure = func(rawSession, rawSocket, rawControlSocket string) {
		es, ek := control.ResolveTarget(rawSession, rawSocket, getenv)
		cs := control.SocketPath(es, ek, rawControlSocket)
		opts.Session = es
		opts.Socket = ek
		opts.ControlSocket = cs
		opts.Caller = resolveCaller(rawSession, rawSocket, getenv)
		opts.Controller = control.NewClient(cs)
		opts.ConnectCore = func(ctx context.Context) (ship.CoreClient, error) {
			return hc.Connect(ctx, hc.ConnectOptions{
				Socket:  ek,
				Session: es,
			})
		}
	}
	return opts
}

func newTUIOptions(
	client ship.CoreClient,
	lp *launchParams,
	cfg *ship.Config,
	pal *ship.Palette,
	cfgPath, caller string,
) tui.Options {
	f := lp.f
	docName := f.doc
	if docName == "" {
		docName = ship.DocHerdrApp
	}
	return tui.Options{
		Client: client,
		Reconnect: func(ctx context.Context) (ship.CoreClient, error) {
			return hc.Connect(ctx, hc.ConnectOptions{
				Socket:  lp.effSocket,
				Session: lp.effSession,
			})
		},
		Config:           *cfg,
		Palette:          *pal,
		DocName:          docName,
		Caller:           caller,
		Version:          version,
		ControlSocket:    lp.ctlSock,
		ActivityLogPath:  activityLogPath(lp.effSession, lp.effSocket, os.Getenv),
		SessionStatePath: sessionStatePath(lp.effSession, lp.effSocket, os.Getenv),
		OnReload: func() (ship.Config, ship.Palette, error) {
			_, nc, np, loadErr := loadConfigAndPalette(f)
			return nc, np, loadErr
		},
		OnSaveConfig: func(nc ship.Config) error {
			return toml.Save(cfgPath, nc)
		},
		ThemeNames:      toml.BuiltinThemes,
		ResolveTheme:    toml.ResolvePalette,
		DefaultKeybinds: toml.DefaultKeybinds,
		NormalizeKey:    toml.NormalizeKeySpec,
		ValidActions:    toml.ValidActions,
	}
}

func stateDirFile(session, hcSocket, prefix, ext string, getenv func(string) string) string {
	var stateRoot string
	if xdg := getenv("XDG_STATE_HOME"); xdg != "" {
		stateRoot = xdg
	} else if home := getenv("HOME"); home != "" {
		stateRoot = filepath.Join(home, ".local", "state")
	} else {
		return ""
	}
	key := control.NormalizeKey(session, hcSocket, getenv)
	sum := sha256.Sum256([]byte(key))
	hash := hex.EncodeToString(sum[:8])
	return filepath.Join(stateRoot, "ship", prefix+"-"+hash+ext)
}

func activityLogPath(session, hcSocket string, getenv func(string) string) string {
	return stateDirFile(session, hcSocket, "activity", ".jsonl", getenv)
}

func sessionStatePath(session, hcSocket string, getenv func(string) string) string {
	return stateDirFile(session, hcSocket, "state", ".json", getenv)
}

func resolveVersionInfo(
	ver, sha, bdate string,
	readInfo func() (*debug.BuildInfo, bool),
) (outVer, outCommit, outDate string) {
	outVer, outCommit, outDate = ver, sha, bdate
	if outCommit != "none" || readInfo == nil {
		return outVer, outCommit, outDate
	}
	info, ok := readInfo()
	if !ok || info == nil {
		return outVer, outCommit, outDate
	}
	var modified bool
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev := strings.TrimSpace(s.Value)
			if len(rev) > 7 {
				rev = rev[:7]
			}
			if rev != "" {
				outCommit = rev
			}
		case "vcs.time":
			if t := strings.TrimSpace(s.Value); t != "" {
				outDate = t
			}
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	if modified && !strings.HasSuffix(outVer, "-dirty") {
		outVer += "-dirty"
	}
	return outVer, outCommit, outDate
}

func runAppWithWatch(runFn func(context.Context) error, app *tui.App, f *cliFlags, cfgPath string, stderr io.Writer) int {
	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	watchCtx, watchCancel := context.WithCancel(sigCtx)
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		_ = toml.Watch(watchCtx, toml.WatchOptions{
			ConfigPath: cfgPath,
			OnChange: func(nc ship.Config, np ship.Palette, wErr error) { //nolint:contextcheck // ReloadConfig posts onto App's single-writer loop
				if wErr != nil {
					app.ShowToast(fmt.Sprintf("Config error: %v", wErr), true)
					return
				}
				if f.theme != "" {
					if ov, ovErr := toml.ResolvePalette(f.theme); ovErr == nil {
						np = ov
					}
				}
				app.ReloadConfig(nc, np)
			},
		})
	}()

	runErr := runFn(sigCtx)
	watchCancel()
	<-watchDone
	if runErr != nil {
		printError(stderr, runErr)
		return 1
	}
	return 0
}

func printError(w io.Writer, err error) {
	_, _ = fmt.Fprintf(w, "ship: %v\n", err)
	if se, ok := err.(*ship.Error); ok && se.Hint != "" { //nolint:errorlint // prints direct hint when structured error is returned
		_, _ = fmt.Fprintf(w, "hint: %s\n", se.Hint)
	}
}
