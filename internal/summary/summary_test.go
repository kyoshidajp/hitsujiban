package summary

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCommandArgs(t *testing.T) {
	args := commandArgs()
	for _, want := range []string{"-p", "--model", "haiku", "--no-session-persistence", "--setting-sources",
		"--strict-mcp-config", "--disable-slash-commands", "--tools", "--output-format", "json", "--json-schema"} {
		if !slices.Contains(args, want) {
			t.Errorf("%q を含まない: %v", want, args)
		}
	}
	for _, flag := range []string{"--setting-sources", "--tools"} {
		i := slices.Index(args, flag)
		if i < 0 || i+1 >= len(args) || args[i+1] != "" {
			t.Errorf("%s の次が空文字でない: %v", flag, args)
		}
	}
	i := slices.Index(args, "--settings")
	if i < 0 || args[i+1] != `{"disableAllHooks":true}` {
		t.Errorf("--settings の値が違う: %v", args)
	}
	if slices.Contains(args, "--bare") {
		t.Errorf("--bare を含む: %v", args)
	}
}

func TestChildEnv(t *testing.T) {
	got := childEnv([]string{"PATH=/bin", "HERDR_ENV=1", "HERDR_SOCKET_PATH=/s", "HERDR_PANE_ID=p", "HOME=/h"})
	if want := []string{"PATH=/bin", "HOME=/h"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestBuildPromptTruncates(t *testing.T) {
	human := strings.Repeat("Ａ", 1000) + strings.Repeat("Ｂ", 500)
	asst := strings.Repeat("Ｃ", 1000) + strings.Repeat("Ｄ", 2000)
	p := BuildPrompt(Input{FirstHuman: human, RecentHuman: []string{human}, LastAssistant: asst})

	if !strings.Contains(p, strings.Repeat("Ａ", 1000)+"…") || strings.Contains(p, "Ｂ") {
		t.Error("人の発言が先頭 1,000 文字で切られていない")
	}
	if !strings.Contains(p, "…"+strings.Repeat("Ｄ", 2000)) || strings.Contains(p, "Ｃ") {
		t.Error("応答が末尾 2,000 文字で切られていない")
	}
}

func TestBuildPromptSkipsDuplicateFirst(t *testing.T) {
	p := BuildPrompt(Input{FirstHuman: "ただ一つの発言", RecentHuman: []string{"ただ一つの発言"}})
	if n := strings.Count(p, "ただ一つの発言"); n != 1 {
		t.Fatalf("最初の発言が %d 回出る", n)
	}
}

func TestParseOutputOK(t *testing.T) {
	got, err := parseOutput([]byte(`{"is_error":false,"result":"…","structured_output":{"title":"T","now":"N"}}`))
	if err != nil || got != (Result{Title: "T", Now: "N"}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestParseOutputError(t *testing.T) {
	_, err := parseOutput([]byte(`{"is_error":true,"result":"Not logged in · Please run /login"}`))
	if err == nil || !strings.Contains(err.Error(), "Not logged in") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseOutputGarbage(t *testing.T) {
	for _, in := range []string{"hello", `{"is_error":false,"structured_output":{"title":"","now":"N"}}`, `{"is_error":false}`} {
		if _, err := parseOutput([]byte(in)); err == nil {
			t.Errorf("%q で err が nil", in)
		}
	}
}

func TestSummarizeTimeout(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "slow")
	os.WriteFile(bin, []byte("#!/bin/sh\nexec sleep 5\n"), 0o700)
	c := &ClaudeCLI{Bin: bin, Dir: t.TempDir(), Timeout: 100 * time.Millisecond}

	start := time.Now()
	_, err := c.Summarize(context.Background(), Input{FirstHuman: "x"})
	if err == nil {
		t.Fatal("err が nil")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("%v かかった", d)
	}
}

// TestRealClaude は実際の Haiku を 1 回呼ぶ。HITSUJIBAN_REAL_CLAUDE=1 のときだけ動く。
func TestRealClaude(t *testing.T) {
	if os.Getenv("HITSUJIBAN_REAL_CLAUDE") != "1" {
		t.Skip("HITSUJIBAN_REAL_CLAUDE=1 のときだけ動く")
	}
	home, _ := os.UserHomeDir()
	c := &ClaudeCLI{Dir: filepath.Join(home, ".cache", "hitsujiban")}
	r, err := c.Summarize(context.Background(), Input{
		FirstHuman:    "Embulk の BigQuery への転送が遅いので原因を調べて",
		RecentHuman:   []string{"Embulk の BigQuery への転送が遅いので原因を調べて"},
		LastAssistant: "1 テーブルだけ毎回全件を洗い替えていました。差分転送に変えてよいですか。",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("title=%q now=%q", r.Title, r.Now)
}
