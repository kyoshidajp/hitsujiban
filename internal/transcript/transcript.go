// Package transcript は Claude Code の会話ログ（JSONL）から、ダッシュボードに出す情報を読み取る。
package transcript

import (
	"encoding/json"
	"strings"
	"time"
)

const recentHumanLimit = 5

// PR は会話ログの pr-link 記録が指す PR。
type PR struct {
	Number     int
	URL        string
	Repository string // "example/web-app"
}

// Transcript は会話ログ 1 つから集めた情報。
type Transcript struct {
	FirstHuman     string    // 最初の人の発言
	RecentHuman    []string  // 直近 5 件の人の発言（古い順）
	LastAssistant  string    // 最後の人の発言より後の Claude の応答の本文
	HumanCount     int       // 人の発言の数
	AssistantCount int       // text ブロックを含む assistant の記録の数
	LastPrompt     string    // 最後の last-prompt 記録の lastPrompt
	LastHumanAt    time.Time // 最後の人の発言の timestamp
	PR             *PR       // 最後の pr-link
	LastActivity   time.Time // timestamp を持つ記録のうち最も新しい時刻
}

type record struct {
	Type        string `json:"type"`
	IsMeta      bool   `json:"isMeta"`
	IsSidechain bool   `json:"isSidechain"`
	Origin      *struct {
		Kind string `json:"kind"`
	} `json:"origin"`
	Message *struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Timestamp    string  `json:"timestamp"`
	LastPrompt   *string `json:"lastPrompt"`
	PRNumber     int     `json:"prNumber"`
	PRURL        string  `json:"prUrl"`
	PRRepository string  `json:"prRepository"`
}

type block struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Apply は会話ログの 1 行を解釈して反映する。解釈できない行は無視する。
func (t *Transcript) Apply(line []byte) {
	var r record
	if err := json.Unmarshal(line, &r); err != nil {
		return
	}
	if ts, err := time.Parse(time.RFC3339Nano, r.Timestamp); err == nil && ts.After(t.LastActivity) {
		t.LastActivity = ts
	}

	switch r.Type {
	case "user":
		if r.IsMeta || r.IsSidechain || r.Origin == nil || r.Origin.Kind != "human" || r.Message == nil {
			return
		}
		text, ok := humanText(r.Message.Content)
		if !ok {
			return
		}
		t.HumanCount++
		if t.HumanCount == 1 {
			t.FirstHuman = text
		}
		t.RecentHuman = append(t.RecentHuman, text)
		if len(t.RecentHuman) > recentHumanLimit {
			t.RecentHuman = t.RecentHuman[len(t.RecentHuman)-recentHumanLimit:]
		}
		t.LastAssistant = ""
		if ts, err := time.Parse(time.RFC3339Nano, r.Timestamp); err == nil {
			t.LastHumanAt = ts
		}
	case "assistant":
		if r.IsSidechain || r.Message == nil {
			return
		}
		var blocks []block
		if json.Unmarshal(r.Message.Content, &blocks) != nil {
			return
		}
		var texts []string
		for _, b := range blocks {
			if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
				texts = append(texts, b.Text)
			}
		}
		if len(texts) == 0 {
			return
		}
		t.AssistantCount++
		if t.LastAssistant != "" {
			t.LastAssistant += "\n"
		}
		t.LastAssistant += strings.Join(texts, "\n")
	case "last-prompt":
		if r.LastPrompt != nil {
			t.LastPrompt = *r.LastPrompt
		}
	case "pr-link":
		t.PR = &PR{Number: r.PRNumber, URL: r.PRURL, Repository: r.PRRepository}
	}
}

// humanText は人の発言の本文を返す。tool_result を含むものや本文のないものは false。
func humanText(content json.RawMessage) (string, bool) {
	var s string
	if json.Unmarshal(content, &s) == nil {
		return s, true
	}
	var blocks []block
	if json.Unmarshal(content, &blocks) != nil {
		return "", false
	}
	var texts []string
	for _, b := range blocks {
		switch b.Type {
		case "tool_result":
			return "", false
		case "text":
			texts = append(texts, b.Text)
		}
	}
	if len(texts) == 0 {
		return "", false
	}
	return strings.Join(texts, "\n"), true
}

// Revision は人の発言と Claude の応答の数の合計。要約を作り直すかの判断に使う。
func (t *Transcript) Revision() int {
	return t.HumanCount + t.AssistantCount
}

// Prompt は最新のプロンプト。last-prompt がなければ最後の人の発言。
func (t *Transcript) Prompt() string {
	if t.LastPrompt != "" {
		return t.LastPrompt
	}
	if n := len(t.RecentHuman); n > 0 {
		return t.RecentHuman[n-1]
	}
	return ""
}
