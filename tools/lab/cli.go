package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// runCLI is the terminal path — same engine as the web UI, so a batch started
// here and one started in the browser produce identical directories.
func runCLI(env *Env, args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	models := fs.String("models", "", "id modelů oddělené čárkou (výchozí: všechny nainstalované)")
	promptsFile := fs.String("prompts", "", "soubor s prompty, jeden na řádek")
	subject := fs.String("subject", "", "jeden prompt (alternativa k --prompts)")
	promptsYAML := fs.String("prompts-yaml", "",
		"YAML nebo CSV (id,juggernaut,pony,flux) s prompty po rodinách; --prompts jsou pak prefixy")
	styles := fs.String("styles", "", "id stylů oddělená čárkou")
	stylesFile := fs.String("styles-file", "", "JSON s kandidáty stylů [{id,label,block}]")
	flows := fs.String("flows", "repose,img2img", "txt2img,img2img,repose,hair,restyle")
	baseModel := fs.String("base-model", "",
		"model pozice (flow restyle): vyrobí fotku, kterou --models přemalují")
	charactersFile := fs.String("characters", "",
		"soubor s postavami, jedna na řádek (vlasy, oči, etnikum) — násobí prompty")
	hint := fs.String("hint", "", "čím restyle drží fotku pozice: depth (výchozí) | canny")
	hairFile := fs.String("hair-file", filepath.Join("tools", "lab", "candidates", "hairstyles.json"), "kandidáti účesů (flow hair)")
	hairMasks := fs.String("hair-masks", "", "adresář z lab hairmasks (flow hair)")
	hairstyles := fs.String("hairstyles", "", "id účesů oddělená čárkou (výchozí: všechny)")
	ref := fs.String("ref", "", "referenční obrázek")
	refPrompt := fs.String("ref-prompt", "", "vygenerovat referenci z promptu")
	refTags := fs.Bool("ref-tags", false,
		"WD14 tagy z předlohy za každý prompt, bez promptu jako prompt (make lab-wd14)")
	pose := fs.String("pose", "none", "none|depth|template")
	poseID := fs.String("pose-id", "", "id šablony pózy (ol1..ol8)")
	faceIdentity := fs.String("face-identity", "none",
		"zachovat tvář z předlohy: none|instantid|faceid|both (FLUX vždy PuLID)")
	faceDetail := fs.Bool("face-detail", false,
		"dotáhnout tvář druhým průchodem (FaceDetailer); jen s identitou")
	seed := fs.Int("seed", 777, "seed pro celou matici")
	batch := fs.Int("batch", 1, "obrázků na buňku")
	negative := fs.String("negative", "", "negativní prompt")
	lora := fs.String("lora", "", "jméno LoRA souboru, jak ho hlásí ComfyUI")
	loraStrength := fs.Float64("lora-strength", 0, "síla LoRA (výchozí: appková 0.9)")
	editDenoise := fs.Float64("edit-denoise", 0, "přebít img2img denoise")
	latent := fs.String("latent", "", "šxv, např. 832x1216 — přebije presetový latent (jen txt2img/repose)")
	sweep := fs.String("sweep", "", "cíl=v1|v2|v3")
	overrides := fs.String("override", "", "cíl=hodnota, oddělené čárkou")
	out := fs.String("out", "", "výstupní adresář (výchozí build/lab/<čas>)")
	dry := fs.Bool("dry", false, "nanečisto, bez ComfyUI")
	noBaseline := fs.Bool("no-baseline", false, "vynechat buňku bez stylu")
	noStyles := fs.Bool("no-styles", false, "jen baseline (bez stylu) — prázdné --styles jinak znamená celý registr")
	specFile := fs.String("spec", "", "spec.json běhu (např. z „Doplň díry“ ve studiu) — ostatní volby se pak nečtou")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *specFile != "" {
		return runSpecCLI(env, *specFile, *out)
	}
	var strength *float64
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "lora-strength" {
			strength = loraStrength
		}
	})

	spec := &Spec{
		Models: splitCSV(*models), Styles: splitCSV(*styles), StylesFile: *stylesFile,
		PromptsYAML: *promptsYAML,
		Flows:       splitCSV(*flows), NoBaseline: *noBaseline, NoStyles: *noStyles,
		BaseModel: *baseModel, Hint: *hint,
		HairFile: *hairFile, HairMasks: *hairMasks, Hairstyles: splitCSV(*hairstyles),
		PoseMode: *pose, PoseID: *poseID,
		FaceIdentity: *faceIdentity, FaceDetail: *faceDetail, RefTags: *refTags,
		Seed: *seed, Batch: *batch, Negative: *negative, EditDenoise: *editDenoise, Latent: *latent,
		Lora:  *lora,
		Sweep: *sweep, Overrides: splitCSV(*overrides), Dry: *dry,
		LoraStrength: strength,
	}
	if *charactersFile != "" {
		data, err := os.ReadFile(*charactersFile)
		if err != nil {
			return err
		}
		spec.Characters = strings.Split(string(data), "\n")
		if len(spec.characterLines()) == 0 {
			return fmt.Errorf("%s: žádná postava", *charactersFile)
		}
	}
	switch {
	case *promptsFile != "":
		data, err := os.ReadFile(*promptsFile)
		if err != nil {
			return err
		}
		for _, l := range strings.Split(string(data), "\n") {
			if l = strings.TrimSpace(l); l != "" {
				spec.Prompts = append(spec.Prompts, l)
			}
		}
	case *subject != "":
		spec.Prompts = []string{*subject}
	case *promptsYAML != "":
		// The file carries the prompts; without --prompts there is simply no
		// prefix to put in front of them.
	case *charactersFile != "":
		// A character is a whole prompt on its own when there is no position
		// to put it in.
	case *refTags:
		// The reference's tags are the prompt.
	default:
		return fmt.Errorf("chybí --prompts, --subject, --prompts-yaml, --characters nebo --ref-tags")
	}
	titleFile := *promptsYAML
	if titleFile == "" {
		titleFile = *charactersFile
	}
	if titleFile == "" && *refTags {
		titleFile = "tagy z předlohy"
	}
	spec.Title = firstOr(spec.Prompts, filepath.Base(titleFile))

	dir := *out
	if dir == "" {
		dir = filepath.Join(env.RepoRoot, "build", "lab", time.Now().Format("20060102-150405"))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	if *ref == "" && *refPrompt != "" {
		if spec.Dry {
			return fmt.Errorf("--ref-prompt potřebuje ComfyUI; nanečisto použij --ref")
		}
		fmt.Println("▸ generuji referenci…")
		path, err := generateReference(env, dir, *refPrompt, *seed)
		if err != nil {
			return err
		}
		*ref = path
		fmt.Println("  →", path)
	}
	if *ref != "" {
		abs, err := filepath.Abs(*ref)
		if err != nil {
			return err
		}
		spec.RefFile = abs
		if !spec.Dry {
			name, err := env.Comfy.Upload(abs, "lab_ref_"+filepath.Base(abs))
			if err != nil {
				return err
			}
			spec.RefName = name
		} else {
			spec.RefName = filepath.Base(abs)
		}
	}
	if spec.RefTags && spec.RefFile == "" {
		return fmt.Errorf("--ref-tags potřebuje --ref")
	}
	if spec.PoseMode == "template" && spec.PoseID == "" {
		return fmt.Errorf("--pose template vyžaduje --pose-id (ol1..ol8)")
	}
	if err := spec.resolvePose(env); err != nil {
		return err
	}

	run := NewRun(env, dir, spec)
	stop := followInTerminal(run)
	defer stop()
	if err := run.Dump(); err != nil {
		return err
	}
	run.Generate()
	fmt.Println("▸ hotovo:", dir)
	return nil
}

