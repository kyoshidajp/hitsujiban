package transcript

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func appendFile(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

func TestFind(t *testing.T) {
	projects := t.TempDir()
	os.MkdirAll(filepath.Join(projects, "a"), 0o700)
	want := filepath.Join(projects, "a", "x.jsonl")
	appendFile(t, want, "")

	got, err := Find(projects, "x")
	if err != nil || got != want {
		t.Fatalf("Find = %q, %v", got, err)
	}
	if _, err := Find(projects, "y"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestUpdateIncremental(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	appendFile(t, path, human("1")+"\n")
	tl := &Tail{Path: path}
	if err := tl.Update(); err != nil {
		t.Fatal(err)
	}
	if tl.T.HumanCount != 1 {
		t.Fatalf("HumanCount = %d", tl.T.HumanCount)
	}
	appendFile(t, path, human("2")+"\n")
	if err := tl.Update(); err != nil {
		t.Fatal(err)
	}
	if tl.T.HumanCount != 2 {
		t.Fatalf("HumanCount = %d", tl.T.HumanCount)
	}
}

func TestUpdatePartialLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	line := human("途中で切れる発言")
	half := len(line) / 2
	appendFile(t, path, line[:half])
	tl := &Tail{Path: path}
	if err := tl.Update(); err != nil {
		t.Fatal(err)
	}
	if tl.T.HumanCount != 0 {
		t.Fatalf("HumanCount = %d", tl.T.HumanCount)
	}
	appendFile(t, path, line[half:]+"\n")
	if err := tl.Update(); err != nil {
		t.Fatal(err)
	}
	if tl.T.HumanCount != 1 || tl.T.FirstHuman != "途中で切れる発言" {
		t.Fatalf("HumanCount=%d FirstHuman=%q", tl.T.HumanCount, tl.T.FirstHuman)
	}
}

func TestUpdateLongLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	big := `{"type":"api-request","params":"` + strings.Repeat("x", 2<<20) + `"}`
	appendFile(t, path, big+"\n"+human("後ろ")+"\n")
	tl := &Tail{Path: path}
	if err := tl.Update(); err != nil {
		t.Fatal(err)
	}
	if tl.T.HumanCount != 1 {
		t.Fatalf("HumanCount = %d", tl.T.HumanCount)
	}
}
