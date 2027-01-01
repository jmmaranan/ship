package tui

import "time"

type timerChans struct {
	frame    <-chan time.Time
	docSave  <-chan time.Time
	docGet   <-chan time.Time
	reattach <-chan time.Time
	resize   <-chan time.Time
	toast    <-chan time.Time
	spinner  <-chan time.Time
}

// timerBank owns all single-writer event-loop timers and dynamic spinner ticker.
type timerBank struct {
	frameTimer    *time.Timer
	frameArmed    bool
	docSaveTimer  *time.Timer
	docSaveArmed  bool
	docSaveFireAt time.Time
	docGetTimer   *time.Timer
	docGetArmed   bool
	resizeTimer   *time.Timer
	resizeArmed   bool
	toastTimer    *time.Timer
	reattachTimer *time.Timer
	reattachArmed bool
	spinnerTick   *time.Ticker
	spinnerOn     bool
}

func (tb *timerBank) activeChans() timerChans {
	var tc timerChans
	if tb.frameArmed && tb.frameTimer != nil {
		tc.frame = tb.frameTimer.C
	}
	if tb.docSaveArmed && tb.docSaveTimer != nil {
		tc.docSave = tb.docSaveTimer.C
	}
	if tb.docGetArmed && tb.docGetTimer != nil {
		tc.docGet = tb.docGetTimer.C
	}
	if tb.reattachArmed && tb.reattachTimer != nil {
		tc.reattach = tb.reattachTimer.C
	}
	if tb.resizeArmed && tb.resizeTimer != nil {
		tc.resize = tb.resizeTimer.C
	}
	if tb.toastTimer != nil {
		tc.toast = tb.toastTimer.C
	}
	if tb.spinnerOn && tb.spinnerTick != nil {
		tc.spinner = tb.spinnerTick.C
	}
	return tc
}

func (tb *timerBank) stopAll() {
	stopTimer(tb.frameTimer)
	tb.frameArmed = false
	stopTimer(tb.docSaveTimer)
	tb.docSaveArmed = false
	tb.docSaveFireAt = time.Time{}
	stopTimer(tb.docGetTimer)
	tb.docGetArmed = false
	stopTimer(tb.reattachTimer)
	tb.reattachArmed = false
	stopTimer(tb.resizeTimer)
	tb.resizeArmed = false
	stopTimer(tb.toastTimer)
	tb.toastTimer = nil
	if tb.spinnerTick != nil {
		tb.spinnerTick.Stop()
		tb.spinnerTick = nil
	}
	tb.spinnerOn = false
}

func (tb *timerBank) armFrame(delay time.Duration) {
	if tb.frameArmed {
		return
	}
	if tb.frameTimer == nil {
		tb.frameTimer = time.NewTimer(delay)
	} else {
		resetTimer(tb.frameTimer, delay)
	}
	tb.frameArmed = true
}

func (tb *timerBank) armDocSave(delay time.Duration) {
	fireAt := time.Now().Add(delay)
	if tb.docSaveArmed && !tb.docSaveFireAt.IsZero() && !fireAt.Before(tb.docSaveFireAt) {
		return
	}
	if tb.docSaveTimer == nil {
		tb.docSaveTimer = time.NewTimer(delay)
	} else {
		resetTimer(tb.docSaveTimer, delay)
	}
	tb.docSaveFireAt = fireAt
	tb.docSaveArmed = true
}

func (tb *timerBank) armDocGet(delay time.Duration) {
	if tb.docGetArmed {
		return
	}
	if tb.docGetTimer == nil {
		tb.docGetTimer = time.NewTimer(delay)
	} else {
		resetTimer(tb.docGetTimer, delay)
	}
	tb.docGetArmed = true
}

func (tb *timerBank) armReattach(delay time.Duration) {
	if tb.reattachArmed {
		return
	}
	if tb.reattachTimer == nil {
		tb.reattachTimer = time.NewTimer(delay)
	} else {
		resetTimer(tb.reattachTimer, delay)
	}
	tb.reattachArmed = true
}

func (tb *timerBank) armResize() {
	if tb.resizeTimer == nil {
		tb.resizeTimer = time.NewTimer(resizeDebounce)
	} else {
		resetTimer(tb.resizeTimer, resizeDebounce)
	}
	tb.resizeArmed = true
}

func (tb *timerBank) cancelResize() bool {
	if !tb.resizeArmed {
		return false
	}
	tb.resizeArmed = false
	stopTimer(tb.resizeTimer)
	return true
}

func (tb *timerBank) armToast(d time.Duration) {
	if d <= 0 {
		d = toastDuration
	}
	if tb.toastTimer == nil {
		tb.toastTimer = time.NewTimer(d)
	} else {
		resetTimer(tb.toastTimer, d)
	}
}

func (tb *timerBank) syncSpinner(want bool) {
	if want && !tb.spinnerOn {
		tb.spinnerTick = time.NewTicker(spinnerInterval)
		tb.spinnerOn = true
	} else if !want && tb.spinnerOn {
		if tb.spinnerTick != nil {
			tb.spinnerTick.Stop()
			tb.spinnerTick = nil
		}
		tb.spinnerOn = false
	}
}

func stopTimer(t *time.Timer) {
	if t == nil {
		return
	}
	if !t.Stop() {
		select {
		case <-t.C:
		default:
		}
	}
}

func resetTimer(t *time.Timer, d time.Duration) {
	stopTimer(t)
	t.Reset(d)
}
