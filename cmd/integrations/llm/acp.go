package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/brightpuddle/clara/pkg/contract"
	"github.com/cockroachdb/errors"
)

const defaultACPTimeout = 120 * time.Second

// acpPreamble keeps the harness in plain-completion mode: it is an agent with
// tools, but here it is used only as a text generator.
const acpPreamble = "You are being used as a plain text completion endpoint. " +
	"Do not use any tools, read or write files, or run commands. " +
	"Reply with only the answer to the final user message.\n\n"

// acpQuotaRe matches limit messages that agents emit as ordinary assistant text.
var acpQuotaRe = regexp.MustCompile(`(?i)quota (reached|exceeded|exhausted)|rate limit`)

// acpResult is the outcome of one ACP turn.
type acpResult struct {
	Text       string
	StopReason string
	Usage      json.RawMessage
}

// buildACPPrompt flattens a chat history into a single prompt.
func buildACPPrompt(msgs []contract.Message) string {
	if len(msgs) == 1 && msgs[0].Role == "user" {
		return acpPreamble + msgs[0].Content
	}
	var b strings.Builder
	b.WriteString(acpPreamble)
	for _, m := range msgs {
		role := m.Role
		if role == "" {
			role = "user"
		}
		fmt.Fprintf(&b, "[%s]\n%s\n\n", role, m.Content)
	}
	return b.String()
}

func (p *LLMPlugin) callACPGenerate(
	cfg ProviderConfig,
	m ModelConfig,
	req contract.GenerateRequest,
) (contract.GenerateResponse, error) {
	if cfg.Command == "" {
		return contract.GenerateResponse{}, errors.New("acp provider requires command")
	}
	timeout := defaultACPTimeout
	if cfg.Timeout != "" {
		d, err := time.ParseDuration(cfg.Timeout)
		if err != nil {
			return contract.GenerateResponse{}, errors.Wrap(err, "acp provider timeout")
		}
		timeout = d
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	res, err := runACPTurn(ctx, cfg, m.Model, buildACPPrompt(req.Messages))
	if err != nil {
		return contract.GenerateResponse{}, err
	}
	text := strings.TrimSpace(res.Text)
	if acpQuotaRe.MatchString(text) && len(text) < 400 {
		return contract.GenerateResponse{}, errors.Newf("acp agent limit reached: %s", text)
	}
	if res.StopReason != "end_turn" {
		return contract.GenerateResponse{}, errors.Newf("acp turn ended with %q", res.StopReason)
	}
	if text == "" {
		return contract.GenerateResponse{}, errors.New("acp agent returned no text")
	}
	return contract.GenerateResponse{
		Message: contract.Message{Role: "assistant", Content: text},
	}, nil
}

// runACPTurn starts the agent in an empty scratch directory, runs one prompt in
// a fresh session, and tears the process down. No tools or MCP servers are
// offered; permission requests are refused.
func runACPTurn(
	ctx context.Context,
	cfg ProviderConfig,
	model, prompt string,
) (acpResult, error) {
	dir, err := os.MkdirTemp("", "clara-llm-acp-")
	if err != nil {
		return acpResult{}, errors.Wrap(err, "acp scratch dir")
	}
	defer func() { _ = os.RemoveAll(dir) }()

	cmd := exec.CommandContext(ctx, cfg.Command, cfg.Args...)
	cmd.Dir = dir
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return acpResult{}, errors.Wrap(err, "acp stdin")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return acpResult{}, errors.Wrap(err, "acp stdout")
	}
	if err := cmd.Start(); err != nil {
		return acpResult{}, errors.Wrapf(err, "start %s", cfg.Command)
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	c := newACPConn(stdin, stdout)
	var sid string
	{
		if err := c.call(ctx, "initialize", map[string]any{
			"protocolVersion":    1,
			"clientCapabilities": map[string]any{},
		}, nil); err != nil {
			return acpResult{}, errors.Wrap(err, "acp initialize")
		}
		var ns struct {
			SessionID string `json:"sessionId"`
		}
		if err := c.call(ctx, "session/new", map[string]any{
			"cwd":        dir,
			"mcpServers": []any{},
		}, &ns); err != nil {
			return acpResult{}, errors.Wrap(err, "acp session/new")
		}
		sid = ns.SessionID
	}
	if sid == "" {
		return acpResult{}, errors.New("acp session/new returned no session id")
	}
	c.setSession(sid)

	if model != "" {
		if err := c.call(ctx, "session/set_model",
			map[string]any{"sessionId": sid, "modelId": model}, nil); err != nil {
			return acpResult{}, errors.Wrapf(err, "acp set model %q", model)
		}
	}

	var pr struct {
		StopReason string          `json:"stopReason"`
		Usage      json.RawMessage `json:"usage"`
	}
	if err := c.call(ctx, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt":    []any{map[string]any{"type": "text", "text": prompt}},
	}, &pr); err != nil {
		return acpResult{}, errors.Wrap(err, "acp prompt")
	}
	return acpResult{Text: c.text(), StopReason: pr.StopReason, Usage: pr.Usage}, nil
}

