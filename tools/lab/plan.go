package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/lioilsources/ol1n-lab/internal/video"
)

// MaxCells is the hard ceiling on one run. A sweep multiplies four axes, and
// the arithmetic that turns "all models × all styles" into four hours is easy
// to do by accident — see docs/style-matrix.md, where 600 cells took 3h40m.
const MaxCells = 4000

// ConfirmCells is where the UI stops and asks rather than just starting.
const ConfirmCells = 120

// Spec is one experiment, exactly as the UI submits it and as it is replayed
// from spec.json.
type Spec struct {
	Title   string   `json:"title"`
	Models  []string `json:"models"`
	Prompts []string `json:"prompts"`
	// PromptsYAML is a file of per-family prompt texts (see promptbodies.go).
	// With one, Prompts stops being the axis and becomes a list of prefixes —
	// the axis is every prefix × every entry of the file.
	PromptsYAML string   `json:"promptsYaml"`
	Styles      []string `json:"styles"`
	StylesFile  string   `json:"stylesFile"`
	Flows       []string `json:"flows"`
	NoBaseline  bool     `json:"noBaseline"`
	// NoStyles renders the baseline alone. An empty Styles list means the
	// whole registry (the dump's long-standing reading), so "no styles" has to
	// be said out loud — the reference generator needs one image, not 83.
	NoStyles bool `json:"noStyles,omitempty"`

	// Two-stage run (flow "restyle"): BaseModel renders one photo per prompt
	// column from text, and every picked model then repaints it per style, held
	// to the photo by a ControlNet hint — depth (the default) or canny edges.
	BaseModel string `json:"baseModel,omitempty"`
	Hint      string `json:"hint,omitempty"`
	// Characters is the second prompt layer (hair, eyes, ethnicity): one line
	// is one character, multiplied with the prompt axis and sent to both stages.
	Characters []string `json:"characters,omitempty"`

	// Kadeřník flow: hairstyle candidates and the directory `lab hairmasks`
	// prepared for the reference (masks.json + uploaded mask names).
	HairFile   string   `json:"hairFile"`
	HairMasks  string   `json:"hairMasks"`
	Hairstyles []string `json:"hairstyles"`

	RefName string `json:"refName"` // server-side filename (after upload)
	RefFile string `json:"refFile"` // local path, for the latent bucket
	// RefTags reads WD14 booru tags off the reference (reftags.go) and puts
	// them behind every prompt line, or makes them the prompt when the box is
	// empty. The tags themselves land in refTagText at dump time and in
	// ref-tags.json of the run — never in spec.json, so a replay re-reads them.
	RefTags    bool `json:"refTags,omitempty"`
	refTagText string

	PoseMode    string `json:"poseMode"` // none | depth | template
	PoseID      string `json:"poseId"`
	PoseName    string `json:"poseName"` // uploaded skeleton filename
	SourceDepth string `json:"sourceDepth"`

	// FaceIdentity carries the reference's face into the render on top of the
	// pose: none | instantid | faceid | both (FLUX has one mechanism, so
	// anything but none means PuLID there). FaceDetail adds a cropped second
	// pass over the detected face; it needs an identity to be worth anything.
	FaceIdentity string `json:"faceIdentity"`
	FaceDetail   bool   `json:"faceDetail"`

	Lora string `json:"lora"`
	// Pointer, not a plain float: 0 is a legal strength (the LoRA loaded but
	// silent), so "not chosen" has to be distinguishable from "chosen zero".
	LoraStrength *float64 `json:"loraStrength"`

	Seed        int     `json:"seed"`
	Batch       int     `json:"batch"`
	Negative    string  `json:"negative"`
	Latent      string  `json:"latent"`
	EditDenoise float64 `json:"editDenoise"`

	Overrides  []string `json:"overrides"`
	Sweep      string   `json:"sweep"`
	SweepLabel string   `json:"sweepLabel"`

	Dry bool `json:"dry"`

	// Only narrows the run to these cells (the video studio's „Doplň díry“):
	// the dump still writes the whole product, Dump keeps the listed slots and
	// the position photos they are drawn over. Empty = every cell.
	Only []video.Slot `json:"only,omitempty"`
}

