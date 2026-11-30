package video

import (
	"archive/zip"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestPackBeatsFromSyncTimes(t *testing.T) {
	// 120 BPM: a beat is 0.5 s. Slides of 1, 0.5, 2 beats and one off the grid.
	v := VideoPart{From: 0, To: 4, Times: []float64{0, 0.5, 0.75, 1.75, 1.76}}
	got := PackBeats(v, 120)
	want := []float64{1, 0.5, 2, 0.25}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("doby %v, čekal jsem %v", got, want)
		}
	}
	for _, b := range PackBeats(VideoPart{From: 0, To: 3}, 0) {
		if b != 1 {
			t.Fatalf("bez skladby je snímek na dobu, ne %v", b)
		}
	}
}

func TestPackWritesManifestAndSlides(t *testing.T) {
	lab := fixture(t)
	sb := planFixture(t, lab, "frame: {tiles: model, title: auto, captions: auto}\ntime: {axes: [prompt, style], complete: false}\noutput: {size: 270x480}\n")
	out := filepath.Join(t.TempDir(), "t.beatpack")
	man, err := Pack(context.Background(), sb, PackOptions{LabDir: lab, Out: out, Width: 135})
	if err != nil {
		t.Fatal(err)
	}
	if man.Width != 135 || man.Height != 240 {
		t.Fatalf("velikost %dx%d", man.Width, man.Height)
	}
	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
	}
	mf := files["manifest.json"]
	if mf == nil {
		t.Fatal("chybí manifest.json")
	}
	rc, _ := mf.Open()
	var got PackManifest
	if err := json.NewDecoder(rc).Decode(&got); err != nil {
		t.Fatal(err)
	}
	rc.Close()
	if got.Format != PackFormat || len(got.Slides) != len(sb.Slides) || len(got.Parts) != len(sb.Videos) {
		t.Fatalf("manifest %+v, scénář %d snímků %d dílů", got, len(sb.Slides), len(sb.Videos))
	}
	for _, s := range got.Slides {
		if files[s.File] == nil {
			t.Fatalf("v balíčku chybí %s", s.File)
		}
		if s.Beats != 1 {
			t.Fatalf("bez skladby má snímek 1 dobu, ne %v", s.Beats)
		}
	}
	if last := got.Parts[len(got.Parts)-1]; last.To != len(got.Slides) {
		t.Fatalf("díly nepokrývají snímky: %+v", got.Parts)
	}
}
