package hc

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"path"
	"time"

	"github.com/jmmaranan/ship"
)

const putAbortTimeout = 2 * time.Second

// Subscribe implements ship.CoreClient.
func (c *Client) Subscribe(ctx context.Context) (ship.EventStream, error) {
	var res struct {
		Channel   *uint32         `json:"channel"`
		Seq       uint64          `json:"seq"`
		Terminals []ship.Terminal `json:"terminals"`
	}
	if err := c.callOpen(ctx, "events.subscribe", struct{}{}, &res); err != nil {
		return nil, err
	}
	if res.Channel == nil || *res.Channel == 0 {
		c.finishOpen()
		return nil, &ship.Error{
			Kind:    ship.ErrNeedsFramed,
			Op:      "events.subscribe",
			Message: "herdr-core did not allocate a framed event channel",
		}
	}
	es := newEventStream(c, *res.Channel, res.Seq, res.Terminals)
	c.registerStream(*res.Channel, es)
	return es, nil
}

// ListTerminals implements ship.CoreClient.
func (c *Client) ListTerminals(ctx context.Context, all bool, labels map[string]string) ([]ship.Terminal, []ship.Machine, error) {
	params := struct {
		All    bool              `json:"all,omitempty"`
		Labels map[string]string `json:"labels,omitempty"`
	}{All: all, Labels: labels}
	var res struct {
		Terminals []ship.Terminal `json:"terminals"`
		Machines  []ship.Machine  `json:"machines"`
	}
	if err := c.Call(ctx, "terminal.list", params, &res); err != nil {
		return nil, nil, err
	}
	if res.Terminals == nil {
		res.Terminals = []ship.Terminal{}
	}
	if res.Machines == nil {
		res.Machines = []ship.Machine{}
	}
	return res.Terminals, res.Machines, nil
}

// GetTerminal implements ship.CoreClient.
func (c *Client) GetTerminal(ctx context.Context, terminal string) (ship.Terminal, error) {
	var res ship.Terminal
	err := c.Call(ctx, "terminal.get", struct {
		Terminal string `json:"terminal"`
	}{Terminal: terminal}, &res)
	return res, err
}

// RunTerminal implements ship.CoreClient.
func (c *Client) RunTerminal(ctx context.Context, req ship.RunRequest) (ship.Terminal, error) { //nolint:gocritic // hugeParam: interface signature fixed in ship.CoreClient
	var res ship.Terminal
	err := c.Call(ctx, "terminal.run", req, &res)
	return res, err
}

// ReadTerminal implements ship.CoreClient.
func (c *Client) ReadTerminal(ctx context.Context, terminal string, lines uint32) (ship.ReadResult, error) {
	params := struct {
		Terminal string `json:"terminal"`
		Lines    uint32 `json:"lines,omitempty"`
	}{Terminal: terminal, Lines: lines}
	var res ship.ReadResult
	err := c.Call(ctx, "terminal.read", params, &res)
	return res, err
}

// Attach implements ship.CoreClient.
func (c *Client) Attach(ctx context.Context, req ship.AttachRequest) (ship.Stream, error) {
	var res struct {
		Channel             uint32        `json:"channel"`
		Terminal            ship.Terminal `json:"terminal"`
		ResizeNotifications bool          `json:"resize_notifications"`
		AutomaticInput      bool          `json:"automatic_input"`
	}
	if err := c.callOpen(ctx, "terminal.attach", req, &res); err != nil {
		return nil, err
	}
	if res.Channel == 0 {
		c.finishOpen()
		return nil, &ship.Error{
			Kind:    ship.ErrNeedsFramed,
			Op:      "terminal.attach",
			Message: "herdr-core returned zero attach channel",
		}
	}
	s := newStream(c, res.Channel, &res.Terminal, res.ResizeNotifications, res.AutomaticInput)
	c.registerStream(res.Channel, s)
	return s, nil
}

// Send implements ship.CoreClient.
func (c *Client) Send(ctx context.Context, req ship.SendRequest) (ship.SendResult, error) { //nolint:gocritic // hugeParam: interface signature fixed in ship.CoreClient
	var res ship.SendResult
	err := c.Call(ctx, "terminal.send", req, &res)
	return res, err
}

// SendKeys implements ship.CoreClient.
func (c *Client) SendKeys(ctx context.Context, terminal string, keys []string) (uint64, error) {
	if keys == nil {
		keys = []string{}
	}
	params := struct {
		Terminal string   `json:"terminal"`
		Keys     []string `json:"keys"`
	}{Terminal: terminal, Keys: keys}
	var res struct {
		Turn uint64 `json:"turn"`
	}
	if err := c.Call(ctx, "terminal.keys", params, &res); err != nil {
		return 0, err
	}
	return res.Turn, nil
}

