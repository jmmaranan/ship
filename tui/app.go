// Package tui implements the single-writer ultraviolet terminal multiplexer
// shell, atomic DEC Mode 2026 + Kitty graphics compositor, composable chrome
// surfaces, immediate-mode HitMap mouse router, and ship.Controller IPC seam.
package tui

import (
	"context"
	"image/color"
	"sync"
	"sync/atomic"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

const (
	frameCoalesceDelay     = 4 * time.Millisecond
	docSaveDebounce        = 50 * time.Millisecond
	resizeDebounce         = 16 * time.Millisecond
	altResizeFallbackDelay = 40 * time.Millisecond
	ownResizeEchoWindow    = 2 * time.Second
	toastDuration          = 3 * time.Second
	spinnerInterval        = 100 * time.Millisecond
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
	Client      ship.CoreClient
	Reconnect   func(ctx context.Context) (ship.CoreClient, error)
	Config      ship.Config
	Palette     ship.Palette
	DocName     string
	Caller      string
	Backend     TerminalBackend
	NoAutoSpawn bool
	OnReload    func() (ship.Config, ship.Palette, error)
}

type uvTerminalBackend struct {
	term *uv.Terminal
}

func defaultTerminalBackend() TerminalBackend {
	term, err := uv.ControllingTerminal()
	if err != nil {
		term = uv.DefaultTerminal()
	}
	return &uvTerminalBackend{term: term}
}

func (b *uvTerminalBackend) Screen() *uv.TerminalScreen       { return b.term.Screen() }
func (b *uvTerminalBackend) Events() <-chan uv.Event          { return b.term.Events() }
func (b *uvTerminalBackend) GetWinsize() (*uv.Winsize, error) { return b.term.GetWinsize() }
func (b *uvTerminalBackend) Start() error                     { return b.term.Start() }
func (b *uvTerminalBackend) Stop() error                      { return b.term.Stop() }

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
	opts    Options
	client  ship.CoreClient
	backend TerminalBackend
	scr     *uv.TerminalScreen

	// State owned exclusively by Run(ctx).
	session           *ship.Session
	cfg               ship.Config
	pal               ship.Palette
	theme             themeTokens
	keymap            *compiledKeymap
	runtimes          map[string]*paneRuntime
	modals            []modalEntry
	nextModalSeq      uint64
	hitmap            HitMap
	drag              dragLatch
	sel               selectionState
	toast             toastState
	width, height     int
	outerFocused      bool
	outerMouseAny     bool
	outerKittyFlags   int
	lastCursor        cursorSnapshot
	cursorSaved       bool
	justResized       bool
	gfxNeedsRehydrate bool
	remoteSizeYielded bool
	uiDirty           bool
	lastRenderAt      time.Time
	gfx               *hostGraphics

	// Input modes & Bento panel state
	prefixArmed        bool
	resizeMode         bool
	scrollMode         bool
	panelFocus         panelID
	panelCursor        [panelCount]int
	spacesScroll       int
	spacesScrollManual bool
	lastSpacesActive   string
	syncSpacesScroll   bool
	herdScroll         int
	herdScrollManual   bool
	lastHerdActive     string
	syncHerdScroll     bool
	herdCursorKey      string
	herdGroupCollapsed map[string]bool
	spacesFolded       bool
	herdFolded         bool
	drawerOpen         bool
	drawerWidth        int
	filesFolded        bool
	changesFolded      bool
	drawer             drawerState
	spinnerFrame       int

	// Sync & persistence tracking
	evStream            ship.EventStream
	knownMachineIDs     map[string]string
	maxSeenDocVersion   map[string]uint64
	docFollowupTries    map[string]int
	docGetInFlight      map[string]bool
	docGetBackoff       map[string]time.Duration
	docGetRetryAt       map[string]time.Time
	docGetToasted       map[string]bool
	docSaveInFlight     int
	docConflictTries    map[string]int
	docSaveBackoff      map[string]time.Duration
	docSaveRetryAt      map[string]time.Time
	docSaveToasted      map[string]bool
	docSaveFireAt       time.Time
	labelSyncInFlight   map[string]bool
	labelSyncSent       map[string]string
	seenSentTurn        map[string]uint64
	inFlightSpaceSpawns map[string]int
	hadSpaces           bool
	localDocLoaded      bool
	autoSpawned         bool
	machineRefreshRun   bool
	reconnecting        bool

	// Timers (all one-shot except spinner while workingCount > 0)
	frameTimer    *time.Timer
	frameArmed    bool
	docSaveTimer  *time.Timer
	docSaveArmed  bool
	docGetTimer   *time.Timer
	docGetArmed   bool
	resizeTimer   *time.Timer
	resizeArmed   bool
	toastTimer    *time.Timer
	reattachTimer *time.Timer
	reattachArmed bool
	spinnerTick   *time.Ticker
	spinnerOn     bool

	// Unbounded single-writer FIFO post queue.
	postMu     sync.Mutex
	postQueue  []func()
	postWake   chan struct{}
	frameWake  chan struct{}
	frameDirty atomic.Bool
	started    atomic.Bool
	loopGID    atomic.Uint64
	done       chan struct{}
	doneOnce   sync.Once
	runCancel  context.CancelFunc
	bgCtx      context.Context
	bgCancel   context.CancelFunc
	mu         sync.Mutex
	closed     bool
	quitReq    bool
	lastErr    error
	wg         sync.WaitGroup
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
	docName := opts.DocName
	if docName == "" {
		docName = ship.DocHerdrApp
	}
	backend := opts.Backend
	if backend == nil {
		backend = defaultTerminalBackend()
	}
	a := &App{
		opts:                opts,
		client:              opts.Client,
		backend:             backend,
		scr:                 backend.Screen(),
		session:             ship.NewSession(ship.SessionOptions{DocName: docName}),
		cfg:                 cfg,
		pal:                 pal,
		theme:               deriveTheme(&pal),
		keymap:              compileKeymap(cfg.PrefixKey, cfg.Keybinds),
		runtimes:            make(map[string]*paneRuntime),
		outerFocused:        true,
		herdGroupCollapsed:  make(map[string]bool),
		drawerWidth:         defaultDrawerWidth,
		drawer:              newDrawerState(),
		knownMachineIDs:     make(map[string]string),
		maxSeenDocVersion:   make(map[string]uint64),
		docFollowupTries:    make(map[string]int),
		docGetInFlight:      make(map[string]bool),
		docGetBackoff:       make(map[string]time.Duration),
		docGetRetryAt:       make(map[string]time.Time),
		docGetToasted:       make(map[string]bool),
		docConflictTries:    make(map[string]int),
		docSaveBackoff:      make(map[string]time.Duration),
		docSaveRetryAt:      make(map[string]time.Time),
		docSaveToasted:      make(map[string]bool),
		labelSyncInFlight:   make(map[string]bool),
		labelSyncSent:       make(map[string]string),
		seenSentTurn:        make(map[string]uint64),
		inFlightSpaceSpawns: make(map[string]int),
		postWake:            make(chan struct{}, 1),
		frameWake:           make(chan struct{}, 1),
		done:                make(chan struct{}),
	}
	a.gfx = newHostGraphics(cfg.KittyGraphics, a.markFrameDirty)
	return a, nil
}

