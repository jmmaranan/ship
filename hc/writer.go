package hc

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/jmmaranan/ship"
)

const (
	writeQueued   int32 = 0
	writeCanceled int32 = 1
	writeAccepted int32 = 2

	writeErrDrainTimeout = 500 * time.Millisecond
)

type ctrlFrame struct {
	channel uint32
	kind    uint8
	payload [4]byte
	plen    uint8
}

type writeItem struct {
	raw       []byte
	ctrl      ctrlFrame
	isCtrl    bool
	writtenCh chan error
	state     *atomic.Int32
}

func (c *Client) writeLoop() {
	defer close(c.writeDone)
	var hdrBuf [HeaderSize + 4]byte
	for {
		item, ok := c.popWriteItem()
		if !ok {
			c.drainWriteQueue(wrapUnavailableErr("hc.writeLoop", "client closed", nil))
			return
		}
		if item.state != nil && !item.state.CompareAndSwap(writeQueued, writeAccepted) {
			continue
		}
		var err error
		if item.isCtrl {
			formatHeaderInto(&hdrBuf, item.ctrl.channel, item.ctrl.kind, uint32(item.ctrl.plen))
			copy(hdrBuf[HeaderSize:], item.ctrl.payload[:item.ctrl.plen])
			_, err = c.w.Write(hdrBuf[:HeaderSize+int(item.ctrl.plen)])
		} else {
			_, err = c.w.Write(item.raw)
		}
		if err != nil {
			se := wrapUnavailableErr("hc.writeLoop", "write failed", err)
			if item.writtenCh != nil {
				item.writtenCh <- se
			}
			c.setWriteClosed(se)
			c.drainWriteQueue(se)
			timer := time.NewTimer(writeErrDrainTimeout)
			select {
			case <-c.readDone:
			case <-c.closeStopCh:
			case <-timer.C:
			}
			timer.Stop()
			c.shutdown(se, c.closeRequested.Load())
			_ = c.closer()
			return
		}
		if item.writtenCh != nil {
			item.writtenCh <- nil
		}
	}
}

func (c *Client) popWriteItem() (writeItem, bool) {
	for {
		c.writeMu.Lock()
		if len(c.writeQ) > 0 {
			item := c.writeQ[0]
			c.writeQ[0] = writeItem{}
			c.writeQ = c.writeQ[1:]
			if len(c.writeQ) == 0 {
				c.writeQ = nil
			}
			c.writeMu.Unlock()
			return item, true
		}
		if c.writeClosed {
			c.writeMu.Unlock()
			return writeItem{}, false
		}
		c.writeMu.Unlock()

		select {
		case <-c.writeWake:
		case <-c.writeStop:
			return writeItem{}, false
		}
	}
}

func (c *Client) setWriteClosed(err *ship.Error) {
	c.writeMu.Lock()
	if !c.writeClosed {
		c.writeClosed = true
		c.writeErr = err
	}
	c.writeMu.Unlock()
	wake(c.writeWake)
}

func (c *Client) drainWriteQueue(err *ship.Error) {
	c.writeMu.Lock()
	pending := c.writeQ
	c.writeQ = nil
	c.writeClosed = true
	if c.writeErr == nil {
		c.writeErr = err
	}
	c.writeMu.Unlock()
	for i := range pending {
		if pending[i].writtenCh != nil {
			pending[i].writtenCh <- err
		}
	}
}

func (c *Client) enqueueAsyncFrame(channel uint32, kind uint8, payload []byte) error {
	raw, err := EncodeFrame(channel, kind, payload)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	if c.writeClosed {
		werr := c.writeErr
		c.writeMu.Unlock()
		if werr != nil {
			return werr
		}
		return wrapUnavailableErr("hc.enqueueAsyncFrame", "client closed", nil)
	}
	c.writeQ = append(c.writeQ, writeItem{raw: raw})
	c.writeMu.Unlock()
	wake(c.writeWake)
	return nil
}

func (c *Client) enqueueAsyncCtrl(cf *ctrlFrame) error {
	c.writeMu.Lock()
	if c.writeClosed {
		werr := c.writeErr
		c.writeMu.Unlock()
		if werr != nil {
			return werr
		}
		return wrapUnavailableErr("hc.enqueueAsyncCtrl", "client closed", nil)
	}
	c.writeQ = append(c.writeQ, writeItem{ctrl: *cf, isCtrl: true})
	c.writeMu.Unlock()
	wake(c.writeWake)
	return nil
}

func (c *Client) writeRPC(ctx context.Context, method string, payload []byte, onAccepted, onDropped func()) (written bool, err error) {
	raw, err := EncodeFrame(0, ship.FrameData, payload)
	if err != nil {
		onDropped()
		return false, err
	}
	var state atomic.Int32
	writtenCh := make(chan error, 1)
	c.writeMu.Lock()
	if c.writeClosed {
		werr := c.writeErr
		c.writeMu.Unlock()
		onDropped()
		if werr != nil {
			return false, werr
		}
		return false, wrapUnavailableErr(method, "client closed", nil)
	}
	c.writeQ = append(c.writeQ, writeItem{
		raw:       raw,
		writtenCh: writtenCh,
		state:     &state,
	})
	c.writeMu.Unlock()
	wake(c.writeWake)

	select {
	case werr := <-writtenCh:
		if werr != nil {
			onDropped()
			return false, werr
		}
		return true, nil
	case <-c.done:
		if state.CompareAndSwap(writeQueued, writeCanceled) {
			onDropped()
			return false, c.closedErr(method)
		}
		// Write was already accepted; let caller check respCh for a final reply before EOF.
		select {
		case werr := <-writtenCh:
			if werr != nil {
				return false, werr
			}
		default:
		}
		return true, nil
	case <-ctx.Done():
		if state.CompareAndSwap(writeQueued, writeCanceled) {
			onDropped()
			return false, wrapContextErr(method, ctx.Err())
		}
		onAccepted()
		return false, wrapContextErr(method, ctx.Err())
	}
}

func (c *Client) writeFrame(channel uint32, kind uint8, payload []byte) error {
	return c.enqueueAsyncFrame(channel, kind, payload)
}

func (c *Client) writeCredit(channel, credit uint32) error {
	if credit == 0 {
		return nil
	}
	cf := ctrlFrame{
		channel: channel,
		kind:    ship.FrameCredit,
		payload: EncodeCreditPayload(credit),
		plen:    4,
	}
	return c.enqueueAsyncCtrl(&cf)
}

func (c *Client) writeResize(channel uint32, cols, rows uint16) error {
	cf := ctrlFrame{
		channel: channel,
		kind:    ship.FrameResize,
		payload: EncodeResizePayload(cols, rows),
		plen:    4,
	}
	return c.enqueueAsyncCtrl(&cf)
}

func (c *Client) writeFocus(channel uint32, focused bool) error {
	var p [4]byte
	if focused {
		p[0] = 1
	}
	cf := ctrlFrame{
		channel: channel,
		kind:    ship.FrameFocus,
		payload: p,
		plen:    1,
	}
	return c.enqueueAsyncCtrl(&cf)
}

func (c *Client) writeEmptyClose(channel uint32) error {
	cf := ctrlFrame{
		channel: channel,
		kind:    ship.FrameClose,
		plen:    0,
	}
	return c.enqueueAsyncCtrl(&cf)
}
