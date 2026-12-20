package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/lioilsources/ol1n-lab/internal/video"
)

// „Doplň díry“ (docs/plan-video-studio.md, M5): from the pool's missing slots
// build one lab run that draws exactly those. The run copies the spec of one
// run of the pool — its prompt bodies, characters, seed, negative, reference
// — so the new pictures share the setup of the old ones, and narrows the
// models, styles and flows to the holes, with Spec.Only naming the cells.

// FillPlan is the answer shown before anything is started.
type FillPlan struct {
	Want     int    `json:"want"`
	Have     int    `json:"have"`
	Holes    int    `json:"holes"`
	Template string `json:"template,omitempty"` // run the spec is copied from
	Title    string `json:"title,omitempty"`
	// Fillable is how many holes the template can draw; Unfillable says why
	// the rest cannot, counted per reason.
	Fillable   int            `json:"fillable"`
	Unfillable map[string]int `json:"unfillable"`
	Models     []string       `json:"models"`
	Styles     int            `json:"styles"`
	Scenes     int            `json:"scenes"`
	// Skipped lists runs that cannot serve as a template, with the reason.
	Skipped  []string  `json:"skipped,omitempty"`
	Spec     *Spec     `json:"spec,omitempty"`
	Estimate *Estimate `json:"estimate,omitempty"`
}

// fillSource is what one run of the pool can redraw.
type fillSource struct {
	run    *video.Run
	spec   *Spec
	scenes map[string]bool
	flows  map[string]bool
	prefix map[string]bool
	chars  map[string]bool
}

// why is "" when src can draw s, the reason otherwise.
func (src *fillSource) why(s video.Slot) string {
	switch {
	case !src.flows[s.Flow]:
		return "flow " + s.Flow + " šablona nemá"
	case !src.scenes[s.Scene]:
		return "scéna není v promptovém souboru šablony"
	case !src.prefix[s.Prefix]:
		return "prefix promptu šablona nemá"
	case !src.chars[s.Character]:
		return "postavu šablona nemá"
	}
	return ""
}

func loadFillSource(r *video.Run) (*fillSource, error) {
	data, err := os.ReadFile(filepath.Join(r.Dir, "spec.json"))
	if err != nil {
		return nil, err
	}
	var spec Spec
	if err := json.Unmarshal(data, &spec); err != nil {
		return nil, fmt.Errorf("spec.json: %w", err)
	}
	spec.relocate()
	if spec.Sweep != "" || len(spec.Flows) == 0 {
		return nil, fmt.Errorf("sweep nebo bez flow")
	}
	bodies, err := ParsePromptBodies(filepath.Join(r.Dir, "prompt-bodies.json"))
	if err != nil {
		return nil, err
	}
	src := &fillSource{run: r, spec: &spec, scenes: map[string]bool{}, flows: map[string]bool{},
		prefix: map[string]bool{}, chars: map[string]bool{}}
	for _, b := range bodies {
		src.scenes[b.ID] = true
	}
	for _, f := range spec.Flows {
		src.flows[f] = true
	}
	// The index reads a prefix or character as "" unless it tells the run's
	// columns apart (one value is setup, not an axis) — so does this.
	src.prefix = axisSet(spec.Prompts)
	src.chars = axisSet(spec.characterLines())
	return src, nil
}

func axisSet(lines []string) map[string]bool {
	set := map[string]bool{}
	for _, l := range lines {
		if l = strings.TrimSpace(l); l != "" {
			set[l] = true
		}
	}
	if len(set) <= 1 {
		return map[string]bool{"": true}
	}
	return set
}

