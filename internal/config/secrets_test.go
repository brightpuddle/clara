package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeSecrets writes items as 0400 files in a temp secrets dir and points the resolver at it.
func fakeSecrets(t *testing.T, items map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, v := range items {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(v), 0o400); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CLARA_SECRETS_DIR", dir)
	return dir
}

func TestParseExpandsSecretReferences(t *testing.T) {
	fakeSecrets(t, map[string]string{"op-discord-token": "s3cret: with # yaml \"chars\""})
	t.Setenv("CLARA_TEST_DIR", "/tmp/x")

	cfg, err := parse([]byte(`
data_dir: ${CLARA_TEST_DIR}
integrations:
  discord:
    token: ${secret:op-discord-token}
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DataDir != "/tmp/x" {
		t.Fatalf("env not expanded: %q", cfg.DataDir)
	}
	got := cfg.Integrations["discord"]["token"]
	if got != "s3cret: with # yaml \"chars\"" {
		t.Fatalf("keychain not expanded safely: %v", got)
	}
}

func TestParseMissingSecretItemFails(t *testing.T) {
	fakeSecrets(t, nil)
	_, err := parse([]byte("integrations:\n  x:\n    token: ${secret:op-nope}\n"))
	if err == nil || !strings.Contains(err.Error(), "op-nope") {
		t.Fatalf("expected error naming the missing item, got %v", err)
	}
}

func TestResolvedValueIsNotReExpanded(t *testing.T) {
	fakeSecrets(t, map[string]string{"op-a": "pa$$word${HOME}"})
	cfg, err := parse([]byte("integrations:\n  x:\n    token: ${secret:op-a}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Integrations["x"]["token"] != "pa$$word${HOME}" {
		t.Fatalf("value was re-expanded: %v", cfg.Integrations["x"]["token"])
	}
}

func TestLoadWithConfDExpandsSecret(t *testing.T) {
	fakeSecrets(t, map[string]string{"op-t": "tok"})
	dir := t.TempDir()
	base := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(base, []byte("integrations:\n  x:\n    token: ${secret:op-t}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadWithConfD(base, filepath.Join(dir, "conf.d"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Integrations["x"]["token"] != "tok" {
		t.Fatalf("got %v", cfg.Integrations["x"]["token"])
	}
}

func TestSecretTrailingNewlineTrimmed(t *testing.T) {
	fakeSecrets(t, map[string]string{"op-n": "tok\n"})
	got, err := expandString("${secret:op-n}")
	if err != nil || got != "tok" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestSecretWithLoosePermissionsRejected(t *testing.T) {
	dir := fakeSecrets(t, map[string]string{"op-loose": "x"})
	if err := os.Chmod(filepath.Join(dir, "op-loose"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := expandString("${secret:op-loose}")
	if err == nil || !strings.Contains(err.Error(), "permissions") {
		t.Fatalf("expected permissions error, got %v", err)
	}
}

func TestSecretNameCannotEscapeDir(t *testing.T) {
	fakeSecrets(t, nil)
	for _, name := range []string{"../x", "a/b", ".hidden", ""} {
		if _, err := expandString("${secret:" + name + "}"); err == nil {
			t.Fatalf("name %q should be rejected", name)
		}
	}
}

func TestCheckSecretRefs(t *testing.T) {
	fakeSecrets(t, map[string]string{"op-ok": "v"})
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("a: ${secret:op-ok}\nb: ${secret:op-gone}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	refs, err := CheckSecretRefs(p)
	if err != nil || len(refs) != 2 {
		t.Fatalf("refs=%v err=%v", refs, err)
	}
	if refs[0].Err != nil || refs[1].Err == nil {
		t.Fatalf("unexpected statuses: %+v", refs)
	}
}
