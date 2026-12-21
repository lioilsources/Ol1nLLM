package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A spec written while the lab lived in build/lab keeps absolute paths there;
// after the move to run/lab a replay must still find its reference and
// prompt file, and a path that still exists must stay untouched.
func TestSpecRelocatesPathsFromBuildLab(t *testing.T) {
	root := t.TempDir()
	put := func(rel string) string {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ref := put("run/lab/_refs/ref-1.png")
	stays := put("build/lab/kept.json")
	spec := &Spec{
		RefFile:     filepath.Join(root, "build", "lab", "_refs", "ref-1.png"),
		PromptsYAML: filepath.Join(root, "build", "lab", "_prompts", "gone.yaml"),
		StylesFile:  stays,
		HairFile:    "candidates/hairstyles.json",
	}
	spec.relocate()
	if spec.RefFile != ref {
		t.Errorf("refFile %q, want %q", spec.RefFile, ref)
	}
	if want := filepath.Join(root, "build", "lab", "_prompts", "gone.yaml"); spec.PromptsYAML != want {
		t.Errorf("missing in both places must stay as is, got %q", spec.PromptsYAML)
	}
	if spec.StylesFile != stays {
		t.Errorf("existing path rewritten to %q", spec.StylesFile)
	}
	if spec.HairFile != "candidates/hairstyles.json" {
		t.Errorf("relative path rewritten to %q", spec.HairFile)
	}
}
