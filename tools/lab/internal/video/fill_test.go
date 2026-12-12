package video

import "testing"

func TestHolesAreTheEmptyCoverage(t *testing.T) {
	col := mustLoad(t, fixture(t))
	p := mustPool(t, col, "", runA, runB)
	cov, err := p.Coverage(AxModel, AxStyle, AxPrompt)
	if err != nil {
		t.Fatal(err)
	}
	h, err := p.Holes()
	if err != nil {
		t.Fatal(err)
	}
	have := 0
	for _, row := range cov.Cells {
		for _, n := range row {
			have += n
		}
	}
	want := len(cov.Rows) * len(cov.Cols) * cov.Of
	if h.Want != want || h.Have != have || len(h.Slots) != want-have {
		t.Fatalf("díry %d/%d (%d slotů), čekám %d/%d", h.Have, h.Want, len(h.Slots), have, want)
	}
	seen := map[Slot]bool{}
	for _, pic := range p.Pics {
		seen[CellSlot(pic.Flow, pic.Model, pic.Style, pic.Scene, pic.Prefix, pic.Character)] = true
	}
	for _, s := range h.Slots {
		if seen[s] {
			t.Fatalf("%+v má obrázek, není to díra", s)
		}
	}
}

func TestHolesNeedScenes(t *testing.T) {
	col := mustLoad(t, fixture(t))
	if _, err := mustPool(t, col, IdentityColumn, runA).Holes(); err == nil {
		t.Fatal("bez scén má být chyba")
	}
}
