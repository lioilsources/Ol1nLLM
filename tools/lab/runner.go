package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type CellStatus string

const (
	CellPending CellStatus = "pending"
	CellRunning CellStatus = "running"
	CellDone    CellStatus = "done"
	CellFailed  CellStatus = "failed"
)

type CellState struct {
	ID          string     `json:"id"`
	Status      CellStatus `json:"status"`
	PromptID    string     `json:"promptId,omitempty"`
	Error       string     `json:"error,omitempty"`
	Seconds     float64    `json:"seconds,omitempty"`
	Placeholder bool       `json:"placeholder,omitempty"`
}

// ExportState is the run's relationship with the FINETUNE gallery. A value,
// not a pointer, so RunState.clone() keeps snapshots independent — a pointer
// here would put a shared mutable struct into every SSE snapshot.
type ExportState struct {
	// Status: "" (nikdy) | running | done | failed
	Status   string    `json:"status,omitempty"`
	Done     int       `json:"done,omitempty"`
	Total    int       `json:"total,omitempty"`
	Images   int       `json:"images,omitempty"`
	Cells    int       `json:"cells,omitempty"`
	NewBlobs int       `json:"newBlobs,omitempty"`
	At       time.Time `json:"at,omitempty"`
	Error    string    `json:"error,omitempty"`
	Warning  string    `json:"warning,omitempty"`
	URL      string    `json:"url,omitempty"`
}

type RunState struct {
	ID        string               `json:"id"`
	Title     string               `json:"title"`
	CreatedAt time.Time            `json:"createdAt"`
	Status    string               `json:"status"` // planning|dumped|running|done|failed|stalled|cancelled
	Message   string               `json:"message,omitempty"`
	Dry       bool                 `json:"dry"`
	Version   int                  `json:"version"`
	Cells     map[string]CellState `json:"cells"`
	Queue     QueueState           `json:"queue"`
	Done      int                  `json:"done"`
	Failed    int                  `json:"failed"`
	Total     int                  `json:"total"`
	Export    ExportState          `json:"export"`
}

// Run owns one experiment directory. Everything the UI needs is mirrored to
// state.json, so a browser reload — or a server restart — costs nothing.
type Run struct {
	Dir    string
	Spec   *Spec
	env    *Env
	mu     sync.Mutex
	state  RunState
	man    *Manifest
	cancel context.CancelFunc
	subs   map[chan RunState]struct{}
	// staged maps a position cell to the name its picture has on the ComfyUI
	// server. In memory only: a resumed run uploads again, which is an
	// overwrite of the same name.
	stageMu sync.Mutex
	staged  map[string]string
}

func NewRun(env *Env, dir string, spec *Spec) *Run {
	return &Run{
		Dir: dir, Spec: spec, env: env,
		state: RunState{
			ID: filepath.Base(dir), Title: spec.Title, CreatedAt: time.Now(),
			Status: "planning", Dry: spec.Dry, Cells: map[string]CellState{},
		},
		subs: map[chan RunState]struct{}{},
	}
}

