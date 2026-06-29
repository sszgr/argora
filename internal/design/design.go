package design

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type Profile struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Summary        string   `json:"summary"`
	Source         string   `json:"source"`
	Tags           []string `json:"tags,omitempty"`
	RecommendedFor []string `json:"recommended_for,omitempty"`
	RiskNotes      []string `json:"risk_notes,omitempty"`
	Path           string   `json:"path,omitempty"`
	PreviewPath    string   `json:"preview_path,omitempty"`
	Builtin        bool     `json:"builtin"`
}

type Selection struct {
	ProfileID  string `json:"profile_id"`
	Name       string `json:"name"`
	Path       string `json:"path"`
	SelectedAt string `json:"selected_at"`
}

type builtinProfile struct {
	Profile Profile
	Design  string
	Preview string
}

func List(projectMemoryPath string) ([]Profile, error) {
	profiles := make([]Profile, 0, len(builtins))
	for _, item := range builtins {
		profile := item.Profile
		profile.Builtin = true
		profile.Path = ""
		profile.PreviewPath = ""
		profiles = append(profiles, profile)
	}
	projectProfiles, err := listProjectProfiles(projectMemoryPath)
	if err != nil {
		return nil, err
	}
	profiles = append(profiles, projectProfiles...)
	sort.Slice(profiles, func(i, j int) bool { return profiles[i].ID < profiles[j].ID })
	return profiles, nil
}

func Show(projectMemoryPath, id string) (Profile, string, error) {
	id = cleanID(id)
	if id == "" {
		return Profile{}, "", fmt.Errorf("design profile id is required")
	}
	if item, ok := builtins[id]; ok {
		profile := item.Profile
		profile.Builtin = true
		return profile, strings.TrimSpace(item.Design) + "\n", nil
	}
	dir := filepath.Join(ProfilesPath(projectMemoryPath), id)
	profile, err := loadProjectProfile(dir)
	if err != nil {
		return Profile{}, "", err
	}
	data, err := os.ReadFile(filepath.Join(dir, "DESIGN.md"))
	if err != nil {
		return Profile{}, "", fmt.Errorf("read DESIGN.md: %w", err)
	}
	return profile, string(data), nil
}

func Import(projectMemoryPath, id, name, sourcePath string, now time.Time) (Profile, error) {
	id = cleanID(id)
	if id == "" {
		id = cleanID(strings.TrimSuffix(filepath.Base(sourcePath), filepath.Ext(sourcePath)))
	}
	if id == "" {
		return Profile{}, fmt.Errorf("design profile id is required")
	}
	if _, ok := builtins[id]; ok {
		return Profile{}, fmt.Errorf("design profile %q is built in; choose a different id", id)
	}
	data, err := os.ReadFile(sourcePath)
	if err != nil {
		return Profile{}, fmt.Errorf("read source DESIGN.md: %w", err)
	}
	if strings.TrimSpace(string(data)) == "" {
		return Profile{}, fmt.Errorf("source DESIGN.md is empty")
	}
	if now.IsZero() {
		now = time.Now()
	}
	if strings.TrimSpace(name) == "" {
		name = titleFromID(id)
	}
	dir := filepath.Join(ProfilesPath(projectMemoryPath), id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Profile{}, fmt.Errorf("create design profile: %w", err)
	}
	designPath := filepath.Join(dir, "DESIGN.md")
	if err := os.WriteFile(designPath, []byte(strings.TrimSpace(string(data))+"\n"), 0o644); err != nil {
		return Profile{}, fmt.Errorf("write DESIGN.md: %w", err)
	}
	profile := Profile{
		ID:      id,
		Name:    strings.TrimSpace(name),
		Summary: "Imported design language for Argora UI work.",
		Source:  "imported:" + sourcePath,
		Tags:    []string{"imported"},
		RiskNotes: []string{
			"Treat imported design references as inspiration unless the owner confirms brand and asset rights.",
		},
		Path:        designPath,
		PreviewPath: filepath.Join(dir, "preview.html"),
		Builtin:     false,
	}
	if err := SaveProfileMetadata(dir, profile); err != nil {
		return Profile{}, err
	}
	if err := os.WriteFile(profile.PreviewPath, []byte(genericPreviewHTML(profile)), 0o644); err != nil {
		return Profile{}, fmt.Errorf("write preview: %w", err)
	}
	return profile, nil
}

func Select(projectMemoryPath, runPath, id string, now time.Time) (Selection, error) {
	profile, content, err := Show(projectMemoryPath, id)
	if err != nil {
		return Selection{}, err
	}
	if now.IsZero() {
		now = time.Now()
	}
	dir := filepath.Join(runPath, "design")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Selection{}, fmt.Errorf("create run design dir: %w", err)
	}
	designPath := filepath.Join(dir, "DESIGN.md")
	if err := os.WriteFile(designPath, []byte(strings.TrimSpace(content)+"\n"), 0o644); err != nil {
		return Selection{}, fmt.Errorf("write run DESIGN.md: %w", err)
	}
	selection := Selection{
		ProfileID:  profile.ID,
		Name:       profile.Name,
		Path:       designPath,
		SelectedAt: now.Format(time.RFC3339),
	}
	if err := saveJSON(filepath.Join(dir, "profile.json"), selection); err != nil {
		return Selection{}, err
	}
	preview, err := Preview(projectMemoryPath, profile.ID)
	if err == nil {
		_ = os.WriteFile(filepath.Join(dir, "preview.html"), []byte(preview), 0o644)
	}
	return selection, nil
}

