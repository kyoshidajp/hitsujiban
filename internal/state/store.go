// Package state はセッションごとの見出しと状況をファイルに保存する。
package state

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Entry はセッション 1 つ分の見出しと状況。
type Entry struct {
	Title     string    `json:"title"`
	Now       string    `json:"now"`
	Revision  int       `json:"revision"` // 作ったときの Transcript.Revision()
	UpdatedAt time.Time `json:"updated_at"`
}

type file struct {
	Sessions map[string]Entry `json:"sessions"`
}

// Store はセッション ID ごとの Entry を持ち、変更のたびにファイルへ書く。
type Store struct {
	path string
	mu   sync.Mutex
	m    map[string]Entry
}

// Load は path の内容を読む。ファイルがないときや壊れているときは空の Store を返す。
func Load(path string) (*Store, error) {
	s := &Store{path: path, m: map[string]Entry{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		log.Printf("%s を読めないため、空として扱います: %v", path, err)
		return s, nil
	}
	if f.Sessions != nil {
		s.m = f.Sessions
	}
	return s, nil
}

// Get はセッションの Entry を返す。
func (s *Store) Get(sessionID string) (Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.m[sessionID]
	return e, ok
}

// Put はメモリを更新してからファイルに書く。
func (s *Store) Put(sessionID string, e Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[sessionID] = e
	return s.save()
}

// Prune は before より前に作った Entry を消し、消した数を返す。消すものがなければファイルを書かない。
func (s *Store) Prune(before time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for id, e := range s.m {
		if e.UpdatedAt.Before(before) {
			delete(s.m, id)
			n++
		}
	}
	if n == 0 {
		return 0, nil
	}
	return n, s.save()
}

func (s *Store) save() error {
	b, err := json.MarshalIndent(file{Sessions: s.m}, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".state-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path)
}