// relocate maps file paths a spec stored while the lab lived in build/lab
// (refFile, promptsYaml are absolute) to run/lab, when only the new one
// exists. Specs are read back for replay, resume and „Doplň díry“.
func (s *Spec) relocate() {
	for _, p := range []*string{&s.RefFile, &s.PromptsYAML, &s.StylesFile, &s.HairFile, &s.HairMasks, &s.SourceDepth} {
		*p = movedLabPath(*p)
	}
}

func movedLabPath(p string) string {
	const old, cur = "/build/lab/", "/run/lab/"
	i := strings.Index(filepath.ToSlash(p), old)
	if i < 0 {
		return p
	}
	if _, err := os.Stat(p); err == nil {
		return p
	}
	moved := filepath.FromSlash(filepath.ToSlash(p)[:i] + cur + filepath.ToSlash(p)[i+len(old):])
	if _, err := os.Stat(moved); err == nil {
		return moved
	}
	return p
}

// nimSelected lists the chosen gen-queue models. An empty picked set means
// "all", the same reading the estimate loop uses.
func nimSelected(models []ManifestModel, picked map[string]bool) []string {
	var out []string
	for _, m := range models {
		if m.Backend != BackendNim {
			continue
		}
		if len(picked) > 0 && !picked[m.ID] {
			continue
		}
		out = append(out, m.ID)
	}
	return out
}

type Estimate struct {
	Cells      int      `json:"cells"`
	Variants   int      `json:"variants"`
	EstMinutes float64  `json:"estMinutes"`
	Warnings   []string `json:"warnings"`
	Blockers   []string `json:"blockers"`
}

