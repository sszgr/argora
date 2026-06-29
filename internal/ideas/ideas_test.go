package ideas

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCreateUsesStableIdeaIDAndWritesRevision(t *testing.T) {
	root := t.TempDir()
	record, err := Create(root, "", "这是一个很长的想法，里面可能包含中文、空格、标点，而且不应该进入文件夹名称。", time.Date(2026, 5, 12, 18, 0, 1, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if record.Metadata.ID != "idea-20260512-180001" {
		t.Fatalf("id = %q", record.Metadata.ID)
	}
	if strings.Contains(record.Path, "这是") {
		t.Fatalf("idea path should not include idea text: %s", record.Path)
	}
	assertIdeaExists(t, filepath.Join(record.Path, "idea.md"))
	assertIdeaExists(t, filepath.Join(record.Path, "revisions", "001.md"))
	assertIdeaExists(t, filepath.Join(record.Path, "metadata.json"))
}

func TestReviseCreatesNewRevision(t *testing.T) {
	root := t.TempDir()
	record, err := Create(root, "Todo app", "first draft", time.Date(2026, 5, 12, 18, 0, 1, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	record, err = Revise(root, record.Metadata.ID, "second draft", time.Date(2026, 5, 12, 18, 1, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if record.Metadata.CurrentRevision != "002" {
		t.Fatalf("revision = %q", record.Metadata.CurrentRevision)
	}
	assertIdeaExists(t, filepath.Join(record.Path, "revisions", "001.md"))
	assertIdeaExists(t, filepath.Join(record.Path, "revisions", "002.md"))
	data, err := os.ReadFile(record.IdeaPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "second draft") {
		t.Fatalf("idea.md not updated:\n%s", string(data))
	}
}

func TestListAndText(t *testing.T) {
	root := t.TempDir()
	created, err := Create(root, "Idea", "body", time.Date(2026, 5, 12, 18, 0, 1, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	items, err := List(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Metadata.ID != created.Metadata.ID {
		t.Fatalf("items = %+v", items)
	}
	text, err := Text(items[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "body") {
		t.Fatalf("text = %q", text)
	}
}

func assertIdeaExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("%s missing: %v", path, err)
	}
}
