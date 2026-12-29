package tui

import (
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship/vt"
)

func TestClipNaturalPixelCropAllEdges(t *testing.T) {
	inner := uv.Rect(2, 3, 10, 5) // 100x100px at (20,60) with 10x20 cells
	dp := vt.DirectPlacement{
		HostID:  1,
		Natural: true,
		Screen:  1,
		Col:     -1, // starts 10px left of inner
		Row:     -1, // starts 20px above inner
		OffsetX: 4,  // starts 6px left of inner
		OffsetY: 5,  // starts 15px above inner
		ImgW:    140,
		ImgH:    140,
		SrcX:    2,
		SrcY:    3,
	}
	got, ok := clipNatural(&dp, &clipCtx{inner: inner, target: inner, pxW: 10, pxH: 20})
	if !ok {
		t.Fatalf("expected clipNatural to succeed")
	}
	if !got.Natural || got.Col != 2 || got.Row != 3 || got.OffsetX != 0 || got.OffsetY != 0 {
		t.Fatalf("unexpected clipped origin: %+v", got)
	}
	// Cropped 6px on left + 15px on top; clamped to inner 100x100px.
	if got.SrcX != 8 || got.SrcY != 18 || got.SrcW != 100 || got.SrcH != 100 {
		t.Fatalf("unexpected clipped src: %+v", got)
	}
}

func TestHostGraphicsLRUProtectsPlacedAndPrunesMaps(t *testing.T) {
	hg := newHostGraphics(true, nil)
	hg.confirmDirect()

	// Record placed image #1 (200 MiB), unplaced #2 (200 MiB), unplaced #3 (200 MiB -> >512 MiB!).
	hg.mu.Lock()
	hg.activePlaced[1] = true
	hg.owners[1] = nil
	hg.owners[2] = nil
	hg.owners[3] = nil
	hg.mu.Unlock()

	hg.SendGraphics(vt.HostGraphicBatch{HostID: 1, PayloadBytes: 200 << 20, Data: []byte("a")})
	// Follow-up control batch (PayloadBytes=0) must touch LRU without overwriting byte cost.
	hg.SendGraphics(vt.HostGraphicBatch{HostID: 1, PayloadBytes: 0, Data: []byte("f")})
	hg.mu.Lock()
	ent1 := hg.lruIndex[1].Value.(*lruImageEntry)
	cost1 := ent1.size
	hg.mu.Unlock()
	if cost1 != 200<<20 {
		t.Fatalf("follow-up batch overwrote LRU size: got %d, want %d", cost1, 200<<20)
	}
	hg.SendGraphics(vt.HostGraphicBatch{HostID: 2, PayloadBytes: 200 << 20, Data: []byte("b")})
	hg.SendGraphics(vt.HostGraphicBatch{HostID: 3, PayloadBytes: 200 << 20, Data: []byte("c")})

	hg.mu.Lock()
	_, kept1 := hg.lruIndex[1]
	_, kept2 := hg.lruIndex[2]
	hg.mu.Unlock()
	if !kept1 {
		t.Fatalf("placed image #1 was evicted ahead of unplaced image #2")
	}
	if kept2 {
		t.Fatalf("unplaced image #2 should have been evicted")
	}

	// Explicit Delete:true batch removes hg.owners[3].
	hg.SendGraphics(vt.HostGraphicBatch{HostID: 3, Delete: true, Data: []byte("d")})
	hg.mu.Lock()
	_, hasOwner3 := hg.owners[3]
	hg.mu.Unlock()
	if hasOwner3 {
		t.Fatalf("expected hg.owners[3] removed on batch.Delete")
	}

	// stripIDs pruned when placement is no longer split.
	hg.allocStripID(1, 1, 0)
	hg.allocStripID(1, 1, 1)
	if len(hg.stripIDs) != 2 {
		t.Fatalf("expected 2 stripIDs, got %d", len(hg.stripIDs))
	}
	hg.computePlacementDiff(nil, nil, 10, 20)
	if len(hg.stripIDs) != 0 {
		t.Fatalf("expected stripIDs pruned to 0, got %d", len(hg.stripIDs))
	}
}

func TestHostGraphicsProtectsVirtualHostIDs(t *testing.T) {
	hg := newHostGraphics(true, nil)
	hg.confirmDirect()

	p := vt.New(vt.Options{Cols: 20, Rows: 8, KittyGraphics: true, GraphicsSink: paneGraphicsSink{hg: hg, pane: nil}})
	defer func() { _ = p.Close() }()

	_, _ = p.Write([]byte("\x1b_Ga=T,U=1,f=100,i=1,p=1,c=2,r=2;AAAA\x1b\\"))
	ids := p.GraphicsSnapshot().HostIDs()
	if len(ids) != 1 {
		t.Fatalf("expected 1 virtual hostID, got %v", ids)
	}
	hg.computePlacementDiff([]visiblePanePlacement{{rt: &paneRuntime{vt: p}, inner: uv.Rect(0, 0, 20, 8)}}, nil, 10, 20)
	hg.mu.Lock()
	protected := hg.activePlaced[ids[0]]
	hg.mu.Unlock()
	if !protected {
		t.Fatalf("expected U=1 virtual hostID %d protected in activePlaced", ids[0])
	}
}

