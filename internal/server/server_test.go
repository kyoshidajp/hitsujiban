package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kyoshidajp/hitsujiban/internal/monitor"
	"github.com/kyoshidajp/hitsujiban/internal/transcript"
)

const port = 7465

type fakeSource struct {
	ws    []monitor.Workspace
	at    time.Time
	err   error
	panes map[string]bool
}

func (f *fakeSource) Snapshot() ([]monitor.Workspace, time.Time, error) { return f.ws, f.at, f.err }
func (f *fakeSource) HasPane(p string) bool                             { return f.panes[p] }

type focusRecorder struct {
	called []string
	err    error
}

func (r *focusRecorder) focus(_ context.Context, pane string) error {
	r.called = append(r.called, pane)
	return r.err
}

func sampleSource() *fakeSource {
	return &fakeSource{
		at: time.Date(2026, 11, 28, 10, 59, 0, 0, time.UTC),
		ws: []monitor.Workspace{{ID: "w2P", Name: "Embulk遅い", Number: 8, Sessions: []monitor.Session{
			{PaneID: "w2P:p1", SessionID: "s1", Status: monitor.StatusWait, LastActivity: time.Date(2026, 11, 28, 10, 57, 0, 0, time.UTC),
				Title: "Embulk転送の遅延原因を調査", Now: "見つけました", Prompt: "特定して", PromptAt: time.Date(2026, 11, 28, 10, 43, 0, 0, time.UTC),
				PR: &transcript.PR{Number: 645, URL: "https://github.com/example/web-app/pull/645", Repository: "example/web-app"}},
			{PaneID: "w2P:p2", SessionID: "s2", Status: monitor.StatusWork, SummaryState: monitor.SummaryEmpty},
		}}},
		panes: map[string]bool{"w2P:p1": true, "w2P:p2": true},
	}
}

func do(h http.Handler, method, path, host, origin string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Host = host
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestSessionsJSON(t *testing.T) {
	h := New(sampleSource(), (&focusRecorder{}).focus, (&focusRecorder{}).focus, port)
	rec := do(h, "GET", "/api/sessions", "127.0.0.1:7465", "")
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("code=%d type=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	var body struct {
		UpdatedAt  *time.Time `json:"updated_at"`
		Workspaces []struct {
			ID       string           `json:"id"`
			Name     string           `json:"name"`
			Sessions []map[string]any `json:"sessions"`
		} `json:"workspaces"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.UpdatedAt == nil || len(body.Workspaces) != 1 || body.Workspaces[0].Name != "Embulk遅い" {
		t.Fatalf("body = %s", rec.Body)
	}
	s1, s2 := body.Workspaces[0].Sessions[0], body.Workspaces[0].Sessions[1]
	pr, _ := s1["pr"].(map[string]any)
	if s1["pane_id"] != "w2P:p1" || s1["status"] != "wait" || pr["label"] != "web-app#645" || pr["url"] != "https://github.com/example/web-app/pull/645" {
		t.Fatalf("s1 = %v", s1)
	}
	if s1["prompt_at"] == nil || s1["last_activity"] == nil || s1["title"] != "Embulk転送の遅延原因を調査" {
		t.Fatalf("s1 = %v", s1)
	}
	for _, k := range []string{"last_activity", "prompt_at", "pr"} {
		if v, ok := s2[k]; !ok || v != nil {
			t.Errorf("s2[%q] = %v（null のはず）", k, v)
		}
	}
	if s2["summary_state"] != "empty" {
		t.Errorf("s2.summary_state = %v", s2["summary_state"])
	}
	if s2["title"] != "" || s2["now"] != "" || s2["prompt"] != "" {
		t.Errorf("s2 = %v", s2)
	}
}

func TestSessionsBeforeFirstPoll(t *testing.T) {
	h := New(&fakeSource{}, (&focusRecorder{}).focus, (&focusRecorder{}).focus, port)
	rec := do(h, "GET", "/api/sessions", "localhost:7465", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"updated_at":null`) || !strings.Contains(rec.Body.String(), `"workspaces":[]`) {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body)
	}
}

