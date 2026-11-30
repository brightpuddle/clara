package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/cockroachdb/errors"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// Config holds OAuth2 file paths and enabled scopes for Google APIs.
type Config struct {
	CredentialsFile string
	TokenFile       string
	Scopes          []string
}

// NewHTTPClient loads OAuth2 credentials and a persisted token, returning an
// authenticated *http.Client that automatically refreshes expired tokens.
func NewHTTPClient(ctx context.Context, cfg Config) (*http.Client, error) {
	if cfg.CredentialsFile == "" {
		return nil, errors.New("google credentials_file is required")
	}
	if cfg.TokenFile == "" {
		return nil, errors.New("google token_file is required")
	}

	credPath := expandHome(cfg.CredentialsFile)
	b, err := os.ReadFile(credPath)
	if err != nil {
		return nil, errors.Wrapf(err, "read google credentials %q", credPath)
	}

	oauthCfg, err := google.ConfigFromJSON(b, cfg.Scopes...)
	if err != nil {
		return nil, errors.Wrap(err, "parse google oauth2 credentials")
	}

	tokPath := expandHome(cfg.TokenFile)
	tok, err := loadToken(tokPath)
	if err != nil {
		return nil, errors.Wrapf(err, "load google token %q (run OAuth setup first)", tokPath)
	}

	src := oauthCfg.TokenSource(ctx, tok)
	return oauth2.NewClient(ctx, src), nil
}

func loadToken(path string) (*oauth2.Token, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var tok oauth2.Token
	if err := json.NewDecoder(f).Decode(&tok); err != nil {
		return nil, err
	}
	return &tok, nil
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// RunAuthFlow runs an interactive localhost OAuth2 consent flow and saves the
// resulting token to cfg.TokenFile.
func RunAuthFlow(ctx context.Context, cfg Config) error {
	credPath := expandHome(cfg.CredentialsFile)
	b, err := os.ReadFile(credPath)
	if err != nil {
		return errors.Wrapf(err, "read google credentials %q", credPath)
	}

	oauthCfg, err := google.ConfigFromJSON(b, cfg.Scopes...)
	if err != nil {
		return errors.Wrap(err, "parse google oauth2 credentials")
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return errors.Wrap(err, "listen for oauth callback")
	}
	defer ln.Close()

	oauthCfg.RedirectURL = fmt.Sprintf("http://%s/callback", ln.Addr().String())
	authURL := oauthCfg.AuthCodeURL("clara-google-auth", oauth2.AccessTypeOffline, oauth2.ApprovalForce)

	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)

	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/callback" {
				http.NotFound(w, r)
				return
			}
			if errMsg := r.URL.Query().Get("error"); errMsg != "" {
				http.Error(w, "Authorization failed: "+errMsg, http.StatusBadRequest)
				errCh <- errors.Newf("oauth error: %s", errMsg)
				return
			}
			code := r.URL.Query().Get("code")
			if code == "" {
				http.Error(w, "Missing authorization code", http.StatusBadRequest)
				errCh <- errors.New("missing authorization code in callback")
				return
			}
			fmt.Fprintln(w, "Authorization successful! You can close this tab and return to your terminal.")
			codeCh <- code
		}),
	}

	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	defer srv.Shutdown(context.Background())

	fmt.Printf("Open this URL in your browser to authorize Clara:\n\n  %s\n\nWaiting for callback...\n", authURL)

	var code string
	select {
	case code = <-codeCh:
	case err := <-errCh:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}

	tok, err := oauthCfg.Exchange(ctx, code)
	if err != nil {
		return errors.Wrap(err, "exchange authorization code for token")
	}

	tokPath := expandHome(cfg.TokenFile)
	if err := os.MkdirAll(filepath.Dir(tokPath), 0o700); err != nil {
		return errors.Wrap(err, "create token directory")
	}
	f, err := os.OpenFile(tokPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return errors.Wrapf(err, "write token file %q", tokPath)
	}
	defer f.Close()

	if err := json.NewEncoder(f).Encode(tok); err != nil {
		return errors.Wrap(err, "encode token")
	}

	fmt.Printf("Token saved to %s\n", tokPath)
	return nil
}
