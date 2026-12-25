// Package hc implements the multiplexed 9-byte framed herdr-core wire transport
// and OpenRPC 1.3.2 JSON-RPC client satisfying ship.CoreClient, ship.Stream, and
// ship.EventStream.
package hc

import (
	"encoding/binary"
	"errors"
	"io"
)

const (
	// HeaderSize is the fixed 9-byte little-endian frame header length.
	HeaderSize = 9
	// MaxPayload caps a single wire frame payload at 16 MiB (matching herdr-core).
	MaxPayload = 16 << 20
	// InitialWindow is herdr-core's initial per-channel byte credit grant (256 KiB).
	InitialWindow = 256 << 10
	// MaxPutBytes is herdr-core's maximum raw upload size for terminal.put* (8 MiB).
	MaxPutBytes = 8 << 20
	// MaxPutChunkBytes is herdr-core's maximum raw chunk size for terminal.put_chunk (1 MiB).
	MaxPutChunkBytes = 1 << 20
	// MaxDocBytes is herdr-core's maximum serialized JSON value size for doc.set (1 MiB).
	MaxDocBytes = 1 << 20
	// MaxEventLineBytes bounds a single incomplete JSON event line in EventStream (8 MiB).
	MaxEventLineBytes = 8 << 20
)

// Frame is one decoded wire message on channel (0 = JSON-RPC control, >=1 = stream/events).
type Frame struct {
	Channel uint32
	Kind    uint8
	Payload []byte
}

// EncodeFrame serializes a channel, kind, and payload into a newly allocated wire frame.
// Payloads larger than MaxPayload return *ship.Error{Kind: ship.ErrInvalid} without panicking.
func EncodeFrame(channel uint32, kind uint8, payload []byte) ([]byte, error) {
	if len(payload) > MaxPayload {
		return nil, invalidErr("hc.EncodeFrame", "frame payload exceeds 16 MiB limit")
	}
	n := len(payload)
	buf := make([]byte, HeaderSize+n)
	binary.LittleEndian.PutUint32(buf[0:4], channel)
	buf[4] = kind
	binary.LittleEndian.PutUint32(buf[5:9], uint32(n)) //nolint:gosec // G115: len(payload) checked <= MaxPayload (16 MiB)
	copy(buf[HeaderSize:], payload)
	return buf, nil
}

// ReadFrame reads a single 9-byte framed wire message from r.
// Clean io.EOF before header byte 0 maps to ship.ErrUnavailable; truncated headers,
// truncated payloads, or lengths exceeding MaxPayload map to ship.ErrIO.
func ReadFrame(r io.Reader) (Frame, error) {
	var hdr [HeaderSize]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		if errors.Is(err, io.EOF) {
			return Frame{}, wrapUnavailableErr("hc.ReadFrame", "connection closed", err)
		}
		return Frame{}, wrapIOErr("hc.ReadFrame", "truncated frame header", err)
	}
	channel := binary.LittleEndian.Uint32(hdr[0:4])
	kind := hdr[4]
	length := binary.LittleEndian.Uint32(hdr[5:9])
	if length > MaxPayload {
		return Frame{}, wrapIOErr("hc.ReadFrame", "frame payload length exceeds 16 MiB", nil)
	}
	var payload []byte
	if length > 0 {
		payload = make([]byte, length)
		if _, err := io.ReadFull(r, payload); err != nil {
			return Frame{}, wrapIOErr("hc.ReadFrame", "truncated frame payload", err)
		}
	}
	return Frame{Channel: channel, Kind: kind, Payload: payload}, nil
}

// EncodeResizePayload encodes cols and rows as little-endian uint16 pairs.
func EncodeResizePayload(cols, rows uint16) [4]byte {
	var buf [4]byte
	binary.LittleEndian.PutUint16(buf[0:2], cols)
	binary.LittleEndian.PutUint16(buf[2:4], rows)
	return buf
}

// DecodeResizePayload decodes a 4-byte little-endian [cols, rows] resize payload.
func DecodeResizePayload(payload []byte) (cols, rows uint16, err error) {
	if len(payload) != 4 {
		return 0, 0, wrapIOErr("hc.DecodeResizePayload", "resize payload must be 4 bytes", nil)
	}
	return binary.LittleEndian.Uint16(payload[0:2]), binary.LittleEndian.Uint16(payload[2:4]), nil
}

// EncodeCreditPayload encodes a byte-credit grant as a 4-byte little-endian uint32.
func EncodeCreditPayload(n uint32) [4]byte {
	var buf [4]byte
	binary.LittleEndian.PutUint32(buf[0:4], n)
	return buf
}

// DecodeCreditPayload decodes a 4-byte little-endian byte-credit payload.
func DecodeCreditPayload(payload []byte) (uint32, error) {
	if len(payload) != 4 {
		return 0, wrapIOErr("hc.DecodeCreditPayload", "credit payload must be 4 bytes", nil)
	}
	return binary.LittleEndian.Uint32(payload[0:4]), nil
}

func formatHeaderInto(buf *[HeaderSize + 4]byte, channel uint32, kind uint8, payloadLen uint32) {
	binary.LittleEndian.PutUint32(buf[0:4], channel)
	buf[4] = kind
	binary.LittleEndian.PutUint32(buf[5:9], payloadLen)
}
