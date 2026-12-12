package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/lioilsources/ol1n-lab/internal/video"
)

type fillCell struct{ model, style, scene string }

// writeFillRun is a done run with a prompt file of scenes s1, s2.
func writeFillRun(t *testing.T, lab, id string, spec Spec, cells []fillCell) {
	t.Helper()
	dir := filepath.Join(lab, id)
	for _, d := range []string{"wf", "img"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	var mc []map[string]any
	for _, c := range cells {
		cid := fmt.Sprintf("txt2img__%s__%s__%s", c.model, c.style, c.scene)
		idx := map[string]int{"s1": 0, "s2": 1}[c.scene]
		mc = append(mc, map[string]any{"id": cid, "flow": "txt2img", "model": c.model,
			"style": c.style, "promptIndex": idx, "promptBody": c.scene})
		if err := os.WriteFile(filepath.Join(dir, "img", cid+".png"), buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put := func(name string, v any) {
		data, _ := json.Marshal(v)
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("wf/manifest.json", map[string]any{"cells": mc, "prompts": []string{"s1", "s2"}})
	put("state.json", map[string]any{"status": "done", "title": id})
	put("spec.json", spec)
	put("prompt-bodies.json", []PromptBody{
		{ID: "s1", Texts: map[string]string{"sdxl": "one"}},
		{ID: "s2", Texts: map[string]string{"sdxl": "two"}},
	})
}

func TestPlanFillNarrowsToTheHoles(t *testing.T) {
	lab := t.TempDir()
	// One character is setup, not an axis (the index reads it as ""), so the
	// slots carry "" and the dumped cells the full line — they must still meet.
	base := Spec{Title: "t", Flows: []string{"txt2img"}, Seed: 7, Negative: "neg",
		Characters: []string{"a redhead"}}
	a, b := base, base
	a.Models, a.Styles = []string{"m1"}, []string{"cave"}
	b.Models, b.Styles = []string{"m2"}, []string{"ink"}
	writeFillRun(t, lab, "20260101-000000", a, []fillCell{
		{"m1", "", "s1"}, {"m1", "", "s2"}, {"m1", "cave", "s1"}, {"m1", "cave", "s2"}})
	writeFillRun(t, lab, "20260102-000000", b, []fillCell{
		{"m2", "", "s1"}, {"m2", "", "s2"}, {"m2", "ink", "s1"}})
	col, err := video.Load(lab)
	if err != nil {
		t.Fatal(err)
	}
	p, err := video.NewPool(col.Runs, "", "first")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := planFill(p, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// 2 models × (baseline, cave, ink) × 2 scenes = 12; 7 drawn.
	if plan.Want != 12 || plan.Have != 7 || plan.Holes != 5 || plan.Fillable != 5 {
		t.Fatalf("plán %+v", plan)
	}
	s := plan.Spec
	if s.Seed != 7 || s.Negative != "neg" || !s.NoBaseline || s.NoStyles {
		t.Fatalf("šablona se nepřenesla: %+v", s)
	}
	if len(s.Models) != 2 || len(s.Styles) != 2 || len(s.Only) != 5 {
		t.Fatalf("zúžení: modely %v styly %v buněk %d", s.Models, s.Styles, len(s.Only))
	}
	if filepath.Base(s.PromptsYAML) != "prompt-bodies.json" {
		t.Fatalf("prompty z běhu: %s", s.PromptsYAML)
	}
	if bodies, err := ParsePromptBodies(s.PromptsYAML); err != nil || len(bodies) != 2 {
		t.Fatalf("prompt-bodies.json se má dát přečíst: %v %v", bodies, err)
	}

	// The dump writes the whole product; keepOnly leaves the five.
	man := filepath.Join(t.TempDir(), "manifest.json")
	var cells []map[string]any
	for _, m := range s.Models {
		for _, st := range append([]string{""}, s.Styles...) {
			for _, sc := range []string{"s1", "s2"} {
				cells = append(cells, map[string]any{"id": m + st + sc, "flow": "txt2img",
					"model": m, "style": st, "promptBody": sc, "character": "a redhead", "extra": 1})
			}
		}
	}
	data, _ := json.Marshal(map[string]any{"cells": cells, "prompts": []string{"x"}})
	if err := os.WriteFile(man, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := keepOnly(man, s.Only); err != nil {
		t.Fatal(err)
	}
	got, err := ReadManifest(man)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Cells) != 5 {
		t.Fatalf("po zúžení %d buněk, čekám 5", len(got.Cells))
	}
	raw, _ := os.ReadFile(man)
	if !bytes.Contains(raw, []byte(`"extra"`)) {
		t.Fatal("neznámá pole manifestu se mají zachovat")
	}
}

func TestOnlyEstimateCountsSlots(t *testing.T) {
	s := Spec{Models: []string{"m1"}, Only: []video.Slot{
		{Flow: "txt2img", Model: "m1", Style: "cave", Scene: "s1"},
		{Flow: "txt2img", Model: "m1", Style: "ink", Scene: "s1"},
		{Flow: "txt2img", Model: "m9", Style: "ink", Scene: "s1"}, // not picked
	}}
	e := Estimate{Variants: 1, Cells: 99}
	s.onlyEstimate(&e, nil, map[string]float64{"m1": 30})
	if e.Cells != 2 || e.EstMinutes != 1 {
		t.Fatalf("%d buněk, %.2f min", e.Cells, e.EstMinutes)
	}
}
