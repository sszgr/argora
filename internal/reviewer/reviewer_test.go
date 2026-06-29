package reviewer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"argora/internal/taskgraph"
	"argora/internal/tester"
)

func TestValidateReview(t *testing.T) {
	review := Review{Verdict: "pass", Summary: "ok", Confidence: 0.5}
	if err := Validate(review); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(Review) Review{
		"bad verdict":    func(r Review) Review { r.Verdict = "maybe"; return r },
		"empty summary":  func(r Review) Review { r.Summary = ""; return r },
		"bad confidence": func(r Review) Review { r.Confidence = 1.5; return r },
	} {
		t.Run(name, func(t *testing.T) {
			if err := Validate(mutate(review)); err == nil {
				t.Fatalf("expected validation error")
			}
		})
	}
}

func TestReviewLoadNormalizesArrays(t *testing.T) {
	path := filepath.Join(t.TempDir(), "review.json")
	if err := os.WriteFile(path, []byte(`{"verdict":"pass","summary":"ok","confidence":0.8}`), 0o644); err != nil {
		t.Fatal(err)
	}
	review, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if review.BlockingIssues == nil || review.TestConcerns == nil {
		t.Fatalf("arrays were not normalized: %+v", review)
	}
}

func TestReviewLoadAcceptsObjectIssues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "review.json")
	if err := os.WriteFile(path, []byte(`{
		"verdict":"pass_with_notes",
		"summary":"ok",
		"blocking_issues":[{"issue":"none"}],
		"non_blocking_issues":[{"title":"minor","description":"wording"}],
		"security_concerns":"none",
		"test_concerns":[],
		"confidence":0.8
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	review, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(review.BlockingIssues) != 1 || review.BlockingIssues[0] != "none" {
		t.Fatalf("unexpected blocking issues: %+v", review.BlockingIssues)
	}
	if len(review.NonBlockingIssues) != 1 || review.NonBlockingIssues[0] != "wording" {
		t.Fatalf("unexpected non-blocking issues: %+v", review.NonBlockingIssues)
	}
	if len(review.SecurityConcerns) != 1 || review.SecurityConcerns[0] != "none" {
		t.Fatalf("unexpected security concerns: %+v", review.SecurityConcerns)
	}
}

func TestWriteMarkdown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "review.md")
	review := Review{Verdict: "needs_changes", Summary: "Fix it", BlockingIssues: []string{"bug"}, TestConcerns: []string{"missing"}, Confidence: 0.6}
	if err := WriteMarkdown(path, review); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"needs_changes", "Fix it", "bug", "missing"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("markdown missing %q:\n%s", want, string(data))
		}
	}
}

func TestPromptIncludesReviewContext(t *testing.T) {
	prompt := Prompt(PromptInput{
		Task: taskgraph.Task{
			ID: "task-001", Title: "Task", Description: "Do it",
			AcceptanceCriteria: []string{"works"},
			ValidationCommands: []string{"go test ./..."},
		},
		TestResult:   tester.Result{TaskID: "task-001", Status: "pass"},
		Diff:         "diff --git",
		GuideContext: "Keep reviews focused on concrete risks.",
	})
	for _, want := range []string{"Reviewer Agent", "Output JSON only", "works", "go test ./...", "diff --git", "Keep reviews focused"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}
}