// resumeCLI is the terminal twin of the UI's "Pokračovat": a run cut off
// mid-flight — Ctrl+C, a closed terminal, the system reclaiming memory —
// generates only the cells that have no image yet. It keeps the workflows the
// run was dumped with, so it finishes the matrix it started, and it skips the
// dump, which is the one heavy step.
// resolveRunDir turns what a person types into a run directory: nothing or
// "last" is the newest run, a bare id like 20260914-200437 lives under
// build/lab, anything else is a path. Typing the id is the common case —
// it is what the UI and the terminal output show.
func resolveRunDir(env *Env, arg string) (string, error) {
	base := filepath.Join(env.RepoRoot, "build", "lab")
	if arg == "" || arg == "last" {
		entries, err := os.ReadDir(base)
		if err != nil {
			return "", fmt.Errorf("žádné běhy v %s", base)
		}
		// Run ids are timestamps, so the lexically last one is the newest.
		for i := len(entries) - 1; i >= 0; i-- {
			e := entries[i]
			if !isRunDir(base, e) || strings.HasPrefix(e.Name(), "_") {
				continue
			}
			if _, err := os.Stat(filepath.Join(base, e.Name(), "state.json")); err == nil {
				return filepath.Join(base, e.Name()), nil
			}
		}
		return "", fmt.Errorf("žádné běhy v %s", base)
	}
	if st, err := os.Stat(arg); err == nil && st.IsDir() {
		return arg, nil
	}
	if !strings.ContainsRune(arg, os.PathSeparator) {
		if st, err := os.Stat(filepath.Join(base, arg)); err == nil && st.IsDir() {
			return filepath.Join(base, arg), nil
		}
	}
	return "", fmt.Errorf("běh %q nenalezen (ani jako cesta, ani v %s)", arg, base)
}