// Interrupt implements ship.CoreClient.
func (c *Client) Interrupt(ctx context.Context, terminal string, timeoutSec *float64) (outcome, key string, err error) {
	params := struct {
		Terminal string   `json:"terminal"`
		Timeout  *float64 `json:"timeout,omitempty"`
	}{Terminal: terminal, Timeout: timeoutSec}
	var res struct {
		Outcome string `json:"outcome"`
		Key     string `json:"key"`
	}
	if callErr := c.Call(ctx, "terminal.interrupt", params, &res); callErr != nil {
		return "", "", callErr
	}
	return res.Outcome, res.Key, nil
}

// KillTerminal implements ship.CoreClient.
func (c *Client) KillTerminal(ctx context.Context, terminal string) (ship.Terminal, error) {
	var res ship.Terminal
	err := c.Call(ctx, "terminal.kill", struct {
		Terminal string `json:"terminal"`
	}{Terminal: terminal}, &res)
	return res, err
}

// RemoveTerminal implements ship.CoreClient.
func (c *Client) RemoveTerminal(ctx context.Context, terminal string) error {
	return c.Call(ctx, "terminal.rm", struct {
		Terminal string `json:"terminal"`
	}{Terminal: terminal}, nil)
}

// SetKeep implements ship.CoreClient.
func (c *Client) SetKeep(ctx context.Context, terminal string, keep bool) (ship.Terminal, error) {
	var res ship.Terminal
	err := c.Call(ctx, "terminal.keep", struct {
		Terminal string `json:"terminal"`
		Keep     bool   `json:"keep"`
	}{Terminal: terminal, Keep: keep}, &res)
	return res, err
}

// SetLabels implements ship.CoreClient.
func (c *Client) SetLabels(ctx context.Context, terminal string, labels map[string]string) (ship.Terminal, error) {
	if labels == nil {
		labels = map[string]string{}
	}
	var res ship.Terminal
	err := c.Call(ctx, "terminal.label", struct {
		Terminal string            `json:"terminal"`
		Labels   map[string]string `json:"labels"`
	}{Terminal: terminal, Labels: labels}, &res)
	return res, err
}

// PutFile implements ship.CoreClient.
func (c *Client) PutFile(ctx context.Context, terminal, name string, data []byte) (string, error) {
	if terminal == "" {
		return "", invalidErr("terminal.put", "terminal address must not be empty")
	}
	if len(data) > MaxPutBytes {
		return "", invalidErr("terminal.put", "file exceeds 8 MiB limit")
	}
	cleanName := sanitizeUploadName(name)
	machine, _ := ship.SplitAddr(terminal)
	if len(data) <= MaxPutChunkBytes || machine != "" {
		var res struct {
			Path string `json:"path"`
		}
		err := c.Call(ctx, "terminal.put", struct {
			Terminal string `json:"terminal"`
			Name     string `json:"name"`
			Data     string `json:"data"`
		}{
			Terminal: terminal,
			Name:     cleanName,
			Data:     base64.StdEncoding.EncodeToString(data),
		}, &res)
		return res.Path, err
	}
	return c.putFileChunked(ctx, terminal, cleanName, data)
}

func sanitizeUploadName(name string) string {
	base := path.Base(name)
	if base == "" || base == "." || base == "/" {
		return "file"
	}
	return base
}

func (c *Client) putFileChunked(ctx context.Context, terminal, name string, data []byte) (string, error) {
	var idBuf [16]byte
	if _, err := rand.Read(idBuf[:]); err != nil {
		return "", wrapIOErr("terminal.put_begin", "generate transfer id", err)
	}
	transferID := hex.EncodeToString(idBuf[:])
	if err := c.Call(ctx, "terminal.put_begin", struct {
		Terminal string `json:"terminal"`
		Name     string `json:"name"`
		Bytes    int    `json:"bytes"`
		Transfer string `json:"transfer"`
	}{Terminal: terminal, Name: name, Bytes: len(data), Transfer: transferID}, nil); err != nil {
		return "", err
	}
	abort := func() { //nolint:contextcheck // abort must run even when caller ctx is canceled or expired
		abortCtx, cancel := context.WithTimeout(context.Background(), putAbortTimeout)
		defer cancel()
		_ = c.Call(abortCtx, "terminal.put_abort", struct {
			Transfer string `json:"transfer"`
		}{Transfer: transferID}, nil)
	}
	for offset := 0; offset < len(data); offset += MaxPutChunkBytes {
		end := min(offset+MaxPutChunkBytes, len(data))
		if err := c.Call(ctx, "terminal.put_chunk", struct {
			Transfer string `json:"transfer"`
			Offset   int    `json:"offset"`
			Data     string `json:"data"`
		}{
			Transfer: transferID,
			Offset:   offset,
			Data:     base64.StdEncoding.EncodeToString(data[offset:end]),
		}, nil); err != nil {
			abort()
			return "", err
		}
	}
	var res struct {
		Path string `json:"path"`
	}
	if err := c.Call(ctx, "terminal.put_finish", struct {
		Transfer string `json:"transfer"`
	}{Transfer: transferID}, &res); err != nil {
		abort()
		return "", err
	}
	return res.Path, nil
}

