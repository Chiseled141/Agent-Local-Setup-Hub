// Package supervision controls one operator-selected Codex CLI thread over
// its existing local app-server socket.
package supervision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"path/filepath"
	"strings"
	"time"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type command struct {
	ThreadID string `json:"thread_id,omitempty" jsonschema:"student thread ID returned by observe; required for actions on a desktop-selected student"`
	Action   string `json:"action" jsonschema:"observe, steer, interrupt, or prompt"`
	TurnID   string `json:"turn_id,omitempty" jsonschema:"observed active turn ID required for steer and interrupt"`
	Text     string `json:"text,omitempty" jsonschema:"instruction for steer or prompt"`
}

type item struct {
	Type   string `json:"type"`
	Text   string `json:"text,omitempty"`
	Status string `json:"status,omitempty"`
}

type turn struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Items  []item `json:"items,omitempty"`
}

type observation struct {
	ThreadID string `json:"thread_id"`
	Status   string `json:"status"`
	Latest   *turn  `json:"latest_turn,omitempty"`
}

type connection struct {
	*websocket.Conn
	seq int
}

func (c *connection) call(method string, params any, out any) error {
	c.seq++
	if err := c.WriteJSON(map[string]any{"id": c.seq, "method": method, "params": params}); err != nil {
		return err
	}
	for {
		var reply struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := c.ReadJSON(&reply); err != nil {
			return fmt.Errorf("%s: %w", method, err)
		}
		if reply.Method != "" || string(reply.ID) != fmt.Sprint(c.seq) {
			continue
		}
		if reply.Error != nil {
			return fmt.Errorf("%s: %s", method, reply.Error.Message)
		}
		if out != nil {
			return json.Unmarshal(reply.Result, out)
		}
		return nil
	}
}

func (c *connection) observe(id string) (observation, error) {
	var result struct {
		Thread struct {
			ID     string `json:"id"`
			Status struct {
				Type string `json:"type"`
			} `json:"status"`
		} `json:"thread"`
	}
	if err := c.call("thread/read", map[string]any{"threadId": id, "includeTurns": false}, &result); err != nil {
		return observation{}, err
	}
	t := result.Thread
	if t.ID != id {
		return observation{}, errors.New("student returned a different thread")
	}
	obs := observation{ThreadID: id, Status: t.Status.Type}
	var page struct {
		Data []turn `json:"data"`
	}
	err := c.call("thread/turns/list", map[string]any{"threadId": id, "limit": 1, "sortDirection": "desc", "itemsView": "full"}, &page)
	if err != nil {
		// A new CLI thread has no turn history until the first prompt.
		if strings.Contains(err.Error(), "not materialized yet") || strings.Contains(err.Error(), "list_turns is not supported yet") {
			return obs, nil
		}
		return observation{}, err
	}
	if len(page.Data) > 0 {
		last := page.Data[0]
		visible := make([]item, 0)
		for _, it := range last.Items {
			switch it.Type {
			case "agentMessage":
				r := []rune(it.Text)
				if len(r) > 4096 {
					it.Text = "…" + string(r[len(r)-4096:])
				}
			case "commandExecution", "fileChange", "mcpToolCall":
				it.Text = ""
			default:
				continue
			}
			visible = append(visible, it)
		}
		last.Items = visible[max(0, len(visible)-12):]
		obs.Latest = &last
	}
	return obs, nil
}

func connect(ctx context.Context, socket string) (*connection, func(), error) {
	timeout := 15 * time.Second
	dialer := websocket.Dialer{HandshakeTimeout: timeout, NetDialContext: platform.LocalSocketDialer(socket)}
	ws, _, err := dialer.DialContext(ctx, "ws://localhost/", nil)
	if err != nil {
		return nil, nil, fmt.Errorf("connect to Codex: %w", err)
	}
	stop := context.AfterFunc(ctx, func() { _ = ws.Close() })
	closeConn := func() { stop(); _ = ws.Close() }
	deadline := time.Now().Add(timeout)
	ws.SetReadLimit(32 << 20)
	ws.SetReadDeadline(deadline)
	ws.SetWriteDeadline(deadline)
	c := &connection{Conn: ws}
	if err := c.call("initialize", map[string]any{"clientInfo": map[string]string{"name": "amb_supervisor", "version": "1"}}, nil); err != nil {
		closeConn()
		return nil, nil, err
	}
	if err := ws.WriteJSON(map[string]string{"method": "initialized"}); err != nil {
		closeConn()
		return nil, nil, err
	}
	return c, closeConn, nil
}

