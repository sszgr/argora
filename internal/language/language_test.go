package language

import (
	"strings"
	"testing"
)

func TestResolveOwnerPrefersRequestThenConfigThenIdea(t *testing.T) {
	if got, source := ResolveOwner(ResolveInput{RequestOwner: "zh-CN", ConfigOwner: "en-US", Idea: "build a CRM"}); got != ZhCN || source != "request" {
		t.Fatalf("request override got %s/%s", got, source)
	}
	if got, source := ResolveOwner(ResolveInput{ConfigOwner: "en-US", Idea: "做一个后台"}); got != EnUS || source != "config" {
		t.Fatalf("config override got %s/%s", got, source)
	}
	if got, source := ResolveOwner(ResolveInput{ConfigOwner: "auto", Idea: "做一个后台"}); got != ZhCN || source != "idea" {
		t.Fatalf("idea detection got %s/%s", got, source)
	}
}

func TestInstructionSeparatesOwnerAndEngineeringLanguage(t *testing.T) {
	prompt := Instruction(ZhCN, EnUS)
	for _, want := range []string{"Owner-facing language: zh-CN", "Engineering language: en-US", "JSON keys", "file paths"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("instruction missing %q:\n%s", want, prompt)
		}
	}
}