// resumeCLI generates every cell without an image — interrupted cells and
// failed ones alike, since state comes from the images on disk.
func resumeCLI(env *Env, args []string) error {
	arg := ""
	if len(args) > 0 {
		arg = args[0]
	}
	dir, err := resolveRunDir(env, arg)
	if err != nil {
		return err
	}
	run, err := loadRunDir(env, dir)
	if err != nil {
		return err
	}
	st := run.State()
	fmt.Printf("▸ %s: %d z %d buněk má obrázek, doplním zbytek\n",
		filepath.Base(dir), countImages(run), st.Total)
	if !run.Spec.Dry && !env.Comfy.HasCreds() {
		return fmt.Errorf("chybí CF Access creds v .env.local")
	}
	stop := followInTerminal(run)
	defer stop()
	run.Resume()
	fmt.Println("▸ hotovo:", dir)
	return nil
}

func countImages(run *Run) int {
	n := 0
	if man := run.Manifest(); man != nil {
		for _, c := range man.Cells {
			if hasImage(run.imgPath(c.ID)) {
				n++
			}
		}
	}
	return n
}

// followInTerminal prints a run's state changes: the CLI has no SSE, so it
// mirrors the snapshots the UI would receive, minus the repeats.
func followInTerminal(run *Run) func() {
	ch, stop := run.Subscribe()
	go func() {
		last := ""
		for st := range ch {
			line := fmt.Sprintf("%s %d/%d ok=%d chyb=%d %s",
				st.Status, st.Done+st.Failed, st.Total, st.Done, st.Failed, st.Message)
			if line != last {
				fmt.Println(line)
				last = line
			}
		}
	}()
	return stop
}