func LoadSelection(runPath string) (Selection, error) {
	var selection Selection
	path := filepath.Join(runPath, "design", "profile.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return Selection{}, err
	}
	if err := json.Unmarshal(data, &selection); err != nil {
		return Selection{}, fmt.Errorf("parse design selection: %w", err)
	}
	return selection, nil
}

func Preview(projectMemoryPath, id string) (string, error) {
	id = cleanID(id)
	if item, ok := builtins[id]; ok {
		return strings.TrimSpace(item.Preview) + "\n", nil
	}
	dir := filepath.Join(ProfilesPath(projectMemoryPath), id)
	data, err := os.ReadFile(filepath.Join(dir, "preview.html"))
	if err != nil {
		return "", fmt.Errorf("read design preview: %w", err)
	}
	return string(data), nil
}

func WritePreview(projectMemoryPath, id, destPath string) error {
	content, err := Preview(projectMemoryPath, id)
	if err != nil {
		return err
	}
	if strings.TrimSpace(destPath) == "" {
		return fmt.Errorf("preview destination path is required")
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return fmt.Errorf("create preview dir: %w", err)
	}
	if err := os.WriteFile(destPath, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write preview: %w", err)
	}
	return nil
}

func ProfilesPath(projectMemoryPath string) string {
	return filepath.Join(projectMemoryPath, "design", "profiles")
}

func SaveProfileMetadata(dir string, profile Profile) error {
	profile.Path = ""
	profile.PreviewPath = ""
	return saveJSON(filepath.Join(dir, "metadata.json"), profile)
}

func listProjectProfiles(projectMemoryPath string) ([]Profile, error) {
	root := ProfilesPath(projectMemoryPath)
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return []Profile{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read design profiles: %w", err)
	}
	var out []Profile
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		profile, err := loadProjectProfile(filepath.Join(root, entry.Name()))
		if err != nil {
			return nil, err
		}
		out = append(out, profile)
	}
	return out, nil
}

func loadProjectProfile(dir string) (Profile, error) {
	data, err := os.ReadFile(filepath.Join(dir, "metadata.json"))
	if err != nil {
		return Profile{}, fmt.Errorf("read design profile metadata: %w", err)
	}
	var profile Profile
	if err := json.Unmarshal(data, &profile); err != nil {
		return Profile{}, fmt.Errorf("parse design profile metadata: %w", err)
	}
	profile.ID = cleanID(profile.ID)
	if profile.ID == "" {
		profile.ID = filepath.Base(dir)
	}
	profile.Path = filepath.Join(dir, "DESIGN.md")
	profile.PreviewPath = filepath.Join(dir, "preview.html")
	profile.Builtin = false
	return profile, nil
}

func saveJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal JSON: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write JSON: %w", err)
	}
	return nil
}

func cleanID(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var b strings.Builder
	lastDash := false
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func titleFromID(id string) string {
	parts := strings.Split(id, "-")
	for i, part := range parts {
		if part == "" {
			continue
		}
		parts[i] = strings.ToUpper(part[:1]) + part[1:]
	}
	return strings.Join(parts, " ")
}

func genericPreviewHTML(profile Profile) string {
	return fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>%s Preview</title>
  <style>
    body { margin: 0; font-family: Inter, ui-sans-serif, system-ui, sans-serif; color: #1d2430; background: #f7f8fb; }
    main { max-width: 1120px; margin: 0 auto; padding: 40px 20px; }
    nav, section { background: #fff; border: 1px solid #d9dee8; border-radius: 8px; padding: 18px; margin-bottom: 16px; }
    .row { display: flex; gap: 12px; flex-wrap: wrap; align-items: center; }
    button { border: 0; border-radius: 6px; padding: 10px 14px; background: #2357d9; color: white; font-weight: 700; }
    .secondary { background: #eef2f7; color: #1d2430; }
    .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 12px; }
    .card { border: 1px solid #d9dee8; border-radius: 8px; padding: 14px; background: #fff; }
    input { width: 100%%; box-sizing: border-box; border: 1px solid #c9d1df; border-radius: 6px; padding: 10px; }
  </style>
</head>
<body>
  <main>
    <nav class="row"><strong>%s</strong><span>%s</span><button>Primary</button><button class="secondary">Secondary</button></nav>
    <section>
      <h1>Static Design Preview</h1>
      <p>This page shows common UI surfaces for a selected Argora design profile.</p>
      <div class="grid">
        <div class="card"><h3>Workflow Card</h3><p>Proposal, PRD, design, execution, and review states.</p></div>
        <div class="card"><h3>Form Surface</h3><input value="Owner decision input"></div>
        <div class="card"><h3>Status</h3><p>Approved, blocked, running, and review states.</p></div>
      </div>
    </section>
  </main>
</body>
</html>`, profile.Name, profile.Name, profile.Summary)
}
