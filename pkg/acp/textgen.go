package acp

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/cockroachdb/errors"
)

const defaultIdleTimeout = 10 * time.Minute

// TextConfig configures a TextGen.
type TextConfig struct {
	Command string
	Args    []string
	// Dir is the agent's working directory and every session's cwd. Defaults to
	// an empty directory under the OS temp dir, so the harness has nothing to
	// read or modify.
	Dir string
	Env []string
	// SessionMeta builds the _meta for session/new from a call's system prompt,
	// for agents that take one per session. When nil, the system prompt is
	// prepended to the user prompt instead.
	SessionMeta func(system string) map[string]any
	// IdleTimeout stops the agent process after this long with no calls. Zero
	// means 10 minutes; negative keeps it running.
	IdleTimeout time.Duration
	Stderr      io.Writer
	// OnSessionDone runs after each session is closed, with its id.
	OnSessionDone func(sessionID string)
	// OnStop runs after the agent process is stopped, by idle timeout or Close.
	OnStop func()
}

// Usage is the token usage an agent reports for a turn.
type Usage struct {
	InputTokens  int64 `json:"inputTokens"`
	OutputTokens int64 `json:"outputTokens"`
	TotalTokens  int64 `json:"totalTokens"`
}

// TextResult is the outcome of one text generation turn.
type TextResult struct {
	Text       string
	StopReason string
	Usage      Usage
}

// TextGen drives an ACP agent as a plain text generator. It keeps one warm
// agent process and runs each Generate in its own fresh session, so calls are
// independent and may run concurrently on the shared process.
type TextGen struct {
	cfg TextConfig

	mu     sync.Mutex
	conn   *Conn
	active int
	idle   *time.Timer

	tmu   sync.Mutex
	texts map[string]*strings.Builder
}

func NewTextGen(cfg TextConfig) *TextGen {
	if cfg.Dir == "" {
		cfg.Dir = filepath.Join(os.TempDir(), "clara-acp-textgen")
	}
	if cfg.IdleTimeout == 0 {
		cfg.IdleTimeout = defaultIdleTimeout
	}
	return &TextGen{cfg: cfg, texts: map[string]*strings.Builder{}}
}

// Close stops the agent process.
func (g *TextGen) Close() {
	g.mu.Lock()
	c := g.conn
	g.conn = nil
	if g.idle != nil {
		g.idle.Stop()
	}
	g.mu.Unlock()
	if c != nil {
		_ = c.Close()
		<-c.Done()
		g.stopped()
	}
}

func (g *TextGen) stopped() {
	if g.cfg.OnStop != nil {
		g.cfg.OnStop()
	}
}

// TextRequest is one generation call.
type TextRequest struct {
	Model  string // empty for the agent's default
	System string // optional system prompt
	Prompt string
}

// Generate runs the request in a fresh session. If the agent process dies
// mid-call, the call is retried once on a new process.
func (g *TextGen) Generate(ctx context.Context, req TextRequest) (TextResult, error) {
	res, err := g.generate(ctx, req)
	if errors.Is(err, ErrClosed) && ctx.Err() == nil {
		res, err = g.generate(ctx, req)
	}
	return res, err
}