// RunSummary is what the run list needs — deliberately without the cell map.
type RunSummary struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"createdAt"`
	Status    string    `json:"status"`
	Message   string    `json:"message,omitempty"`
	Dry       bool      `json:"dry"`
	Done      int       `json:"done"`
	Failed    int       `json:"failed"`
	Total     int       `json:"total"`
	Exported  int       `json:"exported,omitempty"`
}

func (r *Run) Summary() RunSummary {
	s := r.State()
	return RunSummary{
		ID: s.ID, Title: s.Title, CreatedAt: s.CreatedAt, Status: s.Status,
		Message: s.Message, Dry: s.Dry, Done: s.Done, Failed: s.Failed, Total: s.Total,
		Exported: s.Export.Images,
	}
}

// clone deep-copies the cell map. A shallow copy shares it with the live
// state, so a subscriber serialising a snapshot while the run mutates its
// cells is a data race — and eventually a "concurrent map iteration and map
// write" crash.
func (s RunState) clone() RunState {
	c := s
	c.Cells = make(map[string]CellState, len(s.Cells))
	for k, v := range s.Cells {
		c.Cells[k] = v
	}
	return c
}

func (r *Run) State() RunState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state.clone()
}

func (r *Run) Manifest() *Manifest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.man
}

func (r *Run) Subscribe() (chan RunState, func()) {
	ch := make(chan RunState, 8)
	r.mu.Lock()
	r.subs[ch] = struct{}{}
	snapshot := r.state.clone()
	r.mu.Unlock()
	ch <- snapshot
	return ch, func() {
		r.mu.Lock()
		delete(r.subs, ch)
		close(ch)
		r.mu.Unlock()
	}
}

// update mutates state under the lock, bumps the version, persists and fans
// out. Every state change goes through here so no subscriber can miss one.
func (r *Run) update(fn func(*RunState)) {
	r.mu.Lock()
	fn(&r.state)
	r.state.Version++
	snapshot := r.state.clone()
	// The sends happen under the same lock that guards subs. Doing them after
	// releasing it leaves exactly the window where an unsubscribing SSE client
	// closes its channel between the copy and the send — "send on closed
	// channel", which takes the whole server down mid-run. The sends are
	// non-blocking, so holding the lock costs nothing.
	for ch := range r.subs {
		select {
		case ch <- snapshot:
		default: // a slow reader must never stall the run
		}
	}
	r.mu.Unlock()
	r.persist(snapshot)
}

func (r *Run) persist(s RunState) {
	data, err := json.MarshalIndent(s, "", " ")
	if err != nil {
		return
	}
	tmp := filepath.Join(r.Dir, "state.json.tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, filepath.Join(r.Dir, "state.json"))
}

// Dump builds the workflows through the app's own code. It is free of GPU cost,
// so it always runs first and its manifest — not an estimate — is what the
// table and the confirmation are built from.
func (r *Run) Dump() error {
	r.update(func(s *RunState) { s.Status = "planning"; s.Message = "generuji workflow…" })
	if !r.env.FlutterOK {
		return r.fail("dump", fmt.Errorf("flutter není použitelný: %s", r.env.FlutterMsg))
	}
	if err := os.MkdirAll(filepath.Join(r.Dir, "wf"), 0o755); err != nil {
		return err
	}
	if r.Spec.RefTags {
		r.update(func(s *RunState) { s.Message = "čtu tagy z předlohy (WD14)…" })
		tags, err := tagReference(r.env, r.Spec.RefFile)
		if err != nil {
			// Running on without them would label the cells with prompts that
			// were never asked for — fail before the dump instead.
			return r.fail("dump", err)
		}
		data, _ := json.MarshalIndent(tags, "", " ")
		_ = os.WriteFile(filepath.Join(r.Dir, "ref-tags.json"), data, 0o644)
		r.Spec.refTagText = tags.Text()
	}
	env, err := r.Spec.DumpEnv(r.Dir)
	if err != nil {
		return r.fail("dump", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "flutter", "test", "tools/lab/dump.dart")
	cmd.Dir = r.env.RepoRoot
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	_ = os.WriteFile(filepath.Join(r.Dir, "dump.log"), out, 0o644)
	manPath := filepath.Join(r.Dir, "wf", "manifest.json")
	if err != nil {
		if _, statErr := os.Stat(manPath); statErr != nil {
			return r.fail("dump", fmt.Errorf("%v — %s", err, dumpError(string(out))))
		}
	}
	if len(r.Spec.Only) > 0 {
		if err := keepOnly(manPath, r.Spec.Only); err != nil {
			return r.fail("dump", err)
		}
	}
	man, err := ReadManifest(manPath)
	if err != nil {
		return r.fail("dump", fmt.Errorf("manifest: %w", err))
	}
	r.update(func(s *RunState) {
		s.Status = "dumped"
		s.Message = fmt.Sprintf("%d buněk připraveno", len(man.Cells))
		s.Total = len(man.Cells)
		for _, c := range man.Cells {
			if _, ok := s.Cells[c.ID]; !ok {
				s.Cells[c.ID] = CellState{ID: c.ID, Status: CellPending}
			}
		}
	})
	r.mu.Lock()
	r.man = man
	r.mu.Unlock()
	specJSON, _ := json.MarshalIndent(r.Spec, "", " ")
	_ = os.WriteFile(filepath.Join(r.Dir, "spec.json"), specJSON, 0o644)
	return nil
}

func (r *Run) fail(phase string, err error) error {
	r.update(func(s *RunState) {
		s.Status = "failed"
		s.Message = phase + ": " + err.Error()
	})
	return err
}

// Generate spends the GPU. Resumable by construction: a cell whose PNG is
// already on disk is skipped, so cancel/resume and a server restart are free.
func (r *Run) Generate() {
	ctx, cancel := context.WithCancel(context.Background())
	r.mu.Lock()
	r.cancel = cancel
	man := r.man
	r.mu.Unlock()
	defer cancel()
	if man == nil {
		_ = r.fail("run", fmt.Errorf("chybí manifest — nejdřív dump"))
		return
	}
	if !r.Spec.Dry {
		release, err := acquireRunLock(r.State().ID)
		if err != nil {
			_ = r.fail("run", err)
			return
		}
		defer release()
	}
	_ = os.MkdirAll(filepath.Join(r.Dir, "img"), 0o755)
	_ = os.MkdirAll(filepath.Join(r.Dir, "thumb"), 0o755)

	cells := generationOrder(man.Cells)

	r.update(func(s *RunState) { s.Status = "running"; s.Message = "" })
	// LAB_PARALLEL keeps that many prompts in ComfyUI's queue. One at a time, the
	// 3 s history poll leaves the GPU idle between cells; on a GPU of our own
	// that is a third of its time. The default stays 1: on a shared box the
	// queue is not ours to fill.
	workers := labParallel()
	slots := make(chan struct{}, workers)
	var wg sync.WaitGroup
	var authFails, netFails atomic.Int32
	var aborted atomic.Bool
	polite := politeFromEnv()
	polite.say = func(m string) {
		if m != "" {
			fmt.Println("▸ " + m)
		}
		r.update(func(s *RunState) { s.Message = m })
	}
	lastModel := ""
	// A restyle is drawn over the picture its position cell makes, so that
	// picture has to be on disk before the restyle is queued — hence batches,
	// each one waited for before the next starts.
	pass := func(cells []ManifestCell) {
	loop:
		for _, c := range cells {
			select {
			case <-ctx.Done():
				break loop
			default:
			}
			if aborted.Load() {
				break
			}
			if hasImage(r.imgPath(c.ID)) {
				r.update(func(s *RunState) { r.markDone(s, c.ID, 0, false) })
				continue
			}
			firstOfModel := c.Model != lastModel
			lastModel = c.Model
			if !r.Spec.Dry && c.Backend != BackendNim {
				polite.wait(ctx, r.env.Comfy, workers == 1)
			}
			slots <- struct{}{}
			wg.Add(1)
			go func(c ManifestCell) {
				defer func() { <-slots; wg.Done() }()
				start := time.Now()
				r.update(func(s *RunState) {
					cs := s.Cells[c.ID]
					cs.Status = CellRunning
					s.Cells[c.ID] = cs
				})
				err := r.generateCell(ctx, c)
				if err != nil {
					var he *HTTPError
					if asHTTPError(err, &he) && he.IsAuth() {
						// Three in a row means the token is wrong, not that one cell
						// is unlucky — failing 400 cells one by one helps nobody.
						if authFails.Add(1) >= 3 && aborted.CompareAndSwap(false, true) {
							_ = r.fail("run", fmt.Errorf("CF Access odmítá požadavky (%v) — zkontroluj .env.local", he))
						}
					} else {
						authFails.Store(0)
					}
					// A lost connection is not a verdict on the cell. Without this
					// a dropped tunnel fails thousands of cells in seconds and the
					// run reports itself finished.
					if isConnectionLoss(err) {
						if netFails.Add(1) >= 8 && aborted.CompareAndSwap(false, true) {
							_ = r.fail("run", fmt.Errorf("ComfyUI nedostupné (%v) — běh lze navázat", err))
						}
					} else {
						netFails.Store(0)
					}
					r.update(func(s *RunState) {
						cs := s.Cells[c.ID]
						cs.Status = CellFailed
						cs.Error = err.Error()
						s.Cells[c.ID] = cs
						s.Failed++
					})
					return
				}
				authFails.Store(0)
				netFails.Store(0)
				secs := time.Since(start).Seconds()
				r.update(func(s *RunState) { r.markDone(s, c.ID, secs, r.Spec.Dry) })
				// A cell this slow means ComfyUI has fallen back to the CPU, and
				// carrying on would cook the machine for hours. The first cell of
				// a model pays for loading the checkpoint and gets a longer limit
				// — but it gets one, because the fallback happens exactly there.
				// With several cells queued the time includes the queue, so the
				// limit only reads true one at a time.
				limit := polite.maxCell
				if firstOfModel {
					limit = polite.maxFirst
				}
				if workers == 1 && limit > 0 && !r.Spec.Dry && secs > limit &&
					aborted.CompareAndSwap(false, true) {
					_ = r.fail("run", fmt.Errorf(
						"buňka %s trvala %.0f s (strop %.0f s) — ComfyUI nejspíš počítá na CPU, běh zastaven",
						c.ID, secs, limit))
				}
			}(c)
		}
		wg.Wait()
	}
	for _, batch := range batchesByDependency(cells, photosFirst()) {
		pass(batch)
	}
	if aborted.Load() {
		return
	}
	if ctx.Err() != nil {
		r.update(func(s *RunState) { s.Status = "cancelled"; s.Message = "zrušeno" })
		return
	}
	r.computeMetrics()
	r.update(func(s *RunState) {
		s.Status = "done"
		s.Message = fmt.Sprintf("hotovo: %d ok, %d chyb", s.Done, s.Failed)
	})
}

// generationOrder groups cells by model, so each checkpoint loads once
// instead of once per style, and within a model runs the flows in blocks of
// flowBlock cells each, taking turns.
//
// ComfyUI keeps the outputs of the previous prompt only, and the flows prepare
// the reference differently (img2img reads the photo as it is, repose fits it
// to the latent first), so the manifest's order — img2img and repose of one
// style side by side — threw the depth map away on every cell: 8.7 s of
// DepthAnything per cell (run 20261123-160559, cyberrealistic-xl, 1536×2048
// reference). One block per flow saves all of it but shows the second flow
// only hours into the run; blocks of 20 pay the depth map once per block and
// put both flows on screen from the start. LAB_FLOW_BLOCK sets the size, 0 is
// a whole flow at a time. The images are the same in any order.
func generationOrder(in []ManifestCell) []ManifestCell {
	return generationOrderBlocks(in, flowBlock())
}

func flowBlock() int {
	if v, err := strconv.Atoi(os.Getenv("LAB_FLOW_BLOCK")); err == nil && v >= 0 {
		return v
	}
	return 20
}

func generationOrderBlocks(in []ManifestCell, block int) []ManifestCell {
	cells := append([]ManifestCell{}, in...)
	sort.SliceStable(cells, func(i, j int) bool { return cells[i].Model < cells[j].Model })
	out := make([]ManifestCell, 0, len(cells))
	for start := 0; start < len(cells); {
		end := start
		for end < len(cells) && cells[end].Model == cells[start].Model {
			end++
		}
		// Flows in order of first appearance, each keeping the manifest's order.
		var flows []string
		byFlow := map[string][]ManifestCell{}
		for _, c := range cells[start:end] {
			if _, ok := byFlow[c.Flow]; !ok {
				flows = append(flows, c.Flow)
			}
			byFlow[c.Flow] = append(byFlow[c.Flow], c)
		}
		for left := end - start; left > 0; {
			for _, f := range flows {
				q := byFlow[f]
				n := len(q)
				if block > 0 && n > block {
					n = block
				}
				out = append(out, q[:n]...)
				byFlow[f] = q[n:]
				left -= n
			}
		}
		start = end
	}
	return out
}

// fluxToCheckpoint rewrites a split FLUX graph (UNETLoader + DualCLIPLoader +
// VAELoader) to one all-in-one checkpoint, for a ComfyUI that has only that.
// LAB_FLUX_CKPT turns it on. The weights differ from the app's, so results from
// such a run are a shortlist, not a measurement of what the app sends.
func fluxToCheckpoint(wf map[string]any, ckpt string) {
	unet, clip, vae := "", "", ""
	for id, raw := range wf {
		n, _ := raw.(map[string]any)
		switch n["class_type"] {
		case "UNETLoader":
			unet = id
		case "DualCLIPLoader":
			clip = id
		case "VAELoader":
			vae = id
		}
	}
	if unet == "" {
		return
	}
	wf[unet] = map[string]any{
		"class_type": "CheckpointLoaderSimple",
		"inputs":     map[string]any{"ckpt_name": ckpt},
	}
	for _, raw := range wf {
		n, _ := raw.(map[string]any)
		inputs, _ := n["inputs"].(map[string]any)
		for k, v := range inputs {
			edge, ok := v.([]any)
			if !ok || len(edge) != 2 {
				continue
			}
			switch edge[0] {
			case clip:
				inputs[k] = []any{unet, float64(1)}
			case vae:
				inputs[k] = []any{unet, float64(2)}
			}
		}
	}
	delete(wf, clip)
	delete(wf, vae)
}

// schnellGraph renders a gen-queue flux-schnell request on ComfyUI instead, for
// a host without the NIM. LAB_SCHNELL_CKPT turns it on and names the
// all-in-one checkpoint. Prompt, size, steps and seed come from the request the
// app built; the sampler (euler/simple, cfg 1) is ComfyUI's stock Schnell
// setting, not the NIM's, so such a run is a shortlist, not a measurement.
func schnellGraph(req map[string]any, ckpt string) map[string]any {
	num := func(k string, def float64) float64 {
		if v, ok := req[k].(float64); ok {
			return v
		}
		return def
	}
	return map[string]any{
		"1": map[string]any{"class_type": "CheckpointLoaderSimple", "inputs": map[string]any{"ckpt_name": ckpt}},
		"2": map[string]any{"class_type": "CLIPTextEncode", "inputs": map[string]any{"text": req["prompt"], "clip": []any{"1", float64(1)}}},
		"3": map[string]any{"class_type": "CLIPTextEncode", "inputs": map[string]any{"text": "", "clip": []any{"1", float64(1)}}},
		"4": map[string]any{"class_type": "EmptySD3LatentImage", "inputs": map[string]any{"width": num("width", 1024), "height": num("height", 1024), "batch_size": float64(1)}},
		"5": map[string]any{"class_type": "KSampler", "inputs": map[string]any{
			"model": []any{"1", float64(0)}, "positive": []any{"2", float64(0)}, "negative": []any{"3", float64(0)},
			"latent_image": []any{"4", float64(0)}, "seed": num("seed", 0), "steps": num("steps", 4),
			"cfg": float64(1), "sampler_name": "euler", "scheduler": "simple", "denoise": float64(1)}},
		"6": map[string]any{"class_type": "VAEDecode", "inputs": map[string]any{"samples": []any{"5", float64(0)}, "vae": []any{"1", float64(2)}}},
		"7": map[string]any{"class_type": "SaveImage", "inputs": map[string]any{"images": []any{"6", float64(0)}, "filename_prefix": "lab_schnell"}},
	}
}

func isConnectionLoss(err error) bool {
	msg := err.Error()
	for _, m := range []string{"connection refused", "connection reset", "EOF", "no route to host", "i/o timeout", "broken pipe"} {
		if strings.Contains(msg, m) {
			return true
		}
	}
	return false
}

func labParallel() int {
	if n, err := strconv.Atoi(os.Getenv("LAB_PARALLEL")); err == nil && n > 1 {
		return n
	}
	return 1
}

func (r *Run) markDone(s *RunState, id string, secs float64, placeholder bool) {
	cs := s.Cells[id]
	if cs.Status != CellDone {
		s.Done++
	}
	cs.Status = CellDone
	cs.Seconds = secs
	cs.Placeholder = placeholder
	s.Cells[id] = cs
}

func (r *Run) imgPath(id string) string   { return filepath.Join(r.Dir, "img", id+".png") }
func (r *Run) thumbPath(id string) string { return filepath.Join(r.Dir, "thumb", id+".jpg") }

func (r *Run) generateCell(ctx context.Context, c ManifestCell) error {
	// Before anything else, dry runs included: a restyle without its position
	// photo has nothing to be drawn over, and saying which photo is missing is
	// more use than whatever ComfyUI makes of a file name that does not exist.
	if c.DependsOn != "" {
		if !hasImage(r.imgPath(c.DependsOn)) {
			return fmt.Errorf("fotka pozice %s se nevygenerovala", c.DependsOn)
		}
	}
	if r.Spec.Dry {
		data := Placeholder(832, 1216, c.ID)
		if err := writeFile(r.imgPath(c.ID), data); err != nil {
			return err
		}
		return writeFile(r.thumbPath(c.ID), Placeholder(213, 320, c.ID))
	}
	schnell := os.Getenv("LAB_SCHNELL_CKPT")
	if c.Backend == BackendNim && schnell == "" {
		return r.generateNimCell(ctx, c)
	}
	raw, err := os.ReadFile(filepath.Join(r.Dir, "wf", c.ID+".json"))
	if err != nil {
		return err
	}
	var wf map[string]any
	if c.Backend == BackendNim {
		var payload struct {
			Request map[string]any `json:"request"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return err
		}
		if payload.Request == nil {
			return fmt.Errorf("%s: gen-queue request bez těla", c.ID)
		}
		wf = schnellGraph(payload.Request, schnell)
	} else if err := json.Unmarshal(raw, &wf); err != nil {
		return err
	}
	if ckpt := os.Getenv("LAB_FLUX_CKPT"); ckpt != "" {
		fluxToCheckpoint(wf, ckpt)
	}
	if c.DependsOn != "" {
		name, err := r.stageImage(c.DependsOn)
		if err != nil {
			return err
		}
		if patchHintImage(wf, c.HintImage, name) == 0 {
			return fmt.Errorf("%s: graf nečte fotku pozice (%s) — manifest a workflow se rozešly",
				c.ID, c.HintImage)
		}
	}
	promptID, err := r.env.Comfy.Submit(wf, "lab-"+r.state.ID)
	if err != nil {
		return err
	}
	r.update(func(s *RunState) {
		cs := s.Cells[c.ID]
		cs.PromptID = promptID
		s.Cells[c.ID] = cs
	})
	deadline := time.Now().Add(30 * time.Minute)
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("zrušeno")
		case <-time.After(3 * time.Second):
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timeout: %s se nedokončil do 30 min", promptID)
		}
		hist, err := r.env.Comfy.History(promptID)
		if err != nil {
			return err
		}
		if hist == nil {
			if q, qerr := r.env.Comfy.Queue(); qerr == nil {
				r.update(func(s *RunState) { s.Queue = q })
			}
			continue
		}
		if hist.Status.StatusStr == "error" {
			return fmt.Errorf("ComfyUI: běh skončil chybou")
		}
		images := hist.SavedImages()
		if len(images) == 0 {
			continue
		}
		data, err := r.env.Comfy.Download(images[0])
		if err != nil {
			return err
		}
		return r.saveImage(c.ID, data)
	}
}

