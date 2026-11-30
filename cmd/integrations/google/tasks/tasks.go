package tasks

import (
	"context"
	"encoding/json"

	"github.com/cockroachdb/errors"
	"github.com/mark3labs/mcp-go/mcp"
	"google.golang.org/api/tasks/v1"
)

// Tools returns the MCP tool definitions for the gtasks.* namespace.
func Tools() []mcp.Tool {
	return []mcp.Tool{
		mcp.NewTool(
			"gtasks.list_lists",
			mcp.WithDescription("List all Google Tasks task lists."),
		),
		mcp.NewTool(
			"gtasks.list",
			mcp.WithDescription("List tasks in a Google Tasks list."),
			mcp.WithString("task_list_id", mcp.Description("Task list ID (defaults to '@default')")),
			mcp.WithBoolean("show_completed", mcp.Description("Include completed tasks (default false)")),
			mcp.WithNumber("max_results", mcp.Description("Maximum tasks to return (default 100)")),
		),
		mcp.NewTool(
			"gtasks.create",
			mcp.WithDescription("Create a new task in a Google Tasks list."),
			mcp.WithString("title", mcp.Required(), mcp.Description("Task title")),
			mcp.WithString("notes", mcp.Description("Task notes/description")),
			mcp.WithString("due", mcp.Description("Due date in RFC3339 format (optional)")),
			mcp.WithString("task_list_id", mcp.Description("Task list ID (defaults to '@default')")),
		),
		mcp.NewTool(
			"gtasks.complete",
			mcp.WithDescription("Mark a Google Task as completed."),
			mcp.WithString("task_id", mcp.Required(), mcp.Description("Task ID")),
			mcp.WithString("task_list_id", mcp.Description("Task list ID (defaults to '@default')")),
		),
		mcp.NewTool(
			"gtasks.update",
			mcp.WithDescription("Update a Google Task's title, notes, or due date."),
			mcp.WithString("task_id", mcp.Required(), mcp.Description("Task ID")),
			mcp.WithString("title", mcp.Description("Updated title")),
			mcp.WithString("notes", mcp.Description("Updated notes")),
			mcp.WithString("due", mcp.Description("Updated due date in RFC3339 format")),
			mcp.WithString("task_list_id", mcp.Description("Task list ID (defaults to '@default')")),
		),
	}
}

// CallTool executes a gtasks.* tool call.
func CallTool(ctx context.Context, svc *tasks.Service, name string, args map[string]any) ([]byte, error) {
	if svc == nil {
		return nil, errors.New("google tasks service not initialized (check google credentials/token)")
	}

	switch name {
	case "gtasks.list_lists":
		res, err := svc.Tasklists.List().Context(ctx).Do()
		if err != nil {
			return nil, errors.Wrap(err, "list google task lists")
		}
		return json.Marshal(res.Items)

	case "gtasks.list":
		listID := stringArg(args, "task_list_id", "@default")
		call := svc.Tasks.List(listID).Context(ctx).ShowCompleted(boolArg(args, "show_completed"))
		if maxRes := int64Arg(args, "max_results", 100); maxRes > 0 {
			call = call.MaxResults(maxRes)
		}
		res, err := call.Do()
		if err != nil {
			return nil, errors.Wrap(err, "list google tasks")
		}
		return json.Marshal(res.Items)

	case "gtasks.create":
		title := stringArg(args, "title", "")
		if title == "" {
			return nil, errors.New("title is required")
		}
		listID := stringArg(args, "task_list_id", "@default")
		t := &tasks.Task{
			Title: title,
			Notes: stringArg(args, "notes", ""),
			Due:   stringArg(args, "due", ""),
		}
		created, err := svc.Tasks.Insert(listID, t).Context(ctx).Do()
		if err != nil {
			return nil, errors.Wrap(err, "create google task")
		}
		return json.Marshal(created)

	case "gtasks.complete":
		taskID := stringArg(args, "task_id", "")
		if taskID == "" {
			return nil, errors.New("task_id is required")
		}
		listID := stringArg(args, "task_list_id", "@default")
		t, err := svc.Tasks.Get(listID, taskID).Context(ctx).Do()
		if err != nil {
			return nil, errors.Wrap(err, "get google task")
		}
		t.Status = "completed"
		updated, err := svc.Tasks.Update(listID, taskID, t).Context(ctx).Do()
		if err != nil {
			return nil, errors.Wrap(err, "complete google task")
		}
		return json.Marshal(updated)

	case "gtasks.update":
		taskID := stringArg(args, "task_id", "")
		if taskID == "" {
			return nil, errors.New("task_id is required")
		}
		listID := stringArg(args, "task_list_id", "@default")
		t, err := svc.Tasks.Get(listID, taskID).Context(ctx).Do()
		if err != nil {
			return nil, errors.Wrap(err, "get google task")
		}
		if v, ok := args["title"].(string); ok && v != "" {
			t.Title = v
		}
		if v, ok := args["notes"].(string); ok {
			t.Notes = v
		}
		if v, ok := args["due"].(string); ok {
			t.Due = v
		}
		updated, err := svc.Tasks.Update(listID, taskID, t).Context(ctx).Do()
		if err != nil {
			return nil, errors.Wrap(err, "update google task")
		}
		return json.Marshal(updated)

	default:
		return nil, errors.Newf("unknown gtasks tool: %s", name)
	}
}

func stringArg(args map[string]any, key, def string) string {
	if v, ok := args[key].(string); ok && v != "" {
		return v
	}
	return def
}

func boolArg(args map[string]any, key string) bool {
	v, _ := args[key].(bool)
	return v
}

func int64Arg(args map[string]any, key string, def int64) int64 {
	if v, ok := args[key].(float64); ok {
		return int64(v)
	}
	return def
}
