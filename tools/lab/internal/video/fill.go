package video

import (
	"fmt"
	"sort"
)

// „Doplň díry“: the combinations the pool should have and has no picture of.
// Within every frame the runs drew (flow × prefix × character), every model ×
// every style × every scene of the pool is expected; what is missing is a
// slot. Filling them is the one real fix for "every run drew other styles".

// Slot is one picture a run can draw: the content axes minus the sweep. Style
// is Baseline for the style-less cell, as everywhere in this package.
type Slot struct {
	Flow      string `json:"flow"`
	Model     string `json:"model"`
	Style     string `json:"style"`
	Scene     string `json:"scene"`
	Prefix    string `json:"prefix,omitempty"`
	Character string `json:"character,omitempty"`
}

// CellSlot is the slot of a manifest cell (style "" = baseline).
func CellSlot(flow, model, style, scene, prefix, character string) Slot {
	if style == "" {
		style = Baseline
	}
	return Slot{Flow: flow, Model: model, Style: style, Scene: scene, Prefix: prefix, Character: character}
}

// Holes is what a pool lacks.
type Holes struct {
	Want  int    `json:"want"`  // expected combinations
	Have  int    `json:"have"`  // of them with a picture
	Slots []Slot `json:"slots"` // the missing ones, in model, style, scene order
}

// Holes lists the missing slots. It needs scene identity — a typed prompt is
// a column label, and a column of one run cannot be redrawn by another — and
// no sweep: a sweep value is a setting, not something a run can be asked for.
func (p *Pool) Holes() (*Holes, error) {
	if p.Identity != IdentityScene {
		return nil, fmt.Errorf("díry umím doplnit jen u běhů s promptovým souborem (scény) — tyhle mají prompty psané do pole")
	}
	if vs := p.Values(AxVariant); len(vs) > 1 || (len(vs) == 1 && vs[0] != "") {
		return nil, fmt.Errorf("běhy se sweepem nedoplním — hodnota sweepu je nastavení, ne obsah; vyber jednu hodnotu v 2 Pokrytí")
	}
	type frame struct{ flow, prefix, character string }
	have := map[Slot]bool{}
	frames := map[frame]bool{}
	for _, pic := range p.Pics {
		s := CellSlot(pic.Flow, pic.Model, pic.Style, pic.Scene, pic.Prefix, pic.Character)
		have[s] = true
		frames[frame{s.Flow, s.Prefix, s.Character}] = true
	}
	fs := make([]frame, 0, len(frames))
	for f := range frames {
		fs = append(fs, f)
	}
	sort.Slice(fs, func(i, j int) bool {
		a, b := fs[i], fs[j]
		if a.flow != b.flow {
			return p.Rank(AxFlow, a.flow) < p.Rank(AxFlow, b.flow) || (p.Rank(AxFlow, a.flow) == p.Rank(AxFlow, b.flow) && a.flow < b.flow)
		}
		if a.prefix != b.prefix {
			return a.prefix < b.prefix
		}
		return a.character < b.character
	})
	h := &Holes{Slots: []Slot{}}
	models, styles, scenes := p.Values(AxModel), p.Values(AxStyle), p.Values(AxPrompt)
	for _, m := range models {
		for _, st := range styles {
			for _, sc := range scenes {
				for _, f := range fs {
					s := Slot{Flow: f.flow, Model: m, Style: st, Scene: sc, Prefix: f.prefix, Character: f.character}
					h.Want++
					if have[s] {
						h.Have++
					} else {
						h.Slots = append(h.Slots, s)
					}
				}
			}
		}
	}
	return h, nil
}