// batchesByDependency orders a run whose cells are drawn over each other's
// pictures. Each batch has to finish before the next is queued.
//
// The default walks photo by photo: one position picture, then every restyle
// of it, then the next. A long run shows finished rows from the first minutes
// instead of thousands of photos and no restyle until they are all done, and
// stopping it halfway leaves complete rows rather than a pile of photos.
//
// photosFirst is the other order — all pictures, then everything else, model
// by model. It loads each checkpoint once; the default switches models at
// every photo, which is free while ComfyUI can keep them all in memory and
// costs a reload per switch when it cannot.
//
// One level of dependency, which is all the dump writes. A cell whose photo is
// not in the list goes last with the independent cells, where generateCell
// fails it with the reason. A run without dependencies is a single batch.
func batchesByDependency(cells []ManifestCell, photosFirst bool) [][]ManifestCell {
	dependents := map[string][]ManifestCell{}
	for _, c := range cells {
		if c.DependsOn != "" {
			dependents[c.DependsOn] = append(dependents[c.DependsOn], c)
		}
	}
	isPhoto := func(c ManifestCell) bool {
		return c.DependsOn == "" && len(dependents[c.ID]) > 0
	}
	photoIDs := map[string]bool{}
	var photos, rest, free []ManifestCell
	for _, c := range cells {
		if isPhoto(c) {
			photos = append(photos, c)
			photoIDs[c.ID] = true
		}
	}
	for _, c := range cells {
		switch {
		case isPhoto(c):
		case photoIDs[c.DependsOn]:
			rest = append(rest, c)
		default:
			rest = append(rest, c)
			free = append(free, c)
		}
	}
	var out [][]ManifestCell
	add := func(batch []ManifestCell) {
		if len(batch) > 0 {
			out = append(out, batch)
		}
	}
	if photosFirst {
		add(photos)
		add(rest)
		return out
	}
	for _, p := range photos {
		add([]ManifestCell{p})
		add(dependents[p.ID])
	}
	add(free)
	return out
}

