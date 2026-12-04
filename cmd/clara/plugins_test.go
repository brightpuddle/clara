package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/brightpuddle/clara/internal/config"
)

// A plugin configured with an explicit path (e.g. the ClaraBridge app bundle) must be found
// again by Load/Reload, not only at startup.
func TestPluginLoaderLoadHonorsConfiguredPath(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "Bridge.app", "ClaraBridge")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	// Not a real plugin: loading gets past path resolution and then fails the handshake.
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{
		Plugins:           []config.PluginConfig{{Name: "macos", Path: bin}},
		PluginSearchPaths: []string{t.TempDir()},
	}
	l := newPluginLoader(nil, nil, cfg, zerolog.Nop())

	err := l.Load("macos")
	if err == nil {
		t.Fatal("expected handshake failure from fake plugin")
	}
	if strings.Contains(err.Error(), "not found in search paths") {
		t.Fatalf("configured path was ignored: %v", err)
	}
}

func TestPluginLoaderLoadUnknownPluginStillNotFound(t *testing.T) {
	cfg := &config.Config{PluginSearchPaths: []string{t.TempDir()}}
	l := newPluginLoader(nil, nil, cfg, zerolog.Nop())
	err := l.Load("nope")
	if err == nil || !strings.Contains(err.Error(), "not found in search paths") {
		t.Fatalf("want not-found error, got %v", err)
	}
}
