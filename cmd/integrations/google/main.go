package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/hashicorp/go-plugin"
	gmailapi "google.golang.org/api/gmail/v1"
	tasksapi "google.golang.org/api/tasks/v1"

	"github.com/brightpuddle/clara/cmd/integrations/google/auth"
	"github.com/brightpuddle/clara/pkg/contract"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "auth" {
		fs := flag.NewFlagSet("auth", flag.ExitOnError)
		creds := fs.String("credentials", "~/.config/clara/google_credentials.json", "Path to Google OAuth2 client credentials JSON")
		token := fs.String("token", "~/.config/clara/google_token.json", "Path to save the Google OAuth2 token JSON")
		_ = fs.Parse(os.Args[2:])

		err := auth.RunAuthFlow(context.Background(), auth.Config{
			CredentialsFile: *creds,
			TokenFile:       *token,
			Scopes:          []string{gmailapi.GmailModifyScope, tasksapi.TasksScope},
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "auth failed: %v\n", err)
			os.Exit(1)
		}
		return
	}

	impl := newIntegration()

	pluginMap := map[string]plugin.Plugin{
		"google": &contract.GoogleIntegrationPlugin{Impl: impl},
	}

	plugin.Serve(&plugin.ServeConfig{
		HandshakeConfig: contract.HandshakeConfig,
		Plugins:         pluginMap,
	})
}