// generateReference reuses the dump for a single txt2img cell, so the reference
// is produced by the same code path as everything else.
func generateReference(env *Env, dir, prompt string, seed int) (string, error) {
	refDir := filepath.Join(dir, "_ref")
	spec := &Spec{
		Prompts: []string{prompt}, Flows: []string{"txt2img"},
		Models: []string{"juggernaut-xl"}, Seed: seed, Batch: 1,
		Latent: "832x1216", Title: "reference", NoStyles: true,
	}
	run := NewRun(env, refDir, spec)
	if err := os.MkdirAll(refDir, 0o755); err != nil {
		return "", err
	}
	if err := run.Dump(); err != nil {
		return "", err
	}
	run.Generate()
	man := run.Manifest()
	if man == nil || len(man.Cells) == 0 {
		return "", fmt.Errorf("reference se nevygenerovala")
	}
	path := run.imgPath(man.Cells[0].ID)
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("reference se nevygenerovala: %w", err)
	}
	final := filepath.Join(dir, "reference.png")
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return final, os.WriteFile(final, data, 0o644)
}

func scoreCLI(env *Env, args []string) error {
	arg := ""
	if len(args) > 0 {
		arg = args[0]
	}
	dir, err := resolveRunDir(env, arg)
	if err != nil {
		return err
	}
	man, err := ReadManifest(filepath.Join(dir, "wf", "manifest.json"))
	if err != nil {
		return err
	}
	// The reference path lives in spec.json; without it there is no face to
	// compare against and identity stays out of the output.
	spec := &Spec{}
	if sd, err := os.ReadFile(filepath.Join(dir, "spec.json")); err == nil {
		_ = json.Unmarshal(sd, spec)
	}
	run := &Run{Dir: dir, env: env, man: man, Spec: spec}
	run.computeMetrics()
	data, err := os.ReadFile(filepath.Join(dir, "metrics.json"))
	if err != nil {
		return err
	}
	var m Metrics
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	fmt.Printf("%-42s %8s %5s\n", "skupina (flow|model|prompt)", "rozptyl", "n")
	for k, g := range m.Groups {
		fmt.Printf("%-42s %8.3f %5d\n", k, g.Spread, g.N)
	}
	fmt.Println("\n" + m.Note)
	printIdentity(man, m)
	return nil
}

