package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmmaranan/ship"
)

func TestActivityLogInMemoryNoDiskIO(t *testing.T) {
	al := newActivityLog("")
	al.start()
	defer al.close(time.Second)

	n := al.recordNotification(activityEntry{Level: activityLevelBlocked, Message: "need approval\x1b[31m\nnow", Terminal: "t1", Program: "claude"})
	if n.ID == "" || strings.Contains(n.Message, "\x1b") || strings.Contains(n.Message, "\n") {
		t.Fatalf("unexpected sanitized notif: %+v", n)
	}
	e := al.recordError("doc.set", "save failed", &ship.Error{Kind: ship.ErrConflict, Op: "doc.set", Hint: "retry", Message: "ver mismatch"}, "t1")
	if e.ErrKind != string(ship.ErrConflict) || e.Hint != "retry" {
		t.Fatalf("unexpected structured error: %+v", e)
	}
	if al.unreadCount() != 1 || al.errorCount() != 1 {
		t.Fatalf("counts = (%d,%d), want (1,1)", al.unreadCount(), al.errorCount())
	}
	if r, ok := al.toggleRead(n.ID); !ok || !r || al.unreadCount() != 0 {
		t.Fatalf("toggleRead failed: r=%v ok=%v unread=%d", r, ok, al.unreadCount())
	}
	if c := al.clearReadNotifications(); c != 1 || len(al.snapshotNotifications()) != 0 {
		t.Fatalf("clearReadNotifications = %d", c)
	}
	if c := al.clearErrors(); c != 1 || al.errorCount() != 0 {
		t.Fatalf("clearErrors = %d", c)
	}
}

func TestActivityLogPersistencePermissionsAndMalformedLines(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	path := filepath.Join(dir, "activity-abc.jsonl")

	// Seed with malformed lines before startup.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	seed := "{bad json\n" +
		`{"v":99,"id":"old","kind":"notification","message":"wrong version"}` + "\n" +
		`{"v":1,"id":"seed-1","ts":1000,"kind":"notification","level":"done","message":"ok","terminal":"t1"}` + "\n"
	if err := os.WriteFile(path, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}

	al := newActivityLog(path)
	al.start()
	if got := al.snapshotNotifications(); len(got) != 1 || got[0].ID != "seed-1" {
		t.Fatalf("loadFromDisk got %+v, want [seed-1]", got)
	}
	e := al.recordNotification(activityEntry{Level: activityLevelBlocked, Message: "blocked msg", Terminal: "t2"})
	al.recordError("machine.add", "ssh failed", &ship.Error{Kind: ship.ErrIO, Hint: "check key", Message: "boom"}, "")
	al.close(2 * time.Second)

	// Verify 0700 dir and 0600 file permissions.
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("dir perm = %v (err=%v), want 0700", fi.Mode().Perm(), err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file perm = %v (err=%v), want 0600", fi.Mode().Perm(), err)
	}

	// Reload verifies round-trip and newest-first order.
	assertReloadedActivity(t, path, e.ID)
}

func assertReloadedActivity(t *testing.T, path, newestID string) {
	t.Helper()
	al2 := newActivityLog(path)
	notifs := al2.snapshotNotifications()
	if len(notifs) != 2 || notifs[0].ID != newestID || notifs[1].ID != "seed-1" {
		t.Fatalf("reloaded notifs = %+v", notifs)
	}
	errs := al2.snapshotErrors()
	if len(errs) != 1 || errs[0].Op != "machine.add" || errs[0].ErrKind != string(ship.ErrIO) || errs[0].Hint != "check key" {
		t.Fatalf("reloaded errs = %+v", errs)
	}
}

func TestActivityLogBoundsCompactionAndRace(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state-cap")
	path := filepath.Join(dir, "activity-cap.jsonl")
	al := newActivityLog(path)
	al.start()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := range 600 {
			al.recordNotification(activityEntry{Level: activityLevelInfo, Message: fmt.Sprintf("msg-%d %s", i, strings.Repeat("x", 80))})
		}
	}()
	go func() {
		defer wg.Done()
		for i := range 550 {
			al.recordError("op", fmt.Sprintf("err-%d", i), nil, "")
		}
	}()
	wg.Wait()
	_ = al.markAllRead()
	al.close(3 * time.Second)

	if len(al.snapshotNotifications()) != maxActivityPerKind {
		t.Fatalf("notifs = %d, want capped at %d", len(al.snapshotNotifications()), maxActivityPerKind)
	}
	if len(al.snapshotErrors()) != maxActivityPerKind {
		t.Fatalf("errs = %d, want capped at %d", len(al.snapshotErrors()), maxActivityPerKind)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("compacted perm = %v, want 0600", fi.Mode().Perm())
	}
	re := newActivityLog(path)
	if re.unreadCount() != 0 || len(re.snapshotNotifications()) != maxActivityPerKind {
		t.Fatalf("reloaded compacted state unexpected: unread=%d n=%d", re.unreadCount(), len(re.snapshotNotifications()))
	}
}

