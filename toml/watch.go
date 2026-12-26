package toml

import (
	"context"
	"time"

	"github.com/jmmaranan/ship"
)

const defaultWatchInterval = 1500 * time.Millisecond

// WatchOptions configures the polling watcher for config.toml and Omarchy themes.
type WatchOptions struct {
	ConfigPath string
	Interval   time.Duration
	OnChange   func(cfg ship.Config, pal ship.Palette, err error)
}

// Watch polls opts.ConfigPath and the active Omarchy theme signature until ctx
// is canceled, invoking opts.OnChange on valid reloads or once per invalid edit.
// It uses stat/generation signatures instead of fsnotify so atomic renames and
// symlink swaps work identically on Linux and macOS.
func Watch(ctx context.Context, opts WatchOptions) error {
	if opts.OnChange == nil {
		return nil
	}
	interval := opts.Interval
	if interval <= 0 {
		interval = defaultWatchInterval
	}
	lastCfgSig := configStatSig(opts.ConfigPath)
	lastOmSig := OmarchySignature()
	var badCfgSig string

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			cfgSig := configStatSig(opts.ConfigPath)
			omSig := OmarchySignature()
			if cfgSig == lastCfgSig && omSig == lastOmSig {
				continue
			}
			cfg, pal, err := reloadConfigAndPalette(opts.ConfigPath)
			if err != nil {
				if cfgSig != badCfgSig {
					badCfgSig = cfgSig
					opts.OnChange(ship.Config{}, ship.Palette{}, err)
				}
				// Advance Omarchy signature so we don't spin on unrelated theme updates.
				lastOmSig = omSig
				continue
			}
			badCfgSig = ""
			lastCfgSig = cfgSig
			lastOmSig = omSig
			opts.OnChange(cfg, pal, nil)
		}
	}
}

func configStatSig(path string) string {
	if path == "" {
		return ""
	}
	return path + "|" + fileStatSig(path)
}

func reloadConfigAndPalette(path string) (ship.Config, ship.Palette, error) {
	cfg := defaultConfigWithKeybinds()
	if path != "" {
		var err error
		cfg, err = Load(path)
		if err != nil {
			return ship.Config{}, ship.Palette{}, err
		}
	}
	pal, err := ResolvePalette(cfg.Theme)
	if err != nil {
		return ship.Config{}, ship.Palette{}, err
	}
	return cfg, pal, nil
}
