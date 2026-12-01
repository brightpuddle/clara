//go:build integration

package main

import (
	"os"
	"testing"
	"time"

	"github.com/brightpuddle/clara/pkg/contract"
)

// Run: ACP_CMD=agy ACP_ARGS=acp ACP_MODEL=gemini-3.8-flash-low \
//
//	go test -tags integration -run TestACPReal -v ./cmd/integrations/llm
func TestACPReal(t *testing.T) {
	cmd := os.Getenv("ACP_CMD")
	if cmd == "" {
		t.Skip("ACP_CMD not set")
	}
	cfg := ProviderConfig{Type: "acp", Command: cmd, Args: []string{"acp"}}
	p := &LLMPlugin{}
	qs := []string{"Reply with exactly: pong", "What is 17*23? Number only."}
	if q := os.Getenv("ACP_PROMPT"); q != "" {
		qs = []string{q}
	}
	for i, q := range qs {
		start := time.Now()
		resp, err := p.callACPGenerate(cfg, ModelConfig{Model: os.Getenv("ACP_MODEL")},
			contract.GenerateRequest{Messages: []contract.Message{{Role: "user", Content: q}}})
		t.Logf("call %d: %v err=%v out=%q", i, time.Since(start), err, resp.Message.Content)
		if err != nil {
			t.Fatal(err)
		}
	}
}
