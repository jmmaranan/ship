package vt

import (
	"sync/atomic"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

// Input mode bit flags stored in inputModes.bits (lock-free atomic mirror).
const (
	modeDECCKM    uint64 = 1 << iota // ?1h application cursor keys
	modeDECNKM                       // ?66h application keypad
	modeDECBKM                       // ?67h backarrow key mode
	modeAltScroll                    // ?1007h alternate screen mouse wheel -> cursor keys
	modeFocus                        // ?1004h focus reporting
	modeBracketed                    // ?2004h bracketed paste
	modeColorSch                     // ?2031h color scheme updates
	modeInBandRsz                    // ?2048h in-band resize reports
	modeAltScreen                    // currently on alternate screen
	modeLFNL                         // ANSIMode 20 line feed / new line
	modeSyncOut                      // ?2026h synchronized output
	modeDECOM                        // ?6h origin mode
	modeDECLRMM                      // ?69h left/right margin mode
	modeAutoWrap                     // ?7h autowrap mode (DECAWM; default on)
)

const (
	mouseTrackNone   uint64 = 0
	mouseTrackX10    uint64 = 9
	mouseTrackNormal uint64 = 1000
	mouseTrackButton uint64 = 1002
	mouseTrackAny    uint64 = 1003

	mouseEncX10      uint64 = 0
	mouseEncUTF8     uint64 = 1005
	mouseEncSGR      uint64 = 1006
	mouseEncURXVT    uint64 = 1015
	mouseEncSGRPixel uint64 = 1016

	kittyStackMax = 8
	kittyFlagMask = 0x1f
)

// inputModes mirrors DEC modes, per-screen Kitty keyboard stacks, and xterm
// modifyOtherKeys into lock-free atomics for fast input encoding without locking emu.
type inputModes struct {
	bits       atomic.Uint64
	mouseTrack atomic.Uint64
	mouseEnc   atomic.Uint64
	kittyFlags atomic.Uint32
	modOther   atomic.Uint32

	// Guarded by PaneVT.mu (mutated only from cvt parser callbacks / hooks).
	activeScreen int
	kittyCur     [2]uint8
	kittyStack   [2][]uint8
	modOtherLvl  uint8
	mouseSet     map[uint64]bool
	mouseEncSet  map[uint64]bool
}

func newInputModes() *inputModes {
	m := &inputModes{
		mouseSet:    make(map[uint64]bool),
		mouseEncSet: make(map[uint64]bool),
	}
	m.bits.Store(modeAutoWrap)
	return m
}

func (m *inputModes) resetAll() {
	m.bits.Store(modeAutoWrap)
	m.mouseTrack.Store(mouseTrackNone)
	m.mouseEnc.Store(mouseEncX10)
	m.kittyFlags.Store(0)
	m.modOther.Store(0)
	m.kittyCur = [2]uint8{}
	m.kittyStack = [2][]uint8{}
	m.modOtherLvl = 0
	clear(m.mouseSet)
	clear(m.mouseEncSet)
}

func (m *inputModes) softReset() {
	// Per cvt v1.1.0 & xterm DECSTR: reset cursor/keypad/origin/modifyOtherKeys,
	// re-enable autowrap, and preserve Kitty keyboard stacks.
	m.setBit(modeDECCKM, false)
	m.setBit(modeDECNKM, false)
	m.setBit(modeDECOM, false)
	m.setBit(modeDECLRMM, false)
	m.setBit(modeAutoWrap, true)
	m.modOtherLvl = 0
	m.modOther.Store(0)
}

func (m *inputModes) setBit(bit uint64, on bool) {
	for {
		old := m.bits.Load()
		next := old &^ bit
		if on {
			next |= bit
		}
		if m.bits.CompareAndSwap(old, next) {
			return
		}
	}
}

func (m *inputModes) hasBit(bit uint64) bool {
	return m.bits.Load()&bit != 0
}

func (m *inputModes) setAltScreen(on bool) {
	m.setBit(modeAltScreen, on)
	if on {
		m.activeScreen = 1
	} else {
		m.activeScreen = 0
	}
	m.kittyFlags.Store(uint32(m.kittyCur[m.activeScreen]))
}

func (m *inputModes) setDECMode(mode ansi.Mode, on bool) {
	if am, ok := mode.(ansi.ANSIMode); ok {
		if am == ansi.ModeLineFeedNewLine {
			m.setBit(modeLFNL, on)
		}
		return
	}
	dm, ok := mode.(ansi.DECMode)
	if !ok {
		return
	}
	if m.setSimpleDECMode(dm, on) {
		return
	}
	if dm < 0 {
		return
	}
	m.setMouseDECMode(uint64(dm), on)
}

func (m *inputModes) setSimpleDECMode(dm ansi.DECMode, on bool) bool {
	switch dm {
	case ansi.ModeCursorKeys:
		m.setBit(modeDECCKM, on)
	case ansi.ModeNumericKeypad:
		m.setBit(modeDECNKM, on)
	case ansi.DECMode(67):
		m.setBit(modeDECBKM, on)
	case ansi.ModeOrigin:
		m.setBit(modeDECOM, on)
	case ansi.ModeAutoWrap:
		m.setBit(modeAutoWrap, on)
	case ansi.ModeLeftRightMargin:
		m.setBit(modeDECLRMM, on)
	case ansi.ModeSynchronizedOutput:
		m.setBit(modeSyncOut, on)
	case ansi.DECMode(1007):
		m.setBit(modeAltScroll, on)
	case ansi.ModeFocusEvent:
		m.setBit(modeFocus, on)
	case ansi.ModeBracketedPaste:
		m.setBit(modeBracketed, on)
	case ansi.ModeLightDark:
		m.setBit(modeColorSch, on)
	case ansi.ModeInBandResize:
		m.setBit(modeInBandRsz, on)
	default:
		return false
	}
	return true
}

func (m *inputModes) setMouseDECMode(num uint64, on bool) {
	switch num {
	case mouseTrackX10, mouseTrackNormal, mouseTrackButton, mouseTrackAny:
		if on {
			m.mouseSet[num] = true
		} else {
			delete(m.mouseSet, num)
		}
		m.recomputeMouseTrack()
	case mouseEncUTF8, mouseEncSGR, mouseEncURXVT, mouseEncSGRPixel:
		if on {
			switch num {
			case mouseEncSGR:
				delete(m.mouseEncSet, mouseEncSGRPixel)
			case mouseEncSGRPixel:
				delete(m.mouseEncSet, mouseEncSGR)
			}
			m.mouseEncSet[num] = true
		} else {
			delete(m.mouseEncSet, num)
		}
		m.recomputeMouseEnc()
	}
}

func (m *inputModes) recomputeMouseTrack() {
	order := [...]uint64{mouseTrackAny, mouseTrackButton, mouseTrackNormal, mouseTrackX10}
	for _, mode := range order {
		if m.mouseSet[mode] {
			m.mouseTrack.Store(mode)
			return
		}
	}
	m.mouseTrack.Store(mouseTrackNone)
}

func (m *inputModes) recomputeMouseEnc() {
	order := [...]uint64{mouseEncSGRPixel, mouseEncSGR, mouseEncURXVT, mouseEncUTF8}
	for _, enc := range order {
		if m.mouseEncSet[enc] {
			m.mouseEnc.Store(enc)
			return
		}
	}
	m.mouseEnc.Store(mouseEncX10)
}

func (m *inputModes) registerHooks(emu *cvt.Emulator) {
	emu.RegisterCsiHandler(ansi.Command('>', 0, 'u'), func(params ansi.Params) bool {
		flags, _, _ := params.Param(0, 0)
		m.pushKitty(uint8(flags & kittyFlagMask))
		return false
	})
	emu.RegisterCsiHandler(ansi.Command('<', 0, 'u'), func(params ansi.Params) bool {
		n, _, _ := params.Param(0, 1)
		m.popKitty(max(n, 1))
		return false
	})
	emu.RegisterCsiHandler(ansi.Command('=', 0, 'u'), func(params ansi.Params) bool {
		flags, _, _ := params.Param(0, 0)
		mode, _, _ := params.Param(1, 1)
		m.setKitty(uint8(flags&kittyFlagMask), mode)
		return false
	})
	emu.RegisterCsiHandler(ansi.Command('>', 0, 'm'), func(params ansi.Params) bool {
		m.handleModifyOtherKeysSet(params)
		return false
	})
	emu.RegisterCsiHandler(ansi.Command('>', 0, 'n'), func(params ansi.Params) bool {
		if p0, _, _ := params.Param(0, 0); p0 == 4 {
			m.modOtherLvl = 0
			m.modOther.Store(0)
		}
		return false
	})
	emu.RegisterCsiHandler(ansi.Command(0, '!', 'p'), func(ansi.Params) bool {
		m.softReset()
		return false
	})
	emu.RegisterEscHandler('c', func() bool {
		m.resetAll()
		return false
	})
}

func (m *inputModes) handleModifyOtherKeysSet(params ansi.Params) {
	if len(params) == 0 {
		m.modOtherLvl = 0
		m.modOther.Store(0)
		return
	}
	p0, _, _ := params.Param(0, 0)
	if p0 != 4 {
		return
	}
	if len(params) < 2 {
		m.modOtherLvl = 0
		m.modOther.Store(0)
		return
	}
	lvl, _, _ := params.Param(1, -1)
	if lvl < 0 || lvl > 2 {
		return
	}
	m.modOtherLvl = uint8(lvl)
	m.modOther.Store(uint32(m.modOtherLvl))
}

func (m *inputModes) pushKitty(flags uint8) {
	scr := m.activeScreen
	st := m.kittyStack[scr]
	if len(st) >= kittyStackMax-1 {
		st = st[1:]
	}
	st = append(st, m.kittyCur[scr])
	m.kittyStack[scr] = st
	m.kittyCur[scr] = flags
	m.kittyFlags.Store(uint32(flags))
}

func (m *inputModes) popKitty(n int) {
	scr := m.activeScreen
	st := m.kittyStack[scr]
	if n > len(st) {
		m.kittyCur[scr] = 0
		m.kittyStack[scr] = st[:0]
		m.kittyFlags.Store(0)
		return
	}
	idx := len(st) - n
	m.kittyCur[scr] = st[idx]
	m.kittyStack[scr] = st[:idx]
	m.kittyFlags.Store(uint32(m.kittyCur[scr]))
}

func (m *inputModes) setKitty(flags uint8, mode int) {
	scr := m.activeScreen
	switch mode {
	case 1:
		m.kittyCur[scr] = flags
	case 2:
		m.kittyCur[scr] |= flags
	case 3:
		m.kittyCur[scr] &^= flags
	default:
		return
	}
	m.kittyFlags.Store(uint32(m.kittyCur[scr]))
}

// KeyboardState returns the active Kitty keyboard flags and xterm modifyOtherKeys level.
func (p *PaneVT) KeyboardState() (kittyFlags, modifyOtherKeys uint8) {
	return uint8(p.modes.kittyFlags.Load() & 0xff), uint8(p.modes.modOther.Load() & 0xff)
}

// MouseTrackingEnabled reports whether any DEC mouse tracking mode is active.
func (p *PaneVT) MouseTrackingEnabled() bool {
	return p.modes.mouseTrack.Load() != mouseTrackNone
}

// MouseAnyMotionEnabled reports whether ?1003h (any-event mouse motion) is active.
func (p *PaneVT) MouseAnyMotionEnabled() bool {
	return p.modes.mouseTrack.Load() == mouseTrackAny
}

// MousePixelEnabled reports whether DEC mode ?1016h (SGR-Pixel mouse encoding) is active.
func (p *PaneVT) MousePixelEnabled() bool {
	return p.modes.mouseTrack.Load() != mouseTrackNone && p.modes.mouseEnc.Load() == mouseEncSGRPixel
}

// BracketedPasteEnabled reports whether DEC mode ?2004h is active.
func (p *PaneVT) BracketedPasteEnabled() bool {
	return p.modes.hasBit(modeBracketed)
}

// FocusReportingEnabled reports whether DEC mode ?1004h is active.
func (p *PaneVT) FocusReportingEnabled() bool {
	return p.modes.hasBit(modeFocus)
}

// InBandResizeEnabled reports whether DEC mode ?2048h is active.
func (p *PaneVT) InBandResizeEnabled() bool {
	return p.modes.hasBit(modeInBandRsz)
}

// ColorSchemeUpdatesEnabled reports whether DEC mode ?2031h is active.
func (p *PaneVT) ColorSchemeUpdatesEnabled() bool {
	return p.modes.hasBit(modeColorSch)
}
