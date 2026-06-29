package intake

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	StatusMissing   = "missing"
	StatusDraft     = "draft"
	StatusAnswered  = "answered"
	StatusDefaulted = "defaulted"
)

type Choice struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type Question struct {
	ID                  string   `json:"id"`
	Label               string   `json:"label"`
	Reason              string   `json:"reason,omitempty"`
	Type                string   `json:"type"`
	Choices             []Choice `json:"choices,omitempty"`
	RecommendedChoice   string   `json:"recommended_choice,omitempty"`
	MaterialToDirection bool     `json:"material_to_direction"`
}

type Answer struct {
	QuestionID string   `json:"question_id"`
	Value      string   `json:"value,omitempty"`
	Values     []string `json:"values,omitempty"`
	Note       string   `json:"note,omitempty"`
}

type Artifact struct {
	RunID       string     `json:"run_id"`
	Status      string     `json:"status"`
	Questions   []Question `json:"questions"`
	Answers     []Answer   `json:"answers,omitempty"`
	Assumptions []string   `json:"assumptions,omitempty"`
	Defaulted   bool       `json:"defaulted"`
	GeneratedAt string     `json:"generated_at,omitempty"`
	AnsweredAt  string     `json:"answered_at,omitempty"`
	UpdatedAt   string     `json:"updated_at,omitempty"`
}

func Path(runPath string) string {
	return filepath.Join(runPath, "intake.json")
}

func SummaryPath(runPath string) string {
	return filepath.Join(runPath, "intake.md")
}

func Load(runPath string) (Artifact, error) {
	data, err := os.ReadFile(Path(runPath))
	if errors.Is(err, os.ErrNotExist) {
		return Artifact{Status: StatusMissing}, err
	}
	if err != nil {
		return Artifact{}, err
	}
	var artifact Artifact
	if err := json.Unmarshal(data, &artifact); err != nil {
		return Artifact{}, fmt.Errorf("parse intake.json: %w", err)
	}
	if strings.TrimSpace(artifact.Status) == "" {
		artifact.Status = StatusDraft
	}
	return artifact, nil
}