// Run starts the outer terminal backend, subscribes to herdr-core, and drives
// the single-writer event and render loop until ctx is canceled or detach runs.
func (a *App) Run(ctx context.Context) (retErr error) {
	runCtx, runCancel := context.WithCancel(ctx)
	bgCtx, bgCancel := context.WithCancel(context.Background())
	a.mu.Lock()
	a.runCancel = runCancel
	a.bgCtx = bgCtx
	a.bgCancel = bgCancel
	a.closed = false
	a.loopGID.Store(currentGoroutineID())
	a.started.Store(true)
	a.mu.Unlock()

	defer func() { //nolint:contextcheck // teardown flushes docs with a bounded shutdown context decoupled from canceled Run ctx
		rec := recover()
		a.teardown(rec != nil, bgCancel)
		runCancel()
		a.wg.Wait()
		a.loopGID.Store(0)
		a.doneOnce.Do(func() { close(a.done) })
		if rec != nil {
			panic(rec)
		}
	}()

	a.configureOuterTerminal()
	if err := a.backend.Start(); err != nil {
		return err
	}
	a.initSize()
	if a.cfg.KittyGraphics {
		_, _ = a.scr.Write(a.gfx.startProbes())
	}
	_, _ = a.scr.WriteString("\x1b[?1004h\x1b[?2027h")
	_ = a.scr.Flush()

	a.startBootstrap() //nolint:contextcheck // background bootstrap uses App's bgCtx
	a.renderFrame()    //nolint:contextcheck // UI hit callbacks enqueue work on App's bgCtx

	for {
		if a.quitReq || runCtx.Err() != nil {
			return a.lastErr
		}
		if err := a.stepLoop(runCtx); err != nil {
			return err
		}
	}
}

type timerChans struct {
	frame    <-chan time.Time
	docSave  <-chan time.Time
	docGet   <-chan time.Time
	reattach <-chan time.Time
	resize   <-chan time.Time
	toast    <-chan time.Time
	spinner  <-chan time.Time
}

