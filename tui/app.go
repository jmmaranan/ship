// Package tui implements the single-writer ultraviolet terminal multiplexer
// shell, atomic DEC Mode 2026 + Kitty graphics compositor, composable chrome
// surfaces, immediate-mode HitMap mouse router, and ship.Controller IPC seam.
package tui

import (
	"context"
	"image/color"
	"time"

	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/vt"
)

const (
	frameCoalesceDelay     = 4 * time.Millisecond
	docSaveDebounce        = 50 * time.Millisecond
	resizeDebounce         = 16 * time.Millisecond
	altResizeFallbackDelay = 40 * time.Millisecond
	ownResizeEchoWindow    = 2 * time.Second
	toastDuration          = 3 * time.Second
	spinnerInterval        = 100 * time.Millisecond
	drawerPollInterval     = 2 * time.Second
	drawerFastDebounce     = 250 * time.Millisecond
	drawerMaxBackoff       = 15 * time.Second
	syncTimeoutDelay       = 1050 * time.Millisecond
	freezeWatchdogDelay    = 1550 * time.Millisecond
	attachQuietDelay       = 50 * time.Millisecond
	attachCapDelay         = 250 * time.Millisecond
	shutdownFlushBudget    = 500 * time.Millisecond
	reconnectMinDelay      = 250 * time.Millisecond
	reconnectMaxDelay      = 2 * time.Second
	reattachMinDelay       = 200 * time.Millisecond
	reattachMaxDelay       = 2 * time.Second
	docBackoffMinDelay     = 250 * time.Millisecond
	docBackoffMaxDelay     = 5 * time.Second
	maxDocFollowupTries    = 3

	triageBlocked = "blocked"
	triageError   = "error"
	triageWorking = "working"
	triageDone    = "done"
)

// TerminalBackend abstracts the outer host terminal so App runs identically
// against a real controlling TTY (uv.Terminal) and deterministic CI buffers.
type TerminalBackend interface {
	Screen() *uv.TerminalScreen
	Events() <-chan uv.Event
	GetWinsize() (*uv.Winsize, error)
	Start() error
	Stop() error
}

// Options configures a tui.App instance.
type Options struct {
	Client                ship.CoreClient
	Reconnect             func(ctx context.Context) (ship.CoreClient, error)
	Config                ship.Config
	Palette               ship.Palette
	DocName               string
	Caller                string
	Version               string
	ControlSocket         string
	TerminalBrowserSocket string
	ActivityLogPath       string
	SessionStatePath      string
	Backend               TerminalBackend
	NoAutoSpawn           bool
	OnReload              func() (ship.Config, ship.Palette, error)
	OnSaveConfig          func(ship.Config) error
	ThemeNames            func() []string
	ResolveTheme          func(string) (ship.Palette, error)
	DefaultKeybinds       func() []ship.Keybind
	NormalizeKey          func(string) (string, bool, error)
	ValidActions          func() []string
}

type colorProfileProvider interface {
	ColorProfile() colorprofile.Profile
}

type uvTerminalBackend struct {
	term    *uv.Terminal
	profile colorprofile.Profile
}

func defaultTerminalBackend() TerminalBackend {
	con, err := uv.ControllingConsole()
	if err != nil {
		con = uv.DefaultConsole()
	}
	profile := colorprofile.Detect(con.Writer(), con.Environ())
	return &uvTerminalBackend{
		term:    uv.NewTerminal(con, nil),
		profile: profile,
	}
}

func (b *uvTerminalBackend) Screen() *uv.TerminalScreen         { return b.term.Screen() }
func (b *uvTerminalBackend) Events() <-chan uv.Event            { return b.term.Events() }
func (b *uvTerminalBackend) GetWinsize() (*uv.Winsize, error)   { return b.term.GetWinsize() }
func (b *uvTerminalBackend) Start() error                       { return b.term.Start() }
func (b *uvTerminalBackend) Stop() error                        { return b.term.Stop() }
func (b *uvTerminalBackend) ColorProfile() colorprofile.Profile { return b.profile }

