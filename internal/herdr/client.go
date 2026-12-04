// Package herdr は herdr のソケット API を呼び出す。
package herdr

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync/atomic"
)

// Workspace は herdr の workspace 1 つを表す。
type Workspace struct {
	ID     string `json:"workspace_id"`
	Label  string `json:"label"`
	Number int    `json:"number"`
}

// Agent は herdr が検出したペインのエージェント 1 つを表す。
type Agent struct {
	Agent       string // "claude" など
	PaneID      string // "w2E:p5"
	WorkspaceID string
	Status      string // herdr の agent_status をそのまま入れる
	SessionID   string // agent_session.value。agent_session がなければ ""
}

// Client は hitsujiban が使う herdr の操作。
type Client interface {
	Workspaces(ctx context.Context) ([]Workspace, error)
	Agents(ctx context.Context) ([]Agent, error)
	Focus(ctx context.Context, paneID string) error
}

// SocketClient は Unix ソケットで herdr とやり取りする Client。
type SocketClient struct {
	path string
	seq  atomic.Uint64
}

// NewSocketClient は socketPath の herdr につなぐ Client を返す。
func NewSocketClient(socketPath string) *SocketClient {
	return &SocketClient{path: socketPath}
}

type request struct {
	ID     string `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params"`
}

type response struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// call は 1 回つないで 1 行の要求を送り、1 行の応答の result を返す。
func (c *SocketClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.path)
	if err != nil {
		return nil, fmt.Errorf("herdr に接続できません: %w", err)
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}

	req, err := json.Marshal(request{
		ID:     fmt.Sprintf("hitsujiban-%d", c.seq.Add(1)),
		Method: method,
		Params: params,
	})
	if err != nil {
		return nil, err
	}
	if _, err := conn.Write(append(req, '\n')); err != nil {
		return nil, fmt.Errorf("herdr への送信に失敗しました: %w", err)
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return nil, fmt.Errorf("herdr の応答を読めません: %w", err)
	}
	var res response
	if err := json.Unmarshal(line, &res); err != nil {
		return nil, fmt.Errorf("herdr の応答を解釈できません: %w", err)
	}
	if res.Error != nil {
		return nil, fmt.Errorf("herdr %s: %s: %s", method, res.Error.Code, res.Error.Message)
	}
	return res.Result, nil
}

// Workspaces は workspace の一覧を返す。
func (c *SocketClient) Workspaces(ctx context.Context) ([]Workspace, error) {
	raw, err := c.call(ctx, "workspace.list", struct{}{})
	if err != nil {
		return nil, err
	}
	var r struct {
		Workspaces []Workspace `json:"workspaces"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	return r.Workspaces, nil
}

// Agents はエージェントの一覧を herdr の並び順で返す。
func (c *SocketClient) Agents(ctx context.Context) ([]Agent, error) {
	raw, err := c.call(ctx, "agent.list", struct{}{})
	if err != nil {
		return nil, err
	}
	var r struct {
		Agents []struct {
			Agent        string `json:"agent"`
			PaneID       string `json:"pane_id"`
			WorkspaceID  string `json:"workspace_id"`
			AgentStatus  string `json:"agent_status"`
			AgentSession *struct {
				Value string `json:"value"`
			} `json:"agent_session"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	agents := make([]Agent, 0, len(r.Agents))
	for _, a := range r.Agents {
		ag := Agent{Agent: a.Agent, PaneID: a.PaneID, WorkspaceID: a.WorkspaceID, Status: a.AgentStatus}
		if a.AgentSession != nil {
			ag.SessionID = a.AgentSession.Value
		}
		agents = append(agents, ag)
	}
	return agents, nil
}

// Focus は herdr でそのペインに移動する。
func (c *SocketClient) Focus(ctx context.Context, paneID string) error {
	_, err := c.call(ctx, "agent.focus", map[string]string{"target": paneID})
	return err
}

// ClosePane はペインを閉じる。ペインで動いている Claude Code も一緒に終わる。
func (c *SocketClient) ClosePane(ctx context.Context, paneID string) error {
	_, err := c.call(ctx, "pane.close", map[string]string{"pane_id": paneID})
	return err
}
