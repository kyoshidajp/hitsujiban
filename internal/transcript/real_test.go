package transcript

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestRealLogs は手元の会話ログを読んで結果を出す。HITSUJIBAN_REAL_LOGS=1 のときだけ動く。
func TestRealLogs(t *testing.T) {
	if os.Getenv("HITSUJIBAN_REAL_LOGS") != "1" {
		t.Skip("HITSUJIBAN_REAL_LOGS=1 のときだけ動く")
	}
	home, _ := os.UserHomeDir()
	files, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", "*.jsonl"))
	sort.Slice(files, func(i, j int) bool {
		a, _ := os.Stat(files[i])
		b, _ := os.Stat(files[j])
		return a.ModTime().After(b.ModTime())
	})
	if len(files) > 5 {
		files = files[:5]
	}
	for _, f := range files {
		tl := &Tail{Path: f}
		if err := tl.Update(); err != nil {
			t.Fatal(err)
		}
		tr := tl.T
		for _, bad := range []string{"Base directory for this skill", "<task-notification>", "<command-name>/clear"} {
			if strings.Contains(tr.FirstHuman, bad) {
				t.Errorf("%s: FirstHuman に %q が含まれる", f, bad)
			}
		}
		first := []rune(tr.FirstHuman)
		if len(first) > 60 {
			first = first[:60]
		}
		t.Logf("%s\n  first=%q\n  prompt=%.60q\n  pr=%+v\n  last=%v human=%d assistant=%d",
			filepath.Base(f), string(first), tr.Prompt(), tr.PR, tr.LastActivity, tr.HumanCount, tr.AssistantCount)
	}
}