// Estimate is deliberately arithmetic, not a dump: it has to answer on every
// keystroke. The exact count arrives later, from the manifest, before any GPU
// time is spent — that two-stage guard is why a sweep cannot surprise you.
func (s *Spec) Estimate(man *Manifest, secondsPerCell map[string]float64) Estimate {
	models := man.Models
	// Non-nil slices on purpose: encoding/json turns a nil slice into null,
	// and every consumer would then need to guard before reading .length.
	e := Estimate{Variants: 1, Warnings: []string{}, Blockers: []string{}}
	if s.Sweep != "" {
		if _, values, err := splitSweep(s.Sweep); err == nil {
			e.Variants = len(values)
		}
	}
	styleCount := len(s.Styles)
	if s.NoStyles {
		styleCount = 0
	} else if styleCount == 0 && s.StylesFile == "" {
		// No list and no file is the whole registry — that is what the dump
		// renders, and counting it as baseline-only under-reported it 83×.
		styleCount = len(man.Styles)
	}
	if styleCount == 0 && s.StylesFile != "" && !s.NoStyles {
		// Without --styles a candidates run renders the whole file — 54 artists
		// × five models is right under the ceiling, so it has to be counted,
		// not taken for a baseline-only run.
		n, err := countStyleCandidates(s.StylesFile)
		if err != nil {
			e.Blockers = append(e.Blockers, "styles-file: "+err.Error())
		}
		styleCount = n
	}
	if styleCount == 0 {
		styleCount = 1 // baseline only
	} else if !s.NoBaseline {
		styleCount++ // baseline alongside the styles
	}
	prompts := len(s.Prompts)
	if prompts == 0 {
		prompts = 1
	}
	// A prompt file turns the box into prefixes, so the axis is the product.
	// An empty box is one empty prefix, not zero cells — the file carries the
	// prompts, and that is the whole point of having uploaded it.
	var bodies []PromptBody
	if s.PromptsYAML != "" {
		parsed, err := ParsePromptBodies(s.PromptsYAML)
		if err != nil {
			e.Blockers = append(e.Blockers, "prompty: "+err.Error())
		} else {
			bodies = parsed
			prompts *= len(bodies)
		}
	}
	// Characters multiply the axis the same way: every position × every
	// character is its own column.
	characters := s.characterLines()
	if len(characters) > 0 {
		prompts *= len(characters)
	}
	flows := 0
	hairFlow := false
	restyle := false
	for _, f := range s.Flows {
		if f == "hair" {
			hairFlow = true
		} else {
			flows++
		}
		if f == "restyle" {
			restyle = true
		}
	}
	if flows == 0 && !hairFlow {
		flows = 1
	}
	// Hair cells are model × hairstyle × variant — no styles or prompts.
	hairCount := 0
	if hairFlow {
		n, err := countHairCandidates(s.HairFile, s.Hairstyles)
		if err != nil {
			e.Blockers = append(e.Blockers, "hair-file: "+err.Error())
		}
		hairCount = n
		if s.HairMasks == "" {
			e.Blockers = append(e.Blockers, "flow hair potřebuje --hair-masks (lab hairmasks)")
		}
	}

	picked := map[string]bool{}
	for _, id := range s.Models {
		picked[id] = true
	}
	// A body that has no text for a family in the run would crash the dump.
	// The dump is the backstop; the file is the slow thing to fix, so it is
	// worth saying here, before anything is started.
	families := promptFamiliesInRun(models, picked)
	// The position model reads the file too, in its own family — and it need
	// not be one of the picked models.
	var base *ManifestModel
	if restyle && s.BaseModel != "" {
		for i := range models {
			if models[i].ID == s.BaseModel {
				base = &models[i]
			}
		}
		if base == nil {
			e.Blockers = append(e.Blockers,
				fmt.Sprintf("model pozice %q není v registru", s.BaseModel))
		} else {
			if base.Txt2img != nil && !*base.Txt2img {
				e.Blockers = append(e.Blockers, fmt.Sprintf(
					"%s neumí txt2img — fotku pozice z textu nevyrobí", base.Label))
			}
			if !picked[base.ID] {
				fam := promptFamilyOf(*base)
				families[fam] = append(families[fam], base.Label)
			}
		}
	}
	for _, msg := range missingPromptTexts(bodies, families) {
		e.Blockers = append(e.Blockers, "prompty: "+msg)
	}
	// A negative typed for a FLUX model goes nowhere: its graph runs at cfg 1
	// and has no negative input, and the NIM request has no such field. Worth
	// saying before the run — in a restyle the position model is often FLUX,
	// and the photo is then drawn without the negative the box promised.
	// Per model, not per family: Qwen-Image reads the FLUX column and still
	// takes a negative.
	var deaf []string
	for _, m := range models {
		inRun := len(picked) == 0 || picked[m.ID] || (base != nil && m.ID == base.ID)
		if inRun && !readsNegative(m) {
			deaf = append(deaf, m.Label)
		}
	}
	if len(deaf) > 0 && (strings.TrimSpace(s.Negative) != "" || hasNegative(bodies)) {
		sort.Strings(deaf)
		e.Warnings = append(e.Warnings, fmt.Sprintf(
			"negativ: %s ho nečte (FLUX negativ nemá) — u těch buněk se neuplatní",
			strings.Join(deaf, ", ")))
	}
	var est float64
	// Stage 1: one photo per prompt column, not per style and not per sweep
	// value — that is the whole economy of the technique.
	if base != nil {
		per := secondsPerCell[base.ID]
		if per == 0 {
			per = defaultSecondsPerCell(*base)
		}
		e.Cells += prompts
		est += float64(prompts) * per
	}
	for _, m := range models {
		if len(picked) > 0 && !picked[m.ID] {
			continue
		}
		per := secondsPerCell[m.ID]
		if per == 0 {
			per = defaultSecondsPerCell(m)
		}
		modelFlows, modelHair := flows, hairCount
		if m.Backend == BackendNim {
			// Only txt2img survives the dump, and a gen-queue model never gets
			// a hair cell. Counting the rest would budget GPU time for pictures
			// that are about to be skipped — and this estimate exists to be the
			// guard before that time is spent.
			modelFlows, modelHair = 0, 0
			for _, f := range s.Flows {
				if f == "txt2img" {
					modelFlows = 1
				}
			}
		}
		cells := (prompts*styleCount*modelFlows + modelHair) * e.Variants
		e.Cells += cells
		est += float64(cells) * per
	}
	e.EstMinutes = est / 60

	if len(s.Models) == 0 {
		e.Blockers = append(e.Blockers, "vyber aspoň jeden model")
	}
	// The dump loops over prompts, so none means zero cells — while the count
	// above pretends one. A run that says "0 ok, 0 chyb" after a GPU-less
	// minute is the wrong way to find out the textarea was empty. A prompt file
	// is prompts too: with one the box is allowed to be empty.
	// A character line is a prompt as well — "a redhead with green eyes" alone
	// is a legal column.
	if len(s.Prompts) == 0 && s.PromptsYAML == "" && len(characters) == 0 && !s.RefTags {
		e.Blockers = append(e.Blockers, "napiš aspoň jeden prompt")
	}
	if len(s.Flows) == 0 {
		e.Blockers = append(e.Blockers, "vyber aspoň jednu flow")
	}
	if restyle && s.BaseModel == "" {
		e.Blockers = append(e.Blockers,
			"flow restyle potřebuje model pozice — ten vyrobí fotku, kterou ostatní přemalují")
	}
	if s.Hint != "" && s.Hint != "depth" && s.Hint != "canny" {
		e.Blockers = append(e.Blockers, fmt.Sprintf("hint musí být depth nebo canny, ne %q", s.Hint))
	}
	if restyle {
		// Edges ride the SDXL union ControlNet; the FLUX hint net is depth-only,
		// so the dump skips those cells. Said here, before the stage-1 photos
		// are paid for.
		canny := s.Hint == "canny" || strings.Contains(s.Sweep, "canny")
		var noHint, depthOnly []string
		for _, m := range models {
			if !picked[m.ID] || m.Backend == BackendNim {
				continue
			}
			switch {
			case !m.SupportsPose && m.CkptName != nil:
				noHint = append(noHint, m.Label)
			case canny && m.CkptName == nil:
				depthOnly = append(depthOnly, m.Label)
			}
		}
		if len(noHint) > 0 {
			e.Warnings = append(e.Warnings, fmt.Sprintf(
				"%s nemá ControlNet — restyle se u něj přeskočí", strings.Join(noHint, ", ")))
		}
		if len(depthOnly) > 0 {
			e.Warnings = append(e.Warnings, fmt.Sprintf(
				"%s umí jen hloubkový hint — buňky s hranami (canny) se u něj přeskočí",
				strings.Join(depthOnly, ", ")))
		}
	}
	if s.RefTags && s.RefFile == "" {
		e.Blockers = append(e.Blockers, "tagy z předlohy potřebují referenční obrázek")
	}
	if s.needsRef() && s.RefName == "" {
		e.Blockers = append(e.Blockers,
			"tahle kombinace potřebuje referenční obrázek (img2img / zachovej pózu / depth)")
	}
	if s.PoseMode == "template" && s.PoseID == "" {
		e.Blockers = append(e.Blockers, "vyber šablonu pózy")
	}
	// A gen-queue model has no graph, so a knob that lives in one cannot be
	// applied — the dump skips those cells with the reason. Saying it here is
	// cheaper than reading it off a run that came back half empty.
	if nim := nimSelected(models, picked); len(nim) > 0 {
		var lost []string
		for _, f := range s.Flows {
			if f != "txt2img" {
				lost = append(lost, f)
			}
		}
		if s.Lora != "" {
			lost = append(lost, "LoRA")
		}
		if s.PoseMode != "" && s.PoseMode != "none" {
			lost = append(lost, "póza")
		}
		if s.FaceIdentity != "" && s.FaceIdentity != "none" {
			lost = append(lost, "tvář")
		}
		if len(lost) > 0 {
			e.Warnings = append(e.Warnings, fmt.Sprintf(
				"%s jede přes gen-queue bez grafu — %s se u něj přeskočí",
				strings.Join(nim, ", "), strings.Join(lost, ", ")))
		}
	}
	// A narrowed run is counted by its slots, before the ceiling is checked.
	if len(s.Only) > 0 {
		s.onlyEstimate(&e, models, secondsPerCell)
	}
	if e.Cells > MaxCells {
		e.Blockers = append(e.Blockers,
			fmt.Sprintf("%d buněk je nad stropem %d — zúž výběr nebo rozděl na víc běhů",
				e.Cells, MaxCells))
	} else if e.Cells > ConfirmCells {
		e.Warnings = append(e.Warnings,
			fmt.Sprintf("%d buněk, odhadem %.0f min", e.Cells, e.EstMinutes))
	}
	// Width/height overrides fight the repose bucket: _prepare computes the
	// latent from the reference, and a post-hoc width silently re-crops the
	// depth hint.
	if s.PoseMode == "depth" && (s.Latent != "" || overridesTouchLatent(s.Overrides, s.Sweep)) {
		e.Warnings = append(e.Warnings,
			"při depth póze nech latent na automatu — ruční rozměr ořízne hloubkovou mapu")
	}
	for _, m := range models {
		if !picked[m.ID] {
			continue
		}
		// A dedicated template (flux-manga) keeps its sampler baked in and
		// _prepare never patches it — but the KSampler node is there, so a
		// KSampler sweep does not skip these cells, it overwrites values the
		// template was built around (FLUX is distilled for cfg 1).
		if m.CkptName == nil && overridesTouchSampler(s.Overrides, s.Sweep) {
			e.Warnings = append(e.Warnings, fmt.Sprintf(
				"%s má sampler zapečený v šabloně (cfg 1.0) — sweep KSampleru ho přepíše, buňky se nepřeskočí",
				m.Label))
		}
	}
	e.faceIdentity(s, man, picked)
	e.loraFit(s, man, picked)
	return e
}

