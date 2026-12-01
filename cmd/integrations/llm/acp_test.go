package main

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/brightpuddle/clara/pkg/contract"
)

// TestMain doubles as a fake ACP agent when LLM_FAKE_ACP is set.
func TestMain(m *testing.M) {
	if mode := os.Getenv("LLM_FAKE_ACP"); mode != "" {
		fakeACPAgent(mode)
		return
	}
	os.Exit(m.Run())
}

func fakeACPAgent(mode string) {
	sc := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	for sc.Scan() {
		var m map[string]any
		_ = json.Unmarshal(sc.Bytes(), &m)
		id, method := m["id"], m["method"]
		reply := func(r any) { _ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": r}) }
		switch method {
		case "initialize":
			reply(map[string]any{"protocolVersion": 1})
		case "session/new":
			reply(map[string]any{"sessionId": "s1"})
		case "session/prompt":
			text := "pong"
			if mode == "quota" {
				text = "Individual quota reached. Resets in 22h."
			}
			_ = out.Encode(map[string]any{
				"jsonrpc": "2.0", "method": "session/update",
				"params": map[string]any{"sessionId": "s1", "update": map[string]any{
					"sessionUpdate": "agent_message_chunk",
					"content":       map[string]any{"type": "text", "text": text},
				}},
			})
			reply(map[string]any{"stopReason": "end_turn"})
		}
	}
}

func fakeProvider(t *testing.T, mode string) ProviderConfig {
	t.Helper()
	t.Setenv("LLM_FAKE_ACP", mode)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return ProviderConfig{Type: "acp", Command: exe}
}

func TestACPGenerate(t *testing.T) {
	p := &LLMPlugin{}
	req := contract.GenerateRequest{Messages: []contract.Message{{Role: "user", Content: "ping"}}}
	resp, err := p.callACPGenerate(fakeProvider(t, "ok"), ModelConfig{}, req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Message.Content != "pong" || resp.Message.Role != "assistant" {
		t.Fatalf("unexpected response %+v", resp.Message)
	}
}

func TestACPQuotaIsError(t *testing.T) {
	p := &LLMPlugin{}
	req := contract.GenerateRequest{Messages: []contract.Message{{Role: "user", Content: "ping"}}}
	_, err := p.callACPGenerate(fakeProvider(t, "quota"), ModelConfig{}, req)
	if err == nil || !strings.Contains(err.Error(), "limit reached") {
		t.Fatalf("want limit error, got %v", err)
	}
}

func TestProviderTypeDefaultsToName(t *testing.T) {
	if providerType("ollama", ProviderConfig{}) != "ollama" {
		t.Fatal("name should be the default type")
	}
	if providerType("agy", ProviderConfig{Type: "acp"}) != "acp" {
		t.Fatal("explicit type should win")
	}
}
