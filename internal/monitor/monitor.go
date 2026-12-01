// Package monitor は herdr と会話ログを定期的に読み、ダッシュボードに出すスナップショットを作る。
package monitor

import (
	"context"
	"errors"
	"log"
	"sort"
	"sync"
	"time"

	"github.com/kyoshidajp/hitsujiban/internal/herdr"
	"github.com/kyoshidajp/hitsujiban/internal/state"
	"github.com/kyoshidajp/hitsujiban/internal/summary"
	"github.com/kyoshidajp/hitsujiban/internal/transcript"
)

const (
	herdrTimeout = 3 * time.Second
	retryAfter   = time.Minute
	queueSize    = 64
	// answerGrace は、最後の発言にまだ応答がないとき要約を待つ時間。
	// herdr は状態をペインの画面から判定するため、発言が会話ログに書かれてから working になるまでに遅れがある。
	// そのあいだは前の状態（idle や done）のまま見えるため、応答のない時点で要約を作らないよう待つ。
	// 待つ時間を過ぎても応答がなければ（中断したときなど）、発言だけで要約する。
	answerGrace = 30 * time.Second
	// summaryWorkers は同時に動かす要約の数。claude -p の子プロセスはこの数まで並ぶ。
	summaryWorkers = 2
)

// Status はダッシュボードに出す状態。
type Status string

const (
	StatusWait Status = "wait" // blocked（許可や質問の画面が出ている）
	StatusDone Status = "done" // done（作業が終わり、まだ見ていない）
	StatusWork Status = "work" // working
	StatusIdle Status = "idle" // idle
	StatusUnk  Status = "unk"  // unknown とそれ以外のすべて
)

// MapStatus は herdr の agent_status を表示の状態にする。
func MapStatus(herdrStatus string) Status {
	switch herdrStatus {
	case "blocked":
		return StatusWait
	case "done":
		return StatusDone
	case "working":
		return StatusWork
	case "idle":
		return StatusIdle
	default:
		return StatusUnk
	}
}

// NeedsSummary は見出しと状況を作り直すかを返す。
// Claude の応答が終わっていて、前回作ったあとに発言か応答が増えていれば作り直す。
func NeedsSummary(herdrStatus string, revision int, e state.Entry, has bool) bool {
	if herdrStatus == "working" || revision <= 0 {
		return false
	}
	return !has || revision > e.Revision
}

// SummaryState は見出しと状況の作成状態。
type SummaryState string

const (
	SummaryReady   SummaryState = "ready"   // 見出しがある
	SummaryPending SummaryState = "pending" // まだないが、応答が終われば作る
	SummaryEmpty   SummaryState = "empty"   // 人の発言がなく、作る材料がない
	SummaryFailed  SummaryState = "failed"  // 作ろうとして失敗し、再試行を待っている
)

// Session はダッシュボードに出すセッション 1 つ。
type Session struct {
	PaneID       string
	SessionID    string
	Status       Status
	SummaryState SummaryState
	LastActivity time.Time // ゼロ値なら不明
	Title, Now   string    // 一度も作っていなければ空
	Prompt       string
	PromptAt     time.Time
	PR           *transcript.PR
}

// Workspace はダッシュボードの列 1 つ。
type Workspace struct {
	ID       string
	Name     string
	Number   int
	Sessions []Session // herdr の agent 一覧の順
}

type job struct {
	sessionID string
	input     summary.Input
	revision  int
}

// Monitor は監視ループと要約のキューを持つ。
type Monitor struct {
	client      herdr.Client
	summarizer  summary.Summarizer
	store       *state.Store
	projectsDir string
	now         func() time.Time
	queue       chan job

	tails map[string]*transcript.Tail // Poll の中だけで使う

	mu        sync.Mutex
	snapshot  []Workspace
	updatedAt time.Time
	pollErr   error // 直近の Poll が herdr から読めなかったときのエラー。読めたら nil
	panes     map[string]bool
	queued    map[string]bool
	failedAt  map[string]time.Time
}

