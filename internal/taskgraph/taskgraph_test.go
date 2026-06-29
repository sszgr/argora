package taskgraph

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidateTaskGraph(t *testing.T) {
	graph := validGraph()
	if err := Validate(graph, "run-1"); err != nil {
		t.Fatal(err)
	}
}

func TestValidateTaskGraphFailures(t *testing.T) {
	tests := map[string]func(Graph) Graph{
		"bad run id": func(g Graph) Graph {
			g.RunID = "other"
			return g
		},
		"no tasks": func(g Graph) Graph {
			g.Tasks = nil
			return g
		},
		"duplicate id": func(g Graph) Graph {
			g.Tasks = append(g.Tasks, g.Tasks[0])
			return g
		},
		"bad dependency": func(g Graph) Graph {
			g.Tasks[0].Dependencies = []string{"missing"}
			return g
		},
		"self dependency": func(g Graph) Graph {
			g.Tasks[0].Dependencies = []string{"task-001"}
			return g
		},
		"bad risk": func(g Graph) Graph {
			g.Tasks[0].RiskLevel = "spicy"
			return g
		},
		"missing validation": func(g Graph) Graph {
			g.Tasks[0].ValidationCommands = nil
			return g
		},
		"dangerous validation": func(g Graph) Graph {
			g.Tasks[0].ValidationCommands = []string{"git reset --hard HEAD"}
			return g
		},
		"powershell without command": func(g Graph) Graph {
			g.Tasks[0].ValidationCommands = []string{"powershell Get-ChildItem"}
			return g
		},
		"unsupported forbidden negation": func(g Graph) Graph {
			g.Tasks[0].ForbiddenFiles = []string{"*", "!prisma/schema.prisma"}
			return g
		},
		"forbidden all conflicts with allowed": func(g Graph) Graph {
			g.Tasks[0].ForbiddenFiles = []string{"*"}
			return g
		},
		"forbidden exact allowed file": func(g Graph) Graph {
			g.Tasks[0].ForbiddenFiles = []string{"prisma\\schema.prisma"}
			return g
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			if err := Validate(mutate(validGraph()), "run-1"); err == nil {
				t.Fatalf("expected validation error")
			}
		})
	}
}

func TestLintValidationCommandExplainsGuardrails(t *testing.T) {
	tests := map[string]struct {
		command string
		ok      bool
		code    string
		shell   string
	}{
		"safe": {
			command: "go test ./...",
			ok:      true,
			shell:   "default_shell",
		},
		"dangerous": {
			command: "git reset --hard HEAD",
			ok:      false,
			code:    "dangerous_fragment",
			shell:   "default_shell",
		},
		"powershell missing mode": {
			command: "powershell Get-ChildItem",
			ok:      false,
			code:    "powershell_missing_mode",
			shell:   "powershell",
		},
		"shell negation warning": {
			command: "! grep secret README.md",
			ok:      true,
			code:    "fragile_shell_negation",
			shell:   "posix",
		},
		"bare npx warning": {
			command: "npx prisma validate",
			ok:      true,
			code:    "npx_may_download",
			shell:   "default_shell",
		},
		"system dependency install": {
			command: "npx playwright install chromium --with-deps",
			ok:      false,
			code:    "system_dependency_install",
			shell:   "default_shell",
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			result := LintValidationCommand(tc.command)
			if result.OK != tc.ok || result.Code != tc.code || result.ShellHint != tc.shell {
				t.Fatalf("lint = %+v", result)
			}
			if result.Message == "" {
				t.Fatalf("expected message: %+v", result)
			}
		})
	}
}

func TestLoadSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "task-graph.json")
	if err := Save(path, validGraph()); err != nil {
		t.Fatal(err)
	}
	graph, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if graph.RunID != "run-1" || len(graph.Tasks) != 1 {
		t.Fatalf("unexpected graph: %+v", graph)
	}
}

func TestLoadInvalidJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "task-graph.json")
	if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatalf("expected invalid json error")
	}
}

func validGraph() Graph {
	return Graph{
		RunID: "run-1",
		Tasks: []Task{
			{
				ID:                 "task-001",
				Title:              "Add database model",
				Description:        "Add the model and migration.",
				AssignedAgent:      "backend-engineer",
				Dependencies:       []string{},
				AllowedFiles:       []string{"prisma/schema.prisma"},
				ForbiddenFiles:     []string{"src/auth/*"},
				AcceptanceCriteria: []string{"Migration can be applied"},
				ValidationCommands: []string{"npm test"},
				RiskLevel:          "medium",
			},
		},
	}
}
