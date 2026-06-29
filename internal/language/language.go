package language

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

const (
	Auto = "auto"
	ZhCN = "zh-CN"
	EnUS = "en-US"
)

type Config struct {
	OwnerLanguage       string `toml:"owner_language"`
	EngineeringLanguage string `toml:"engineering_language"`
}

type Artifact struct {
	OwnerLanguage       string `json:"owner_language"`
	EngineeringLanguage string `json:"engineering_language"`
	Source              string `json:"source"`
	CreatedAt           string `json:"created_at"`
}

func DefaultConfig() Config {
	return Config{OwnerLanguage: Auto, EngineeringLanguage: EnUS}
}

func NormalizeOwner(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "auto":
		return Auto
	case "zh", "zh-cn", "zh_cn", "cn", "chinese", "中文", "简体中文":
		return ZhCN
	case "en", "en-us", "en_us", "english":
		return EnUS
	default:
		return Auto
	}
}

func NormalizeEngineering(value string) string {
	return EnUS
}

func DetectFromText(text string) string {
	for _, r := range text {
		if unicode.Is(unicode.Han, r) {
			return ZhCN
		}
	}
	return EnUS
}

func DetectFromAcceptLanguage(header string) string {
	header = strings.ToLower(strings.TrimSpace(header))
	if header == "" {
		return ""
	}
	if strings.Contains(header, "zh") {
		return ZhCN
	}
	if strings.Contains(header, "en") {
		return EnUS
	}
	return ""
}

type ResolveInput struct {
	ConfigOwner    string
	RequestOwner   string
	Idea           string
	AcceptLanguage string
}

func ResolveOwner(input ResolveInput) (language, source string) {
	if requested := NormalizeOwner(input.RequestOwner); requested != Auto {
		return requested, "request"
	}
	if configured := NormalizeOwner(input.ConfigOwner); configured != Auto {
		return configured, "config"
	}
	if strings.TrimSpace(input.Idea) != "" {
		detected := DetectFromText(input.Idea)
		if detected == ZhCN {
			return detected, "idea"
		}
	}
	if detected := DetectFromAcceptLanguage(input.AcceptLanguage); detected != "" {
		return detected, "browser"
	}
	if strings.TrimSpace(input.Idea) != "" {
		return EnUS, "idea"
	}
	return EnUS, "default"
}

func Path(runPath string) string {
	return filepath.Join(runPath, "language.json")
}

func Save(runPath string, artifact Artifact) error {
	if artifact.OwnerLanguage == "" {
		artifact.OwnerLanguage = EnUS
	}
	if artifact.EngineeringLanguage == "" {
		artifact.EngineeringLanguage = EnUS
	}
	if artifact.Source == "" {
		artifact.Source = "default"
	}
	if artifact.CreatedAt == "" {
		artifact.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	data, err := json.MarshalIndent(artifact, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal language artifact: %w", err)
	}
	data = append(data, '\n')
	if err := os.MkdirAll(runPath, 0o755); err != nil {
		return fmt.Errorf("create run dir: %w", err)
	}
	return os.WriteFile(Path(runPath), data, 0o644)
}

func Load(runPath string) (Artifact, error) {
	data, err := os.ReadFile(Path(runPath))
	if err != nil {
		return Artifact{}, err
	}
	var artifact Artifact
	if err := json.Unmarshal(data, &artifact); err != nil {
		return Artifact{}, fmt.Errorf("parse language artifact: %w", err)
	}
	artifact.OwnerLanguage = NormalizeOwner(artifact.OwnerLanguage)
	if artifact.OwnerLanguage == Auto {
		artifact.OwnerLanguage = EnUS
	}
	artifact.EngineeringLanguage = NormalizeEngineering(artifact.EngineeringLanguage)
	return artifact, nil
}

func Instruction(ownerLanguage, engineeringLanguage string) string {
	ownerLanguage = NormalizeOwner(ownerLanguage)
	if ownerLanguage == Auto {
		ownerLanguage = EnUS
	}
	engineeringLanguage = NormalizeEngineering(engineeringLanguage)
	return fmt.Sprintf(`Language policy:
- Owner-facing language: %s.
- Engineering language: %s.
- Write owner-facing questions, summaries, proposal content, PRD content, recommendations, and decision explanations in the owner-facing language.
- Keep code identifiers, commands, file paths, JSON keys, validation output, branch names, API routes, and technical evidence in the engineering language or original source language.
`, ownerLanguage, engineeringLanguage)
}