// onlyEstimate recounts a narrowed run: one cell per slot of a picked model,
// plus one position photo per prompt column a restyle slot needs.
func (s *Spec) onlyEstimate(e *Estimate, models []ManifestModel, secondsPerCell map[string]float64) {
	per := func(id string) float64 {
		if v := secondsPerCell[id]; v > 0 {
			return v
		}
		for _, m := range models {
			if m.ID == id {
				return defaultSecondsPerCell(m)
			}
		}
		return 60
	}
	picked := map[string]bool{}
	for _, id := range s.Models {
		picked[id] = true
	}
	type column struct{ scene, prefix, character string }
	photos := map[column]bool{}
	e.Cells, e.EstMinutes = 0, 0
	est := 0.0
	for _, sl := range s.Only {
		if !picked[sl.Model] {
			continue
		}
		e.Cells += e.Variants
		est += float64(e.Variants) * per(sl.Model)
		if sl.Flow == "restyle" {
			photos[column{sl.Scene, sl.Prefix, sl.Character}] = true
		}
	}
	if len(photos) > 0 && s.BaseModel != "" {
		e.Cells += len(photos)
		est += float64(len(photos)) * per(s.BaseModel)
	}
	e.EstMinutes = est / 60
}

// faceIdentity says up front where the face toggle will quietly do nothing.
// It reads the reference through the depth chain, so without a flow that
// injects one there is no face to read and the run looks identical to a plain
// repose — an expensive way to discover a checkbox was ignored.
func (e *Estimate) faceIdentity(s *Spec, man *Manifest, picked map[string]bool) {
	on := s.FaceIdentity != "" && s.FaceIdentity != "none"
	if !on && !s.FaceDetail {
		return
	}
	if !s.hasDepthSource(man, picked) {
		e.Warnings = append(e.Warnings,
			"tvář se čte z předlohy přes hloubkovou mapu — tahle kombinace žádnou "+
				"nevyrábí, takže se přepínač neprojeví")
	}
	if s.FaceDetail && !on {
		e.Warnings = append(e.Warnings,
			"dotažení tváře běží jen se zapnutou identitou — samo o sobě by "+
				"tvář jen přelosovalo")
	}
	if s.FaceDetail && s.Batch > 1 {
		e.Warnings = append(e.Warnings, fmt.Sprintf(
			"dotažení tváře nad batch %d není ověřené — první ostrý běh zkontroluj, "+
				"jestli projde celá dávka", s.Batch))
	}
	if !on {
		return
	}
	var flux []string
	for _, m := range man.Models {
		if picked[m.ID] && m.CkptName == nil {
			flux = append(flux, m.Label)
		}
	}
	if len(flux) > 0 {
		e.Warnings = append(e.Warnings, fmt.Sprintf(
			"%s jede PuLID — InstantID ani FaceID na FLUX nejsou; manifest zapíše "+
				"metodu, která opravdu běžela", strings.Join(flux, ", ")))
	}
}

