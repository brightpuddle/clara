package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"

	"github.com/cockroachdb/errors"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/rs/zerolog"
	gmailapi "google.golang.org/api/gmail/v1"
	"google.golang.org/api/option"
	tasksapi "google.golang.org/api/tasks/v1"

	"github.com/brightpuddle/clara/cmd/integrations/google/auth"
	"github.com/brightpuddle/clara/cmd/integrations/google/gmail"
	"github.com/brightpuddle/clara/cmd/integrations/google/tasks"
)

const pluginDescription = "Google Workspace & Personal integration (Gmail, Google Tasks, and future Google services)"

// Config configures the Google integration plugin.
type Config struct {
	CredentialsFile string   `json:"credentials_file"`
	TokenFile       string   `json:"token_file"`
	Services        []string `json:"services"`
}

// Integration implements contract.Integration for Google APIs.
type Integration struct {
	cfg      Config
	log      zerolog.Logger
	gmailSvc *gmailapi.Service
	tasksSvc *tasksapi.Service
}

func newIntegration() *Integration {
	return &Integration{
		log: zerolog.New(os.Stderr).With().Timestamp().Logger(),
	}
}

func (i *Integration) Configure(configData []byte) error {
	if len(configData) > 0 {
		if err := json.Unmarshal(configData, &i.cfg); err != nil {
			return errors.Wrap(err, "parse google integration config")
		}
	}
	if len(i.cfg.Services) == 0 {
		i.cfg.Services = []string{"gmail", "tasks"}
	}

	if i.cfg.CredentialsFile == "" || i.cfg.TokenFile == "" {
		i.log.Warn().Msg("google credentials_file or token_file not configured; tools will return an error until configured")
		return nil
	}

	var scopes []string
	if i.hasService("gmail") {
		scopes = append(scopes, gmailapi.GmailModifyScope)
	}
	if i.hasService("tasks") {
		scopes = append(scopes, tasksapi.TasksScope)
	}

	ctx := context.Background()
	httpClient, err := auth.NewHTTPClient(ctx, auth.Config{
		CredentialsFile: i.cfg.CredentialsFile,
		TokenFile:       i.cfg.TokenFile,
		Scopes:          scopes,
	})
	if err != nil {
		i.log.Warn().Err(err).Msg("google oauth client not ready; tools will return an error until token is present")
		return nil
	}

	if i.hasService("gmail") {
		svc, err := gmailapi.NewService(ctx, option.WithHTTPClient(httpClient))
		if err != nil {
			return errors.Wrap(err, "init gmail service")
		}
		i.gmailSvc = svc
	}
	if i.hasService("tasks") {
		svc, err := tasksapi.NewService(ctx, option.WithHTTPClient(httpClient))
		if err != nil {
			return errors.Wrap(err, "init google tasks service")
		}
		i.tasksSvc = svc
	}

	return nil
}

func (i *Integration) Description() (string, error) {
	return pluginDescription, nil
}

func (i *Integration) Tools() ([]byte, error) {
	var all []mcp.Tool
	if i.hasService("gmail") {
		all = append(all, gmail.Tools()...)
	}
	if i.hasService("tasks") {
		all = append(all, tasks.Tools()...)
	}
	return json.Marshal(all)
}

func (i *Integration) CallTool(name string, argsData []byte) ([]byte, error) {
	var args map[string]any
	if len(argsData) > 0 {
		if err := json.Unmarshal(argsData, &args); err != nil {
			return nil, errors.Wrap(err, "parse tool arguments")
		}
	}
	if args == nil {
		args = make(map[string]any)
	}

	ctx := context.Background()
	switch {
	case strings.HasPrefix(name, "gmail."):
		return gmail.CallTool(ctx, i.gmailSvc, name, args)
	case strings.HasPrefix(name, "gtasks."):
		return tasks.CallTool(ctx, i.tasksSvc, name, args)
	default:
		return nil, errors.Newf("unknown google tool: %s", name)
	}
}

func (i *Integration) hasService(name string) bool {
	if len(i.cfg.Services) == 0 {
		return name == "gmail" || name == "tasks"
	}
	for _, s := range i.cfg.Services {
		if strings.EqualFold(s, name) {
			return true
		}
	}
	return false
}
