package tui

import (
	"bytes"
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func TestNonGraphemeReanchorColorProfiles(t *testing.T) {
	cases := []struct {
		name        string
		profile     colorprofile.Profile
		mustContain []string
		mustNotHave []string
	}{
		{
			name:        "TrueColor preserves 24-bit SGR and OSC 8",
			profile:     colorprofile.TrueColor,
			mustContain: []string{"38;2;255;100;50", "48;2;10;20;30", "\x1b]8;;https://example.com"},
		},
		{
			name:        "ANSI256 downsamples without 24-bit SGR",
			profile:     colorprofile.ANSI256,
			mustContain: []string{"38;5;", "48;5;", "\x1b]8;;https://example.com"},
			mustNotHave: []string{"38;2;", "48;2;"},
		},
		{
			name:        "ANSI downsamples without 24-bit or 256-color SGR",
			profile:     colorprofile.ANSI,
			mustContain: []string{"\x1b[", "\x1b]8;;https://example.com"},
			mustNotHave: []string{"38;2;", "48;2;", "38;5;", "48;5;"},
		},
		{
			name:        "Ascii omits color SGR codes",
			profile:     colorprofile.Ascii,
			mustNotHave: []string{"38;2;", "48;2;", "38;5;", "48;5;"},
		},
		{
			name:        "NoTTY emits zero SGR and zero OSC 8",
			profile:     colorprofile.NoTTY,
			mustContain: []string{"X"},
			mustNotHave: []string{"\x1b[0m", "\x1b[m", "38;", "48;", "\x1b]8;"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var sink bytes.Buffer
			scr := uv.NewTerminalScreen(&sink, uv.Environ{"TERM=xterm-256color"})
			scr.Resize(20, 4)
			scr.SetCell(2, 1, &uv.Cell{Content: "👨‍👩‍👧‍👦", Width: 2})
			scr.SetCell(4, 1, &uv.Cell{
				Content: "X",
				Width:   1,
				Style: uv.Style{
					Fg: ansi.RGBColor{R: 255, G: 100, B: 50},
					Bg: ansi.RGBColor{R: 10, G: 20, B: 30},
				},
				Link: uv.Link{URL: "https://example.com"},
			})

			oc := outerCaps{
				graphemeReported: true,
				graphemeVal:      ansi.ModeNotRecognized,
				colorProfile:     tc.profile,
				colorProfileSet:  true,
			}
			got := string(oc.buildNonGraphemeReanchor(scr, 20, 4, true))
			for _, sub := range tc.mustContain {
				if !strings.Contains(got, sub) {
					t.Fatalf("%s: expected %q in %q", tc.name, sub, got)
				}
			}
			for _, sub := range tc.mustNotHave {
				if strings.Contains(got, sub) {
					t.Fatalf("%s: unexpected %q in %q", tc.name, sub, got)
				}
			}
		})
	}
}