// New は Monitor を作る。
func New(c herdr.Client, s summary.Summarizer, st *state.Store, projectsDir string) *Monitor {
	return &Monitor{
		client:      c,
		summarizer:  s,
		store:       st,
		projectsDir: projectsDir,
		now:         time.Now,
		queue:       make(chan job, queueSize),
		tails:       map[string]*transcript.Tail{},
		panes:       map[string]bool{},
		queued:      map[string]bool{},
		failedAt:    map[string]time.Time{},
	}
}

// Poll は 1 回分の監視を行う。herdr から読めなければスナップショットを変えずに error を返し、
// その error を Snapshot で返す。
func (m *Monitor) Poll(ctx context.Context) error {
	workspaces, agents, err := m.readHerdr(ctx)
	if err != nil {
		m.mu.Lock()
		m.pollErr = err
		m.mu.Unlock()
		return err
	}

	byWS := map[string][]Session{}
	seen := map[string]bool{}
	panes := map[string]bool{}
	for _, a := range agents {
		if a.Agent != "claude" || a.SessionID == "" {
			continue
		}
		seen[a.SessionID] = true
		panes[a.PaneID] = true
		s := Session{PaneID: a.PaneID, SessionID: a.SessionID, Status: MapStatus(a.Status)}
		if e, ok := m.store.Get(a.SessionID); ok {
			s.Title, s.Now = e.Title, e.Now
		}
		revision := 0
		if tl := m.tail(a.SessionID); tl != nil {
			t := &tl.T
			s.LastActivity, s.Prompt, s.PromptAt, s.PR = t.LastActivity, t.Prompt(), t.LastHumanAt, t.PR
			revision = t.Revision()
			m.maybeEnqueue(a.Status, a.SessionID, t)
		}
		s.SummaryState = m.summaryState(s.Title, a.SessionID, revision)
		byWS[a.WorkspaceID] = append(byWS[a.WorkspaceID], s)
	}
	for id := range m.tails {
		if !seen[id] {
			delete(m.tails, id)
		}
	}
	m.mu.Lock()
	for id := range m.failedAt {
		if !seen[id] {
			delete(m.failedAt, id)
		}
	}
	m.mu.Unlock()

	sort.SliceStable(workspaces, func(i, j int) bool { return workspaces[i].Number < workspaces[j].Number })
	snap := make([]Workspace, 0, len(workspaces))
	for _, w := range workspaces {
		if ss := byWS[w.ID]; len(ss) > 0 {
			snap = append(snap, Workspace{ID: w.ID, Name: w.Label, Number: w.Number, Sessions: ss})
		}
	}

	m.mu.Lock()
	m.snapshot, m.updatedAt, m.panes, m.pollErr = snap, m.now(), panes, nil
	m.mu.Unlock()
	return nil
}

func (m *Monitor) readHerdr(ctx context.Context) ([]herdr.Workspace, []herdr.Agent, error) {
	hctx, cancel := context.WithTimeout(ctx, herdrTimeout)
	defer cancel()
	workspaces, err := m.client.Workspaces(hctx)
	if err != nil {
		return nil, nil, err
	}
	agents, err := m.client.Agents(hctx)
	if err != nil {
		return nil, nil, err
	}
	return workspaces, agents, nil
}

func (m *Monitor) summaryState(title, sessionID string, revision int) SummaryState {
	if title != "" {
		return SummaryReady
	}
	if revision == 0 {
		return SummaryEmpty
	}
	m.mu.Lock()
	_, failed := m.failedAt[sessionID]
	m.mu.Unlock()
	if failed {
		return SummaryFailed
	}
	return SummaryPending
}

// tail は会話ログを読み進めた Tail を返す。会話ログがまだなければ nil。
func (m *Monitor) tail(sessionID string) *transcript.Tail {
	tl := m.tails[sessionID]
	if tl == nil {
		path, err := transcript.Find(m.projectsDir, sessionID)
		if err != nil {
			if !errors.Is(err, transcript.ErrNotFound) {
				log.Printf("会話ログを探せません（%s）: %v", sessionID, err)
			}
			return nil
		}
		tl = &transcript.Tail{Path: path}
		m.tails[sessionID] = tl
	}
	if err := tl.Update(); err != nil {
		log.Printf("会話ログを読めません（%s）: %v", tl.Path, err)
	}
	return tl
}

