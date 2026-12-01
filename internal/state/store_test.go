package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadMissingFile(t *testing.T) {
	s, err := Load(filepath.Join(t.TempDir(), "none", "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get("x"); ok {
		t.Fatal("空のはず")
	}
}

func TestPutThenLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "state.json")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	e := Entry{Title: "見出し", Now: "状況", Revision: 7, UpdatedAt: time.Date(2026, 11, 28, 1, 0, 0, 0, time.UTC)}
	if err := s.Put("sess", e); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.Get("sess"); !ok || got != e {
		t.Fatalf("Get = %+v %v", got, ok)
	}

	s2, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := s2.Get("sess")
	if !ok || got.Title != e.Title || got.Now != e.Now || got.Revision != e.Revision || !got.UpdatedAt.Equal(e.UpdatedAt) {
		t.Fatalf("再読み込みの Get = %+v %v", got, ok)
	}
}

func TestLoadCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	os.WriteFile(path, []byte("{"), 0o600)
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get("x"); ok {
		t.Fatal("空のはず")
	}
}

func TestFilePermission(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s, _ := Load(path)
	if err := s.Put("a", Entry{Title: "t"}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("perm = %v", fi.Mode().Perm())
	}
}

func TestPrune(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s, _ := Load(path)
	base := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	s.Put("old", Entry{Title: "古い", UpdatedAt: base.Add(-31 * 24 * time.Hour)})
	s.Put("new", Entry{Title: "新しい", UpdatedAt: base.Add(-time.Hour)})

	n, err := s.Prune(base.Add(-30 * 24 * time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if _, ok := s.Get("old"); ok {
		t.Fatal("古い Entry が残った")
	}
	s2, _ := Load(path)
	if _, ok := s2.Get("old"); ok {
		t.Fatal("ファイルに古い Entry が残った")
	}
	if _, ok := s2.Get("new"); !ok {
		t.Fatal("新しい Entry が消えた")
	}
}

func TestPruneNothingDoesNotWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s, _ := Load(path)
	if n, err := s.Prune(time.Now()); err != nil || n != 0 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("消すものがないのにファイルを書いた: %v", err)
	}
}