// loraFit says up front what the dump would otherwise say cell by cell: a LoRA
// of a different architecture is not applied, it is skipped. Finding that out
// from an empty table after the GPU time is the expensive way to learn it.
func (e *Estimate) loraFit(s *Spec, man *Manifest, picked map[string]bool) {
	if s.Lora == "" {
		return
	}
	var lora *ManifestLora
	for i := range man.Loras {
		if man.Loras[i].Name == s.Lora {
			lora = &man.Loras[i]
		}
	}
	if lora == nil {
		return // a file the registry dump has not seen; the dump will judge it
	}
	var bad, weak []string
	for _, m := range man.Models {
		if !picked[m.ID] {
			continue
		}
		switch lora.Fit[m.ID] {
		case "incompatible":
			bad = append(bad, m.Label)
		case "weak":
			weak = append(weak, m.Label)
		}
	}
	if len(bad) > 0 {
		msg := fmt.Sprintf("%s (%s) nesedne na %s — ty buňky se přeskočí",
			s.Lora, lora.FamilyLabel, strings.Join(bad, ", "))
		if len(bad) == len(picked) {
			e.Blockers = append(e.Blockers, msg)
		} else {
			e.Warnings = append(e.Warnings, msg)
		}
	}
	if len(weak) > 0 {
		e.Warnings = append(e.Warnings, fmt.Sprintf(
			"%s je %s — na %s se načte, ale táhne slaběji",
			s.Lora, lora.FamilyLabel, strings.Join(weak, ", ")))
	}
}