func (m *Monitor) maybeEnqueue(herdrStatus, sessionID string, t *transcript.Transcript) {
	e, has := m.store.Get(sessionID)
	if !NeedsSummary(herdrStatus, t.Revision(), e, has) {
		return
	}
	if t.HumanCount > 0 && t.LastAssistant == "" && m.now().Sub(t.LastHumanAt) < answerGrace {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.queued[sessionID] {
		return
	}
	if at, ok := m.failedAt[sessionID]; ok && m.now().Sub(at) < retryAfter {
		return
	}
	j := job{
		sessionID: sessionID,
		input: summary.Input{
			FirstHuman:    t.FirstHuman,
			RecentHuman:   append([]string(nil), t.RecentHuman...),
			LastAssistant: t.LastAssistant,
		},
		revision: t.Revision(),
	}
	select {
	case m.queue <- j:
		m.queued[sessionID] = true
	default:
		// キューが満杯なら次の Poll に回す。
	}
}

func (m *Monitor) process(ctx context.Context, j job) {
	r, err := m.summarizer.Summarize(ctx, j.input)
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.queued, j.sessionID)
	if err != nil {
		log.Printf("要約に失敗しました（%s）: %v", j.sessionID, err)
		m.failedAt[j.sessionID] = m.now()
		m.updateSnapshot(j.sessionID, func(s *Session) {
			if s.Title == "" {
				s.SummaryState = SummaryFailed
			}
		})
		return
	}
	delete(m.failedAt, j.sessionID)
	if err := m.store.Put(j.sessionID, state.Entry{Title: r.Title, Now: r.Now, Revision: j.revision, UpdatedAt: m.now()}); err != nil {
		log.Printf("要約を保存できません（%s）: %v", j.sessionID, err)
	}
	m.updateSnapshot(j.sessionID, func(s *Session) {
		s.Title, s.Now, s.SummaryState = r.Title, r.Now, SummaryReady
	})
}

// updateSnapshot はスナップショットのうち、そのセッションの項目を書き換える。m.mu を持って呼ぶ。
func (m *Monitor) updateSnapshot(sessionID string, f func(*Session)) {
	for wi := range m.snapshot {
		for si := range m.snapshot[wi].Sessions {
			if s := &m.snapshot[wi].Sessions[si]; s.SessionID == sessionID {
				f(s)
			}
		}
	}
}

// processQueued はキューにある分を同期的に処理する（テスト用）。
func (m *Monitor) processQueued(ctx context.Context) {
	for {
		select {
		case j := <-m.queue:
			m.process(ctx, j)
		default:
			return
		}
	}
}

// Run は interval ごとの Poll と、summaryWorkers 個の要約のワーカーを ctx が終わるまで動かす。
// 同じセッションの要約は queued で 1 件に絞るため、並行して動くのは別のセッションの要約だけになる。
func (m *Monitor) Run(ctx context.Context, interval time.Duration) {
	for range summaryWorkers {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case j := <-m.queue:
					m.process(ctx, j)
				}
			}
		}()
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if err := m.Poll(ctx); err != nil && ctx.Err() == nil {
			log.Printf("herdr から読めません: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Snapshot は直近のスナップショットと、最後に Poll が成功した時刻と、
// 直近の Poll が herdr から読めなかったときのエラーを返す。
func (m *Monitor) Snapshot() ([]Workspace, time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Workspace, len(m.snapshot))
	for i, w := range m.snapshot {
		w.Sessions = append([]Session(nil), w.Sessions...)
		out[i] = w
	}
	return out, m.updatedAt, m.pollErr
}

// HasPane は直近のスナップショットにそのペインがあるかを返す。
func (m *Monitor) HasPane(paneID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.panes[paneID]
}
