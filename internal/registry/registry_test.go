package registry

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRegistryUpsertRemove(t *testing.T) {
	reg := &Registry{}
	now := time.Date(2026, 5, 8, 0, 0, 0, 0, time.UTC)

	first := reg.Upsert(Project{
		ID:         "argora",
		Name:       "Argora",
		RepoPath:   ".",
		MemoryPath: "/tmp/argora",
	}, now)
	if len(reg.Projects) != 1 {
		t.Fatalf("projects = %d, want 1", len(reg.Projects))
	}

	later := now.Add(time.Hour)
	second := reg.Upsert(Project{
		ID:         "argora",
		Name:       "Argora Updated",
		RepoPath:   ".",
		MemoryPath: "/tmp/argora",
	}, later)
	if len(reg.Projects) != 1 {
		t.Fatalf("projects = %d, want 1", len(reg.Projects))
	}
	if second.CreatedAt != first.CreatedAt {
		t.Fatalf("created_at changed: %q -> %q", first.CreatedAt, second.CreatedAt)
	}
	if second.UpdatedAt == first.UpdatedAt {
		t.Fatalf("updated_at did not change")
	}

	if !reg.Remove("argora") {
		t.Fatalf("remove returned false")
	}
	if len(reg.Projects) != 0 {
		t.Fatalf("projects = %d, want 0", len(reg.Projects))
	}
}

func TestRegistryLoadOrCreate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "registry.json")
	reg, err := LoadOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(reg.Projects) != 0 {
		t.Fatalf("projects = %d, want 0", len(reg.Projects))
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Projects) != 0 {
		t.Fatalf("loaded projects = %d, want 0", len(loaded.Projects))
	}
}
