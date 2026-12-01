package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/brightpuddle/clara/pkg/acp"
	"github.com/brightpuddle/clara/pkg/contract"
	"github.com/cockroachdb/errors"
)

const (
	defaultACPTimeout = 120 * time.Second

	// agyPruneBatch is how many finished sessions accumulate before they are
	// deleted; the process stopping also flushes them.
	agyPruneBatch = 10
	// agyMaxAge is the age past which agy conversations are deleted whatever
	// their origin.
	agyMaxAge        = "30d"
	agyAgePruneEvery = 24 * time.Hour
)

// defaultACPSystem keeps the harness in plain-completion mode: it is an agent
// with tools, but here it is used only as a text generator.
const defaultACPSystem = "You are a plain text completion endpoint. " +
	"Never use tools, read or write files, or run commands. " +
	"Reply with only the answer to the final user message, with no preamble."

// acpQuotaRe matches limit messages that agents emit as ordinary assistant text.
var acpQuotaRe = regexp.MustCompile(`(?i)quota (reached|exceeded|exhausted)|rate limit`)

// acpPool holds one warm acp.TextGen per configured acp provider.
type acpPool struct {
	mu   sync.Mutex
	gens map[string]*acp.TextGen
}

func (p *acpPool) reset() {
	p.mu.Lock()
	gens := p.gens
	p.gens = nil
	p.mu.Unlock()
	for _, g := range gens {
		g.Close()
	}
}

func (p *acpPool) get(name string, cfg ProviderConfig) *acp.TextGen {
	p.mu.Lock()
	defer p.mu.Unlock()
	if g, ok := p.gens[name]; ok {
		return g
	}
	if p.gens == nil {
		p.gens = map[string]*acp.TextGen{}
	}
	tc := acp.TextConfig{Command: cfg.Command, Args: cfg.Args, Stderr: os.Stderr}
	if filepath.Base(cfg.Command) == "agy" {
		pr := newAgyPruner(cfg.Command)
		tc.SessionMeta = agySessionMeta
		tc.OnSessionDone = pr.done
		tc.OnStop = pr.flush
		go pr.pruneOld()
	}
	g := acp.NewTextGen(tc)
	p.gens[name] = g
	return g
}

// agySessionMeta sets the session's system prompt through agy's ACP extension.
func agySessionMeta(system string) map[string]any {
	return map[string]any{
		"antigravity": map[string]any{"systemPrompt": map[string]any{"append": system}},
	}
}

// buildACPRequest splits a chat history into a system prompt and a prompt.
func buildACPRequest(cfg ProviderConfig, model string, msgs []contract.Message) acp.TextRequest {
	system := defaultACPSystem
	if cfg.SystemPrompt != "" {
		system = cfg.SystemPrompt
	}
	var rest []contract.Message
	for _, m := range msgs {
		if m.Role == "system" {
			system += "\n\n" + m.Content
			continue
		}
		rest = append(rest, m)
	}
	prompt := ""
	if len(rest) == 1 && (rest[0].Role == "user" || rest[0].Role == "") {
		prompt = rest[0].Content
	} else {
		var b strings.Builder
		for _, m := range rest {
			role := m.Role
			if role == "" {
				role = "user"
			}
			fmt.Fprintf(&b, "[%s]\n%s\n\n", role, m.Content)
		}
		prompt = strings.TrimSpace(b.String())
	}
	return acp.TextRequest{Model: model, System: system, Prompt: prompt}
}

func (p *LLMPlugin) callACPGenerate(
	name string,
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

	res, err := p.acp.get(name, cfg).Generate(ctx, buildACPRequest(cfg, m.Model, req.Messages))
	if err != nil {
		return contract.GenerateResponse{}, errors.Wrapf(err, "acp provider %s", name)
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

// agyPruner deletes agy conversations through the agy CLI: the sessions this
// plugin created as soon as they are idle, and anything older than agyMaxAge.
type agyPruner struct {
	bin string

	mu       sync.Mutex
	pending  []string
	lastAged time.Time
}

func newAgyPruner(bin string) *agyPruner { return &agyPruner{bin: bin} }

func (a *agyPruner) done(id string) {
	a.mu.Lock()
	a.pending = append(a.pending, id)
	full := len(a.pending) >= agyPruneBatch
	a.mu.Unlock()
	if full {
		go a.flush()
	}
}

func (a *agyPruner) flush() {
	a.mu.Lock()
	ids := a.pending
	a.pending = nil
	aged := time.Since(a.lastAged) >= agyAgePruneEvery
	a.mu.Unlock()
	if len(ids) > 0 {
		a.run(append([]string{"conversations", "clean", "--yes"}, ids...)...)
	}
	if aged {
		a.pruneOld()
	}
}

func (a *agyPruner) pruneOld() {
	a.mu.Lock()
	a.lastAged = time.Now()
	a.mu.Unlock()
	a.run("conversations", "clean", "--older-than", agyMaxAge, "--yes")
}

func (a *agyPruner) run(args ...string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if out, err := exec.CommandContext(ctx, a.bin, args...).CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "agy %s: %v: %s\n", strings.Join(args[:2], " "), err, out)
	}
}