func (a *App) stepLoop(ctx context.Context) error {
	tc := a.activeTimerChans()
	select {
	case <-ctx.Done():
		return nil
	case ev, ok := <-a.backend.Events():
		if !ok {
			return nil
		}
		a.handleBackendEvent(ev) //nolint:contextcheck // event handlers enqueue RPCs on App's bgCtx
	case <-a.postWake:
		a.drainPosts()
		a.syncTimers() //nolint:contextcheck // syncTimers enqueues label RPCs on App's bgCtx
		if a.frameDirty.Load() {
			a.renderOrScheduleFrame() //nolint:contextcheck // UI hit callbacks enqueue work on App's bgCtx
		}
	case <-a.frameWake:
		a.renderOrScheduleFrame() //nolint:contextcheck // UI hit callbacks enqueue work on App's bgCtx
	case <-tc.frame:
		a.frameArmed = false
		a.frameDirty.Store(false)
		a.syncTimers()  //nolint:contextcheck // syncTimers enqueues label RPCs on App's bgCtx
		a.renderFrame() //nolint:contextcheck // UI hit callbacks enqueue work on App's bgCtx
	case <-tc.docSave:
		a.docSaveArmed = false
		a.docSaveFireAt = time.Time{}
		a.flushDirtyDocs() //nolint:contextcheck // async saves use App's bgCtx
	case <-tc.docGet:
		a.docGetArmed = false
		a.retryFailedDocGets() //nolint:contextcheck // async DocGet retries use App's bgCtx
	case <-tc.reattach:
		a.reattachArmed = false
		a.retryDroppedStreams() //nolint:contextcheck // async Attach retries use App's bgCtx
	case <-tc.resize:
		a.resizeArmed = false
		a.syncPaneSizes()
		a.renderFrame() //nolint:contextcheck // UI hit callbacks enqueue work on App's bgCtx
	case <-tc.toast:
		a.toast.visible = false
		a.toastTimer = nil
		a.renderFrame() //nolint:contextcheck // UI hit callbacks enqueue work on App's bgCtx
	case <-tc.spinner:
		a.spinnerFrame = (a.spinnerFrame + 1) % len(spinnerFrames)
		a.syncTimers()  //nolint:contextcheck // syncTimers enqueues label RPCs on App's bgCtx
		a.renderFrame() //nolint:contextcheck // UI hit callbacks enqueue work on App's bgCtx
	}
	return nil
}

func (a *App) handleBackendEvent(ev uv.Event) {
	a.uiDirty = false
	a.handleEvent(ev)
	a.drainPendingEvents()
	if a.uiDirty || a.frameDirty.Swap(false) {
		a.uiDirty = false
		a.syncTimers()
		a.renderFrame()
	}
}

func (a *App) activeTimerChans() timerChans {
	var tc timerChans
	if a.frameArmed && a.frameTimer != nil {
		tc.frame = a.frameTimer.C
	}
	if a.docSaveArmed && a.docSaveTimer != nil {
		tc.docSave = a.docSaveTimer.C
	}
	if a.docGetArmed && a.docGetTimer != nil {
		tc.docGet = a.docGetTimer.C
	}
	if a.reattachArmed && a.reattachTimer != nil {
		tc.reattach = a.reattachTimer.C
	}
	if a.resizeArmed && a.resizeTimer != nil {
		tc.resize = a.resizeTimer.C
	}
	if a.toastTimer != nil {
		tc.toast = a.toastTimer.C
	}
	if a.spinnerOn && a.spinnerTick != nil {
		tc.spinner = a.spinnerTick.C
	}
	return tc
}

func (a *App) configureOuterTerminal() {
	// Disable ultraviolet's internal Mode 2027 writer before Start() to avoid
	// racing TerminalScreen.Write against the reader goroutine.
	a.scr.SetWidthMethod(ansi.GraphemeWidth)
	a.scr.EnterAltScreen()
	// Keep TerminalScreen's own cursor hidden so Flush() never invokes its
	// broken MoveTo (which writes into s.rend.buf without flushing).
	// Outer cursor control is emitted explicitly in flushScreenAndGraphics.
	a.scr.HideCursor()
	a.scr.SetSynchronizedUpdates(true)
	a.scr.EnableBracketedPaste()
	a.scr.SetMouseEncoding(uv.MouseEncodingSGR)
	if a.cfg.Mouse {
		a.scr.SetMouseMode(uv.MouseModeDrag)
	}
	a.scr.SetKeyboardEnhancements(&uv.KeyboardEnhancements{
		DisambiguateEscapeCodes: true,
		ReportAlternateKeys:     true,
	})
}

func (a *App) initSize() {
	ws, err := a.backend.GetWinsize()
	if err == nil && ws != nil && ws.Col > 0 && ws.Row > 0 {
		a.width = int(ws.Col)
		a.height = int(ws.Row)
	} else {
		a.width = max(1, a.scr.Width())
		a.height = max(1, a.scr.Height())
	}
	a.scr.Resize(a.width, a.height)
	a.justResized = true
	a.gfx.clearPrevPlacements()
}
