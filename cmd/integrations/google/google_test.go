package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
)

func TestGoogleIntegration_ToolsAndFiltering(t *testing.T) {
	impl := newIntegration()
	if err := impl.Configure(nil); err != nil {
		t.Fatalf("Configure(nil) failed: %v", err)
	}

	raw, err := impl.Tools()
	if err != nil {
		t.Fatalf("Tools() failed: %v", err)
	}

	var tools []mcp.Tool
	if err := json.Unmarshal(raw, &tools); err != nil {
		t.Fatalf("unmarshal tools: %v", err)
	}

	var hasGmail, hasGtasks bool
	for _, tool := range tools {
		if strings.HasPrefix(tool.Name, "gmail.") {
			hasGmail = true
		}
		if strings.HasPrefix(tool.Name, "gtasks.") {
			hasGtasks = true
		}
	}
	if !hasGmail || !hasGtasks {
		t.Fatalf("expected both gmail.* and gtasks.* tools, got gmail=%v gtasks=%v", hasGmail, hasGtasks)
	}

	// Filter to tasks only
	if err := impl.Configure([]byte(`{"services":["tasks"]}`)); err != nil {
		t.Fatalf("Configure(tasks) failed: %v", err)
	}
	raw, err = impl.Tools()
	if err != nil {
		t.Fatalf("Tools() failed: %v", err)
	}
	tools = nil
	if err := json.Unmarshal(raw, &tools); err != nil {
		t.Fatalf("unmarshal tools: %v", err)
	}
	for _, tool := range tools {
		if strings.HasPrefix(tool.Name, "gmail.") {
			t.Fatalf("unexpected gmail tool when only tasks enabled: %s", tool.Name)
		}
	}
}
