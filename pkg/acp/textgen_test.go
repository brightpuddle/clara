package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestMain doubles as a fake ACP agent when FAKE_ACP_AGENT is set.
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_ACP_AGENT") != "" {
		fakeAgent()
		return
	}
	os.Exit(m.Run())
}

func fakeAgent() {
	sc := bufio.NewScanner(os.Stdin)
	var mu sync.Mutex
	out := json.NewEncoder(os.Stdout)
	send := func(v any) { mu.Lock(); _ = out.Encode(v); mu.Unlock() }
	n := 0
	meta := map[string]string{}
	for sc.Scan() {
		var m struct {
			ID     any             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.Unmarshal(sc.Bytes(), &m)
		reply := func(r any) { send(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": r}) }
		switch m.Method {
		case "session/new":
			n++
			sid := fmt.Sprintf("s%d", n)
			var p struct {
				Meta map[string]any `json:"_meta"`
			}
			_ = json.Unmarshal(m.Params, &p)
			if p.Meta != nil {
				b, _ := json.Marshal(p.Meta)
				meta[sid] = string(b)
			}
			reply(map[string]any{"sessionId": sid})
		case "session/prompt":
			var p struct {
				SessionID string `json:"sessionId"`
				Prompt    []struct {
					Text string `json:"text"`
				} `json:"prompt"`
			}
			_ = json.Unmarshal(m.Params, &p)
			id := m.ID
			go func() {
				time.Sleep(200 * time.Millisecond)
				text := "echo:" + p.Prompt[0].Text + "|meta:" + meta[p.SessionID]
				send(map[string]any{"jsonrpc": "2.0", "method": "session/update",
					"params": map[string]any{"sessionId": p.SessionID, "update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]any{"type": "text", "text": text},
					}}})
				send(map[string]any{"jsonrpc": "2.0", "id": id,
					"result": map[string]any{"stopReason": "end_turn"}})
			}()
		default:
			if m.ID != nil {
				reply(map[string]any{})
			}
		}
	}
}

func newFake(t *testing.T, cfg TextConfig) *TextGen {
	t.Helper()
	t.Setenv("FAKE_ACP_AGENT", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Command = exe
	cfg.Dir = t.TempDir()
	g := NewTextGen(cfg)
	t.Cleanup(g.Close)
	return g
}

func TestTextGenConcurrentSessionsShareProcess(t *testing.T) {
	var mu sync.Mutex
	var done []string
	g := newFake(t, TextConfig{OnSessionDone: func(id string) {
		mu.Lock()
		done = append(done, id)
		mu.Unlock()
	}})
	start := time.Now()
	var wg sync.WaitGroup
	got := make([]string, 8)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := g.Generate(context.Background(), TextRequest{Prompt: fmt.Sprint("q", i)})
			if err != nil {
				t.Error(err)
			}
			got[i] = res.Text
		}()
	}
	wg.Wait()
	if el := time.Since(start); el > 1200*time.Millisecond {
		t.Fatalf("8 calls took %v; expected concurrency (~200ms each in parallel)", el)
	}
	for i, s := range got {
		if !strings.HasPrefix(s, fmt.Sprint("echo:q", i, "|")) {
			t.Fatalf("call %d got %q (sessions crossed?)", i, s)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(done) != 8 {
		t.Fatalf("OnSessionDone ran %d times, want 8", len(done))
	}
}

func TestTextGenSystemPrompt(t *testing.T) {
	meta := newFake(t, TextConfig{SessionMeta: func(s string) map[string]any {
		return map[string]any{"sys": s}
	}})
	res, err := meta.Generate(context.Background(), TextRequest{System: "BE TERSE", Prompt: "hi"})
	if err != nil || !strings.Contains(res.Text, `"sys":"BE TERSE"`) {
		t.Fatalf("meta route: %q %v", res.Text, err)
	}
	plain := newFake(t, TextConfig{})
	res, err = plain.Generate(context.Background(), TextRequest{System: "BE TERSE", Prompt: "hi"})
	if err != nil || !strings.HasPrefix(res.Text, "echo:BE TERSE\n\nhi") {
		t.Fatalf("prefix route: %q %v", res.Text, err)
	}
}

func TestTextGenIdleStopAndRestart(t *testing.T) {
	stopped := make(chan struct{}, 1)
	g := newFake(t, TextConfig{
		IdleTimeout: 100 * time.Millisecond,
		OnStop:      func() { stopped <- struct{}{} },
	})
	if _, err := g.Generate(context.Background(), TextRequest{Prompt: "a"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("agent not stopped after idle timeout")
	}
	if res, err := g.Generate(context.Background(), TextRequest{Prompt: "b"}); err != nil ||
		!strings.HasPrefix(res.Text, "echo:b") {
		t.Fatalf("restart failed: %q %v", res.Text, err)
	}
}

func TestTextGenContextTimeout(t *testing.T) {
	g := newFake(t, TextConfig{})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := g.Generate(ctx, TextRequest{Prompt: "slow"}); err == nil {
		t.Fatal("expected timeout error")
	}
}