type acpWire struct {
	ID     *int64          `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// acpConn is a minimal newline-delimited JSON-RPC client over stdio.
type acpConn struct {
	w io.Writer

	wmu sync.Mutex

	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan acpWire
	sid     string
	buf     strings.Builder
	closed  bool
}

func newACPConn(w io.Writer, r io.Reader) *acpConn {
	c := &acpConn{w: w, pending: map[int64]chan acpWire{}}
	go c.readLoop(r)
	return c
}

func (c *acpConn) setSession(sid string) {
	c.mu.Lock()
	c.sid = sid
	c.mu.Unlock()
}

func (c *acpConn) text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}

func (c *acpConn) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err = c.w.Write(append(b, '\n'))
	return err
}

func (c *acpConn) call(ctx context.Context, method string, params, out any) error {
	ch := make(chan acpWire, 1)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errors.New("acp connection closed")
	}
	c.nextID++
	id := c.nextID
	c.pending[id] = ch
	c.mu.Unlock()

	if err := c.send(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": method, "params": params,
	}); err != nil {
		return errors.Wrap(err, "write request")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case m, ok := <-ch:
		if !ok {
			return errors.New("acp connection closed")
		}
		if m.Error != nil {
			return errors.Newf("rpc error %d: %s", m.Error.Code, m.Error.Message)
		}
		if out != nil && len(m.Result) > 0 {
			return json.Unmarshal(m.Result, out)
		}
		return nil
	}
}

func (c *acpConn) readLoop(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		var m acpWire
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		switch {
		case m.Method != "" && m.ID != nil:
			c.handleRequest(m)
		case m.Method != "":
			c.handleNotify(m)
		case m.ID != nil:
			c.mu.Lock()
			ch := c.pending[*m.ID]
			delete(c.pending, *m.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		}
	}
	c.mu.Lock()
	c.closed = true
	for id, ch := range c.pending {
		close(ch)
		delete(c.pending, id)
	}
	c.mu.Unlock()
}

func (c *acpConn) handleRequest(m acpWire) {
	resp := map[string]any{"jsonrpc": "2.0", "id": *m.ID}
	if m.Method == "session/request_permission" {
		resp["result"] = map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
	} else {
		resp["error"] = map[string]any{"code": -32601, "message": "method not found"}
	}
	_ = c.send(resp)
}

func (c *acpConn) handleNotify(m acpWire) {
	if m.Method != "session/update" {
		return
	}
	var p struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			Kind    string `json:"sessionUpdate"`
			Content struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"update"`
	}
	if json.Unmarshal(m.Params, &p) != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if p.SessionID != c.sid || p.Update.Kind != "agent_message_chunk" ||
		p.Update.Content.Type != "text" {
		return
	}
	c.buf.WriteString(p.Update.Content.Text)
}
