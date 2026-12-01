package monitor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kyoshidajp/hitsujiban/internal/herdr"
	"github.com/kyoshidajp/hitsujiban/internal/state"
	"github.com/kyoshidajp/hitsujiban/internal/summary"
)

type fakeHerdr struct {
	mu         sync.Mutex
	workspaces []herdr.Workspace
	agents     []herdr.Agent
	err        error
}

func (f *fakeHerdr) Workspaces(context.Context) ([]herdr.Workspace, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.workspaces, f.err
}

func (f *fakeHerdr) Agents(context.Context) ([]herdr.Agent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.agents, f.err
}

func (f *fakeHerdr) Focus(context.Context, string) error { return nil }

func (f *fakeHerdr) setStatus(pane, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.agents {
		if f.agents[i].PaneID == pane {
			f.agents[i].Status = status
		}
	}
}

type fakeSummarizer struct {
	mu    sync.Mutex
	calls []summary.Input
	fail  func(summary.Input) bool
}

func (f *fakeSummarizer) Summarize(_ context.Context, in summary.Input) (summary.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, in)
	if f.fail != nil && f.fail(in) {
		return summary.Result{}, errors.New("失敗")
	}
	return summary.Result{Title: "見出し:" + in.FirstHuman, Now: "状況:" + in.FirstHuman}, nil
}

func (f *fakeSummarizer) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type env struct {
	t        *testing.T
	projects string
	herdr    *fakeHerdr
	sum      *fakeSummarizer
	store    *state.Store
	m        *Monitor
	clock    time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	st, err := state.Load(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, projects: filepath.Join(dir, "projects"), herdr: &fakeHerdr{}, sum: &fakeSummarizer{}, store: st,
		clock: time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)}
	os.MkdirAll(filepath.Join(e.projects, "p"), 0o700)
	e.m = New(e.herdr, e.sum, st, e.projects)
	e.m.now = func() time.Time { return e.clock }
	return e
}