// hasDepthSource says whether any picked flow/model would put a `__depth_src__`
// in the graph — the node the face is read from, so it is exactly the gate on
// identity. Three ways in, and the third is easy to forget: img2img on an SDXL
// model carries the source's own structure over by itself (auto-depth), so the
// face toggle works there without anyone asking for a pose.
func (s *Spec) hasDepthSource(man *Manifest, picked map[string]bool) bool {
	if s.PoseMode == "template" {
		return false // a skeleton is a pose, not a photo — no face in it
	}
	var img2img bool
	for _, f := range s.Flows {
		switch f {
		case "repose", "restyle":
			// The reference — or the position photo — *is* the hint, and the
			// LoadImage the face is read from is there for depth and canny alike.
			return true
		case "img2img":
			img2img = true
		}
	}
	if s.PoseMode == "depth" {
		return true // explicit, and legal on img2img and txt2img alike
	}
	if !img2img {
		return false
	}
	for _, m := range man.Models {
		if picked[m.ID] && m.SupportsPose && m.CkptName != nil {
			return true
		}
	}
	return false
}

// countStyleCandidates reads only the ids of a --styles-file. Every other key
// (block, texts for other model families, notes) is the dump's business — the
// plan needs the count, and must not choke on fields it does not know.
func countStyleCandidates(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	var list []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return 0, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	for i, c := range list {
		if c.ID == "" {
			return 0, fmt.Errorf("%s: kandidát #%d nemá id", filepath.Base(path), i)
		}
	}
	return len(list), nil
}

func (s *Spec) needsRef() bool {
	for _, f := range s.Flows {
		if f == "img2img" || f == "repose" || f == "hair" {
			return true
		}
	}
	return s.PoseMode == "depth"
}

// resolvePose turns the chosen skeleton id into the file name LoadImage reads.
// The browser only ever knows the id, so whoever starts a run has to do this —
// skipping it left POSE_NAME empty and the dump died on every template run.
// Same deterministic name as the app (ol1n_pose_*.png) with overwrite, so
// doing it twice is free.
func (s *Spec) resolvePose(env *Env) error {
	if s.PoseMode != "template" {
		return nil
	}
	if s.PoseID == "" {
		return fmt.Errorf("vyber šablonu pózy")
	}
	// The id arrives in a POST body and becomes a path: only a bare name may
	// reach filepath.Join.
	if s.PoseID != filepath.Base(s.PoseID) || strings.HasPrefix(s.PoseID, ".") {
		return fmt.Errorf("neplatné id šablony pózy: %q", s.PoseID)
	}
	asset := filepath.Join(env.RepoRoot, "assets", "poses", s.PoseID+".png")
	if _, err := os.Stat(asset); err != nil {
		return fmt.Errorf("šablona pózy %q neexistuje (%s)", s.PoseID, asset)
	}
	if s.Dry {
		s.PoseName = s.PoseID + ".png"
		return nil
	}
	name, err := env.Comfy.Upload(asset, "ol1n_pose_"+s.PoseID+".png")
	if err != nil {
		return fmt.Errorf("upload šablony pózy %s: %w", s.PoseID, err)
	}
	s.PoseName = name
	return nil
}