func TestActivityLogMultiViewerMergeLockAndTombstones(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state-mv")
	path := filepath.Join(dir, "activity-mv.jsonl")

	v1 := newActivityLog(path)
	v2 := newActivityLog(path)
	v1.start()
	v2.start()

	// Both viewers observe the same agent transition with the same DedupKey.
	n1 := v1.recordNotification(activityEntry{Level: activityLevelBlocked, Message: "approve", Terminal: "t1", DedupKey: "agent:t1:blocked:1:approve"})
	v2.recordNotification(activityEntry{Level: activityLevelBlocked, Message: "approve", Terminal: "t1", DedupKey: "agent:t1:blocked:1:approve"})
	n2 := v2.recordNotification(activityEntry{Level: activityLevelDone, Message: "done-only-v2", Terminal: "t2", DedupKey: "agent:t2:done:2:done-only-v2"})
	v1.close(2 * time.Second)
	v2.close(2 * time.Second)

	// Verify lock file created with 0600 perms.
	if fi, err := os.Stat(path + ".lock"); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("lock file perm = %v (err=%v), want 0600", fi.Mode().Perm(), err)
	}

	// Reload merges duplicates by DedupKey and keeps unique v2 entry.
	v3 := newActivityLog(path)
	v3.start()
	notifs := v3.snapshotNotifications()
	if len(notifs) != 2 {
		t.Fatalf("merged multi-viewer notifs = %d, want 2 (%+v)", len(notifs), notifs)
	}

	// Mark n1 read then unread -> close -> reload -> MUST remain unread!
	assertUnreadAndCrossViewerOps(t, dir, path, n1.ID, n1.DedupKey)
	_ = n2
}

func assertUnreadAndCrossViewerOps(t *testing.T, dir, path, n1ID, n1DK string) {
	t.Helper()
	v3 := newActivityLog(path)
	v3.start()
	targetID := n1ID
	snapV3 := v3.snapshotNotifications()
	for i := range snapV3 {
		if snapV3[i].DedupKey == n1DK {
			targetID = snapV3[i].ID
			break
		}
	}
	v3.setRead(targetID, true)
	if r, ok := v3.toggleRead(targetID); !ok || r {
		t.Fatalf("toggleRead to unread failed: r=%v ok=%v", r, ok)
	}
	v3.close(2 * time.Second)
	vUnread := newActivityLog(path)
	unreadSnap := vUnread.snapshotNotifications()
	for i := range unreadSnap {
		item := &unreadSnap[i]
		if (item.ID == n1ID || item.DedupKey == n1DK) && item.Read {
			t.Fatalf("mark-as-unread reverted on reload: %+v", *item)
		}
	}

	// Two logs on one file: A clears, B adds an entry -> cleared entry stays gone!
	vA := newActivityLog(path)
	vB := newActivityLog(path)
	vA.start()
	vB.start()
	vA.clearNotifications()
	vA.close(2 * time.Second)
	vB.recordNotification(activityEntry{Level: activityLevelInfo, Message: "only-from-B", Terminal: "t9", DedupKey: "agent:t9:123:info:0:only-from-B"})
	vB.close(2 * time.Second)
	gotAfterClear := newActivityLog(path).snapshotNotifications()
	if len(gotAfterClear) != 1 || gotAfterClear[0].Message != "only-from-B" {
		t.Fatalf("A's cleared entries resurrected by B: %+v", gotAfterClear)
	}

	// Two logs on one file: A and B each add 1 repeat of same error -> count increases by exactly 2!
	eA := newActivityLog(path)
	eA.start()
	eA.recordError("sync.err", "boom", nil, "t1")
	eA.close(2 * time.Second)
	eC := newActivityLog(path)
	eD := newActivityLog(path)
	eC.start()
	eD.start()
	eC.recordError("sync.err", "boom", nil, "t1")
	eC.close(2 * time.Second)
	eD.recordError("sync.err", "boom", nil, "t1")
	eD.close(2 * time.Second)
	if errs := newActivityLog(path).snapshotErrors(); len(errs) != 1 || errs[0].Count != 3 {
		t.Fatalf("expected single error with exact count=3 (1+1+1), got %+v", errs)
	}

	// Reused terminal ID with different CreatedMs stays distinct.
	reusedPath := filepath.Join(dir, "reused.jsonl")
	reused := newActivityLog(reusedPath)
	reused.start()
	reused.recordNotification(activityEntry{Level: activityLevelBlocked, Message: "same", Terminal: "t1", DedupKey: "agent:t1:1000:blocked:1:same"})
	reused.recordNotification(activityEntry{Level: activityLevelBlocked, Message: "same", Terminal: "t1", DedupKey: "agent:t1:2000:blocked:1:same"})
	reused.close(2 * time.Second)
	if got := newActivityLog(reusedPath).snapshotNotifications(); len(got) != 2 {
		t.Fatalf("different CreatedMs entries collided: %+v", got)
	}
}