type cursorSnapshot struct {
	valid   bool
	visible bool
	x, y    int
	shape   uv.CursorShape
	blink   bool
	color   color.Color
}

type dragLatch struct {
	active bool
	onMove func(x, y int)
	onEnd  func(x, y int)
}

type selectionState struct {
	active     bool
	dragMoved  bool
	paneAddr   string
	paneInner  uv.Rectangle
	anchorRow  int
	anchorCol  int
	endRow     int
	endCol     int
	lineMode   bool
	lastClickT time.Time
	lastClickX int
	lastClickY int
	clickCount int
}

type modalEntry struct {
	seq   uint64
	modal Modal
}

// App is the single-writer ship TUI multiplexer.
type App struct {
	opts       Options
	session    *ship.Session
	cfg        ship.Config
	pal        ship.Palette
	theme      themeTokens
	runtimes   map[string]*paneRuntime
	toast      toastState
	activity   *activityLog
	stateStore *sessionStateStore

	loop   loopQueue
	timers timerBank
	comp   outerCompositor
	sync   coreSync
	panels panelState
	input  inputState
}

// New constructs an initialized App without starting I/O.
//
//nolint:gocritic // hugeParam: signature fixed by 005-tui-shell spec
func New(opts Options) (*App, error) {
	if opts.Client == nil {
		return nil, &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      "tui.New",
			Message: "CoreClient is required",
		}
	}
	cfg := opts.Config
	if cfg.PrefixKey == "" {
		cfg = ship.DefaultConfig()
	}
	cfg = cfg.Clone()
	pal := normalizePalette(&opts.Palette)
	baseFocus := pal.Focus
	applyFocusColorOverride(&pal, cfg.FocusColor)
	th := deriveTheme(&pal)
	th.BaseFocus = baseFocus
	docName := opts.DocName
	if docName == "" {
		docName = ship.DocHerdrApp
	}
	backend := opts.Backend
	customBackend := opts.Backend != nil
	if backend == nil {
		backend = defaultTerminalBackend()
	}
	a := &App{
		opts:       opts,
		session:    ship.NewSession(ship.SessionOptions{DocName: docName}),
		cfg:        cfg,
		pal:        pal,
		theme:      th,
		runtimes:   make(map[string]*paneRuntime),
		activity:   newActivityLog(opts.ActivityLogPath),
		stateStore: newSessionStateStore(opts.SessionStatePath),
		loop:       newLoopQueue(),
	}
	a.comp = outerCompositor{
		app:          a,
		backend:      backend,
		scr:          backend.Screen(),
		outerFocused: true,
		notifier:     hostNotifier{customBackend: customBackend},
	}
	if cpp, ok := backend.(colorProfileProvider); ok {
		a.comp.caps.colorProfile = cpp.ColorProfile()
		a.comp.caps.colorProfileSet = true
	}
	a.comp.gfx = newHostGraphics(cfg.KittyGraphics, a.loop.markFrameDirty)
	a.sync = newCoreSync(a, opts.Client)
	a.panels = newPanelState(a)
	a.input = inputState{
		app:    a,
		keymap: compileKeymap(cfg.PrefixKey, cfg.Keybinds),
	}
	return a, nil
}