// printIdentity sums the face numbers per model and sweep value — the shape
// a face sweep is read in: does identity climb with the knob, and where does
// a model stop finding a face at all.
func printIdentity(man *Manifest, m Metrics) {
	type row struct {
		sum, min float64
		n, none  int
	}
	rows := map[string]*row{}
	var order []string
	for _, c := range man.Cells {
		cm, ok := m.Cells[c.ID]
		if !ok || cm.Faces == nil {
			continue
		}
		k := c.Flow + "|" + c.Model
		if c.Variant != nil {
			k += "|" + c.Variant.Label + "=" + c.Variant.Value
		}
		r := rows[k]
		if r == nil {
			r = &row{min: 2}
			rows[k] = r
			order = append(order, k)
		}
		if cm.Identity == nil {
			r.none++
			continue
		}
		r.sum += *cm.Identity
		r.n++
		if *cm.Identity < r.min {
			r.min = *cm.Identity
		}
	}
	if len(rows) == 0 {
		if m.IdentityNote != "" {
			fmt.Println("\n" + m.IdentityNote)
		}
		return
	}
	fmt.Printf("\n%-52s %6s %6s %4s %9s\n", "tvář (flow|model|sweep)", "průměr", "min", "n", "bez tváře")
	for _, k := range order {
		r := rows[k]
		if r.n == 0 {
			fmt.Printf("%-52s %6s %6s %4d %9d\n", k, "—", "—", 0, r.none)
			continue
		}
		fmt.Printf("%-52s %6.3f %6.3f %4d %9d\n", k, r.sum/float64(r.n), r.min, r.n, r.none)
	}
	fmt.Println("\n" + m.IdentityNote)
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// exportCLI pushes a finished run to the FINETUNE gallery. Same code path as
// the button in the UI, so a run exported from the terminal lands identically.
func exportCLI(env *Env, args []string) error {
	fs := flag.NewFlagSet("export", flag.ExitOnError)
	// Sending is opt-in, not the default. An export is outward-facing and
	// cannot be taken back — the gallery has no delete endpoint — so the bare
	// command shows what would go and stops.
	send := fs.Bool("send", false, "opravdu odeslat (bez toho se jen vypíše plán)")
	if err := fs.Parse(flagsFirst(args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("lab export <adresář běhu> [--send]")
	}
	dir := fs.Arg(0)
	run, err := loadRunDir(env, dir)
	if err != nil {
		return err
	}
	plan, err := run.BuildExport()
	if err != nil {
		return err
	}
	fmt.Printf("session  %s\n", plan.SessionID)
	fmt.Printf("obrázků  %d%s\n", plan.Images,
		map[bool]string{true: fmt.Sprintf(" (přeskočeno %d nehotových)", plan.Skipped)}[plan.Skipped > 0])
	fmt.Printf("manifest %d kB\n", len(plan.Body)/1024)
	fmt.Printf("modely   %s\n", strings.Join(plan.Models, ", "))
	if known, err := env.Finetune.KnownModels(); err == nil {
		if miss := unknownModels(plan, known); len(miss) > 0 {
			fmt.Printf("pozor    galerie nezná %s — obrázky dojdou, ale nepůjde podle nich filtrovat\n",
				strings.Join(miss, ", "))
		}
	}
	if !*send {
		fmt.Println("\nnic neodesláno — spusť znovu s --send")
		return nil
	}
	needed, err := env.Finetune.SendManifest(plan.Body)
	if err != nil {
		return err
	}
	var todo int64
	for _, sha := range needed {
		if st, err := os.Stat(plan.Paths[sha]); err == nil {
			todo += st.Size()
		}
	}
	fmt.Printf("server chce %d nových blobů (%s)\n", len(needed), humanBytes(todo))
	bar := newProgress(len(needed), todo)
	for _, sha := range needed {
		path, ok := plan.Paths[sha]
		if !ok {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := env.Finetune.PutBlob(sha, data); err != nil {
			fmt.Println()
			return err
		}
		bar.add(len(data))
	}
	bar.finish()
	sum, err := env.Finetune.Finalize(plan.SessionID)
	if err != nil {
		return err
	}
	fmt.Printf("hotovo: %d obrázků, %d nových\n%s/session/%s\n",
		sum.Images, sum.NewBlobs, env.Finetune.Base, plan.SessionID)
	return nil
}

// flagsFirst moves positional arguments behind the flags. Go's flag package
// stops parsing at the first non-flag word, so `lab export DIR --send` would
// otherwise silently ignore --send — and for a command whose flag decides
// whether anything leaves the machine, silently ignoring it is not acceptable.
func flagsFirst(args []string) []string {
	var flags, rest []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
		} else {
			rest = append(rest, a)
		}
	}
	return append(flags, rest...)
}

// loadRunDir rebuilds a Run from its directory — state.json says which cells
// finished, spec.json what the run was, manifest.json what the cells are.
func loadRunDir(env *Env, dir string) (*Run, error) {
	man, err := ReadManifest(filepath.Join(dir, "wf", "manifest.json"))
	if err != nil {
		return nil, fmt.Errorf("%s: chybí manifest (%w)", dir, err)
	}
	spec := &Spec{}
	if sd, err := os.ReadFile(filepath.Join(dir, "spec.json")); err == nil {
		_ = json.Unmarshal(sd, spec)
	}
	run := &Run{Dir: dir, env: env, man: man, Spec: spec,
		subs: map[chan RunState]struct{}{}}
	data, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil {
		return nil, fmt.Errorf("%s: chybí state.json (%w)", dir, err)
	}
	if err := json.Unmarshal(data, &run.state); err != nil {
		return nil, err
	}
	return run, nil
}

// ── upload progress ────────────────────────────────────────
//
// A whole lab directory is gigabytes over a home uplink, so the counter has to
// answer "how long is this going to take", not just "is it alive". Bytes, not
// images: cells differ in size by 3× and an image count would lurch.

type progress struct {
	items, done      int
	totalBytes, sent int64
	start            time.Time
	tty              bool
	lastLen          int
}

func newProgress(items int, totalBytes int64) *progress {
	fi, err := os.Stdout.Stat()
	return &progress{
		items: items, totalBytes: totalBytes, start: time.Now(),
		tty: err == nil && fi.Mode()&os.ModeCharDevice != 0,
	}
}

func (p *progress) add(n int) {
	p.done++
	p.sent += int64(n)
	if p.tty {
		p.render(true)
		return
	}
	// Piped into a file or a loop: a carriage return would be noise, so report
	// at every tenth instead of on every image.
	if p.items >= 10 && p.done%(p.items/10) == 0 {
		p.render(false)
		fmt.Println()
	}
}

func (p *progress) finish() {
	if p.done == 0 {
		return
	}
	if p.tty {
		p.render(true)
	}
	fmt.Println()
}

func (p *progress) render(inplace bool) {
	line := "  " + progressLine(p.done, p.items, p.sent, p.totalBytes,
		time.Since(p.start))
	if inplace {
		// Overwrite the tail of a previously longer line rather than leaving
		// fragments of it on screen.
		if pad := p.lastLen - len(line); pad > 0 {
			line += strings.Repeat(" ", pad)
		}
		p.lastLen = len(line)
		line = "\r" + line
	}
	fmt.Print(line)
}

// progressLine is pure so the formatting can be tested without a terminal.
func progressLine(done, items int, sent, total int64, elapsed time.Duration) string {
	frac := 0.0
	if total > 0 {
		frac = float64(sent) / float64(total)
	}
	const width = 24
	filled := int(frac * width)
	if filled > width {
		filled = width
	}
	bar := strings.Repeat("\u2588", filled) + strings.Repeat("\u00b7", width-filled)

	rate := float64(sent) / elapsed.Seconds()
	eta := "\u2014"
	if rate > 0 && sent < total {
		eta = shortDuration(time.Duration(float64(total-sent)/rate) * time.Second)
	}
	return fmt.Sprintf("[%s] %d/%d  %s / %s  %s/s  zbývá %s",
		bar, done, items, humanBytes(sent), humanBytes(total),
		humanBytes(int64(rate)), eta)
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f kB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func shortDuration(d time.Duration) string {
	d = d.Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
}

// isRunDir reports whether a build/lab entry is a run directory. Finished runs
// are offloaded to an external disk and left behind as symlinks, which a
// DirEntry reports as non-directories — Stat follows the link. A dangling
// link (disk unplugged) is skipped, not an error.
func isRunDir(base string, e os.DirEntry) bool {
	if e.IsDir() {
		return true
	}
	if e.Type()&os.ModeSymlink == 0 {
		return false
	}
	st, err := os.Stat(filepath.Join(base, e.Name()))
	return err == nil && st.IsDir()
}

// runSpecCLI runs a spec as written: the studio's „Doplň díry“ saves one, and
// the run goes through `sparkctl exec … -- lab run --spec`, so the broker
// knows about the GPU time.
func runSpecCLI(env *Env, path, out string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var spec Spec
	if err := json.Unmarshal(data, &spec); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if man, err := ReadManifest(filepath.Join(env.RepoRoot, "build", "lab", "_registry", "wf", "manifest.json")); err == nil {
		if est := spec.Estimate(man, nil); len(est.Blockers) > 0 {
			return fmt.Errorf("spec nejde spustit: %s", strings.Join(est.Blockers, " · "))
		}
	}
	dir := out
	if dir == "" {
		dir = filepath.Join(env.RepoRoot, "build", "lab", time.Now().Format("20060102-150405"))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := spec.resolvePose(env); err != nil {
		return err
	}
	run := NewRun(env, dir, &spec)
	stop := followInTerminal(run)
	defer stop()
	if err := run.Dump(); err != nil {
		return err
	}
	run.Generate()
	fmt.Println("▸ hotovo:", dir)
	return nil
}
