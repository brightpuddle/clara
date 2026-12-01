package main

import (
	"strings"
	"testing"

	"github.com/brightpuddle/clara/pkg/contract"
)

func TestBuildACPRequest(t *testing.T) {
	msgs := []contract.Message{
		{Role: "system", Content: "be brief"},
		{Role: "user", Content: "hi"},
		{Role: "assistant", Content: "hello"},
		{Role: "user", Content: "bye"},
	}
	r := buildACPRequest(ProviderConfig{}, "m", msgs)
	if !strings.HasPrefix(r.System, defaultACPSystem) || !strings.HasSuffix(r.System, "be brief") {
		t.Fatalf("system = %q", r.System)
	}
	if r.Prompt != "[user]\nhi\n\n[assistant]\nhello\n\n[user]\nbye" || r.Model != "m" {
		t.Fatalf("request = %+v", r)
	}
	one := buildACPRequest(ProviderConfig{SystemPrompt: "custom"}, "",
		[]contract.Message{{Role: "user", Content: "ping"}})
	if one.System != "custom" || one.Prompt != "ping" {
		t.Fatalf("single = %+v", one)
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

func TestACPRequiresCommand(t *testing.T) {
	p := &LLMPlugin{}
	_, err := p.callACPGenerate("x", ProviderConfig{Type: "acp"}, ModelConfig{},
		contract.GenerateRequest{})
	if err == nil {
		t.Fatal("want error for missing command")
	}
}

func TestACPQuotaRegexp(t *testing.T) {
	if !acpQuotaRe.MatchString("Individual quota reached. Resets in 22h38m.") {
		t.Fatal("quota text should match")
	}
	if acpQuotaRe.MatchString("The capital of France is Paris.") {
		t.Fatal("normal text should not match")
	}
}
