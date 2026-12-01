package transcript

import (
	"fmt"
	"reflect"
	"testing"
	"time"
)

func apply(t *Transcript, lines ...string) {
	for _, l := range lines {
		t.Apply([]byte(l))
	}
}

func human(text string) string {
	return fmt.Sprintf(`{"type":"user","origin":{"kind":"human"},"message":{"role":"user","content":%q},"timestamp":"2026-11-28T00:01:53Z"}`, text)
}

func assistant(blocks string) string {
	return `{"type":"assistant","message":{"role":"assistant","content":[` + blocks + `]},"timestamp":"2026-11-28T00:02:00Z"}`
}

func TestHumanDetection(t *testing.T) {
	var tr Transcript
	apply(&tr,
		human("Embulk が遅い"),
		`{"type":"user","isMeta":true,"message":{"content":[{"type":"text","text":"Base directory for this skill"}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"…"}]}}`,
		`{"type":"user","origin":{"kind":"task-notification"},"message":{"content":"<task-notification>…"}}`,
		`{"type":"user","message":{"content":"<command-name>/clear</command-name>"}}`,
		`{"type":"user","origin":{"kind":"human"},"isSidechain":true,"message":{"content":"サブエージェント"}}`,
	)
	if tr.HumanCount != 1 || tr.FirstHuman != "Embulk が遅い" {
		t.Fatalf("HumanCount=%d FirstHuman=%q", tr.HumanCount, tr.FirstHuman)
	}
	if want := time.Date(2026, 11, 28, 0, 1, 53, 0, time.UTC); !tr.LastHumanAt.Equal(want) {
		t.Fatalf("LastHumanAt = %v", tr.LastHumanAt)
	}
}

func TestHumanTextBlocks(t *testing.T) {
	var tr Transcript
	apply(&tr, `{"type":"user","origin":{"kind":"human"},"message":{"content":[{"type":"text","text":"一行目"},{"type":"text","text":"二行目"}]}}`)
	if tr.HumanCount != 1 || tr.FirstHuman != "一行目\n二行目" {
		t.Fatalf("HumanCount=%d FirstHuman=%q", tr.HumanCount, tr.FirstHuman)
	}
}

func TestAssistantText(t *testing.T) {
	var tr Transcript
	apply(&tr,
		human("調べて"),
		assistant(`{"type":"thinking","thinking":"…"}`),
		assistant(`{"type":"text","text":"調べます"}`),
		assistant(`{"type":"tool_use","id":"t1","name":"Bash","input":{}}`),
		assistant(`{"type":"text","text":"原因は X です"}`),
	)
	if tr.AssistantCount != 2 || tr.LastAssistant != "調べます\n原因は X です" {
		t.Fatalf("AssistantCount=%d LastAssistant=%q", tr.AssistantCount, tr.LastAssistant)
	}
	apply(&tr, human("次"))
	if tr.LastAssistant != "" || tr.Revision() != 4 {
		t.Fatalf("LastAssistant=%q Revision=%d", tr.LastAssistant, tr.Revision())
	}
}

func TestSidechainAssistantIgnored(t *testing.T) {
	var tr Transcript
	apply(&tr, `{"type":"assistant","isSidechain":true,"message":{"content":[{"type":"text","text":"sub"}]}}`)
	if tr.AssistantCount != 0 {
		t.Fatalf("AssistantCount=%d", tr.AssistantCount)
	}
}

func TestRecentHumanKeepsFive(t *testing.T) {
	var tr Transcript
	for i := 1; i <= 7; i++ {
		apply(&tr, human(fmt.Sprint(i)))
	}
	if want := []string{"3", "4", "5", "6", "7"}; !reflect.DeepEqual(tr.RecentHuman, want) {
		t.Fatalf("RecentHuman = %v", tr.RecentHuman)
	}
	if tr.FirstHuman != "1" {
		t.Fatalf("FirstHuman = %q", tr.FirstHuman)
	}
}

func TestLastPrompt(t *testing.T) {
	var tr Transcript
	apply(&tr, human("最初"))
	if tr.Prompt() != "最初" {
		t.Fatalf("last-prompt なしの Prompt() = %q", tr.Prompt())
	}
	apply(&tr, `{"type":"last-prompt","lastPrompt":"期間を広げて","leafUuid":"a","sessionId":"s"}`)
	if tr.Prompt() != "期間を広げて" {
		t.Fatalf("Prompt() = %q", tr.Prompt())
	}
	apply(&tr, `{"type":"last-prompt","leafUuid":"b","sessionId":"s"}`)
	if tr.Prompt() != "期間を広げて" {
		t.Fatalf("lastPrompt のない記録で Prompt() = %q", tr.Prompt())
	}
}

func TestPRLink(t *testing.T) {
	var tr Transcript
	apply(&tr, `{"type":"pr-link","prNumber":644,"prUrl":"https://github.com/example/web-app/pull/644","prRepository":"example/web-app","timestamp":"2026-11-28T00:21:07Z"}`)
	apply(&tr, `{"type":"pr-link","prNumber":645,"prUrl":"https://github.com/example/web-app/pull/645","prRepository":"example/web-app","timestamp":"2026-11-28T00:22:07Z"}`)
	want := &PR{Number: 645, URL: "https://github.com/example/web-app/pull/645", Repository: "example/web-app"}
	if !reflect.DeepEqual(tr.PR, want) {
		t.Fatalf("PR = %+v", tr.PR)
	}
}

func TestLastActivity(t *testing.T) {
	var tr Transcript
	apply(&tr,
		`{"type":"system","timestamp":"2026-11-28T01:00:00Z"}`,
		`{"type":"system","timestamp":"2026-11-28T00:30:00Z"}`,
		`{"type":"last-prompt","lastPrompt":"x"}`,
		`{"type":"mode","mode":"normal"}`,
	)
	if want := time.Date(2026, 11, 28, 1, 0, 0, 0, time.UTC); !tr.LastActivity.Equal(want) {
		t.Fatalf("LastActivity = %v", tr.LastActivity)
	}
}

func TestBrokenLineIgnored(t *testing.T) {
	var tr Transcript
	apply(&tr, human("a"), "{not json", `{"type":"user","message":{"content":12}}`)
	if tr.HumanCount != 1 || tr.FirstHuman != "a" {
		t.Fatalf("HumanCount=%d FirstHuman=%q", tr.HumanCount, tr.FirstHuman)
	}
}