// Run starts the outer terminal backend, subscribes to herdr-core, and drives
// the single-writer event and render loop until ctx is canceled or detach runs.
func (a *App) Run(ctx context.Context) (retErr error) {
	runCtx, runCancel, bgCancel := a.loop.beginRun(ctx)

	defer func() { //nolint:contextcheck // teardown flushes docs with a bounded shutdown context decoupled from canceled Run ctx
		rec := recover()
		a.teardown(rec != nil, bgCancel)
		a.loop.finishRun(runCancel)
		if rec != nil {
			panic(rec)
		}
	}()

	a.comp.configureTerminal()
	if err := a.comp.backend.Start(); err != nil {
		return err
	}
	a.comp.initSize()
	if a.cfg.KittyGraphics {
		vt.SweepDeadShmFiles()
		_, _ = a.comp.scr.Write(a.comp.gfx.startProbes())
	}
	_, _ = a.comp.scr.WriteString(startupModeSequences)
	_ = a.comp.scr.Flush()

	a.activity.start()
	a.stateStore.start()
	a.sync.startBootstrap() //nolint:contextcheck // background bootstrap uses App's bgCtx
	a.comp.renderFrame()    //nolint:contextcheck // UI hit callbacks enqueue work on App's bgCtx

	for {
		if a.loop.quitReq || runCtx.Err() != nil {
			return a.loop.lastErr
		}
		if err := a.stepLoop(runCtx); err != nil {
			return err
		}
	}
}

func (a *App) stepLoop(ctx context.Context) error {
	tc := a.timers.activeChans()
	select {
	case <-ctx.Done():
		return nil
	case ev, ok := <-a.comp.backend.Events():
		if !ok {
			return nil
		}
		a.handleBackendEvent(ev) //nolint:contextcheck // event handlers enqueue RPCs on App's bgCtx
	case <-a.loop.postWake:
		a.loop.drainPosts()
		a.syncTimers() //nolint:contextcheck // syncTimers enqueues label RPCs on App's bgCtx
		a.loop.runIfFrameDirty(a.renderOrScheduleFrame)
	case <-a.loop.frameWake:
		a.renderOrScheduleFrame() //nolint:contextcheck // UI hit callbacks enqueue work on App's bgCtx
	case <-tc.frame:
		a.timers.frameArmed = false
		a.loop.frameDirty.Store(false)
		a.syncTimers()       //nolint:contextcheck // syncTimers enqueues label RPCs on App's bgCtx
		a.comp.renderFrame() //nolint:contextcheck // UI hit callbacks enqueue work on App's bgCtx
	case <-tc.docSave:
		a.timers.docSaveArmed = false
		a.timers.docSaveFireAt = time.Time{}
		a.sync.flushDirtyDocs() //nolint:contextcheck // async saves use App's bgCtx
	case <-tc.docGet:
		a.timers.docGetArmed = false
		a.sync.retryFailedDocGets() //nolint:contextcheck // async DocGet retries use App's bgCtx
	case <-tc.reattach:
		a.timers.reattachArmed = false
		a.sync.retryDroppedStreams() //nolint:contextcheck // async Attach retries use App's bgCtx
	case <-tc.resize:
		a.timers.resizeArmed = false
		a.syncPaneSizes()
		a.comp.renderFrame() //nolint:contextcheck // UI hit callbacks enqueue work on App's bgCtx
	case <-tc.toast:
		a.toast.visible = false
		a.timers.toastTimer = nil
		a.comp.renderFrame() //nolint:contextcheck // UI hit callbacks enqueue work on App's bgCtx
	case <-tc.spinner:
		a.panels.spinnerFrame = (a.panels.spinnerFrame + 1) % len(spinnerFrames)
		a.syncTimers()       //nolint:contextcheck // syncTimers enqueues label RPCs on App's bgCtx
		a.comp.renderFrame() //nolint:contextcheck // UI hit callbacks enqueue work on App's bgCtx
	case <-tc.drawerPoll:
		a.panels.drawer.pollRefresh(false) //nolint:contextcheck // async refresh uses App's bgCtx
	case <-tc.drawerRefresh:
		a.timers.drawerRefreshArmed = false
		a.panels.drawer.pollRefresh(true) //nolint:contextcheck // async refresh uses App's bgCtx
	}
	return nil
}

func (a *App) handleBackendEvent(ev uv.Event) {
	a.comp.uiDirty = false
	a.input.handleEvent(ev)
	a.input.drainPendingEvents()
	if a.comp.uiDirty || a.loop.frameDirty.Swap(false) {
		a.comp.uiDirty = false
		a.syncTimers()
		a.comp.renderFrame()
	}
}