// planFill picks the run that can draw the most holes and builds its spec.
// man and timings feed the estimate; a nil man skips it (tests, CLI dry).
func planFill(p *video.Pool, man *Manifest, timings map[string]float64) (*FillPlan, error) {
	h, err := p.Holes()
	if err != nil {
		return nil, err
	}
	plan := &FillPlan{Want: h.Want, Have: h.Have, Holes: len(h.Slots), Unfillable: map[string]int{}, Models: []string{}}
	if len(h.Slots) == 0 {
		return plan, nil
	}
	var best *fillSource
	var bestN int
	var skipped []string
	// Only runs that still have pictures in the selection: a run the
	// selection filtered away would copy settings nobody asked for.
	inPool := map[string]bool{}
	for _, pic := range p.Pics {
		inPool[pic.Run] = true
	}
	for _, r := range p.Runs {
		if !inPool[r.ID] {
			continue
		}
		src, err := loadFillSource(r)
		if err != nil {
			skipped = append(skipped, r.ID+": "+err.Error())
			continue
		}
		n := 0
		for _, s := range h.Slots {
			if src.why(s) == "" {
				n++
			}
		}
		// Newer wins a tie: its spec is the one the lab writes today.
		if best == nil || n > bestN || (n == bestN && r.Created.After(best.run.Created)) {
			best, bestN = src, n
		}
	}
	if best == nil {
		return nil, fmt.Errorf("žádný běh se nedá použít jako šablona (%s)", strings.Join(skipped, "; "))
	}
	plan.Skipped = skipped
	plan.Template, plan.Title = best.run.ID, best.run.Title

	var only []video.Slot
	models, styles, scenes, flows := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	baseline := false
	for _, s := range h.Slots {
		if why := best.why(s); why != "" {
			plan.Unfillable[why]++
			continue
		}
		only = append(only, s)
		models[s.Model], scenes[s.Scene], flows[s.Flow] = true, true, true
		if s.Style == video.Baseline {
			baseline = true
		} else {
			styles[s.Style] = true
		}
	}
	plan.Fillable = len(only)
	if len(only) == 0 {
		return plan, nil
	}
	spec := *best.spec // a copy: the slices below are replaced, not appended to
	spec.Title = "Díry: " + orStr(best.spec.Title, best.run.ID)
	spec.Models = ordered(p, video.AxModel, models)
	spec.Styles = ordered(p, video.AxStyle, styles)
	spec.Flows = ordered(p, video.AxFlow, flows)
	spec.NoStyles = len(styles) == 0
	spec.NoBaseline = !baseline
	spec.PromptsYAML = filepath.Join(best.run.Dir, "prompt-bodies.json")
	spec.Dry = false
	spec.Only = only
	plan.Spec = &spec
	plan.Models = spec.Models
	plan.Styles, plan.Scenes = len(styles), len(scenes)
	if baseline {
		plan.Styles++
	}
	if man != nil {
		est := spec.Estimate(man, timings)
		plan.Estimate = &est
	}
	return plan, nil
}

func ordered(p *video.Pool, axis string, set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for v := range set {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		ri, rj := p.Rank(axis, out[i]), p.Rank(axis, out[j])
		if ri != rj {
			return ri < rj
		}
		return out[i] < out[j]
	})
	return out
}

// keepOnly narrows a freshly dumped manifest to the listed slots and the
// position photos they are drawn over. It edits the JSON as a document, so
// fields this Go side does not model survive the rewrite.
func keepOnly(manPath string, only []video.Slot) error {
	data, err := os.ReadFile(manPath)
	if err != nil {
		return err
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("manifest: %w", err)
	}
	cells, _ := doc["cells"].([]any)
	want := map[video.Slot]bool{}
	for _, s := range only {
		want[s] = true
	}
	str := func(c map[string]any, k string) string { v, _ := c[k].(string); return v }
	// Same rule as the index: a single prefix or character is setup, "".
	axis := func(k string) func(string) string {
		distinct := map[string]bool{}
		for _, raw := range cells {
			c, _ := raw.(map[string]any)
			if c["flow"] != "position" {
				distinct[str(c, k)] = true
			}
		}
		return func(v string) string {
			if len(distinct) <= 1 {
				return ""
			}
			return v
		}
	}
	prefix, character := axis("promptPrefix"), axis("character")
	keep := map[string]bool{}
	for _, raw := range cells {
		c, _ := raw.(map[string]any)
		s := video.CellSlot(str(c, "flow"), str(c, "model"), str(c, "style"),
			str(c, "promptBody"), prefix(str(c, "promptPrefix")), character(str(c, "character")))
		if want[s] {
			keep[str(c, "id")] = true
			if dep := str(c, "dependsOn"); dep != "" {
				keep[dep] = true
			}
		}
	}
	if len(keep) == 0 {
		return fmt.Errorf("z %d buněk dumpu nesedí na díry žádná — šablona se od běhu liší", len(cells))
	}
	out := make([]any, 0, len(keep))
	for _, raw := range cells {
		c, _ := raw.(map[string]any)
		if keep[str(c, "id")] {
			out = append(out, raw)
		}
	}
	doc["cells"] = out
	data, err = json.MarshalIndent(doc, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(manPath, data, 0o644)
}