func (e *env) write(sessionID string, lines ...string) {
	e.t.Helper()
	f, err := os.OpenFile(filepath.Join(e.projects, "p", sessionID+".jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		e.t.Fatal(err)
	}
	defer f.Close()
	for _, l := range lines {
		fmt.Fprintln(f, l)
	}
}

func humanLine(text string) string {
	return fmt.Sprintf(`{"type":"user","origin":{"kind":"human"},"message":{"content":%q},"timestamp":"2026-11-28T09:50:00Z"}`, text)
}

func assistantLine(text string) string {
	return fmt.Sprintf(`{"type":"assistant","message":{"content":[{"type":"text","text":%q}]},"timestamp":"2026-11-28T09:51:00Z"}`, text)
}

func (e *env) poll() {
	e.t.Helper()
	if err := e.m.Poll(context.Background()); err != nil {
		e.t.Fatal(err)
	}
	e.m.processQueued(context.Background())
}

func (e *env) session(pane string) Session {
	e.t.Helper()
	ws, _, _ := e.m.Snapshot()
	for _, w := range ws {
		for _, s := range w.Sessions {
			if s.PaneID == pane {
				return s
			}
		}
	}
	e.t.Fatalf("%s がスナップショットにない", pane)
	return Session{}
}

func TestMapStatus(t *testing.T) {
	cases := map[string]Status{"blocked": StatusWait, "done": StatusDone, "working": StatusWork, "idle": StatusIdle,
		"unknown": StatusUnk, "": StatusUnk, "xyz": StatusUnk}
	for in, want := range cases {
		if got := MapStatus(in); got != want {
			t.Errorf("MapStatus(%q) = %q", in, got)
		}
	}
}

func TestNeedsSummary(t *testing.T) {
	cases := []struct {
		status string
		rev    int
		e      state.Entry
		has    bool
		want   bool
	}{
		{"idle", 3, state.Entry{}, false, true},
		{"working", 3, state.Entry{}, false, false},
		{"blocked", 3, state.Entry{Revision: 3}, true, false},
		{"done", 4, state.Entry{Revision: 3}, true, true},
		{"idle", 0, state.Entry{}, false, false},
	}
	for _, c := range cases {
		if got := NeedsSummary(c.status, c.rev, c.e, c.has); got != c.want {
			t.Errorf("NeedsSummary(%q, %d, %+v, %v) = %v", c.status, c.rev, c.e, c.has, got)
		}
	}
}

func TestPollBuildsSnapshot(t *testing.T) {
	e := newEnv(t)
	e.herdr.workspaces = []herdr.Workspace{{ID: "w2", Label: "その他", Number: 3}, {ID: "w1", Label: "GAS移行", Number: 2}, {ID: "w3", Label: "空", Number: 1}}
	e.herdr.agents = []herdr.Agent{
		{Agent: "claude", PaneID: "w1:p1", WorkspaceID: "w1", Status: "idle", SessionID: "s1"},
		{Agent: "codex", PaneID: "w2:p1", WorkspaceID: "w2", Status: "idle", SessionID: "c1"},
		{Agent: "claude", PaneID: "w2:p2", WorkspaceID: "w2", Status: "blocked", SessionID: "s2"},
		{Agent: "claude", PaneID: "w1:p2", WorkspaceID: "w1", Status: "working", SessionID: "s3"},
	}
	e.poll()

	ws, updated, _ := e.m.Snapshot()
	if !updated.Equal(e.clock) {
		t.Fatalf("updated = %v", updated)
	}
	if len(ws) != 2 || ws[0].Name != "GAS移行" || ws[1].Name != "その他" {
		t.Fatalf("workspaces = %+v", ws)
	}
	if len(ws[0].Sessions) != 2 || ws[0].Sessions[0].PaneID != "w1:p1" || ws[0].Sessions[1].PaneID != "w1:p2" {
		t.Fatalf("GAS移行 = %+v", ws[0].Sessions)
	}
	if len(ws[1].Sessions) != 1 || ws[1].Sessions[0].PaneID != "w2:p2" || ws[1].Sessions[0].Status != StatusWait {
		t.Fatalf("その他 = %+v", ws[1].Sessions)
	}
	if !e.m.HasPane("w2:p2") || e.m.HasPane("w2:p1") {
		t.Fatal("HasPane が違う")
	}
}

func TestPollFillsTranscriptFields(t *testing.T) {
	e := newEnv(t)
	e.herdr.workspaces = []herdr.Workspace{{ID: "w1", Label: "a", Number: 1}}
	e.herdr.agents = []herdr.Agent{{Agent: "claude", PaneID: "w1:p1", WorkspaceID: "w1", Status: "working", SessionID: "s1"}}
	e.write("s1", humanLine("調べて"), `{"type":"last-prompt","lastPrompt":"調べて"}`,
		`{"type":"pr-link","prNumber":5,"prUrl":"https://github.com/o/r/pull/5","prRepository":"o/r","timestamp":"2026-11-28T09:55:00Z"}`)
	e.poll()

	s := e.session("w1:p1")
	if s.Prompt != "調べて" || s.PR == nil || s.PR.Number != 5 || s.SessionID != "s1" {
		t.Fatalf("session = %+v", s)
	}
	if !s.PromptAt.Equal(time.Date(2026, 11, 28, 9, 50, 0, 0, time.UTC)) || !s.LastActivity.Equal(time.Date(2026, 11, 28, 9, 55, 0, 0, time.UTC)) {
		t.Fatalf("PromptAt=%v LastActivity=%v", s.PromptAt, s.LastActivity)
	}
}

func TestPollMissingTranscript(t *testing.T) {
	e := newEnv(t)
	e.herdr.workspaces = []herdr.Workspace{{ID: "w1", Label: "a", Number: 1}}
	e.herdr.agents = []herdr.Agent{{Agent: "claude", PaneID: "w1:p1", WorkspaceID: "w1", Status: "idle", SessionID: "none"}}
	e.poll()

	if s := e.session("w1:p1"); s.Title != "" {
		t.Fatalf("Title = %q", s.Title)
	}
	if e.sum.count() != 0 {
		t.Fatal("Summarizer が呼ばれた")
	}

	// あとから会話ログができたら読み始める。
	e.write("none", humanLine("始めた"))
	e.poll()
	if s := e.session("w1:p1"); s.Prompt != "始めた" {
		t.Fatalf("Prompt = %q", s.Prompt)
	}
}

func TestPollHerdrDown(t *testing.T) {
	e := newEnv(t)
	e.herdr.workspaces = []herdr.Workspace{{ID: "w1", Label: "a", Number: 1}}
	e.herdr.agents = []herdr.Agent{{Agent: "claude", PaneID: "w1:p1", WorkspaceID: "w1", Status: "idle", SessionID: "s1"}}
	e.poll()
	first, firstAt, err := e.m.Snapshot()
	if err != nil {
		t.Fatalf("読めたのに err = %v", err)
	}

	e.herdr.err = errors.New("connection refused")
	e.clock = e.clock.Add(5 * time.Second)
	if err := e.m.Poll(context.Background()); err == nil {
		t.Fatal("err が nil")
	}
	ws, at, err := e.m.Snapshot()
	if len(ws) != len(first) || ws[0].Sessions[0].PaneID != "w1:p1" || !at.Equal(firstAt) {
		t.Fatalf("スナップショットが変わった: %+v %v", ws, at)
	}
	if err == nil || err.Error() != "connection refused" {
		t.Fatalf("Snapshot の err = %v", err)
	}

	e.herdr.err = nil
	e.poll()
	if _, _, err := e.m.Snapshot(); err != nil {
		t.Fatalf("読めるようになっても err = %v", err)
	}
}

func TestSummaryFlow(t *testing.T) {
	e := newEnv(t)
	e.herdr.workspaces = []herdr.Workspace{{ID: "w1", Label: "a", Number: 1}}
	e.herdr.agents = []herdr.Agent{{Agent: "claude", PaneID: "w1:p1", WorkspaceID: "w1", Status: "idle", SessionID: "s1"}}
	e.write("s1", humanLine("調べて"), assistantLine("調べました"))

	e.poll()
	if e.sum.count() != 1 {
		t.Fatalf("呼ばれた回数 = %d", e.sum.count())
	}
	if s := e.session("w1:p1"); s.Title != "見出し:調べて" || s.Now != "状況:調べて" {
		t.Fatalf("session = %+v", s)
	}
	if ent, ok := e.store.Get("s1"); !ok || ent.Revision != 2 {
		t.Fatalf("store = %+v %v", ent, ok)
	}
	if e.sum.calls[0].LastAssistant != "調べました" {
		t.Fatalf("Input = %+v", e.sum.calls[0])
	}

	e.poll()
	if e.sum.count() != 1 {
		t.Fatalf("増えていないのに呼ばれた: %d", e.sum.count())
	}

	e.write("s1", humanLine("次"))
	e.herdr.setStatus("w1:p1", "working")
	e.poll()
	if e.sum.count() != 1 || e.session("w1:p1").Title != "見出し:調べて" {
		t.Fatalf("作業中に呼ばれた: %d", e.sum.count())
	}

	e.herdr.setStatus("w1:p1", "idle")
	e.poll()
	if e.sum.count() != 2 {
		t.Fatalf("呼ばれた回数 = %d", e.sum.count())
	}
}

func TestSummaryFailureBackoff(t *testing.T) {
	e := newEnv(t)
	e.herdr.workspaces = []herdr.Workspace{{ID: "w1", Label: "a", Number: 1}}
	e.herdr.agents = []herdr.Agent{
		{Agent: "claude", PaneID: "w1:p1", WorkspaceID: "w1", Status: "idle", SessionID: "bad"},
		{Agent: "claude", PaneID: "w1:p2", WorkspaceID: "w1", Status: "idle", SessionID: "good"},
	}
	e.store.Put("bad", state.Entry{Title: "前回", Now: "前回の状況", Revision: 1})
	e.write("bad", humanLine("失敗する"), assistantLine("応答"))
	e.sum.fail = func(in summary.Input) bool { return in.FirstHuman == "失敗する" }

	badCalls := func() int {
		n := 0
		for _, c := range e.sum.calls {
			if c.FirstHuman == "失敗する" {
				n++
			}
		}
		return n
	}

	e.poll()
	if badCalls() != 1 || e.session("w1:p1").Title != "前回" {
		t.Fatalf("calls=%d title=%q", badCalls(), e.session("w1:p1").Title)
	}

	e.clock = e.clock.Add(30 * time.Second)
	e.write("good", humanLine("成功する"))
	e.poll()
	if badCalls() != 1 {
		t.Fatalf("30 秒後に再試行した: %d", badCalls())
	}
	if e.session("w1:p2").Title != "見出し:成功する" {
		t.Fatalf("ほかのセッションが要約されない: %+v", e.session("w1:p2"))
	}

	e.clock = e.clock.Add(31 * time.Second)
	e.poll()
	if badCalls() != 2 {
		t.Fatalf("61 秒後に再試行しない: %d", badCalls())
	}
}

func TestPollDoesNotDuplicateQueue(t *testing.T) {
	e := newEnv(t)
	e.herdr.workspaces = []herdr.Workspace{{ID: "w1", Label: "a", Number: 1}}
	e.herdr.agents = []herdr.Agent{{Agent: "claude", PaneID: "w1:p1", WorkspaceID: "w1", Status: "idle", SessionID: "s1"}}
	e.write("s1", humanLine("一度だけ"))
	for range 3 {
		if err := e.m.Poll(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	e.m.processQueued(context.Background())
	if e.sum.count() != 1 {
		t.Fatalf("呼ばれた回数 = %d", e.sum.count())
	}
}

func TestSummaryState(t *testing.T) {
	e := newEnv(t)
	e.herdr.workspaces = []herdr.Workspace{{ID: "w1", Label: "a", Number: 1}}
	e.herdr.agents = []herdr.Agent{
		{Agent: "claude", PaneID: "w1:nolog", WorkspaceID: "w1", Status: "idle", SessionID: "nolog"},
		{Agent: "claude", PaneID: "w1:cleared", WorkspaceID: "w1", Status: "idle", SessionID: "cleared"},
		{Agent: "claude", PaneID: "w1:working", WorkspaceID: "w1", Status: "working", SessionID: "working"},
		{Agent: "claude", PaneID: "w1:ok", WorkspaceID: "w1", Status: "idle", SessionID: "ok"},
		{Agent: "claude", PaneID: "w1:bad", WorkspaceID: "w1", Status: "idle", SessionID: "bad"},
	}
	e.write("cleared", `{"type":"user","message":{"content":"<command-name>/clear</command-name>"}}`)
	e.write("working", humanLine("作業中"))
	e.write("ok", humanLine("成功する"))
	e.write("bad", humanLine("失敗する"))
	e.sum.fail = func(in summary.Input) bool { return in.FirstHuman == "失敗する" }
	e.poll()

	want := map[string]SummaryState{
		"w1:nolog": SummaryEmpty, "w1:cleared": SummaryEmpty, "w1:working": SummaryPending,
		"w1:ok": SummaryReady, "w1:bad": SummaryFailed,
	}
	for pane, st := range want {
		if got := e.session(pane).SummaryState; got != st {
			t.Errorf("%s: SummaryState = %q, want %q", pane, got, st)
		}
	}

	// 次の Poll でも失敗中のまま（再試行を待つ間）
	e.clock = e.clock.Add(10 * time.Second)
	e.poll()
	if got := e.session("w1:bad").SummaryState; got != SummaryFailed {
		t.Errorf("再 Poll 後の bad: %q", got)
	}
}

func TestForgetFailureOfClosedSession(t *testing.T) {
	e := newEnv(t)
	e.herdr.workspaces = []herdr.Workspace{{ID: "w1", Label: "a", Number: 1}}
	e.herdr.agents = []herdr.Agent{{Agent: "claude", PaneID: "w1:p1", WorkspaceID: "w1", Status: "idle", SessionID: "bad"}}
	e.write("bad", humanLine("失敗する"), assistantLine("応答"))
	e.sum.fail = func(summary.Input) bool { return true }
	e.poll()
	if _, ok := e.m.failedAt["bad"]; !ok {
		t.Fatal("失敗が記録されていない")
	}

	e.herdr.agents = nil
	e.poll()
	if _, ok := e.m.failedAt["bad"]; ok {
		t.Fatal("閉じたセッションの失敗の記録が残った")
	}
}

// blockingSummarizer は release が閉じるまで返らず、同時に動いている数を数える。
type blockingSummarizer struct {
	mu       sync.Mutex
	inFlight int
	peak     int
	release  chan struct{}
}

func (b *blockingSummarizer) Summarize(ctx context.Context, in summary.Input) (summary.Result, error) {
	b.mu.Lock()
	b.inFlight++
	b.peak = max(b.peak, b.inFlight)
	b.mu.Unlock()
	select {
	case <-b.release:
	case <-ctx.Done():
	}
	b.mu.Lock()
	b.inFlight--
	b.mu.Unlock()
	return summary.Result{Title: "見出し", Now: "状況"}, nil
}

func (b *blockingSummarizer) peakCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.peak
}

func TestSummariesRunConcurrently(t *testing.T) {
	e := newEnv(t)
	e.herdr.workspaces = []herdr.Workspace{{ID: "w1", Label: "a", Number: 1}}
	for _, id := range []string{"s1", "s2", "s3"} {
		e.herdr.agents = append(e.herdr.agents, herdr.Agent{Agent: "claude", PaneID: "w1:" + id, WorkspaceID: "w1", Status: "idle", SessionID: id})
		e.write(id, humanLine("調べて"), assistantLine("調べました"))
	}
	b := &blockingSummarizer{release: make(chan struct{})}
	e.m.summarizer = b

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go e.m.Run(ctx, time.Hour)

	deadline := time.Now().Add(2 * time.Second)
	for b.peakCount() < summaryWorkers && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := b.peakCount(); got != summaryWorkers {
		t.Fatalf("同時に動いた要約 = %d、want %d", got, summaryWorkers)
	}
	close(b.release)

	// ワーカーが state.json を書き終える前に TempDir を消さないよう、3 件とも保存されるのを待つ。
	saved := func() bool {
		for _, id := range []string{"s1", "s2", "s3"} {
			if _, ok := e.store.Get(id); !ok {
				return false
			}
		}
		return true
	}
	for !saved() && time.Now().Before(deadline.Add(2*time.Second)) {
		time.Sleep(10 * time.Millisecond)
	}
	if !saved() {
		t.Fatal("3 件の要約が保存されなかった")
	}
}

func TestWaitForAnswerAfterHumanMessage(t *testing.T) {
	e := newEnv(t)
	e.herdr.workspaces = []herdr.Workspace{{ID: "w1", Label: "a", Number: 1}}
	// 発言の直後は、herdr が working に変わる前で、前の状態（idle）のまま見えることがある。
	e.herdr.agents = []herdr.Agent{{Agent: "claude", PaneID: "w1:p1", WorkspaceID: "w1", Status: "idle", SessionID: "s1"}}
	e.write("s1", humanLine("調べて"))
	e.clock = time.Date(2026, 11, 28, 9, 50, 5, 0, time.UTC) // 発言の 5 秒後

	e.poll()
	if e.sum.count() != 0 {
		t.Fatal("応答を待たずに要約した")
	}
	if s := e.session("w1:p1"); s.SummaryState != SummaryPending {
		t.Fatalf("SummaryState = %v", s.SummaryState)
	}

	// 応答が来ないまま待つ時間を過ぎたら（中断したときなど）、発言だけで要約する。
	e.clock = e.clock.Add(answerGrace)
	e.poll()
	if e.sum.count() != 1 {
		t.Fatalf("待つ時間を過ぎても要約しない: %d", e.sum.count())
	}
}

func TestSummarizeAnsweredMessageWithoutWaiting(t *testing.T) {
	e := newEnv(t)
	e.herdr.workspaces = []herdr.Workspace{{ID: "w1", Label: "a", Number: 1}}
	e.herdr.agents = []herdr.Agent{{Agent: "claude", PaneID: "w1:p1", WorkspaceID: "w1", Status: "done", SessionID: "s1"}}
	e.write("s1", humanLine("調べて"), assistantLine("調べました"))
	e.clock = time.Date(2026, 11, 28, 9, 50, 5, 0, time.UTC)

	e.poll()
	if e.sum.count() != 1 {
		t.Fatalf("応答があるのに要約しない: %d", e.sum.count())
	}
}