// overridesTouchSampler reports whether any override or the sweep aims at the
// KSampler class — the one target a dedicated template has but never gets
// patched from a preset.
func overridesTouchSampler(overrides []string, sweep string) bool {
	all := append([]string{}, overrides...)
	if sweep != "" {
		all = append(all, sweep)
	}
	for _, o := range all {
		target, _, _ := strings.Cut(o, "=")
		scope, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(target), "?"), ".")
		if scope == "KSampler" {
			return true
		}
	}
	return false
}

func overridesTouchLatent(overrides []string, sweep string) bool {
	all := append([]string{}, overrides...)
	if sweep != "" {
		all = append(all, sweep)
	}
	for _, o := range all {
		if strings.Contains(o, "width") || strings.Contains(o, "height") ||
			strings.Contains(o, "EmptyLatent") {
			return true
		}
	}
	return false
}

func splitSweep(s string) (string, []string, error) {
	eq := strings.Index(s, "=")
	if eq < 1 {
		return "", nil, fmt.Errorf("sweep musí být cíl=v1|v2")
	}
	var vals []string
	for _, v := range strings.Split(s[eq+1:], "|") {
		if v = strings.TrimSpace(v); v != "" {
			vals = append(vals, v)
		}
	}
	if len(vals) == 0 {
		return "", nil, fmt.Errorf("sweep bez hodnot")
	}
	return s[:eq], vals, nil
}

