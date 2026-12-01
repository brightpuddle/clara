import { expect, test } from "bun:test";
import { parseTextToolCall } from "./text_tools.ts";

test("final answers are not tool calls", () => {
  expect(parseTextToolCall("You have 3 reminders due today.")).toBeNull();
});

test("parses a clara_call_tool block", () => {
  const r = parseTextToolCall(
    'Sure.\n<clara_call_tool>\n<tool_name>zk.note_search</tool_name>\n<arguments>{"query": "budget"}</arguments>\n</clara_call_tool>'
  );
  expect(r).toEqual({
    name: "clara_call_tool",
    args: { tool_name: "zk.note_search", arguments: { query: "budget" } },
  });
});

test("arguments may be fenced or omitted", () => {
  const fenced = parseTextToolCall(
    "<clara_call_tool><tool_name>a.b</tool_name><arguments>```json\n{\"x\":1}\n```</arguments></clara_call_tool>"
  );
  expect(fenced).toEqual({ name: "clara_call_tool", args: { tool_name: "a.b", arguments: { x: 1 } } });
  const none = parseTextToolCall("<clara_call_tool><tool_name>tmux.session.list</tool_name></clara_call_tool>");
  expect(none).toEqual({ name: "clara_call_tool", args: { tool_name: "tmux.session.list", arguments: {} } });
});

test("bad JSON and missing name are reported as errors", () => {
  expect(parseTextToolCall("<clara_call_tool><tool_name>a.b</tool_name><arguments>{oops</arguments></clara_call_tool>")).toHaveProperty("error");
  expect(parseTextToolCall("<clara_call_tool><arguments>{}</arguments></clara_call_tool>")).toHaveProperty("error");
});

test("parses delegate_to_opencode", () => {
  const r = parseTextToolCall("<delegate_to_opencode><prompt> fix it </prompt><workdir>/tmp/x</workdir></delegate_to_opencode>");
  expect(r).toEqual({ name: "delegate_to_opencode", args: { prompt: "fix it", workdir: "/tmp/x" } });
  expect(parseTextToolCall("<delegate_to_opencode></delegate_to_opencode>")).toHaveProperty("error");
});