func TestHostGraphicsEndRehydrateDropsSkippedIDs(t *testing.T) {
	hg := newHostGraphics(true, nil)
	hg.confirmDirect()

	hg.SendGraphics(vt.HostGraphicBatch{HostID: 1, PayloadBytes: 64, Data: []byte("up1")})
	hg.SendGraphics(vt.HostGraphicBatch{HostID: 2, PayloadBytes: 64, Data: []byte("up2")})
	_ = hg.takePreBytes()

	hg.beginRehydrate()
	hg.SendGraphics(vt.HostGraphicBatch{HostID: 1, PayloadBytes: 64, Data: []byte("rehyd1")})
	rehyd := hg.endRehydrate()
	if string(rehyd) != "rehyd1" {
		t.Fatalf("endRehydrate bytes = %q, want %q", rehyd, "rehyd1")
	}

	hg.mu.Lock()
	has1 := hg.uploaded[1]
	has2 := hg.uploaded[2]
	hg.mu.Unlock()
	if !has1 {
		t.Fatal("expected rehydrated hostID 1 retained in uploaded")
	}
	if has2 {
		t.Fatal("expected skipped hostID 2 dropped from uploaded")
	}
}

func TestPrepareFrameGraphicsEmitsPreDeletesOnVanishedPlacement(t *testing.T) {
	hg := newHostGraphics(true, nil)
	hg.confirmDirect()
	app := &App{}
	comp := &outerCompositor{app: app, gfx: hg, cellPxW: 10, cellPxH: 20}

	p := vt.New(vt.Options{Cols: 20, Rows: 10, CellPxW: 10, CellPxH: 20, KittyGraphics: true, GraphicsSink: paneGraphicsSink{hg: hg}})
	defer func() { _ = p.Close() }()

	_, _ = p.Write([]byte("\x1b[1;1H\x1b_Ga=T,f=32,s=40,v=40,i=1,p=7,C=1;AAAA\x1b\\"))
	vis := []visiblePanePlacement{{rt: &paneRuntime{vt: p}, inner: uv.Rect(0, 0, 20, 10)}}

	_, post1, _ := comp.prepareFrameGraphics(false, vis, nil)
	if !strings.Contains(string(post1), "a=p,q=2,i=") {
		t.Fatalf("expected initial a=p in postGfx, got %q", post1)
	}

	// Remove the direct placement (retaining the image). prepareFrameGraphics must emit d=i in preGfx.
	_, _ = p.Write([]byte("\x1b_Ga=d,d=i,i=1,p=7\x1b\\"))
	pre2, post2, del2 := comp.prepareFrameGraphics(false, vis, nil)
	if !strings.Contains(string(pre2), "a=d,d=i,i=") || !strings.Contains(string(pre2), ",p=7,q=2") {
		t.Fatalf("expected preDelete d=i,p=7 in preGfx, got pre=%q post=%q del=%q", pre2, post2, del2)
	}
	if strings.Contains(string(post2), "a=p,") {
		t.Fatalf("expected no a=p after placement disappeared, got %q", post2)
	}
}

func TestComputePlacementDiffSkipsNotUploadedYet(t *testing.T) {
	hg := newHostGraphics(true, nil)
	hg.confirmDirect()
	// Use a detached sink so vt allocates/records a DirectPlacement WITHOUT populating hg.uploaded.
	p := vt.New(vt.Options{Cols: 20, Rows: 10, CellPxW: 10, CellPxH: 20, KittyGraphics: true})
	defer func() { _ = p.Close() }()
	_, _ = p.Write([]byte("\x1b[1;1H\x1b_Ga=T,f=32,s=40,v=40,i=1,p=3,C=1;AAAA\x1b\\"))

	preDel, postPut := hg.computePlacementDiff([]visiblePanePlacement{{rt: &paneRuntime{vt: p}, inner: uv.Rect(0, 0, 20, 10)}}, nil, 10, 20)
	if len(preDel) != 0 || len(postPut) != 0 {
		t.Fatalf("expected not-uploaded-yet placement skipped, got preDel=%q postPut=%q", preDel, postPut)
	}
}

func TestClipAndSubtractPlacementNatural(t *testing.T) {
	dp := vt.DirectPlacement{
		HostID:  42,
		Natural: true,
		Screen:  1,
		Col:     0,
		Row:     0,
		ImgW:    100,
		ImgH:    100,
	}
	inner := uv.Rect(0, 0, 10, 5) // 100x100px with 10x20 cells
	occ := []uv.Rectangle{uv.Rect(4, 2, 2, 1)}
	strips := clipAndSubtractPlacement(&dp, inner, 0, occ, 10, 20)
	if len(strips) != 4 {
		t.Fatalf("expected 4 natural strips around interior occluder, got %d (%+v)", len(strips), strips)
	}
	for i := range strips {
		if !strips[i].Natural || strips[i].SrcW <= 0 || strips[i].SrcH <= 0 {
			t.Fatalf("strip %d lost Natural or pixel crop bounds: %+v", i, strips[i])
		}
	}
}
