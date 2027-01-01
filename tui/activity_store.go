package tui

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
)

const compactTargetBytes = 384 * 1024 // 75% of 512 KiB maxActivityFileBytes

type activityOpKind uint8

const (
	opAddNotif activityOpKind = iota
	opAddError
	opSetRead
	opMarkAllRead
	opClearRead
	opClearAll
)

type activityWriteOp struct {
	seq       uint64
	kind      activityOpKind
	entry     activityEntry
	id        string
	dedupKey  string
	read      bool
	clearKind string
}

func errorDedupKey(e *activityEntry) string {
	return e.Op + "\x00" + e.ErrKind + "\x00" + e.Message + "\x00" + e.Terminal
}

func effectiveCount(e *activityEntry) int {
	if e.Count > 1 {
		return e.Count
	}
	return 1
}

func (al *activityLog) loadFromDisk() {
	notifs, errs, sz, err := readActivityFile(al.path)
	if err != nil {
		return
	}
	al.fileSize = sz
	al.notifs = collapseRawNotifications(notifs)
	al.errs = collapseRawErrors(errs)
}

func readActivityFile(path string) (notifs, errs []activityEntry, size int64, err error) {
	f, err := os.Open(path) //nolint:gosec // G304: state file path resolved by cmd/ship or test
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, 0, nil
		}
		return nil, nil, 0, err
	}
	defer func() { _ = f.Close() }()

	if fi, serr := f.Stat(); serr == nil {
		size = fi.Size()
	}
	reader := bufio.NewReaderSize(f, 4096)
	for {
		raw, tooLong, rerr := readBoundedLine(reader, maxActivityScanBytes)
		if rerr != nil && !errors.Is(rerr, io.EOF) {
			return nil, nil, 0, rerr
		}
		if e, ok := parseActivityLine(raw, tooLong); ok {
			switch e.Kind {
			case activityKindNotif:
				notifs = append(notifs, e)
			case activityKindError:
				errs = append(errs, e)
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
	}
	return notifs, errs, size, nil
}

func parseActivityLine(raw []byte, tooLong bool) (activityEntry, bool) {
	if tooLong || len(raw) == 0 {
		return activityEntry{}, false
	}
	line := bytes.TrimSpace(raw)
	if len(line) == 0 {
		return activityEntry{}, false
	}
	var e activityEntry
	if json.Unmarshal(line, &e) != nil || e.V != activitySchemaVersion || e.ID == "" {
		return activityEntry{}, false
	}
	return e, true
}

func readBoundedLine(r *bufio.Reader, maxBytes int) (line []byte, tooLong bool, err error) {
	var buf []byte
	for {
		frag, isPrefix, rerr := r.ReadLine()
		if rerr != nil {
			return nil, tooLong, rerr
		}
		if tooLong {
			if !isPrefix {
				return nil, true, nil
			}
			continue
		}
		if len(buf)+len(frag) > maxBytes {
			buf = nil
			tooLong = true
			if !isPrefix {
				return nil, true, nil
			}
			continue
		}
		buf = append(buf, frag...)
		if !isPrefix {
			return buf, false, nil
		}
	}
}

// applyBatchLocked treats the on-disk JSONL file as the source of truth under
// the advisory flock, applies only this window's queued delta ops in FIFO
// order, caps counts/bytes, and atomically writes the result (0600).
func (al *activityLog) applyBatchLocked(batch []activityWriteOp) (outNotifs, outErrs []activityEntry, size int64, err error) {
	err = withActivityFileLock(al.path, func() error {
		rawNotifs, rawErrs, _, rerr := readActivityFile(al.path)
		if rerr != nil {
			return rerr
		}
		notifs := collapseRawNotifications(rawNotifs)
		errs := collapseRawErrors(rawErrs)
		for i := range batch {
			notifs, errs = applyActivityOp(notifs, errs, &batch[i])
		}
		notifs = capSortedEntries(notifs)
		errs = capSortedEntries(errs)
		notifs, errs, size = trimToByteBudget(notifs, errs, compactTargetBytes)
		buf := encodeActivityLines(notifs, errs)
		sz, werr := atomicWrite0600(al.path, buf)
		if werr != nil {
			return werr
		}
		outNotifs, outErrs, size = notifs, errs, sz
		return nil
	})
	return outNotifs, outErrs, size, err
}

func applyActivityOp(notifs, errs []activityEntry, op *activityWriteOp) (outNotifs, outErrs []activityEntry) {
	switch op.kind {
	case opAddNotif:
		return applyAddNotification(notifs, &op.entry), errs
	case opAddError:
		return notifs, applyAddError(errs, &op.entry)
	case opSetRead:
		for i := range notifs {
			if notifs[i].ID == op.id || (op.dedupKey != "" && notifs[i].DedupKey == op.dedupKey) {
				notifs[i].Read = op.read
				break
			}
		}
		return notifs, errs
	case opMarkAllRead:
		for i := range notifs {
			notifs[i].Read = true
		}
		return notifs, errs
	case opClearRead:
		kept := make([]activityEntry, 0, len(notifs))
		for i := range notifs {
			if !notifs[i].Read {
				kept = append(kept, notifs[i])
			}
		}
		return kept, errs
	case opClearAll:
		if op.clearKind == activityKindError {
			return notifs, nil
		}
		return nil, errs
	default:
		return notifs, errs
	}
}

func applyAddNotification(notifs []activityEntry, incoming *activityEntry) []activityEntry {
	if incoming.DedupKey != "" {
		for i := range notifs {
			if notifs[i].DedupKey == incoming.DedupKey {
				// Distinct raw records with the same dedup_key collapse with Read = a || b.
				merged := *incoming
				merged.Read = notifs[i].Read || incoming.Read
				notifs[i] = merged
				return notifs
			}
		}
	}
	return appendCapped(notifs, incoming, maxActivityPerKind)
}

func applyAddError(errs []activityEntry, incoming *activityEntry) []activityEntry {
	key := errorDedupKey(incoming)
	for i := len(errs) - 1; i >= 0; i-- {
		if errorDedupKey(&errs[i]) != key {
			continue
		}
		existing := errs[i]
		existing.Count = effectiveCount(&existing) + effectiveCount(incoming)
		if incoming.TS >= existing.TS {
			existing.TS = incoming.TS
		}
		if len(incoming.Detail) > len(existing.Detail) {
			existing.Detail = incoming.Detail
		}
		if len(incoming.Hint) > len(existing.Hint) {
			existing.Hint = incoming.Hint
		}
		errs = append(errs[:i], errs[i+1:]...)
		return append(errs, existing)
	}
	cp := *incoming
	if cp.Count <= 1 {
		cp.Count = 0
	}
	return appendCapped(errs, &cp, maxActivityPerKind)
}

// collapseRawNotifications deduplicates raw lines loaded from disk. Read = a || b
// applies ONLY when collapsing two distinct raw records sharing a dedup_key.
func collapseRawNotifications(raw []activityEntry) []activityEntry {
	byKey := make(map[string]activityEntry, len(raw))
	for i := range raw {
		e := raw[i]
		key := e.ID
		if e.DedupKey != "" {
			key = "dk:" + e.DedupKey
		}
		prev, exists := byKey[key]
		if !exists {
			byKey[key] = e
			continue
		}
		merged := prev
		if e.TS >= prev.TS {
			merged = e
		}
		merged.Read = prev.Read || e.Read
		byKey[key] = merged
	}
	out := make([]activityEntry, 0, len(byKey))
	for k := range byKey {
		out = append(out, byKey[k])
	}
	return capSortedEntries(out)
}

func collapseRawErrors(raw []activityEntry) []activityEntry {
	byKey := make(map[string]activityEntry, len(raw))
	seenIDs := make(map[string]bool, len(raw))
	for i := range raw {
		e := &raw[i]
		key := errorDedupKey(e)
		prev, exists := byKey[key]
		if !exists {
			cp := *e
			if cp.Count <= 1 {
				cp.Count = 0
			}
			byKey[key] = cp
			seenIDs[cp.ID] = true
			continue
		}
		byKey[key] = mergeRawErrorPair(&prev, e, seenIDs)
	}
	out := make([]activityEntry, 0, len(byKey))
	for k := range byKey {
		out = append(out, byKey[k])
	}
	return capSortedEntries(out)
}

func mergeRawErrorPair(prev, e *activityEntry, seenIDs map[string]bool) activityEntry {
	merged := *prev
	if e.TS >= merged.TS {
		merged.TS = e.TS
	}
	if seenIDs[e.ID] {
		merged.Count = max(effectiveCount(prev), effectiveCount(e))
	} else {
		merged.Count = effectiveCount(prev) + effectiveCount(e)
		seenIDs[e.ID] = true
	}
	if merged.Count <= 1 {
		merged.Count = 0
	}
	if len(e.Detail) > len(merged.Detail) {
		merged.Detail = e.Detail
	}
	if len(e.Hint) > len(merged.Hint) {
		merged.Hint = e.Hint
	}
	return merged
}

func capSortedEntries(entries []activityEntry) []activityEntry {
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].TS != entries[j].TS {
			return entries[i].TS < entries[j].TS
		}
		return entries[i].ID < entries[j].ID
	})
	if len(entries) > maxActivityPerKind {
		entries = entries[len(entries)-maxActivityPerKind:]
	}
	return entries
}

