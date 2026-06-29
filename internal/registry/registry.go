package registry

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type Registry struct {
	Projects []Project `json:"projects"`
}

type Project struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	RepoPath   string `json:"repo_path"`
	RemoteURL  string `json:"remote_url"`
	MemoryPath string `json:"memory_path"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
}

func LoadOrCreate(path string) (*Registry, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		reg := &Registry{Projects: []Project{}}
		if err := reg.Save(path); err != nil {
			return nil, err
		}
		return reg, nil
	} else if err != nil {
		return nil, fmt.Errorf("stat registry: %w", err)
	}
	return Load(path)
}

func Load(path string) (*Registry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read registry: %w", err)
	}
	var reg Registry
	if err := json.Unmarshal(data, &reg); err != nil {
		return nil, fmt.Errorf("parse registry: %w", err)
	}
	if reg.Projects == nil {
		reg.Projects = []Project{}
	}
	return &reg, nil
}

func (r *Registry) Save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create registry dir: %w", err)
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal registry: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write registry: %w", err)
	}
	return nil
}

func (r *Registry) Upsert(entry Project, now time.Time) Project {
	entry.RepoPath = cleanAbs(entry.RepoPath)
	entry.UpdatedAt = now.Format(time.RFC3339)
	for i, existing := range r.Projects {
		if existing.ID == entry.ID {
			if entry.CreatedAt == "" {
				entry.CreatedAt = existing.CreatedAt
			}
			if entry.CreatedAt == "" {
				entry.CreatedAt = now.Format(time.RFC3339)
			}
			r.Projects[i] = entry
			return entry
		}
	}
	if entry.CreatedAt == "" {
		entry.CreatedAt = now.Format(time.RFC3339)
	}
	r.Projects = append(r.Projects, entry)
	return entry
}

func (r *Registry) Remove(id string) bool {
	for i, entry := range r.Projects {
		if entry.ID == id {
			r.Projects = append(r.Projects[:i], r.Projects[i+1:]...)
			return true
		}
	}
	return false
}

func (r *Registry) FindByID(id string) (Project, bool) {
	for _, entry := range r.Projects {
		if entry.ID == id {
			return entry, true
		}
	}
	return Project{}, false
}

func (r *Registry) FindByRepoPath(path string) (Project, bool) {
	want := cleanAbs(path)
	for _, entry := range r.Projects {
		if cleanAbs(entry.RepoPath) == want {
			return entry, true
		}
	}
	return Project{}, false
}

func cleanAbs(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	return filepath.Clean(abs)
}
