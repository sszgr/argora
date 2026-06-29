package design

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestListIncludesBuiltins(t *testing.T) {
	items, err := List(t.TempDir())
	if err != nil {
		t.Fatalf("list profiles: %v", err)
	}
	if len(items) < 4 {
		t.Fatalf("expected built-in profiles, got %d", len(items))
	}
	found := false
	for _, item := range items {
		if item.ID == "dense-devtool" && item.Builtin {
			found = true
		}
	}
	if !found {
		t.Fatalf("dense-devtool builtin not listed: %+v", items)
	}
}

func TestImportSelectAndPreview(t *testing.T) {
	memoryPath := t.TempDir()
	source := filepath.Join(t.TempDir(), "DESIGN.md")
	if err := os.WriteFile(source, []byte("# DESIGN.md\n\nUse crisp UI.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	profile, err := Import(memoryPath, "custom-ui", "Custom UI", source, time.Date(2026, 6, 6, 1, 2, 3, 0, time.UTC))
	if err != nil {
		t.Fatalf("import profile: %v", err)
	}
	if profile.ID != "custom-ui" || profile.Builtin {
		t.Fatalf("unexpected profile: %+v", profile)
	}
	runPath := filepath.Join(memoryPath, "runs", "run-1")
	selection, err := Select(memoryPath, runPath, "custom-ui", time.Date(2026, 6, 6, 1, 2, 3, 0, time.UTC))
	if err != nil {
		t.Fatalf("select profile: %v", err)
	}
	if selection.ProfileID != "custom-ui" {
		t.Fatalf("unexpected selection: %+v", selection)
	}
	data, err := os.ReadFile(filepath.Join(runPath, "design", "DESIGN.md"))
	if err != nil {
		t.Fatalf("read run DESIGN.md: %v", err)
	}
	if !strings.Contains(string(data), "Use crisp UI") {
		t.Fatalf("run DESIGN.md missing imported content:\n%s", data)
	}
	previewPath := filepath.Join(runPath, "design", "preview.html")
	preview, err := os.ReadFile(previewPath)
	if err != nil {
		t.Fatalf("read preview: %v", err)
	}
	if !strings.Contains(string(preview), "Custom UI") {
		t.Fatalf("preview missing profile name:\n%s", preview)
	}
}