func TestSessionsHerdrError(t *testing.T) {
	src := sampleSource()
	h := New(src, (&focusRecorder{}).focus, (&focusRecorder{}).focus, port)
	if rec := do(h, "GET", "/api/sessions", "localhost:7465", ""); !strings.Contains(rec.Body.String(), `"herdr_error":null`) {
		t.Fatalf("読めているのに herdr_error がある: %s", rec.Body)
	}
	src.err = errors.New("herdr に接続できません")
	rec := do(h, "GET", "/api/sessions", "localhost:7465", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"herdr_error":"herdr に接続できません"`) || !strings.Contains(rec.Body.String(), `"w2P:p1"`) {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body)
	}
}

func TestFocus(t *testing.T) {
	r := &focusRecorder{}
	h := New(sampleSource(), r.focus, (&focusRecorder{}).focus, port)
	rec := do(h, "POST", "/api/sessions/w2P:p1/focus", "127.0.0.1:7465", "http://127.0.0.1:7465")
	if rec.Code != http.StatusNoContent || len(r.called) != 1 || r.called[0] != "w2P:p1" {
		t.Fatalf("code=%d called=%v", rec.Code, r.called)
	}
}

func TestFocusUnknownPane(t *testing.T) {
	r := &focusRecorder{}
	h := New(sampleSource(), r.focus, (&focusRecorder{}).focus, port)
	rec := do(h, "POST", "/api/sessions/w9:p9/focus", "127.0.0.1:7465", "http://127.0.0.1:7465")
	if rec.Code != http.StatusNotFound || len(r.called) != 0 {
		t.Fatalf("code=%d called=%v", rec.Code, r.called)
	}
}

func TestFocusError(t *testing.T) {
	r := &focusRecorder{err: errors.New("herdr down")}
	h := New(sampleSource(), r.focus, (&focusRecorder{}).focus, port)
	rec := do(h, "POST", "/api/sessions/w2P:p1/focus", "localhost:7465", "http://localhost:7465")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("code=%d", rec.Code)
	}
}

func TestFocusRejectsForeignOrigin(t *testing.T) {
	r := &focusRecorder{}
	h := New(sampleSource(), r.focus, (&focusRecorder{}).focus, port)
	for _, origin := range []string{"https://evil.example", "", "http://127.0.0.1:9999"} {
		rec := do(h, "POST", "/api/sessions/w2P:p1/focus", "127.0.0.1:7465", origin)
		if rec.Code != http.StatusForbidden {
			t.Errorf("origin=%q code=%d", origin, rec.Code)
		}
	}
	if len(r.called) != 0 {
		t.Fatalf("focus が呼ばれた: %v", r.called)
	}
}

func TestClose(t *testing.T) {
	r := &focusRecorder{}
	h := New(sampleSource(), (&focusRecorder{}).focus, r.focus, port)
	rec := do(h, "POST", "/api/sessions/w2P:p2/close", "127.0.0.1:7465", "http://127.0.0.1:7465")
	if rec.Code != http.StatusNoContent || len(r.called) != 1 || r.called[0] != "w2P:p2" {
		t.Fatalf("code=%d called=%v", rec.Code, r.called)
	}
}

// 直近のスナップショットにないペインは、Claude Code のセッションかどうかわからないので閉じない。
func TestCloseUnknownPane(t *testing.T) {
	r := &focusRecorder{}
	h := New(sampleSource(), (&focusRecorder{}).focus, r.focus, port)
	rec := do(h, "POST", "/api/sessions/w9:p9/close", "127.0.0.1:7465", "http://127.0.0.1:7465")
	if rec.Code != http.StatusNotFound || len(r.called) != 0 {
		t.Fatalf("code=%d called=%v", rec.Code, r.called)
	}
}

func TestCloseError(t *testing.T) {
	r := &focusRecorder{err: errors.New("herdr down")}
	h := New(sampleSource(), (&focusRecorder{}).focus, r.focus, port)
	rec := do(h, "POST", "/api/sessions/w2P:p1/close", "127.0.0.1:7465", "http://127.0.0.1:7465")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("code=%d", rec.Code)
	}
}

func TestCloseRejectsForeignOrigin(t *testing.T) {
	r := &focusRecorder{}
	h := New(sampleSource(), (&focusRecorder{}).focus, r.focus, port)
	for _, origin := range []string{"https://evil.example", "", "http://127.0.0.1:9999"} {
		rec := do(h, "POST", "/api/sessions/w2P:p1/close", "127.0.0.1:7465", origin)
		if rec.Code != http.StatusForbidden {
			t.Errorf("origin=%q code=%d", origin, rec.Code)
		}
	}
	if len(r.called) != 0 {
		t.Fatalf("close が呼ばれた: %v", r.called)
	}
}

func TestRejectsForeignHost(t *testing.T) {
	h := New(sampleSource(), (&focusRecorder{}).focus, (&focusRecorder{}).focus, port)
	for _, host := range []string{"evil.example:7465", "127.0.0.1:9999"} {
		if rec := do(h, "GET", "/api/sessions", host, ""); rec.Code != http.StatusForbidden {
			t.Errorf("host=%q code=%d", host, rec.Code)
		}
	}
}

func TestServesIndex(t *testing.T) {
	h := New(sampleSource(), (&focusRecorder{}).focus, (&focusRecorder{}).focus, port)
	rec := do(h, "GET", "/", "127.0.0.1:7465", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "<title>") {
		t.Fatalf("code=%d body=%.100s", rec.Code, rec.Body)
	}
}

func TestServesFavicon(t *testing.T) {
	h := New(sampleSource(), (&focusRecorder{}).focus, (&focusRecorder{}).focus, port)
	rec := do(h, "GET", "/favicon.svg", "127.0.0.1:7465", "")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("code=%d type=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
}
