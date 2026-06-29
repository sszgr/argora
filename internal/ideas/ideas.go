package ideas

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"argora/internal/textfix"
)

type Metadata struct {
	ID              string `json:"id"`
	Title           string `json:"title"`
	Status          string `json:"status"`
	CurrentRevision string `json:"current_revision"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

type Record struct {
	Metadata Metadata
	Path     string
	IdeaPath string
}

func Create(projectMemoryPath, title, text string, now time.Time) (Record, error) {
	if now.IsZero() {
		now = time.Now()
	}
	text = strings.TrimSpace(textfix.RepairLikelyUTF8AsGBK(text))
	if text == "" {
		return Record{}, fmt.Errorf("idea text must not be empty")
	}
	id, err := nextID(filepath.Join(projectMemoryPath, "ideas"), now)
	if err != nil {
		return Record{}, err
	}
	if strings.TrimSpace(title) == "" {
		title = firstLine(text)
	}
	title = textfix.RepairLikelyUTF8AsGBK(title)
	meta := Metadata{
		ID:              id,
		Title:           strings.TrimSpace(title),
		Status:          "draft",
		CurrentRevision: "001",
		CreatedAt:       now.Format(time.RFC3339),
		UpdatedAt:       now.Format(time.RFC3339),
	}
	record := recordFromMeta(projectMemoryPath, meta)
	if err := os.MkdirAll(filepath.Join(record.Path, "revisions"), 0o755); err != nil {
		return Record{}, fmt.Errorf("create idea workspace: %w", err)
	}
	body := render(meta.Title, text)
	if err := os.WriteFile(record.IdeaPath, []byte(body), 0o644); err != nil {
		return Record{}, fmt.Errorf("write idea.md: %w", err)
	}
	if err := os.WriteFile(filepath.Join(record.Path, "revisions", "001.md"), []byte(body), 0o644); err != nil {
		return Record{}, fmt.Errorf("write idea revision: %w", err)
	}
	if err := saveMetadata(record.Path, meta); err != nil {
		return Record{}, err
	}
	return record, nil
}

func Revise(projectMemoryPath, id, text string, now time.Time) (Record, error) {
	if now.IsZero() {
		now = time.Now()
	}
	text = strings.TrimSpace(textfix.RepairLikelyUTF8AsGBK(text))
	if text == "" {
		return Record{}, fmt.Errorf("idea text must not be empty")
	}
	record, err := Show(projectMemoryPath, id)
	if err != nil {
		return Record{}, err
	}
	next := nextRevision(record.Metadata.CurrentRevision)
	record.Metadata.CurrentRevision = next
	record.Metadata.UpdatedAt = now.Format(time.RFC3339)
	body := render(record.Metadata.Title, text)
	if err := os.WriteFile(record.IdeaPath, []byte(body), 0o644); err != nil {
		return Record{}, fmt.Errorf("write idea.md: %w", err)
	}
	if err := os.WriteFile(filepath.Join(record.Path, "revisions", next+".md"), []byte(body), 0o644); err != nil {
		return Record{}, fmt.Errorf("write idea revision: %w", err)
	}
	if err := saveMetadata(record.Path, record.Metadata); err != nil {
		return Record{}, err
	}
	return Show(projectMemoryPath, id)
}

func List(projectMemoryPath string) ([]Record, error) {
	dir := filepath.Join(projectMemoryPath, "ideas")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []Record{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read ideas dir: %w", err)
	}
	var out []Record
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		record, err := Show(projectMemoryPath, entry.Name())
		if err != nil {
			return nil, err
		}
		out = append(out, record)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Metadata.ID > out[j].Metadata.ID
	})
	return out, nil
}

func Show(projectMemoryPath, id string) (Record, error) {
	path := filepath.Join(projectMemoryPath, "ideas", id)
	data, err := os.ReadFile(filepath.Join(path, "metadata.json"))
	if err != nil {
		return Record{}, fmt.Errorf("read idea metadata: %w", err)
	}
	var meta Metadata
	if err := json.Unmarshal(data, &meta); err != nil {
		return Record{}, fmt.Errorf("parse idea metadata: %w", err)
	}
	return Record{
		Metadata: meta,
		Path:     path,
		IdeaPath: filepath.Join(path, "idea.md"),
	}, nil
}

func Text(record Record) (string, error) {
	data, err := os.ReadFile(record.IdeaPath)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func nextID(ideasDir string, now time.Time) (string, error) {
	base := "idea-" + now.Format("20060102-150405")
	id := base
	for i := 2; ; i++ {
		if _, err := os.Stat(filepath.Join(ideasDir, id)); errors.Is(err, os.ErrNotExist) {
			return id, nil
		} else if err != nil {
			return "", fmt.Errorf("stat idea dir: %w", err)
		}
		id = fmt.Sprintf("%s-%d", base, i)
	}
}

func recordFromMeta(projectMemoryPath string, meta Metadata) Record {
	path := filepath.Join(projectMemoryPath, "ideas", meta.ID)
	return Record{
		Metadata: meta,
		Path:     path,
		IdeaPath: filepath.Join(path, "idea.md"),
	}
}

func saveMetadata(path string, meta Metadata) error {
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(filepath.Join(path, "metadata.json"), data, 0o644)
}

func render(title, text string) string {
	return fmt.Sprintf("# %s\n\n%s\n", strings.TrimSpace(title), strings.TrimSpace(text))
}

func firstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			if len(line) > 80 {
				return strings.TrimSpace(line[:80])
			}
			return line
		}
	}
	return "Untitled idea"
}

func nextRevision(current string) string {
	var n int
	if _, err := fmt.Sscanf(current, "%03d", &n); err != nil || n < 1 {
		n = 1
	}
	return fmt.Sprintf("%03d", n+1)
}
