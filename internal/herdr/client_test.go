package herdr

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeServer は 1 接続ごとに 1 行の要求を受け取り、決めた 1 行を返す。
type fakeServer struct {
	path     string
	response string
	requests chan map[string]any
}

func newFakeServer(t *testing.T, response string) *fakeServer {
	t.Helper()
	// macOS ではソケットのパスが 104 バイトまでのため、短いパスを使う。
	dir, err := os.MkdirTemp("", "hb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	s := &fakeServer{path: filepath.Join(dir, "s.sock"), response: response, requests: make(chan map[string]any, 10)}
	ln, err := net.Listen("unix", s.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			line, err := bufio.NewReader(conn).ReadBytes('\n')
			if err == nil {
				var req map[string]any
				if json.Unmarshal(line, &req) == nil {
					s.requests <- req
				}
				conn.Write([]byte(s.response + "\n"))
			}
			conn.Close()
		}
	}()
	return s
}

func (s *fakeServer) lastRequest(t *testing.T) map[string]any {
	t.Helper()
	select {
	case r := <-s.requests:
		return r
	case <-time.After(time.Second):
		t.Fatal("要求を受け取っていない")
		return nil
	}
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	t.Cleanup(cancel)
	return c
}

func TestAgents(t *testing.T) {
	s := newFakeServer(t, `{"id":"x","result":{"type":"agent_list","agents":[`+
		`{"agent":"claude","pane_id":"w2E:p5","workspace_id":"w2E","agent_status":"blocked",`+
		`"agent_session":{"agent":"claude","kind":"id","value":"51d5"}},`+
		`{"agent":"codex","pane_id":"w2E:p6","workspace_id":"w2E","agent_status":"idle"}]}}`)
	c := NewSocketClient(s.path)

	got, err := c.Agents(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	want := Agent{Agent: "claude", PaneID: "w2E:p5", WorkspaceID: "w2E", Status: "blocked", SessionID: "51d5"}
	if len(got) != 2 || got[0] != want {
		t.Fatalf("got %+v", got)
	}
	if got[1].SessionID != "" || got[1].Agent != "codex" {
		t.Fatalf("got[1] = %+v", got[1])
	}
	if m := s.lastRequest(t)["method"]; m != "agent.list" {
		t.Fatalf("method = %v", m)
	}
}

func TestWorkspaces(t *testing.T) {
	s := newFakeServer(t, `{"id":"x","result":{"type":"workspace_list","workspaces":[`+
		`{"workspace_id":"w2M","label":"GAS移行","number":2,"pane_count":2}]}}`)
	c := NewSocketClient(s.path)

	got, err := c.Workspaces(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != (Workspace{ID: "w2M", Label: "GAS移行", Number: 2}) {
		t.Fatalf("got %+v", got)
	}
	if m := s.lastRequest(t)["method"]; m != "workspace.list" {
		t.Fatalf("method = %v", m)
	}
}

func TestFocusSendsTarget(t *testing.T) {
	s := newFakeServer(t, `{"id":"x","result":{"type":"ok"}}`)
	c := NewSocketClient(s.path)

	if err := c.Focus(ctx(t), "w2E:p5"); err != nil {
		t.Fatal(err)
	}
	req := s.lastRequest(t)
	if req["method"] != "agent.focus" {
		t.Fatalf("method = %v", req["method"])
	}
	params, _ := req["params"].(map[string]any)
	if params["target"] != "w2E:p5" {
		t.Fatalf("params = %v", req["params"])
	}
}

func TestClosePaneSendsPaneID(t *testing.T) {
	s := newFakeServer(t, `{"id":"x","result":{"type":"ok"}}`)
	c := NewSocketClient(s.path)

	if err := c.ClosePane(ctx(t), "w2E:p5"); err != nil {
		t.Fatal(err)
	}
	req := s.lastRequest(t)
	if req["method"] != "pane.close" {
		t.Fatalf("method = %v", req["method"])
	}
	params, _ := req["params"].(map[string]any)
	if params["pane_id"] != "w2E:p5" {
		t.Fatalf("params = %v", req["params"])
	}
}

func TestErrorResponse(t *testing.T) {
	s := newFakeServer(t, `{"id":"x","error":{"code":"not_found","message":"no pane"}}`)
	c := NewSocketClient(s.path)

	err := c.Focus(ctx(t), "w9:p9")
	if err == nil || !strings.Contains(err.Error(), "not_found") || !strings.Contains(err.Error(), "no pane") {
		t.Fatalf("err = %v", err)
	}
}

func TestSocketMissing(t *testing.T) {
	c := NewSocketClient("/nonexistent/hitsujiban.sock")
	if _, err := c.Agents(ctx(t)); err == nil {
		t.Fatal("err が nil")
	}
}