func TestActivityLogByteBudgetCompactionAndErrorRepeatCount(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state-budget")
	path := filepath.Join(dir, "activity-budget.jsonl")
	al := newActivityLog(path)
	al.start()

	// Repeat error dedups in place, sets count=2,3, bubbles to top, keeps richer detail.
	al.recordError("doc.set", "conflict", &ship.Error{Kind: ship.ErrConflict, Message: "v1"}, "t1")
	al.recordError("other.op", "other", nil, "t2")
	al.recordError("doc.set", "conflict", &ship.Error{Kind: ship.ErrConflict, Hint: "refetching now", Message: "version mismatch detail longer"}, "t1")
	errs := al.snapshotErrors()
	if len(errs) != 2 || errs[0].Op != "doc.set" || errs[0].Count != 2 || errs[0].Hint != "refetching now" {
		t.Fatalf("repeat error merge failed: %+v", errs)
	}

	// Write 500 large-detail errors (> 512 KiB) and verify compaction trims to <= 384 KiB.
	big := strings.Repeat("D", 1800)
	for i := range 500 {
		al.recordError("big.op", fmt.Sprintf("large-err-%d", i), fmt.Errorf("%s", big), "")
	}
	al.close(3 * time.Second)

	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() > compactTargetBytes {
		t.Fatalf("compacted file size = %d bytes, want <= %d bytes (384 KiB)", fi.Size(), compactTargetBytes)
	}
}

func TestActivityReadErrorDoesNotClobber(t *testing.T) {
	dir := t.TempDir()
	// Non-existent file is treated as empty without error.
	missing := filepath.Join(dir, "missing.jsonl")
	n, e, sz, err := readActivityFile(missing)
	if err != nil || len(n) != 0 || len(e) != 0 || sz != 0 {
		t.Fatalf("missing file: got (%d, %d, %d, %v), want empty nil err", len(n), len(e), sz, err)
	}

	// Non-ENOENT open/read error (directory at file path) returns error instead of empty slice.
	badPath := filepath.Join(dir, "is-a-dir.jsonl")
	if mkErr := os.Mkdir(badPath, 0o700); mkErr != nil {
		t.Fatal(mkErr)
	}
	if _, _, _, rerr := readActivityFile(badPath); rerr == nil {
		t.Fatal("expected error reading directory as activity file, got nil")
	}

	// Unreadable existing file (when non-root) must not be overwritten by a subsequent write.
	if os.Geteuid() == 0 {
		return
	}
	path := filepath.Join(dir, "locked.jsonl")
	seed := `{"v":1,"id":"seed-1","ts":1,"kind":"notification","message":"keep-me"}` + "\n"
	if werr := os.WriteFile(path, []byte(seed), 0o600); werr != nil {
		t.Fatal(werr)
	}
	if cerr := os.Chmod(path, 0o000); cerr != nil {
		t.Fatal(cerr)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	al := newActivityLog(path)
	al.start()
	al.recordNotification(activityEntry{Message: "while-unreadable"})
	al.close(2 * time.Second)

	if cerr := os.Chmod(path, 0o600); cerr != nil {
		t.Fatal(cerr)
	}
	al.start()
	al.close(2 * time.Second)
	raw, rerr := os.ReadFile(path) //nolint:gosec // G304: path is under t.TempDir()
	if rerr != nil {
		t.Fatal(rerr)
	}
	if !strings.Contains(string(raw), "keep-me") || !strings.Contains(string(raw), "while-unreadable") {
		t.Fatalf("expected both seed and queued entry preserved after permissions restored, got %q", string(raw))
	}
}
