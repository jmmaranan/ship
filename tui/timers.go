package tui

import "time"

type timerChans struct {
	frame         <-chan time.Time
	docSave       <-chan time.Time
	docGet        <-chan time.Time
	reattach      <-chan time.Time
	resize        <-chan time.Time
	toast         <-chan time.Time
	spinner       <-chan time.Time
	drawerPoll    <-chan time.Time
	drawerRefresh <-chan time.Time
}

// timerBank owns all single-writer event-loop timers and dynamic spinner ticker.
type timerBank struct {
	frameTimer         *time.Timer
	frameArmed         bool
	docSaveTimer       *time.Timer
	docSaveArmed       bool
	docSaveFireAt      time.Time
	docGetTimer        *time.Timer
	docGetArmed        bool
	resizeTimer        *time.Timer
	resizeArmed        bool
	toastTimer         *time.Timer
	reattachTimer      *time.Timer
	reattachArmed      bool
	spinnerTick        *time.Ticker
	spinnerOn          bool
	drawerPollTick     *time.Ticker
	drawerPollOn       bool
	drawerRefreshTimer *time.Timer
	drawerRefreshArmed bool
}

func timerChan(t *time.Timer, armed bool) <-chan time.Time {
	if armed && t != nil {
		return t.C
	}
	return nil
}

func tickerChan(t *time.Ticker, on bool) <-chan time.Time {
	if on && t != nil {
		return t.C
	}
	return nil
}

func (tb *timerBank) activeChans() timerChans {
	return timerChans{
		frame:         timerChan(tb.frameTimer, tb.frameArmed),
		docSave:       timerChan(tb.docSaveTimer, tb.docSaveArmed),
		docGet:        timerChan(tb.docGetTimer, tb.docGetArmed),
		reattach:      timerChan(tb.reattachTimer, tb.reattachArmed),
		resize:        timerChan(tb.resizeTimer, tb.resizeArmed),
		toast:         timerChan(tb.toastTimer, tb.toastTimer != nil),
		spinner:       tickerChan(tb.spinnerTick, tb.spinnerOn),
		drawerPoll:    tickerChan(tb.drawerPollTick, tb.drawerPollOn),
		drawerRefresh: timerChan(tb.drawerRefreshTimer, tb.drawerRefreshArmed),
	}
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
	if tb.drawerPollTick != nil {
		tb.drawerPollTick.Stop()
		tb.drawerPollTick = nil
	}
	tb.drawerPollOn = false
	tb.cancelDrawerRefresh()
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

func (tb *timerBank) syncDrawerPoll(want bool) {
	if want && !tb.drawerPollOn {
		tb.drawerPollTick = time.NewTicker(drawerPollInterval)
		tb.drawerPollOn = true
	} else if !want && tb.drawerPollOn {
		if tb.drawerPollTick != nil {
			tb.drawerPollTick.Stop()
			tb.drawerPollTick = nil
		}
		tb.drawerPollOn = false
		tb.cancelDrawerRefresh()
	}
}

func (tb *timerBank) armDrawerRefresh(delay time.Duration) {
	if tb.drawerRefreshArmed {
		return
	}
	if tb.drawerRefreshTimer == nil {
		tb.drawerRefreshTimer = time.NewTimer(delay)
	} else {
		resetTimer(tb.drawerRefreshTimer, delay)
	}
	tb.drawerRefreshArmed = true
}

func (tb *timerBank) cancelDrawerRefresh() {
	if !tb.drawerRefreshArmed {
		return
	}
	tb.drawerRefreshArmed = false
	stopTimer(tb.drawerRefreshTimer)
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
