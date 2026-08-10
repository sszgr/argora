package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseScriptsAreWired(t *testing.T) {
	root := filepath.Clean(filepath.Join("..", ".."))
	makefile := readText(t, filepath.Join(root, "Makefile"))
	smoke := readText(t, filepath.Join(root, "scripts", "release-smoke.sh"))
	versionCheck := readText(t, filepath.Join(root, "scripts", "release-version-check.sh"))

	for _, want := range []string{
		"release-check:",
		"$(MAKE) check",
		"$(MAKE) release-version-check",
		"$(MAKE) release-smoke",
		"release: release-check clean web-build build-cross",
		"release-smoke:",
		"scripts/release-smoke.sh",
		"release-version-check:",
		"scripts/release-version-check.sh",
	} {
		if !strings.Contains(makefile, want) {
			t.Fatalf("Makefile missing %q", want)
		}
	}

	for _, want := range []string{
		"run_argora propose --skip-intake",
		"run_argora prd generate",
		"run_argora prd approve",
		"run_argora plan",
		"run_argora approve-tasks",
		"run_argora run",
		"run_argora integrate",
		"run_argora decisions resolve",
		"run_argora submit",
		"run_argora report",
		"memory_update_suggestions",
		"pending-updates.json",
		"ARGORA_SMOKE_TMPDIR",
		"tests/task-001-test.json",
		"reviews/task-001-review.json",
		"attempts/task-001/001/validation.json",
		"submit_finished",
	} {
		if !strings.Contains(smoke, want) {
			t.Fatalf("release smoke script missing %q", want)
		}
	}

	for _, want := range []string{
		"make build",
		"VERSION is required",
		"VERSION must be an exact v-prefixed stable semantic version",
		"version: $VERSION",
		"commit: $EXPECTED_COMMIT",
		"build_time: $EXPECTED_BUILD_TIME",
	} {
		if !strings.Contains(versionCheck, want) {
			t.Fatalf("release version check script missing %q", want)
		}
	}
}

func readText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}