func execute(ctx context.Context, socket, thread string, cmd command) (any, error) {
	c, closeConn, err := connect(ctx, socket)
	if err != nil {
		return nil, err
	}
	defer closeConn()
	obs, err := c.observe(thread)
	if err != nil {
		return nil, err
	}
	if cmd.Action == "observe" {
		return obs, nil
	}
	params := map[string]any{"threadId": thread}
	var method string
	switch cmd.Action {
	case "interrupt", "steer":
		if cmd.TurnID == "" || obs.Latest == nil || obs.Latest.ID != cmd.TurnID || obs.Latest.Status != "inProgress" {
			return nil, errors.New("observe the student and supply its current active turn ID")
		}
		if cmd.Action == "interrupt" {
			method = "turn/interrupt"
			params["turnId"] = cmd.TurnID
		} else {
			method = "turn/steer"
			params["expectedTurnId"] = cmd.TurnID
		}
	case "prompt":
		if obs.Status != "idle" {
			return nil, fmt.Errorf("student is %s; observe until idle before sending a new prompt", obs.Status)
		}
		method = "turn/start"
	default:
		return nil, errors.New("choose observe, steer, interrupt, or prompt")
	}
	if cmd.Action != "interrupt" {
		if strings.TrimSpace(cmd.Text) == "" || len(cmd.Text) > 64*1024 {
			return nil, errors.New("provide a prompt of 1 to 65536 bytes")
		}
		params["input"] = []map[string]string{{"type": "text", "text": cmd.Text}}
	}
	var receipt struct {
		TurnID string `json:"turnId"`
		Turn   turn   `json:"turn"`
	}
	if err := c.call(method, params, &receipt); err != nil {
		return nil, err
	}
	id := cmd.TurnID
	if receipt.TurnID != "" {
		id = receipt.TurnID
	}
	if receipt.Turn.ID != "" {
		id = receipt.Turn.ID
	}
	return map[string]string{"accepted": cmd.Action, "thread_id": thread, "turn_id": id}, nil
}

// Register pins a mentor server to the explicit command-line target.
func Register(srv *mcp.Server, socket, thread string) error {
	if !filepath.IsAbs(socket) {
		return errors.New("--student-socket requires an absolute local Codex socket path")
	}
	id, err := uuid.Parse(thread)
	if err != nil {
		return errors.New("--student-thread requires the Codex thread UUID")
	}
	registerTool(srv, func(command) (Target, error) { return Target{Socket: socket, ThreadID: id.String()}, nil })
	return nil
}

func RegisterSelected(srv *mcp.Server, configDir string) {
	registerTool(srv, func(cmd command) (Target, error) {
		t, err := Selected(configDir)
		if err != nil {
			return Target{}, err
		}
		if t == nil {
			return Target{}, errors.New("choose Connect student on the Projects page first")
		}
		if cmd.Action != "observe" && cmd.ThreadID != t.ThreadID {
			return Target{}, errors.New("observe the selected student and supply its thread_id before acting")
		}
		return *t, nil
	})
}

func registerTool(srv *mcp.Server, target func(command) (Target, error)) {
	mcp.AddTool(srv, &mcp.Tool{Name: "amb_supervise", Description: "Control the selected live Codex student. Observe visible output and turn status; steer or interrupt the observed turn; send a prompt when idle. After an interruption or connection error observe again before acting."}, func(ctx context.Context, _ *mcp.CallToolRequest, cmd command) (*mcp.CallToolResult, any, error) {
		t, err := target(cmd)
		if err != nil {
			return nil, nil, err
		}
		res, err := execute(ctx, t.Socket, t.ThreadID, cmd)
		if err != nil {
			return nil, nil, err
		}
		data, err := json.Marshal(res)
		if err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}}, nil, nil
	})
}