func trimToByteBudget(notifs, errs []activityEntry, maxBytes int64) (outNotifs, outErrs []activityEntry, totalBytes int64) {
	nSizes := make([]int64, len(notifs))
	eSizes := make([]int64, len(errs))
	for i := range notifs {
		if b, err := json.Marshal(&notifs[i]); err == nil {
			nSizes[i] = int64(len(b) + 1)
			totalBytes += nSizes[i]
		}
	}
	for i := range errs {
		if b, err := json.Marshal(&errs[i]); err == nil {
			eSizes[i] = int64(len(b) + 1)
			totalBytes += eSizes[i]
		}
	}
	ni, ei := 0, 0
	for totalBytes > maxBytes && (ni < len(notifs) || ei < len(errs)) {
		var dropNotif bool
		switch {
		case ni >= len(notifs):
			dropNotif = false
		case ei >= len(errs):
			dropNotif = true
		default:
			dropNotif = notifs[ni].TS <= errs[ei].TS
		}
		if dropNotif {
			totalBytes -= nSizes[ni]
			ni++
		} else {
			totalBytes -= eSizes[ei]
			ei++
		}
	}
	return notifs[ni:], errs[ei:], totalBytes
}

func encodeActivityLines(notifs, errs []activityEntry) []byte {
	var buf bytes.Buffer
	for i := range notifs {
		if b, err := json.Marshal(&notifs[i]); err == nil {
			buf.Write(b)
			buf.WriteByte('\n')
		}
	}
	for i := range errs {
		if b, err := json.Marshal(&errs[i]); err == nil {
			buf.Write(b)
			buf.WriteByte('\n')
		}
	}
	return buf.Bytes()
}

func atomicWrite0600(path string, data []byte) (int64, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(dir, ".activity-*.tmp")
	if err != nil {
		return 0, err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return 0, err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return 0, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return 0, err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return 0, err
	}
	return int64(len(data)), nil
}