func (g *TextGen) generate(ctx context.Context, req TextRequest) (TextResult, error) {
	c, err := g.acquire(ctx)
	if err != nil {
		return TextResult{}, err
	}
	defer g.release(c)

	params := map[string]any{"cwd": g.cfg.Dir, "mcpServers": []any{}}
	prompt := req.Prompt
	switch {
	case req.System == "":
	case g.cfg.SessionMeta != nil:
		params["_meta"] = g.cfg.SessionMeta(req.System)
	default:
		prompt = req.System + "\n\n" + prompt
	}
	var ns struct {
		SessionID string `json:"sessionId"`
	}
	if err := c.Call(ctx, "session/new", params, &ns); err != nil {
		return TextResult{}, err
	}
	sid := ns.SessionID
	if sid == "" {
		return TextResult{}, errors.New("session/new returned no session id")
	}
	sb := &strings.Builder{}
	g.tmu.Lock()
	g.texts[sid] = sb
	g.tmu.Unlock()
	defer g.endSession(c, sid)

	if req.Model != "" {
		if err := c.Call(ctx, "session/set_model",
			map[string]any{"sessionId": sid, "modelId": req.Model}, nil); err != nil {
			return TextResult{}, errors.Wrapf(err, "set model %q", req.Model)
		}
	}

	var pr struct {
		StopReason string `json:"stopReason"`
		Usage      Usage  `json:"usage"`
	}
	err = c.Call(ctx, "session/prompt", map[string]any{
		"sessionId": sid,
		"prompt":    []any{map[string]any{"type": "text", "text": prompt}},
	}, &pr)
	if err != nil {
		if ctx.Err() != nil {
			_ = c.Notify("session/cancel", map[string]any{"sessionId": sid})
		}
		return TextResult{}, err
	}
	g.tmu.Lock()
	text := sb.String()
	g.tmu.Unlock()
	return TextResult{Text: text, StopReason: pr.StopReason, Usage: pr.Usage}, nil
}

func (g *TextGen) endSession(c *Conn, sid string) {
	g.tmu.Lock()
	delete(g.texts, sid)
	g.tmu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = c.Call(ctx, "session/close", map[string]any{"sessionId": sid}, nil)
	if g.cfg.OnSessionDone != nil {
		g.cfg.OnSessionDone(sid)
	}
}

// acquire returns the live connection, starting the agent if needed, and
// counts the caller as active so the idle timer cannot stop the process.
func (g *TextGen) acquire(ctx context.Context) (*Conn, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.idle != nil {
		g.idle.Stop()
	}
	if g.conn == nil {
		c, err := g.start(ctx)
		if err != nil {
			return nil, err
		}
		g.conn = c
	}
	g.active++
	return g.conn, nil
}

func (g *TextGen) release(c *Conn) {
	g.mu.Lock()
	g.active--
	if g.active == 0 && g.cfg.IdleTimeout > 0 && g.conn == c {
		g.idle = time.AfterFunc(g.cfg.IdleTimeout, func() { g.stopIfIdle(c) })
	}
	g.mu.Unlock()
}

func (g *TextGen) stopIfIdle(c *Conn) {
	g.mu.Lock()
	if g.conn != c || g.active > 0 {
		g.mu.Unlock()
		return
	}
	g.conn = nil
	g.mu.Unlock()
	_ = c.Close()
	<-c.Done()
	g.stopped()
}

func (g *TextGen) start(ctx context.Context) (*Conn, error) {
	if err := os.MkdirAll(g.cfg.Dir, 0o700); err != nil {
		return nil, errors.Wrap(err, "create agent dir")
	}
	rw, err := Spawn(g.cfg.Command, g.cfg.Args, g.cfg.Dir, g.cfg.Env, g.cfg.Stderr)
	if err != nil {
		return nil, err
	}
	var c *Conn
	c = NewConn(rw, g.handleRequest, g.handleNotify, func(error) {
		_ = rw.Close()
		g.mu.Lock()
		if g.conn == c {
			g.conn = nil
		}
		g.mu.Unlock()
	})
	err = c.Call(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
	}, nil)
	if err != nil {
		_ = c.Close()
		return nil, errors.Wrap(err, "acp initialize")
	}
	return c, nil
}

func (g *TextGen) handleRequest(method string, _ json.RawMessage) (any, error) {
	if method == "session/request_permission" {
		return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil
	}
	return nil, &RPCError{Code: CodeMethodNotFound, Message: "method not found: " + method}
}

func (g *TextGen) handleNotify(method string, params json.RawMessage) {
	if method != "session/update" {
		return
	}
	var p struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			Kind    string          `json:"sessionUpdate"`
			Content json.RawMessage `json:"content"`
		} `json:"update"`
	}
	if json.Unmarshal(params, &p) != nil || p.Update.Kind != "agent_message_chunk" {
		return
	}
	var c struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(p.Update.Content, &c) != nil || c.Type != "text" {
		return
	}
	g.tmu.Lock()
	if sb := g.texts[p.SessionID]; sb != nil {
		sb.WriteString(c.Text)
	}
	g.tmu.Unlock()
}
