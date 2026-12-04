package config

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/cockroachdb/errors"
	"gopkg.in/yaml.v3"
)

// secretPrefix marks a ${secret:<name>} reference, resolved from a flat file named <name>
// in the secrets directory (CLARA_SECRETS_DIR, default ~/.local/share/clara/secrets).
// Files must not be readable by group or others; the directory is outside any repo.
const secretPrefix = "secret:"

// SecretsDir returns the directory holding secret files.
func SecretsDir() string {
	if d := os.Getenv("CLARA_SECRETS_DIR"); d != "" {
		return d
	}
	return filepath.Join(DefaultDataDir(), "secrets")
}

func lookupSecret(name string) (string, error) {
	if name == "" || strings.HasPrefix(name, ".") || strings.ContainsAny(name, "/\\") {
		return "", errors.Newf("invalid secret name %q", name)
	}
	path := filepath.Join(SecretsDir(), name)
	info, err := os.Stat(path)
	if err != nil {
		return "", errors.Newf("secret %q not readable at %s", name, path)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", errors.Newf(
			"secret %q has unsafe permissions %o (want 0400); run chmod 400 %s",
			name, info.Mode().Perm(), path,
		)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", errors.Newf("secret %q not readable at %s", name, path)
	}
	return strings.TrimRight(string(data), "\r\n"), nil
}

// expandString expands $VAR, ${VAR} and ${secret:name} in s in a single pass.
// Resolved values are never re-expanded. A missing secret is an error.
func expandString(s string) (string, error) {
	var firstErr error
	out := os.Expand(s, func(name string) string {
		if name, ok := strings.CutPrefix(name, secretPrefix); ok {
			v, err := lookupSecret(name)
			if err != nil && firstErr == nil {
				firstErr = err
			}
			return v
		}
		return os.Getenv(name)
	})
	return out, firstErr
}

// expandNode expands every scalar value in the YAML tree. Expanding after parsing (not
// on the raw text) means secrets containing YAML metacharacters cannot corrupt the file.
func expandNode(n *yaml.Node) error {
	if n == nil {
		return nil
	}
	if n.Kind == yaml.ScalarNode && strings.Contains(n.Value, "$") {
		v, err := expandString(n.Value)
		if err != nil {
			return err
		}
		n.Value = v
		return nil
	}
	for _, c := range n.Content {
		if err := expandNode(c); err != nil {
			return err
		}
	}
	return nil
}

// decodeExpanded parses YAML, expands references in scalar values, and decodes into out.
func decodeExpanded(data []byte, out any) error {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return err
	}
	if err := expandNode(&root); err != nil {
		return err
	}
	if root.Kind == 0 {
		return nil
	}
	return root.Decode(out)
}

// SecretRef is a secret reference found in a config file.
type SecretRef struct {
	Name string
	Err  error
}

// CheckSecretRefs lists every ${secret:name} reference in the YAML files at the
// given paths and reports whether each resolves on this host. Values are never returned.
func CheckSecretRefs(paths ...string) ([]SecretRef, error) {
	seen := map[string]bool{}
	var refs []SecretRef
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, errors.Wrapf(err, "read %q", p)
		}
		var root yaml.Node
		if err := yaml.Unmarshal(data, &root); err != nil {
			return nil, errors.Wrapf(err, "parse %q", p)
		}
		var walk func(*yaml.Node)
		walk = func(n *yaml.Node) {
			if n.Kind == yaml.ScalarNode {
				os.Expand(n.Value, func(name string) string {
					if name, ok := strings.CutPrefix(name, secretPrefix); ok && !seen[name] {
						seen[name] = true
						_, err := lookupSecret(name)
						refs = append(refs, SecretRef{Name: name, Err: err})
					}
					return ""
				})
				return
			}
			for _, c := range n.Content {
				walk(c)
			}
		}
		walk(&root)
	}
	return refs, nil
}