// DumpEnv translates a spec into the env contract of tools/lab/dump.dart.
//
// Every path goes out absolute: the dump subprocess runs with its working
// directory at the package root (dump.dart reads assets relatively), so a
// relative path here would resolve somewhere else entirely.
func (s *Spec) DumpEnv(dir string) ([]string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	env := os.Environ()
	set := func(k, v string) {
		if v != "" {
			env = append(env, k+"="+v)
		}
	}
	abs := func(p string) string {
		if p == "" {
			return ""
		}
		a, err := filepath.Abs(p)
		if err != nil {
			return p
		}
		return a
	}
	prompts := withRefTags(s.Prompts, s.refTagText)
	promptsPath := filepath.Join(dir, "prompts.txt")
	if err := os.WriteFile(promptsPath,
		[]byte(strings.Join(prompts, "\n")+"\n"), 0o644); err != nil {
		return nil, err
	}
	// The YAML is parsed here and handed over as JSON, next to prompts.txt:
	// one parser in the system, and the run directory keeps exactly the bodies
	// it ran on — so a resume replays them without re-reading a file that may
	// have been edited since.
	if s.PromptsYAML != "" {
		bodies, err := ParsePromptBodies(s.PromptsYAML)
		if err != nil {
			return nil, err
		}
		data, err := json.Marshal(bodies)
		if err != nil {
			return nil, err
		}
		bodiesPath := filepath.Join(dir, "prompt-bodies.json")
		if err := os.WriteFile(bodiesPath, data, 0o644); err != nil {
			return nil, err
		}
		set("PROMPT_BODIES", bodiesPath)
	}
	// Same reasoning for the characters: the run directory keeps the lines it
	// ran on.
	if chars := s.characterLines(); len(chars) > 0 {
		charsPath := filepath.Join(dir, "characters.txt")
		if err := os.WriteFile(charsPath,
			[]byte(strings.Join(chars, "\n")+"\n"), 0o644); err != nil {
			return nil, err
		}
		set("CHARACTERS_FILE", charsPath)
	}
	set("BASE_MODEL", s.BaseModel)
	set("HINT", s.Hint)
	set("OUT_DIR", filepath.Join(dir, "wf"))
	set("MANIFEST", "1")
	set("PROMPTS_FILE", promptsPath)
	set("SUBJECT", firstOr(prompts, "a photo"))
	set("SEED", strconv.Itoa(s.Seed))
	set("BATCH", strconv.Itoa(maxIntv(s.Batch, 1)))
	set("FLOWS", strings.Join(s.Flows, ","))
	set("MODELS", strings.Join(s.Models, ","))
	set("STYLES", strings.Join(s.Styles, ","))
	set("STYLES_FILE", abs(s.StylesFile))
	set("HAIR_FILE", abs(s.HairFile))
	set("HAIR_MASKS_DIR", abs(s.HairMasks))
	set("HAIRSTYLES", strings.Join(s.Hairstyles, ","))
	set("REF_NAME", s.RefName)
	set("REF_FILE", abs(s.RefFile))
	set("POSE_MODE", s.PoseMode)
	set("POSE_NAME", s.PoseName)
	set("SOURCE_DEPTH", s.SourceDepth)
	// set() drops empty strings, so an unset identity simply never reaches the
	// dump — which defaults it to "none" anyway.
	set("FACE_IDENTITY", s.FaceIdentity)
	if s.FaceDetail {
		set("FACE_DETAIL", "1")
	}
	set("LORA", s.Lora)
	if s.Lora != "" && s.LoraStrength != nil {
		// FormatFloat, not set(): "0" must reach the dump, and set() drops
		// empty strings only — but a literal zero is exactly what we mean.
		env = append(env, "LORA_STRENGTH="+
			strconv.FormatFloat(*s.LoraStrength, 'f', -1, 64))
	}
	set("NEGATIVE", s.Negative)
	set("LATENT", s.Latent)
	set("OVERRIDE_AT", strings.Join(s.Overrides, ","))
	set("SWEEP", s.Sweep)
	set("SWEEP_LABEL", s.SweepLabel)
	if s.NoBaseline {
		set("NO_BASELINE", "1")
	}
	if s.NoStyles {
		set("NO_STYLES", "1")
	}
	if s.EditDenoise > 0 {
		set("EDIT_DENOISE", strconv.FormatFloat(s.EditDenoise, 'f', -1, 64))
	}
	return env, nil
}

// characterLines is Characters without blanks — a trailing newline in the
// textarea must not become an empty character that doubles the axis.
func (s *Spec) characterLines() []string {
	var out []string
	for _, c := range s.Characters {
		if c = strings.TrimSpace(c); c != "" {
			out = append(out, c)
		}
	}
	return out
}

// defaultSecondsPerCell is the guess used until a model has real timings.
func defaultSecondsPerCell(m ManifestModel) float64 {
	per := 30.0 // conservative default; refined from real timings
	if steps, ok := m.Preset["steps"].(float64); ok && steps <= 8 {
		per = 12
	}
	// A NIM model has no preset to read the step count from, and the default
	// would over-report it threefold: Schnell is four steps behind a queue
	// that usually has nothing in it.
	if m.Backend == BackendNim {
		per = 10
	}
	// Qwen-Image's graph has its numbers baked in, so the preset says nothing.
	// Measured on SPARK 2026-11-10: 131–167 s of execution per 1328² picture
	// at 20 steps, next to another run's Illustrious cells.
	if m.ID == "qwen-image" {
		per = 150
	}
	return per
}

func firstOr(list []string, def string) string {
	if len(list) > 0 && list[0] != "" {
		return list[0]
	}
	return def
}

func maxIntv(v, min int) int {
	if v < min {
		return min
	}
	return v
}

// countHairCandidates is the hair flow's share of the estimate: every
// candidate, or the picked ones that exist in the file.
func countHairCandidates(path string, picked []string) (int, error) {
	if path == "" {
		return 0, fmt.Errorf("chybí --hair-file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	var cands []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(data, &cands); err != nil {
		return 0, err
	}
	if len(picked) == 0 {
		return len(cands), nil
	}
	want := map[string]bool{}
	for _, id := range picked {
		want[id] = true
	}
	n := 0
	for _, c := range cands {
		if want[c.ID] {
			n++
		}
	}
	return n, nil
}
