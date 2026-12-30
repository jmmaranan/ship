// Command ship launches the ship v2 terminal workspace multiplexer.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/hc"
	"github.com/jmmaranan/ship/toml"
	"github.com/jmmaranan/ship/tui"
)

var version = "v2.0.0-dev"

type cliFlags struct {
	session string
	socket  string
	config  string
	theme   string
	doc     string
	version bool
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
	fs.StringVar(&f.config, "config", "", "path to ship config.toml")
	fs.StringVar(&f.config, "c", "", "path to ship config.toml (shorthand)")
	fs.StringVar(&f.theme, "theme", "", "override theme palette")
	fs.StringVar(&f.doc, "doc", ship.DocHerdrApp, "layout document name")
	fs.BoolVar(&f.version, "version", false, "print version and exit")
	fs.BoolVar(&f.version, "v", false, "print version and exit (shorthand)")
	if err := fs.Parse(args); err != nil {
		return cliFlags{}, err
	}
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
	if f.version {
		_, _ = fmt.Fprintf(stdout, "ship %s\n", version)
		return 0
	}
	cfgPath, cfg, pal, err := loadConfigAndPalette(&f)
	if err != nil {
		printError(stderr, err)
		return 2
	}
	caller := resolveCaller(f.session, f.socket, getenv)
	connCtx, connCancel := context.WithTimeout(context.Background(), 10*time.Second)
	client, err := hc.Connect(connCtx, hc.ConnectOptions{
		Socket:  f.socket,
		Session: f.session,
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

	app, err := tui.New(newTUIOptions(client, &f, &cfg, &pal, cfgPath, caller))
	if err != nil {
		printError(stderr, err)
		return 1
	}
	return runAppWithWatch(app.Run, app, &f, cfgPath, stderr)
}

func newTUIOptions(
	client ship.CoreClient,
	f *cliFlags,
	cfg *ship.Config,
	pal *ship.Palette,
	cfgPath, caller string,
) tui.Options {
	docName := f.doc
	if docName == "" {
		docName = ship.DocHerdrApp
	}
	return tui.Options{
		Client: client,
		Reconnect: func(ctx context.Context) (ship.CoreClient, error) {
			return hc.Connect(ctx, hc.ConnectOptions{
				Socket:  f.socket,
				Session: f.session,
			})
		},
		Config:  *cfg,
		Palette: *pal,
		DocName: docName,
		Caller:  caller,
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
