package hc

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmmaranan/ship"
)

func setupIsolatedSession(t *testing.T) (session, rtDir, cfgDir, stateDir string) {
	t.Helper()
	var rnd [4]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	suffix := hex.EncodeToString(rnd[:])
	session = "ship-v2-test-" + suffix
	parentSession := os.Getenv("HC_SESSION")
	if session == "default" || session == parentSession {
		t.Fatalf("refusing to touch live session %q (parent=%q)", session, parentSession)
	}

	baseDir := "/tmp/sh-hc-" + suffix
	rtDir = filepath.Join(baseDir, "rt")
	cfgDir = filepath.Join(baseDir, "cfg")
	stateDir = filepath.Join(baseDir, "state")
	for _, d := range []string{baseDir, rtDir, cfgDir, stateDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatalf("MkdirAll %s: %v", d, err)
		}
	}
	t.Cleanup(func() { _ = os.RemoveAll(baseDir) })
	return session, rtDir, cfgDir, stateDir
}

func assertTempCoreID(t *testing.T, stateDir, wantID string) {
	t.Helper()
	if wantID == "" {
		t.Fatalf("hello returned empty core.id")
	}
	var foundID string
	_ = filepath.WalkDir(stateDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || d.Name() != "core.json" {
			return nil
		}
		raw, readErr := os.ReadFile(p) //nolint:gosec // G304: reading temp core.json created by this test
		if readErr == nil {
			var doc struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(raw, &doc) == nil && doc.ID != "" {
				foundID = doc.ID
				return fs.SkipAll
			}
		}
		return nil
	})
	if foundID == "" {
		t.Fatalf("no core.json found under temp XDG_STATE_HOME %q (refusing to mutate unknown daemon)", stateDir)
	}
	if foundID != wantID {
		t.Fatalf("connected core.id %q != temp core.json id %q (refusing to mutate unknown daemon)", wantID, foundID)
	}
}

func TestLiveIsolatedSessionSmoke(t *testing.T) {
	bin, ok := ResolveBinary("hc")
	if !ok {
		t.Skip("hc binary not installed; skipping isolated live smoke test")
	}
	session, rtDir, cfgDir, stateDir := setupIsolatedSession(t)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	client, err := Connect(ctx, ConnectOptions{
		HCBinary: bin,
		Session:  session,
		ExtraEnv: []string{
			"HC_SOCKET=",
			"XDG_RUNTIME_DIR=" + rtDir,
			"XDG_CONFIG_HOME=" + cfgDir,
			"XDG_STATE_HOME=" + stateDir,
		},
	})
	if err != nil {
		t.Fatalf("Connect isolated hc session %q: %v", session, err)
	}
	ver, core, _ := client.HelloInfo()
	if ver == "" || core.ID == "" {
		_ = client.Close()
		t.Fatalf("unexpected HelloInfo: version=%q core=%+v", ver, core)
	}
	assertTempCoreID(t, stateDir, core.ID)
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer stopCancel()
		_ = client.Call(stopCtx, "server.stop", []any{}, nil)
		_ = client.Close()
	})

	es, err := client.Subscribe(ctx)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = es.Close() }()

	term, err := client.RunTerminal(ctx, ship.RunRequest{
		Argv: []string{"/bin/sh", "-c", "printf 'ship-live-ok\\n'; sleep 2"},
		Size: &ship.InitialSize{Cols: 80, Rows: 24},
	})
	if err != nil {
		t.Fatalf("RunTerminal: %v", err)
	}
	defer func() {
		_, _ = client.KillTerminal(context.Background(), term.Address)
		_ = client.RemoveTerminal(context.Background(), term.Address)
	}()
	waitForLiveCreatedEvent(t, es, term.Address)

	s, err := client.Attach(ctx, ship.AttachRequest{
		Terminal: term.Address,
		Cols:     80,
		Rows:     24,
		History:  50,
	})
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	defer func() { _ = s.Close() }()

	if err = s.Resize(100, 30); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	if err = s.SendInput([]byte("")); err != nil {
		t.Fatalf("SendInput empty: %v", err)
	}

	waitForLiveMarker(t, s, []byte("ship-live-ok"))

	if _, err = client.ListTemplates(ctx); err != nil {
		t.Fatalf("ListTemplates: %v", err)
	}
	verifyLiveDocs(ctx, t, client)
}

func verifyLiveDocs(ctx context.Context, t *testing.T, client *Client) {
	t.Helper()
	snap, err := client.DocGet(ctx, "ship-test-doc", "")
	if err != nil {
		t.Fatalf("DocGet initial: %v", err)
	}
	v1, err := client.DocSet(ctx, "ship-test-doc", "", map[string]string{"hello": "world"}, snap.Version)
	if err != nil {
		t.Fatalf("DocSet: %v", err)
	}
	if _, err = client.DocSet(ctx, "ship-test-doc", "", map[string]string{"stale": "yes"}, snap.Version); !ship.IsErrorKind(err, ship.ErrConflict) {
		t.Fatalf("stale DocSet err = %v, want ErrConflict", err)
	}
	if _, err = client.DocDelete(ctx, "ship-test-doc", "", v1); err != nil {
		t.Fatalf("DocDelete: %v", err)
	}
}

func waitForLiveCreatedEvent(t *testing.T, es ship.EventStream, addr string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev, open := <-es.Events():
			if !open {
				t.Fatalf("event stream closed before created event for %s; err=%v", addr, es.Err())
			}
			if ev.Method == "event" && ev.Type == "created" && ev.Terminal == addr {
				if ev.Seq <= es.InitialSeq() {
					t.Fatalf("created event seq %d <= initial seq %d", ev.Seq, es.InitialSeq())
				}
				if len(ev.Data) == 0 {
					t.Fatalf("created event for %s had empty Data", addr)
				}
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for live created event for %s", addr)
		}
	}
}

func waitForLiveMarker(t *testing.T, s ship.Stream, marker []byte) {
	t.Helper()
	var got bytes.Buffer
	deadline := time.After(5 * time.Second)
	for !bytes.Contains(got.Bytes(), marker) {
		select {
		case ev, open := <-s.Events():
			if !open {
				t.Fatalf("stream closed before marker; output=%q err=%v", got.String(), s.Err())
			}
			if ev.Kind == ship.FrameData && len(ev.Data) > 0 {
				got.Write(ev.Data)
				if err := s.SendCredit(safeUint32(len(ev.Data))); err != nil {
					t.Fatalf("SendCredit: %v", err)
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for live output; got=%q", got.String())
		}
	}
}