// ListTemplates implements ship.CoreClient.
func (c *Client) ListTemplates(ctx context.Context) ([]ship.Template, error) {
	var res struct {
		Templates []ship.Template `json:"templates"`
	}
	if err := c.Call(ctx, "templates.list", struct{}{}, &res); err != nil {
		return nil, err
	}
	if res.Templates == nil {
		res.Templates = []ship.Template{}
	}
	return res.Templates, nil
}

// ListMachines implements ship.CoreClient.
func (c *Client) ListMachines(ctx context.Context) ([]ship.Machine, error) {
	var res struct {
		Machines []ship.Machine `json:"machines"`
	}
	if err := c.Call(ctx, "machine.list", struct{}{}, &res); err != nil {
		return nil, err
	}
	if res.Machines == nil {
		res.Machines = []ship.Machine{}
	}
	return res.Machines, nil
}

// AddMachine implements ship.CoreClient.
func (c *Client) AddMachine(ctx context.Context, req ship.MachineAddRequest) (ship.Machine, error) {
	var res ship.Machine
	err := c.Call(ctx, "machine.add", req, &res)
	return res, err
}

// ConnectMachine implements ship.CoreClient.
func (c *Client) ConnectMachine(ctx context.Context, machine string) (ship.Machine, error) {
	var res ship.Machine
	err := c.Call(ctx, "machine.connect", struct {
		Machine string `json:"machine"`
	}{Machine: machine}, &res)
	return res, err
}

// RenameMachine implements ship.CoreClient.
func (c *Client) RenameMachine(ctx context.Context, machine, newName string) (ship.Machine, error) {
	var res ship.Machine
	err := c.Call(ctx, "machine.rename", struct {
		Machine string `json:"machine"`
		NewName string `json:"new_name"`
	}{Machine: machine, NewName: newName}, &res)
	return res, err
}

// RemoveMachine implements ship.CoreClient.
func (c *Client) RemoveMachine(ctx context.Context, machine string) error {
	return c.Call(ctx, "machine.rm", struct {
		Machine string `json:"machine"`
	}{Machine: machine}, nil)
}

// DocGet implements ship.CoreClient.
func (c *Client) DocGet(ctx context.Context, name, machine string) (ship.DocSnapshot, error) {
	params := struct {
		Name string `json:"name"`
		On   string `json:"on,omitempty"`
	}{Name: name, On: machine}
	var res ship.DocSnapshot
	err := c.Call(ctx, "doc.get", params, &res)
	return res, err
}

func encodeJSONNoEscape(value any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte{'\n'}), nil
}

// DocSet implements ship.CoreClient.
func (c *Client) DocSet(ctx context.Context, name, machine string, value any, version uint64) (uint64, error) {
	if value == nil {
		return 0, invalidErr("doc.set", "document value must not be nil")
	}
	raw, err := encodeJSONNoEscape(value)
	if err != nil {
		return 0, invalidErr("doc.set", "marshal document value")
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return 0, invalidErr("doc.set", "document value must not be JSON null")
	}
	if len(raw) > MaxDocBytes {
		return 0, invalidErr("doc.set", "document value exceeds 1 MiB limit")
	}
	params := struct {
		Name    string          `json:"name"`
		On      string          `json:"on,omitempty"`
		Value   json.RawMessage `json:"value"`
		Version uint64          `json:"version"`
	}{Name: name, On: machine, Value: raw, Version: version}
	var res struct {
		Version uint64 `json:"version"`
	}
	if callErr := c.Call(ctx, "doc.set", params, &res); callErr != nil {
		return 0, callErr
	}
	return res.Version, nil
}

// DocDelete implements ship.CoreClient.
func (c *Client) DocDelete(ctx context.Context, name, machine string, version uint64) (uint64, error) {
	params := struct {
		Name    string          `json:"name"`
		On      string          `json:"on,omitempty"`
		Value   json.RawMessage `json:"value"`
		Version uint64          `json:"version"`
	}{Name: name, On: machine, Value: json.RawMessage("null"), Version: version}
	var res struct {
		Version uint64 `json:"version"`
	}
	if err := c.Call(ctx, "doc.set", params, &res); err != nil {
		return 0, err
	}
	return res.Version, nil
}