// photosFirst reads LAB_STAGE_ORDER. Anything but "photos-first" is the
// default, photo by photo.
func photosFirst() bool {
	return os.Getenv("LAB_STAGE_ORDER") == "photos-first"
}

// stagedImageName is the name a position photo gets on the ComfyUI server:
// unique per run and cell, so two runs cannot read each other's photo, and
// deterministic, so a resume overwrites instead of piling up copies.
func stagedImageName(runID, cellID string) string {
	clean := func(s string) string {
		return strings.Map(func(r rune) rune {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
				r == '_', r == '-', r == '.':
				return r
			}
			return '_'
		}, s)
	}
	return "lab_pos_" + clean(runID) + "_" + clean(cellID) + ".png"
}

// stageImage uploads a position photo once per run and returns its server-side
// name. Held under the lock for the whole upload on purpose: every restyle of
// one photo asks at the same moment, and all but the first should wait for the
// name rather than upload the same file again.
func (r *Run) stageImage(cellID string) (string, error) {
	r.stageMu.Lock()
	defer r.stageMu.Unlock()
	if name, ok := r.staged[cellID]; ok {
		return name, nil
	}
	name, err := r.env.Comfy.Upload(r.imgPath(cellID), stagedImageName(r.state.ID, cellID))
	if err != nil {
		return "", fmt.Errorf("upload fotky pozice %s: %w", cellID, err)
	}
	if r.staged == nil {
		r.staged = map[string]string{}
	}
	r.staged[cellID] = name
	return name, nil
}

