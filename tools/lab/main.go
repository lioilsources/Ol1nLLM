// Command lab drives batch ComfyUI experiments for the Ol1nLLM Image Studio.
//
// Workflows are not built here — they are dumped by the app's own code
// (tools/lab/dump.dart via `flutter test`), so what the lab measures is what
// the app actually sends. This binary plans the matrix, runs it, scores it and
// serves the web UI.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	defaultComfyURL = "https://comfyui.ol1n.com"
	// gen-queue is routed at llm.ol1n.com/nim/* — same host and dart-define
	// name the app uses, so .env.local configures both with one line.
	defaultNimURL = "https://llm.ol1n.com"
	defaultPort   = 8765
)

type Env struct {
	RepoRoot    string
	ComfyURL    string
	NimURL      string
	FinetuneURL string
	Finetune    *Finetune
	ClientID    string
	Secret      string
	Comfy       *Comfy
	Nim         *Nim
	FlutterOK   bool
	FlutterMsg  string
}

func loadEnv() (*Env, error) {
	root, err := repoRoot()
	if err != nil {
		return nil, err
	}
	vals := parseDotEnv(filepath.Join(root, ".env.local"))
	get := func(k, def string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		if v := vals[k]; v != "" {
			return v
		}
		return def
	}
	e := &Env{
		RepoRoot:    root,
		ComfyURL:    get("COMFYUI_URL", defaultComfyURL),
		NimURL:      get("FLUX_NIM_URL", defaultNimURL),
		FinetuneURL: get("FINETUNE_URL", defaultFinetuneURL),
		ClientID:    get("CF_ACCESS_CLIENT_ID", ""),
		Secret:      get("CF_ACCESS_CLIENT_SECRET", ""),
	}
	e.Comfy = NewComfy(e.ComfyURL, e.ClientID, e.Secret)
	e.Nim = NewNim(e.NimURL, e.ClientID, e.Secret)
	// Same CF Access token as ComfyUI — both sit behind the same tunnel.
	e.Finetune = NewFinetune(e.FinetuneURL, e.ClientID, e.Secret)
	e.FlutterOK, e.FlutterMsg = flutterVersion(root)
	warnOldLabDir(root)
	return e, nil
}

// LabDir is where runs, references, recipes and videos live. It used to be
// build/lab; `flutter clean` deletes build/, and on a machine where the lab
// is a symlink to an external disk that cut the link, so it moved to run/
// (gitignored, outside Flutter's reach).
func (e *Env) LabDir() string { return filepath.Join(e.RepoRoot, "run", "lab") }

// warnOldLabDir tells a checkout that still has its runs in build/lab how to
// move them; nothing is moved automatically — it can be tens of gigabytes.
func warnOldLabDir(root string) {
	old, cur := filepath.Join(root, "build", "lab"), filepath.Join(root, "run", "lab")
	if _, err := os.Stat(cur); err == nil {
		return
	}
	if _, err := os.Stat(old); err != nil {
		return
	}
	fmt.Fprintf(os.Stderr, "lab: běhy jsou ještě v build/lab, lab je teď čte z run/lab — přesuň je:\n  mkdir -p %s && mv %s %s\n",
		filepath.Join(root, "run"), old, cur)
}

// repoRoot walks up from the working directory to the Flutter package root.
// dump.dart reads assets/comfyui/*.json through package-relative paths, so
// every subprocess must run from there regardless of where lab was started.
func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "pubspec.yaml")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("nenašel jsem kořen repa (pubspec.yaml) — spusť lab uvnitř projektu")
		}
		dir = parent
	}
}

// parseDotEnv reads KEY=value lines. Missing file is not an error: the server
// still starts so the UI can explain what is missing, and dry runs need no
// credentials at all.
func parseDotEnv(path string) map[string]string {
	out := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		v = strings.Trim(v, `"'`)
		out[strings.TrimSpace(k)] = v
	}
	return out
}

func usage() {
	fmt.Fprint(os.Stderr, `lab — batch experimenty nad ComfyUI přes kód appky

  lab serve [--port 8765] [--open] [--force-dry]   webové UI
  lab check                                        ověří flutter, CF Access a ComfyUI
  lab run --out DIR [přepínače]                    dávka z terminálu
  lab resume [ID|DIR|last]                         doplnit buňky bez obrázku — přerušené i selhané
  lab score [ID|DIR|last]                          přepočítat metriky (bez argumentu poslední běh)
  lab hairmasks --ref portrét.png                  masky Kadeřníka pro flow hair
  lab export DIR                                   odeslat běh do FINETUNE gallery
  lab video …                                      videa napříč běhy (lab video bez argumentů = nápověda)

Přepínače pro `+"`lab run`"+` odpovídají ovládacím prvkům v UI:
  --models a,b   --prompts soubor   --styles a,b   --styles-file f.json
  --flows txt2img,img2img,repose,hair   --pose none|depth|template  --pose-id ol3
  --hair-masks DIR (z lab hairmasks)    --hair-file f.json   --hairstyles a,b
  --ref obrázek.png | --ref-prompt "…"   --seed 777  --batch 1
  --sweep cíl=v1,v2,v3              --override cíl=hodnota   --dry
`)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd := os.Args[1]
	args := os.Args[2:]
	env, err := loadEnv()
	if err != nil {
		fatal(err)
	}
	switch cmd {
	case "serve":
		fs := flag.NewFlagSet("serve", flag.ExitOnError)
		port := fs.Int("port", defaultPort, "port")
		open := fs.Bool("open", false, "otevřít prohlížeč")
		dry := fs.Bool("force-dry", false, "nikdy neodesílat na ComfyUI")
		_ = fs.Parse(args)
		fatal(serve(env, *port, *open, *dry))
	case "check":
		fatal(check(env))
	case "run":
		fatal(runCLI(env, args))
	case "resume":
		fatal(resumeCLI(env, args))
	case "score":
		fatal(scoreCLI(env, args))
	case "hairmasks":
		fatal(hairmasksCLI(env, args))
	case "export":
		fatal(exportCLI(env, args))
	case "video":
		fatal(videoCLI(env, args))
	case "-h", "--help", "help":
		usage()
	default:
		usage()
		os.Exit(2)
	}
}

func fatal(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "chyba:", err)
		os.Exit(1)
	}
}

// check is the pre-flight the UI shows in its header: without these three
// green, every later failure is a red herring.
func check(env *Env) error {
	fmt.Printf("kořen repa   %s\n", env.RepoRoot)
	fmt.Printf("flutter      %s\n", statusLine(env.FlutterOK, env.FlutterMsg))
	fmt.Printf("CF Access    %s\n", statusLine(env.Comfy.HasCreds(),
		"CF_ACCESS_CLIENT_ID / _SECRET (.env.local)"))
	fmt.Printf("ComfyUI      %s\n", env.ComfyURL)
	if !env.Comfy.HasCreds() {
		fmt.Println("             přeskočeno — bez creds; dry-run funguje i tak")
		return nil
	}
	ck, err := env.Comfy.Checkpoints()
	if err != nil {
		fmt.Printf("             ✗ %v\n", err)
		return nil
	}
	q, err := env.Comfy.Queue()
	if err != nil {
		fmt.Printf("             ✗ %v\n", err)
		return nil
	}
	fmt.Printf("             ✓ %d checkpointů, fronta běží=%d čeká=%d\n",
		len(ck), q.Running, q.Pending)
	return nil
}

func statusLine(ok bool, msg string) string {
	if ok {
		return "✓ " + msg
	}
	return "✗ " + msg
}
