package hc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"

	"github.com/jmmaranan/ship"
)

func TestEncodeAndReadFrameRoundTrips(t *testing.T) {
	cases := []struct {
		name    string
		channel uint32
		kind    uint8
		payload []byte
	}{
		{name: "empty", channel: 0, kind: ship.FrameClose, payload: nil},
		{name: "standard", channel: 7, kind: ship.FrameData, payload: []byte("hello world")},
		{name: "large", channel: 42, kind: ship.FrameData, payload: bytes.Repeat([]byte{0xAB}, 512<<10)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := EncodeFrame(tc.channel, tc.kind, tc.payload)
			if err != nil {
				t.Fatalf("EncodeFrame error: %v", err)
			}
			if len(raw) != HeaderSize+len(tc.payload) {
				t.Fatalf("encoded length = %d, want %d", len(raw), HeaderSize+len(tc.payload))
			}
			got, err := ReadFrame(bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("ReadFrame error: %v", err)
			}
			if got.Channel != tc.channel || got.Kind != tc.kind {
				t.Fatalf("header = (%d, %d), want (%d, %d)", got.Channel, got.Kind, tc.channel, tc.kind)
			}
			if !bytes.Equal(got.Payload, tc.payload) {
				t.Fatalf("payload mismatch: len %d != %d", len(got.Payload), len(tc.payload))
			}
		})
	}
}

func TestEncodeFrameRejectsOversizedPayload(t *testing.T) {
	oversized := make([]byte, MaxPayload+1)
	if _, err := EncodeFrame(1, ship.FrameData, oversized); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestReadFrameErrors(t *testing.T) {
	t.Run("clean EOF", func(t *testing.T) {
		_, err := ReadFrame(bytes.NewReader(nil))
		if !ship.IsErrorKind(err, ship.ErrUnavailable) {
			t.Fatalf("err = %v, want ErrUnavailable", err)
		}
		if !errors.Is(err, io.EOF) {
			t.Fatalf("expected wrapped io.EOF, got %v", err)
		}
	})

	t.Run("truncated header", func(t *testing.T) {
		_, err := ReadFrame(bytes.NewReader([]byte{1, 2, 3, 4}))
		if !ship.IsErrorKind(err, ship.ErrIO) {
			t.Fatalf("err = %v, want ErrIO", err)
		}
	})

	t.Run("oversized length header", func(t *testing.T) {
		var hdr [HeaderSize]byte
		binary.LittleEndian.PutUint32(hdr[0:4], 1)
		hdr[4] = ship.FrameData
		binary.LittleEndian.PutUint32(hdr[5:9], MaxPayload+1)
		_, err := ReadFrame(bytes.NewReader(hdr[:]))
		if !ship.IsErrorKind(err, ship.ErrIO) {
			t.Fatalf("err = %v, want ErrIO", err)
		}
	})

	t.Run("truncated payload", func(t *testing.T) {
		var hdr [HeaderSize]byte
		binary.LittleEndian.PutUint32(hdr[0:4], 2)
		hdr[4] = ship.FrameData
		binary.LittleEndian.PutUint32(hdr[5:9], 10)
		data := append(hdr[:], []byte("short")...)
		_, err := ReadFrame(bytes.NewReader(data))
		if !ship.IsErrorKind(err, ship.ErrIO) {
			t.Fatalf("err = %v, want ErrIO", err)
		}
	})
}

func TestResizeAndCreditCodecs(t *testing.T) {
	r := EncodeResizePayload(132, 43)
	cols, rows, err := DecodeResizePayload(r[:])
	if err != nil {
		t.Fatalf("DecodeResizePayload error: %v", err)
	}
	if cols != 132 || rows != 43 {
		t.Fatalf("resize = (%d, %d), want (132, 43)", cols, rows)
	}
	if _, _, err = DecodeResizePayload([]byte{1, 2}); !ship.IsErrorKind(err, ship.ErrIO) {
		t.Fatalf("short resize err = %v, want ErrIO", err)
	}

	c := EncodeCreditPayload(InitialWindow)
	n, err := DecodeCreditPayload(c[:])
	if err != nil {
		t.Fatalf("DecodeCreditPayload error: %v", err)
	}
	if n != InitialWindow {
		t.Fatalf("credit = %d, want %d", n, InitialWindow)
	}
	if _, err = DecodeCreditPayload([]byte{1, 2, 3}); !ship.IsErrorKind(err, ship.ErrIO) {
		t.Fatalf("short credit err = %v, want ErrIO", err)
	}
}

func TestControlFrameWritesZeroAllocs(t *testing.T) {
	c := &Client{
		w:         io.Discard,
		writeQ:    make([]writeItem, 0, 16),
		writeWake: make(chan struct{}, 1),
		writeStop: make(chan struct{}),
		writeDone: make(chan struct{}),
	}
	go c.writeLoop()
	t.Cleanup(func() {
		close(c.writeStop)
		<-c.writeDone
	})
	checks := []struct {
		name string
		fn   func()
	}{
		{"credit", func() { _ = c.writeCredit(3, 1024) }},
		{"resize", func() { _ = c.writeResize(3, 120, 40) }},
		{"focus", func() { _ = c.writeFocus(3, true) }},
		{"emptyClose", func() { _ = c.writeEmptyClose(3) }},
	}
	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			allocs := testing.AllocsPerRun(100, tc.fn)
			if allocs != 0 {
				t.Fatalf("%s allocated %.2f times per run, want 0", tc.name, allocs)
			}
		})
	}
}
