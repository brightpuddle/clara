package gmail

import (
	"context"
	"encoding/json"

	"github.com/cockroachdb/errors"
	"github.com/mark3labs/mcp-go/mcp"
	"google.golang.org/api/gmail/v1"
)

// Tools returns the MCP tool definitions for the gmail.* namespace.
func Tools() []mcp.Tool {
	return []mcp.Tool{
		mcp.NewTool(
			"gmail.search",
			mcp.WithDescription("Search Gmail messages using standard Gmail query syntax."),
			mcp.WithString("query", mcp.Required(), mcp.Description("Gmail search query (e.g. 'is:unread in:inbox')")),
			mcp.WithNumber("max_results", mcp.Description("Maximum messages to return (default 20)")),
		),
		mcp.NewTool(
			"gmail.get",
			mcp.WithDescription("Get a Gmail message by ID."),
			mcp.WithString("message_id", mcp.Required(), mcp.Description("Gmail message ID")),
			mcp.WithString("format", mcp.Description("Response format: minimal, full, raw, metadata (default metadata)")),
		),
		mcp.NewTool(
			"gmail.archive",
			mcp.WithDescription("Archive a Gmail message by removing the INBOX label."),
			mcp.WithString("message_id", mcp.Required(), mcp.Description("Gmail message ID")),
		),
		mcp.NewTool(
			"gmail.label",
			mcp.WithDescription("Add or remove labels on a Gmail message."),
			mcp.WithString("message_id", mcp.Required(), mcp.Description("Gmail message ID")),
			mcp.WithArray("add_labels", mcp.Description("Label IDs to add"), mcp.WithStringItems()),
			mcp.WithArray("remove_labels", mcp.Description("Label IDs to remove"), mcp.WithStringItems()),
		),
	}
}

// CallTool executes a gmail.* tool call.
func CallTool(ctx context.Context, svc *gmail.Service, name string, args map[string]any) ([]byte, error) {
	if svc == nil {
		return nil, errors.New("gmail service not initialized (check google credentials/token)")
	}

	switch name {
	case "gmail.search":
		query := stringArg(args, "query", "")
		if query == "" {
			return nil, errors.New("query is required")
		}
		maxRes := int64Arg(args, "max_results", 20)
		res, err := svc.Users.Messages.List("me").Q(query).MaxResults(maxRes).Context(ctx).Do()
		if err != nil {
			return nil, errors.Wrap(err, "search gmail messages")
		}
		return json.Marshal(res.Messages)

	case "gmail.get":
		msgID := stringArg(args, "message_id", "")
		if msgID == "" {
			return nil, errors.New("message_id is required")
		}
		format := stringArg(args, "format", "metadata")
		msg, err := svc.Users.Messages.Get("me", msgID).Format(format).Context(ctx).Do()
		if err != nil {
			return nil, errors.Wrap(err, "get gmail message")
		}
		return json.Marshal(msg)

	case "gmail.archive":
		msgID := stringArg(args, "message_id", "")
		if msgID == "" {
			return nil, errors.New("message_id is required")
		}
		req := &gmail.ModifyMessageRequest{
			RemoveLabelIds: []string{"INBOX"},
		}
		msg, err := svc.Users.Messages.Modify("me", msgID, req).Context(ctx).Do()
		if err != nil {
			return nil, errors.Wrap(err, "archive gmail message")
		}
		return json.Marshal(msg)

	case "gmail.label":
		msgID := stringArg(args, "message_id", "")
		if msgID == "" {
			return nil, errors.New("message_id is required")
		}
		req := &gmail.ModifyMessageRequest{
			AddLabelIds:    stringSliceArg(args, "add_labels"),
			RemoveLabelIds: stringSliceArg(args, "remove_labels"),
		}
		msg, err := svc.Users.Messages.Modify("me", msgID, req).Context(ctx).Do()
		if err != nil {
			return nil, errors.Wrap(err, "modify gmail message labels")
		}
		return json.Marshal(msg)

	default:
		return nil, errors.Newf("unknown gmail tool: %s", name)
	}
}

func stringArg(args map[string]any, key, def string) string {
	if v, ok := args[key].(string); ok && v != "" {
		return v
	}
	return def
}

func int64Arg(args map[string]any, key string, def int64) int64 {
	if v, ok := args[key].(float64); ok {
		return int64(v)
	}
	return def
}

func stringSliceArg(args map[string]any, key string) []string {
	raw, ok := args[key].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}