// patchHintImage points every LoadImage that reads the dump's placeholder at
// the real file, and says how many it found. Zero is the caller's error: the
// graph would run on a file that does not exist.
func patchHintImage(wf map[string]any, placeholder, name string) int {
	n := 0
	for _, raw := range wf {
		node, _ := raw.(map[string]any)
		if node["class_type"] != "LoadImage" {
			continue
		}
		inputs, _ := node["inputs"].(map[string]any)
		if inputs["image"] == placeholder {
			inputs["image"] = name
			n++
		}
	}
	return n
}

// nimPollInterval is the app's own cadence (FluxNimService). A var rather than
// a const so the tests can drive the loop without sleeping through a queue.
var nimPollInterval = 3 * time.Second

// generateNimCell runs one gen-queue job. Same shape as the ComfyUI path —
// submit, poll, download — but there is no graph to send and no per-step
// progress to read: NIM renders synchronously behind the queue, so a job is
// only ever queued, running, done or failed.
func (r *Run) generateNimCell(ctx context.Context, c ManifestCell) error {
	raw, err := os.ReadFile(filepath.Join(r.Dir, "wf", c.ID+".json"))
	if err != nil {
		return err
	}
	var payload struct {
		Model   string         `json:"model"`
		Request map[string]any `json:"request"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return err
	}
	if payload.Model == "" || payload.Request == nil {
		return fmt.Errorf("%s: gen-queue request bez modelu nebo těla", c.ID)
	}
	job, _, err := r.env.Nim.Submit(payload.Model, payload.Request)
	if err != nil {
		return err
	}
	r.update(func(s *RunState) {
		cs := s.Cells[c.ID]
		cs.PromptID = job
		s.Cells[c.ID] = cs
	})
	deadline := time.Now().Add(30 * time.Minute)
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("zrušeno")
		case <-time.After(nimPollInterval):
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timeout: %s se nedokončil do 30 min", job)
		}
		st, err := r.env.Nim.Status(payload.Model, job)
		if err != nil {
			return err
		}
		switch st.Status {
		case "done":
			data, err := r.env.Nim.Result(payload.Model, job)
			if err != nil {
				return err
			}
			return r.saveImage(c.ID, data)
		case "error":
			return fmt.Errorf("gen-queue: %s",
				defaultStr(st.Error, "běh skončil chybou"))
		}
	}
}

func (r *Run) saveImage(id string, data []byte) error {
	// Decode before writing: an empty or broken download used to land on
	// disk first and fail at the thumbnail, and the file's mere existence then
	// counted as a finished cell — resume never redid it (seven 0-byte PNGs in
	// 20261114-031858).
	thumb, err := Thumbnail(data, thumbMax)
	if err != nil {
		return fmt.Errorf("obrázek nejde přečíst (%d B): %w", len(data), err)
	}
	if err := writeFile(r.imgPath(id), data); err != nil {
		return err
	}
	return writeFile(r.thumbPath(id), thumb)
}

// hasImage: the cell's picture is on disk and not empty. A 0-byte file is a
// failed download from before saveImage decoded first; treat it as missing so
// resume redoes the cell.
func hasImage(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Size() > 0
}

func (r *Run) computeMetrics() {
	man := r.Manifest()
	if man == nil {
		return
	}
	hist := map[string][]float64{}
	images := map[string]string{}
	for _, c := range man.Cells {
		data, err := os.ReadFile(r.imgPath(c.ID))
		if err != nil {
			continue
		}
		h, err := Histogram(data)
		if err != nil {
			continue
		}
		hist[c.ID] = h
		images[c.ID] = r.imgPath(c.ID)
	}
	m := ComputeMetrics(man.Cells, hist)
	faces, note := r.scoreIdentity(images)
	m.IdentityNote = note
	for id, f := range faces {
		cm := m.Cells[id]
		n := f.Faces
		cm.Identity, cm.Faces, cm.FacePx = f.Identity, &n, f.Face
		m.Cells[id] = cm
	}
	data, _ := json.MarshalIndent(m, "", " ")
	_ = os.WriteFile(filepath.Join(r.Dir, "metrics.json"), data, 0o644)
}

// Reconcile rebuilds cell state from what is actually on disk. A run killed
// mid-flight (server restart, Ctrl+C) leaves cells marked "running" that never
// finished, and the counters have to come from the images, not from memory.
func (r *Run) Reconcile() {
	man := r.Manifest()
	if man == nil {
		return
	}
	r.update(func(s *RunState) {
		s.Cells = make(map[string]CellState, len(man.Cells))
		s.Done, s.Failed = 0, 0
		s.Total = len(man.Cells)
		for _, c := range man.Cells {
			if hasImage(r.imgPath(c.ID)) {
				s.Cells[c.ID] = CellState{ID: c.ID, Status: CellDone}
				s.Done++
			} else {
				s.Cells[c.ID] = CellState{ID: c.ID, Status: CellPending}
			}
		}
		s.Message = fmt.Sprintf("navazuji — %d z %d už hotovo", s.Done, s.Total)
	})
}

// Resume re-enters the pipeline. Cells with an image on disk are skipped, so
// picking a run back up costs only what is genuinely missing.
func (r *Run) Resume() {
	if r.Manifest() == nil {
		if err := r.Dump(); err != nil {
			return
		}
	}
	r.Reconcile()
	r.Generate()
}

func (r *Run) Cancel() {
	r.mu.Lock()
	c := r.cancel
	r.mu.Unlock()
	if c != nil {
		c()
	}
}

func asHTTPError(err error, out **HTTPError) bool {
	he, ok := err.(*HTTPError)
	if ok {
		*out = he
	}
	return ok
}

func tailLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " / ")
}

// dumpError pulls the reason out of `flutter test` output. Its last lines are
// the runner's summary ("Some tests failed", the file name), so a plain tail
// cut away exactly the line that said what went wrong — that one sits under
// the `[E]` marker, above the stack trace.
func dumpError(out string) string {
	lines := strings.Split(out, "\n")
	for i, l := range lines {
		if !strings.HasSuffix(strings.TrimSpace(l), "[E]") {
			continue
		}
		var msg []string
		for _, m := range lines[i+1:] {
			m = strings.TrimSpace(m)
			if m == "" || isDartFrame(m) || len(msg) == 4 {
				break
			}
			msg = append(msg, m)
		}
		if len(msg) > 0 {
			return strings.Join(msg, " / ")
		}
	}
	return "poslední řádky: " + tailLines(out, 6)
}

// isDartFrame recognises a stack_trace line: `tools/lab/dump.dart 158:19  main`,
// `package:matcher  expect`, `dart:core  List.[]`.
func isDartFrame(line string) bool {
	f := strings.Fields(line)
	return len(f) >= 2 && (strings.HasSuffix(f[0], ".dart") ||
		strings.HasPrefix(f[0], "package:") || strings.HasPrefix(f[0], "dart:"))
}

// StartExport validates and kicks off an upload to the FINETUNE gallery.
//
// The plan is built synchronously — reading and hashing the images is local
// work and it is the only way to answer "is there anything to send" honestly
// before the caller is told the export started.
func (r *Run) StartExport(ft *Finetune) (*ExportPlan, error) {
	if ft == nil || !ft.HasCreds() {
		return nil, fmt.Errorf("chybí CF Access creds — FINETUNE je za stejným tunelem jako ComfyUI")
	}
	r.mu.Lock()
	running := r.state.Export.Status == "running"
	r.mu.Unlock()
	if running {
		return nil, fmt.Errorf("odesílání už běží")
	}
	plan, err := r.BuildExport()
	if err != nil {
		return nil, err
	}
	r.update(func(s *RunState) {
		s.Export = ExportState{Status: "running", Images: plan.Images, Cells: plan.Cells}
	})
	go r.runExport(ft, plan)
	return plan, nil
}

func (r *Run) runExport(ft *Finetune, plan *ExportPlan) {
	// Cheap and read-only, so it happens before anything is uploaded: the
	// warning is most useful while there is still time to not send.
	if known, err := ft.KnownModels(); err == nil {
		if miss := unknownModels(plan, known); len(miss) > 0 {
			warn := fmt.Sprintf("galerie nezná modely %s — obrázky dojdou, "+
				"ale nepůjde podle nich filtrovat, dokud je tam někdo nepřidá",
				strings.Join(miss, ", "))
			r.update(func(s *RunState) { s.Export.Warning = warn })
		}
	}
	needed, err := ft.SendManifest(plan.Body)
	if err != nil {
		r.exportFailed(err)
		return
	}
	sort.Strings(needed)
	r.update(func(s *RunState) { s.Export.Total = len(needed) })
	for i, sha := range needed {
		path, ok := plan.Paths[sha]
		if !ok {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			r.exportFailed(fmt.Errorf("%s: %w", filepath.Base(path), err))
			return
		}
		if err := ft.PutBlob(sha, data); err != nil {
			r.exportFailed(err)
			return
		}
		done := i + 1
		r.update(func(s *RunState) { s.Export.Done = done })
	}
	sum, err := ft.Finalize(plan.SessionID)
	if err != nil {
		r.exportFailed(err)
		return
	}
	if sum.Images == 0 {
		sum.Images = plan.Images
	}
	r.update(func(s *RunState) {
		s.Export = ExportState{
			Status: "done", Images: sum.Images, Cells: plan.Cells,
			NewBlobs: sum.NewBlobs,
			Total:    len(needed), Done: len(needed), At: time.Now(),
			URL: ft.Base + "/session/" + plan.SessionID,
		}
	})
}

func (r *Run) exportFailed(err error) {
	r.update(func(s *RunState) {
		s.Export.Status = "failed"
		s.Export.Error = err.Error()
		s.Export.At = time.Now()
	})
}

// polite is how a long run behaves on a ComfyUI it shares with people: it
// never queues behind someone else's job and leaves a gap between its own
// cells. Read from the environment rather than the spec so that `lab resume`
// — which replays a stored spec — can be told too.
//
//	LAB_SHARED_PAUSE      seconds between cells; also turns on waiting for an
//	                      empty queue before each one
//	LAB_MAX_CELL_SECONDS  stop the run when a cell takes longer than this
//	LAB_MAX_FIRST_CELL_SECONDS  the same for the first cell of a model
//
// In this mode a "no face" error also stops the run instead of failing
// thousands of cells one by one.
//
//	LAB_THERMAL_CMD     a shell command printing the machine's temperature;
//	                    defaults to SPARK's thermal log, set it empty to turn
//	                    the guard off (another ComfyUI, a dry run elsewhere)
//	LAB_THERMAL_MAX     at or above this no new cell starts … (default 95)
//	LAB_THERMAL_RESUME  … until it is back under this (default 90)
//
// The guard applies to every path that generates — `lab run`, `lab resume`,
// the UI and complete.sh — because SPARK went down three times in one day
// (2026-11-23) under runs that had no guard at all. The temperature is read at
// most once a minute. It fails closed: after thermalMaxMisses readings in a
// row that give no number, no new cell starts until one does. A guard that
// quietly carries on when it cannot see is how those runs cooked the machine
// (complete.sh asked for an ssh alias that did not resolve off Tailscale).
type polite struct {
	pause    time.Duration
	maxCell  float64
	maxFirst float64

	thermalCmd                string
	thermalMax, thermalResume float64
	thermal                   *thermalState
	// say puts a line where the person watching the run sees it — the run's
	// message in the UI, stdout in the terminal.
	say func(string)
}

type thermalState struct {
	at     time.Time
	misses int
}

// defaultThermalCmd reads the hottest zone from SPARK's thermal log over the
// LAN name, which resolves without Tailscale (the `spark` alias does not).
const defaultThermalCmd = "ssh -o ConnectTimeout=5 -o BatchMode=yes sync-spark-99bb_local " +
	"'tail -1 ~/ops/thermal.csv' | cut -d, -f9"

// thermalMaxMisses is how many unreadable temperatures in a row are put down
// to a blip before the run holds.
const thermalMaxMisses = 3

func politeFromEnv() polite {
	var p polite
	if v, err := strconv.ParseFloat(os.Getenv("LAB_SHARED_PAUSE"), 64); err == nil && v > 0 {
		p.pause = time.Duration(v * float64(time.Second))
	}
	if v, err := strconv.ParseFloat(os.Getenv("LAB_MAX_CELL_SECONDS"), 64); err == nil && v > 0 {
		p.maxCell = v
	}
	if v, err := strconv.ParseFloat(os.Getenv("LAB_MAX_FIRST_CELL_SECONDS"), 64); err == nil && v > 0 {
		p.maxFirst = v
	}
	cmd, set := os.LookupEnv("LAB_THERMAL_CMD")
	if !set {
		cmd = defaultThermalCmd
	}
	p.thermalCmd = strings.TrimSpace(cmd)
	p.thermalMax = 95
	if v, err := strconv.ParseFloat(os.Getenv("LAB_THERMAL_MAX"), 64); err == nil && v > 0 {
		p.thermalMax = v
	}
	p.thermalResume = 90
	if v, err := strconv.ParseFloat(os.Getenv("LAB_THERMAL_RESUME"), 64); err == nil && v > 0 {
		p.thermalResume = v
	}
	if p.thermalResume > p.thermalMax {
		p.thermalResume = p.thermalMax
	}
	p.thermal = &thermalState{}
	p.say = func(m string) { fmt.Println("▸ " + m) }
	return p
}

// wait runs before each cell sent to ComfyUI. With a pause set and one cell at
// a time it first holds until nothing is running or pending — the lab submits
// one cell and waits for it, so anything in the queue here is someone else's.
// An unreachable queue does not block: the cell will fail on its own and say
// why. The temperature is checked whatever the pause.
func (p polite) wait(ctx context.Context, c *Comfy, alone bool) {
	sleep := func(d time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(d):
			return true
		}
	}
	if p.pause > 0 && alone {
		for {
			q, err := c.Queue()
			if err != nil || q.Running+q.Pending == 0 {
				break
			}
			if !sleep(5 * time.Second) {
				return
			}
		}
	}
	p.cool(sleep)
	if p.pause > 0 {
		sleep(p.pause)
	}
}

// temperature runs the configured command; ok is false when there is no
// reading to act on.
func (p polite) temperature() (float64, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/bin/sh", "-c", p.thermalCmd).Output()
	if err != nil {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	return v, err == nil
}

// cool holds the next cell back while the machine is too hot — from the
// maximum down to the resume temperature, so it does not start again a
// degree below the line and cross it with the next cell — or while the
// temperature cannot be read.
func (p polite) cool(sleep func(time.Duration) bool) {
	if p.thermalCmd == "" || p.thermalMax <= 0 || time.Since(p.thermal.at) < time.Minute {
		return
	}
	read := func() (float64, bool) {
		p.thermal.at = time.Now()
		t, ok := p.temperature()
		if ok {
			p.thermal.misses = 0
		} else {
			p.thermal.misses++
		}
		return t, ok
	}
	t, ok := read()
	blind := func() bool { return !ok && p.thermal.misses >= thermalMaxMisses }
	hot := ok && t >= p.thermalMax
	if !hot && !blind() {
		return
	}
	for {
		switch {
		case blind():
			p.say(fmt.Sprintf("teplotu stroje nejde přečíst (%d× za sebou) — čekám; "+
				"vypnout: LAB_THERMAL_CMD=\"\"", p.thermal.misses))
		case ok && t >= p.thermalResume:
			p.say(fmt.Sprintf("%.1f °C — čekám, až stroj vychladne pod %.0f °C", t, p.thermalResume))
		default:
			p.say("")
			return
		}
		if !sleep(time.Minute) {
			return
		}
		t, ok = read()
	}
}
