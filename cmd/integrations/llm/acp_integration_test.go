//go:build integration

package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brightpuddle/clara/pkg/contract"
)

func agyConversations(t *testing.T) int {
	t.Helper()
	out, err := exec.Command("agy", "conversations", "list").CombinedOutput()
	if err != nil {
		t.Fatalf("agy conversations list: %v: %s", err, out)
	}
	var n int
	if _, err := fmt.Sscanf(string(out), "Saved conversations: %d", &n); err != nil {
		t.Fatalf("parse conversations list: %v: %.80s", err, out)
	}
	return n
}

// Run: go test -tags integration -run TestACPReal -v ./cmd/integrations/llm
// Uses the real agy CLI and gemini-4-hydrogen-low.
func TestACPReal(t *testing.T) {
	if _, err := exec.LookPath("agy"); err != nil {
		t.Skip("agy not installed")
	}
	model := os.Getenv("ACP_MODEL")
	if model == "" {
		model = "gemini-4-hydrogen-low"
	}
	cfg := ProviderConfig{Type: "acp", Command: "agy", Args: []string{"acp"}}
	p := &LLMPlugin{}
	defer p.acp.reset()
	ask := func(msgs ...contract.Message) (string, time.Duration, error) {
		start := time.Now()
		resp, err := p.callACPGenerate("agy", cfg, ModelConfig{Model: model},
			contract.GenerateRequest{Messages: msgs})
		return resp.Message.Content, time.Since(start), err
	}
	user := func(s string) contract.Message { return contract.Message{Role: "user", Content: s} }

	before := agyConversations(t)
	for i, q := range []string{"Reply with exactly: pong", "What is 17*23? Number only."} {
		out, d, err := ask(user(q))
		t.Logf("sequential %d: %v out=%q err=%v", i, d, out, err)
		if err != nil {
			t.Fatal(err)
		}
	}

	out, d, err := ask(
		contract.Message{Role: "system", Content: "Always answer in the style of a pirate."},
		user("What is the capital of France? One sentence."))
	t.Logf("system prompt: %v out=%q err=%v", d, out, err)

	start := time.Now()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			want := fmt.Sprint((i + 3) * 7)
			out, _, err := ask(user(fmt.Sprintf("What is %d*7? Number only.", i+3)))
			if err != nil || strings.TrimSpace(out) != want {
				t.Errorf("parallel %d: out=%q want %q err=%v", i, out, want, err)
			}
		}()
	}
	wg.Wait()
	t.Logf("parallel x8 wall: %v", time.Since(start))

	p.acp.reset() // stops the process, flushing pending prunes
	time.Sleep(2 * time.Second)
	after := agyConversations(t)
	t.Logf("conversations before=%d after=%d", before, after)
	if after > before {
		t.Errorf("leaked %d conversations", after-before)
	}
}
