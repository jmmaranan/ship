package tui

import (
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/jmmaranan/ship"
)

const (
	progClaude = "claude"
	progAgy    = "agy"
	progCodex  = "codex"
	progGemini = "gemini"
)

type programSpec struct {
	unicode   string
	nerd      string
	shortName string
	isAgent   bool
	colorFn   func(pal *ship.Palette, th *themeTokens) color.Color
}

var (
	specClaude = programSpec{unicode: "✦", nerd: "\uf0e7", shortName: progClaude, isAgent: true, colorFn: func(p *ship.Palette, _ *themeTokens) color.Color { return p.Focus }}
	specAgy    = programSpec{unicode: "◈", nerd: "\uf135", shortName: progAgy, isAgent: true, colorFn: func(p *ship.Palette, _ *themeTokens) color.Color { return p.Accent }}
	specCodex  = programSpec{unicode: "⬢", nerd: "\uf121", shortName: progCodex, isAgent: true, colorFn: func(p *ship.Palette, _ *themeTokens) color.Color { return p.Green }}
	specGemini = programSpec{unicode: "❖", nerd: "\uf005", shortName: progGemini, isAgent: true, colorFn: func(_ *ship.Palette, th *themeTokens) color.Color { return th.GeminiColor }}
	specAgent  = programSpec{unicode: "◉", nerd: "\uf544", shortName: "", isAgent: true, colorFn: func(p *ship.Palette, _ *themeTokens) color.Color { return p.Blue }}
	specEditor = programSpec{unicode: "✎", nerd: "\ue62b", shortName: "", colorFn: func(p *ship.Palette, _ *themeTokens) color.Color { return p.Green }}
	specGit    = programSpec{unicode: "⎇", nerd: "\ue702", shortName: "", colorFn: func(p *ship.Palette, _ *themeTokens) color.Color { return p.Focus }}
	specShell  = programSpec{unicode: "❯", nerd: "\uf120", shortName: "", colorFn: func(p *ship.Palette, _ *themeTokens) color.Color { return p.Subtext }}
	specCLI    = programSpec{unicode: "▪", nerd: "\uf489", shortName: "", colorFn: func(p *ship.Palette, _ *themeTokens) color.Color { return p.Subtext }}
)

func isRuntimeWrapper(name string) bool {
	switch name {
	case "node", "bun", "deno", "python", "python3", "ruby":
		return true
	default:
		return false
	}
}

func classifyProgramName(raw string) (spec programSpec, shortName string, matched bool) {
	name := strings.ToLower(strings.TrimPrefix(filepath.Base(strings.TrimSpace(raw)), "-"))
	name = strings.TrimSuffix(name, "-mainthread")
	switch name {
	case progClaude, "claude-code":
		return specClaude, progClaude, true
	case progAgy, "antigravity":
		return specAgy, progAgy, true
	case progCodex:
		return specCodex, progCodex, true
	case progGemini:
		return specGemini, progGemini, true
	case "opencode", "pi", "aider", "amp", "cursor", "copilot":
		return specAgent, name, true
	case "nvim", "vim", "hx", "helix":
		return specEditor, name, true
	case "lazygit", "git", "tig":
		return specGit, name, true
	case "sh", "bash", "zsh", "fish", "dash", "ksh", "csh", "tcsh", "nu", "nushell", "elvish", "xonsh", "pwsh":
		return specShell, name, true
	default:
		return specCLI, name, false
	}
}

func foregroundRawName(term *ship.Terminal) string {
	if term == nil || term.Foreground == nil {
		return ""
	}
	if s := strings.TrimSpace(term.Foreground.Name); s != "" {
		return s
	}
	if len(term.Foreground.Argv) > 0 && strings.TrimSpace(term.Foreground.Argv[0]) != "" {
		return term.Foreground.Argv[0]
	}
	return ""
}

func firstNonEmptyCandidate(term *ship.Terminal) (spec programSpec, name string, allowTitleHint bool) {
	if term == nil {
		return specCLI, "", false
	}
	if term.Template != nil && strings.TrimSpace(*term.Template) != "" {
		s, nm, ok := classifyProgramName(*term.Template)
		if ok && s.unicode != specShell.unicode {
			return s, nm, false
		}
		if nm != "" {
			spec, name = s, nm
		}
	}
	// R1: when Foreground reports a known shell or non-wrapper program, trust it
	// directly and never consult OSC window titles (which often contain repo paths).
	if fgRaw := foregroundRawName(term); fgRaw != "" {
		s, nm, _ := classifyProgramName(fgRaw)
		return s, nm, isRuntimeWrapper(nm)
	}
	if len(term.Argv) > 0 && strings.TrimSpace(term.Argv[0]) != "" {
		s, nm, _ := classifyProgramName(term.Argv[0])
		if name == "" || s.unicode != specShell.unicode {
			spec, name = s, nm
		}
		return spec, name, isRuntimeWrapper(name) || spec.unicode == specShell.unicode
	}
	if name == "" {
		spec, name, _ = classifyProgramName(term.DisplayName())
	}
	return spec, name, true
}

func detectProgramSpec(term *ship.Terminal) (spec programSpec, shortName string) {
	spec, name, allowTitle := firstNonEmptyCandidate(term)
	if allowTitle && term != nil && term.Title != "" {
		if tSpec, tName := matchHint(term.Title); tName != "" {
			spec, name = tSpec, tName
		}
	}
	if name == "" && term != nil {
		name = term.DisplayName()
	}
	return spec, name
}

func isAgentTerminal(term *ship.Terminal) bool {
	if term == nil || !term.IsLive() {
		return false
	}
	spec, _ := detectProgramSpec(term)
	if spec.isAgent {
		return true
	}
	return spec.unicode != specShell.unicode && term.Status != nil && term.TriageState() != ""
}

func detectProgram(term *ship.Terminal, iconStyle string, th *themeTokens, pal *ship.Palette) (icon string, brand color.Color, shortName string) {
	spec, name := detectProgramSpec(term)
	shortName = name
	brand = spec.colorFn(pal, th)
	switch iconStyle {
	case iconStyleOff:
		icon = ""
	case iconStyleNerd:
		icon = spec.nerd
	default:
		icon = spec.unicode
	}
	return icon, brand, shortName
}

func isPathOrHostWord(word string) bool {
	if strings.ContainsAny(word, "/\\~@") {
		return true
	}
	return strings.Contains(word, ":/") || strings.Contains(word, ":~")
}

// matchHint discards path/host words before whole-token matching so titles like
// "user@host:~/workspace/claude" or "investigate-crash" never false-match agents.
func matchHint(title string) (spec programSpec, shortName string) {
	for _, word := range strings.Fields(title) {
		if isPathOrHostWord(word) {
			continue
		}
		tokens := strings.FieldsFunc(strings.ToLower(word), func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r)
		})
		for i := range tokens {
			if i+1 < len(tokens) && tokens[i] == progClaude && tokens[i+1] == "code" {
				return specClaude, progClaude
			}
			s, nm, ok := classifyProgramName(tokens[i])
			if ok && s.unicode != specShell.unicode {
				return s, nm
			}
		}
	}
	return programSpec{}, ""
}

func shortenHomePath(cwd string) string {
	if cwd == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return cwd
	}
	home = filepath.Clean(home)
	clean := filepath.Clean(cwd)
	if clean == home {
		return "~"
	}
	prefix := home + string(filepath.Separator)
	if strings.HasPrefix(clean, prefix) {
		return "~/" + strings.TrimPrefix(clean, prefix)
	}
	return cwd
}