func Save(runPath string, artifact Artifact) error {
	if err := Validate(artifact); err != nil {
		return err
	}
	data, err := json.MarshalIndent(artifact, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(runPath, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(Path(runPath), data, 0o644); err != nil {
		return err
	}
	return os.WriteFile(SummaryPath(runPath), []byte(RenderMarkdown(artifact)), 0o644)
}

func Validate(artifact Artifact) error {
	switch artifact.Status {
	case StatusDraft, StatusAnswered, StatusDefaulted:
	default:
		return fmt.Errorf("invalid intake status %q", artifact.Status)
	}
	if strings.TrimSpace(artifact.RunID) == "" {
		return fmt.Errorf("run_id is required")
	}
	if len(artifact.Questions) < 3 || len(artifact.Questions) > 7 {
		return fmt.Errorf("intake must contain 3-7 questions")
	}
	seen := map[string]bool{}
	for _, q := range artifact.Questions {
		id := strings.TrimSpace(q.ID)
		if id == "" {
			return fmt.Errorf("question id is required")
		}
		if seen[id] {
			return fmt.Errorf("duplicate question id %q", id)
		}
		seen[id] = true
		if strings.TrimSpace(q.Label) == "" {
			return fmt.Errorf("question %q label is required", id)
		}
		switch q.Type {
		case "single_select", "multi_select", "short_text":
		default:
			return fmt.Errorf("question %q has invalid type %q", id, q.Type)
		}
		if q.Type != "short_text" && len(q.Choices) < 2 {
			return fmt.Errorf("question %q needs at least two choices", id)
		}
		if q.Type == "short_text" && len(q.Choices) > 0 {
			return fmt.Errorf("question %q short_text must not define choices", id)
		}
	}
	return nil
}

func DecodeGenerated(runID string, data []byte, now time.Time) (Artifact, error) {
	data = stripJSONFence(data)
	var artifact Artifact
	if err := json.Unmarshal(data, &artifact); err != nil {
		return Artifact{}, fmt.Errorf("parse generated intake JSON: %w", err)
	}
	artifact.RunID = runID
	artifact.Status = StatusDraft
	artifact.Answers = nil
	artifact.Defaulted = false
	if now.IsZero() {
		now = time.Now()
	}
	artifact.GeneratedAt = now.Format(time.RFC3339Nano)
	artifact.UpdatedAt = artifact.GeneratedAt
	normalizeQuestions(&artifact)
	if err := Validate(artifact); err != nil {
		return Artifact{}, err
	}
	return artifact, nil
}

func AnswerQuestions(base Artifact, answers []Answer, now time.Time) (Artifact, error) {
	if base.Status == StatusMissing || len(base.Questions) == 0 {
		return Artifact{}, fmt.Errorf("intake questions are missing")
	}
	questions := map[string]Question{}
	for _, q := range base.Questions {
		questions[q.ID] = q
	}
	seen := map[string]bool{}
	for i, answer := range answers {
		q, ok := questions[answer.QuestionID]
		if !ok {
			return Artifact{}, fmt.Errorf("answer %d references unknown question %q", i+1, answer.QuestionID)
		}
		if seen[answer.QuestionID] {
			return Artifact{}, fmt.Errorf("duplicate answer for question %q", answer.QuestionID)
		}
		seen[answer.QuestionID] = true
		if err := validateAnswer(q, answer); err != nil {
			return Artifact{}, err
		}
	}
	for _, q := range base.Questions {
		if !seen[q.ID] {
			return Artifact{}, fmt.Errorf("missing answer for question %q", q.ID)
		}
	}
	if now.IsZero() {
		now = time.Now()
	}
	base.Answers = answers
	base.Status = StatusAnswered
	base.Defaulted = false
	base.Assumptions = nil
	base.AnsweredAt = now.Format(time.RFC3339Nano)
	base.UpdatedAt = base.AnsweredAt
	return base, Validate(base)
}

func Default(base Artifact, now time.Time) (Artifact, error) {
	if base.Status == StatusMissing || len(base.Questions) == 0 {
		return Artifact{}, fmt.Errorf("intake questions are missing")
	}
	answers := make([]Answer, 0, len(base.Questions))
	assumptions := make([]string, 0, len(base.Questions))
	for _, q := range base.Questions {
		answer := Answer{QuestionID: q.ID}
		switch q.Type {
		case "single_select":
			value := q.RecommendedChoice
			if value == "" && len(q.Choices) > 0 {
				value = q.Choices[0].ID
			}
			answer.Value = value
			assumptions = append(assumptions, fmt.Sprintf("%s: assumed %s", q.Label, choiceLabel(q, value)))
		case "multi_select":
			value := q.RecommendedChoice
			if value == "" && len(q.Choices) > 0 {
				value = q.Choices[0].ID
			}
			answer.Values = []string{value}
			assumptions = append(assumptions, fmt.Sprintf("%s: assumed %s", q.Label, choiceLabel(q, value)))
		default:
			answer.Value = "Use Argora's smart default for this question."
			assumptions = append(assumptions, fmt.Sprintf("%s: Argora will choose a conservative MVP default", q.Label))
		}
		answers = append(answers, answer)
	}
	if now.IsZero() {
		now = time.Now()
	}
	base.Answers = answers
	base.Assumptions = assumptions
	base.Status = StatusDefaulted
	base.Defaulted = true
	base.AnsweredAt = now.Format(time.RFC3339Nano)
	base.UpdatedAt = base.AnsweredAt
	return base, Validate(base)
}

func Ready(artifact Artifact) bool {
	return artifact.Status == StatusAnswered || artifact.Status == StatusDefaulted
}

func ContextMarkdown(artifact Artifact) string {
	if !Ready(artifact) {
		return ""
	}
	var b strings.Builder
	if artifact.Defaulted {
		b.WriteString("## Intake Assumptions\n\n")
		b.WriteString("The owner skipped detailed intake. Treat the following as assumptions, not confirmed requirements.\n\n")
	} else {
		b.WriteString("## Confirmed Intake\n\n")
	}
	answers := map[string]Answer{}
	for _, answer := range artifact.Answers {
		answers[answer.QuestionID] = answer
	}
	for _, q := range artifact.Questions {
		answer, ok := answers[q.ID]
		if !ok {
			continue
		}
		b.WriteString("- ")
		b.WriteString(q.Label)
		b.WriteString(": ")
		b.WriteString(renderAnswer(q, answer))
		b.WriteByte('\n')
	}
	if len(artifact.Assumptions) > 0 {
		b.WriteString("\nAdditional assumptions:\n")
		for _, item := range artifact.Assumptions {
			b.WriteString("- ")
			b.WriteString(item)
			b.WriteByte('\n')
		}
	}
	return strings.TrimSpace(b.String()) + "\n"
}

func RenderMarkdown(artifact Artifact) string {
	var b strings.Builder
	b.WriteString("# Idea Intake\n\n")
	b.WriteString("Status: ")
	b.WriteString(artifact.Status)
	b.WriteString("\n\n")
	if artifact.Defaulted {
		b.WriteString("The owner chose Smart defaults. Answers below are assumptions.\n\n")
	}
	answers := map[string]Answer{}
	for _, answer := range artifact.Answers {
		answers[answer.QuestionID] = answer
	}
	for _, q := range artifact.Questions {
		b.WriteString("## ")
		b.WriteString(q.Label)
		b.WriteString("\n\n")
		if q.Reason != "" {
			b.WriteString(q.Reason)
			b.WriteString("\n\n")
		}
		if answer, ok := answers[q.ID]; ok {
			b.WriteString("Answer: ")
			b.WriteString(renderAnswer(q, answer))
			b.WriteString("\n\n")
		} else if q.RecommendedChoice != "" {
			b.WriteString("Recommended default: ")
			b.WriteString(choiceLabel(q, q.RecommendedChoice))
			b.WriteString("\n\n")
		}
	}
	return b.String()
}

func validateAnswer(q Question, answer Answer) error {
	switch q.Type {
	case "short_text":
		if strings.TrimSpace(answer.Value) == "" {
			return fmt.Errorf("answer for question %q is required", q.ID)
		}
	case "single_select":
		if !choiceExists(q, answer.Value) {
			return fmt.Errorf("answer for question %q must be one of the defined choices", q.ID)
		}
	case "multi_select":
		if len(answer.Values) == 0 {
			return fmt.Errorf("answer for question %q needs at least one value", q.ID)
		}
		for _, value := range answer.Values {
			if !choiceExists(q, value) {
				return fmt.Errorf("answer for question %q contains unknown choice %q", q.ID, value)
			}
		}
	}
	return nil
}

func normalizeQuestions(artifact *Artifact) {
	for i := range artifact.Questions {
		q := &artifact.Questions[i]
		q.ID = slug(q.ID)
		if q.ID == "" {
			q.ID = fmt.Sprintf("q%d", i+1)
		}
		q.Type = strings.TrimSpace(q.Type)
		if q.Type == "select" {
			q.Type = "single_select"
		}
		for j := range q.Choices {
			q.Choices[j].ID = slug(q.Choices[j].ID)
			if q.Choices[j].ID == "" {
				q.Choices[j].ID = fmt.Sprintf("choice%d", j+1)
			}
		}
		if q.RecommendedChoice != "" {
			q.RecommendedChoice = slug(q.RecommendedChoice)
		}
	}
	sort.SliceStable(artifact.Questions, func(i, j int) bool {
		return artifact.Questions[i].ID < artifact.Questions[j].ID
	})
}

func renderAnswer(q Question, answer Answer) string {
	if q.Type == "multi_select" {
		labels := make([]string, 0, len(answer.Values))
		for _, value := range answer.Values {
			labels = append(labels, choiceLabel(q, value))
		}
		return strings.Join(labels, ", ")
	}
	if q.Type == "single_select" {
		return choiceLabel(q, answer.Value)
	}
	return strings.TrimSpace(answer.Value)
}

func choiceExists(q Question, id string) bool {
	id = strings.TrimSpace(id)
	for _, choice := range q.Choices {
		if choice.ID == id {
			return true
		}
	}
	return false
}

func choiceLabel(q Question, id string) string {
	for _, choice := range q.Choices {
		if choice.ID == id {
			return choice.Label
		}
	}
	return id
}

func slug(input string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(input)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case r == '_' || r == '-' || r == ' ':
			if !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

func stripJSONFence(data []byte) []byte {
	text := strings.TrimSpace(string(data))
	if strings.HasPrefix(text, "```") {
		lines := strings.Split(text, "\n")
		if len(lines) >= 3 {
			lines = lines[1 : len(lines)-1]
			text = strings.TrimSpace(strings.Join(lines, "\n"))
		}
	}
	return []byte(text)
}
