// Package server はダッシュボードの画面と API を返す。
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"path"
	"time"

	"github.com/kyoshidajp/hitsujiban/internal/monitor"
	"github.com/kyoshidajp/hitsujiban/web"
)

// paneTimeout はペインへの移動と、ペインを閉じる操作を待つ時間。
const paneTimeout = 3 * time.Second

// Source はスナップショットを返すもの（monitor.Monitor）。
type Source interface {
	Snapshot() ([]monitor.Workspace, time.Time, error)
	HasPane(paneID string) bool
}

// FocusFunc は herdr でペインに移動する。
type FocusFunc func(ctx context.Context, paneID string) error

// CloseFunc は herdr でペインを閉じる。
type CloseFunc func(ctx context.Context, paneID string) error

type prJSON struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

type sessionJSON struct {
	PaneID       string     `json:"pane_id"`
	Status       string     `json:"status"`
	SummaryState string     `json:"summary_state"`
	LastActivity *time.Time `json:"last_activity"`
	Title        string     `json:"title"`
	Now          string     `json:"now"`
	Prompt       string     `json:"prompt"`
	PromptAt     *time.Time `json:"prompt_at"`
	PR           *prJSON    `json:"pr"`
}

type workspaceJSON struct {
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	Sessions []sessionJSON `json:"sessions"`
}

type sessionsJSON struct {
	UpdatedAt  *time.Time      `json:"updated_at"`
	HerdrError *string         `json:"herdr_error"` // 直近に herdr から読めなかったときの理由。読めていれば null
	Workspaces []workspaceJSON `json:"workspaces"`
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// New はダッシュボードの handler を返す。port は Host と Origin の確認に使う。
func New(src Source, focus FocusFunc, closePane CloseFunc, port int) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sessions", func(w http.ResponseWriter, r *http.Request) {
		ws, at, pollErr := src.Snapshot()
		body := sessionsJSON{UpdatedAt: timePtr(at), Workspaces: make([]workspaceJSON, 0, len(ws))}
		if pollErr != nil {
			msg := pollErr.Error()
			body.HerdrError = &msg
		}
		for _, wsp := range ws {
			wj := workspaceJSON{ID: wsp.ID, Name: wsp.Name, Sessions: make([]sessionJSON, 0, len(wsp.Sessions))}
			for _, s := range wsp.Sessions {
				sj := sessionJSON{
					PaneID: s.PaneID, Status: string(s.Status), SummaryState: string(s.SummaryState), LastActivity: timePtr(s.LastActivity),
					Title: s.Title, Now: s.Now, Prompt: s.Prompt, PromptAt: timePtr(s.PromptAt),
				}
				if s.PR != nil {
					sj.PR = &prJSON{Label: fmt.Sprintf("%s#%d", path.Base(s.PR.Repository), s.PR.Number), URL: s.PR.URL}
				}
				wj.Sessions = append(wj.Sessions, sj)
			}
			body.Workspaces = append(body.Workspaces, wj)
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(body)
	})
	// paneAction は直近のスナップショットにあるペインにだけ do を実行する。
	// スナップショットにないペインは Claude Code のセッションかどうかわからないので、触らない。
	paneAction := func(name string, do func(ctx context.Context, paneID string) error) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			pane := r.PathValue("pane")
			if !src.HasPane(pane) {
				http.Error(w, "unknown pane", http.StatusNotFound)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), paneTimeout)
			defer cancel()
			if err := do(ctx, pane); err != nil {
				log.Printf("%s（%s）: %v", name, pane, err)
				http.Error(w, "herdr failed", http.StatusBadGateway)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}
	}
	mux.HandleFunc("POST /api/sessions/{pane}/focus", paneAction("ペインに移動できません", focus))
	mux.HandleFunc("POST /api/sessions/{pane}/close", paneAction("ペインを閉じられません", closePane))
	mux.Handle("GET /", http.FileServerFS(web.FS))

	hosts := map[string]bool{fmt.Sprintf("127.0.0.1:%d", port): true, fmt.Sprintf("localhost:%d", port): true}
	origins := map[string]bool{}
	for h := range hosts {
		origins["http://"+h] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// DNS rebinding で別の名前から読まれないよう、Host を確かめる。
		if !hosts[r.Host] {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		// ほかのサイトからペインを動かしたり閉じたりされないよう、POST は自分の Origin だけを受け付ける。
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !origins[r.Header.Get("Origin")] {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
