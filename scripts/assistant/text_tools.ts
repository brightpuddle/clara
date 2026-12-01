/** Text-protocol tool calls for chat backends without native function calling. */

export type TextToolCall = { name: "clara_call_tool" | "delegate_to_opencode"; args: any };

function parseJsonLoose(raw: string): any {
  const t = raw.trim().replace(/^```(?:json)?\s*/i, "").replace(/\s*```$/, "");
  return t ? JSON.parse(t) : {};
}

/** Extracts a single text-protocol tool call from a model reply, or null if it is a final answer. */
export function parseTextToolCall(content: string): TextToolCall | { error: string } | null {
  const call = content.match(/<clara_call_tool>([\s\S]*?)<\/clara_call_tool>/i);
  if (call) {
    const name = call[1].match(/<tool_name>([\s\S]*?)<\/tool_name>/i)?.[1]?.trim();
    const rawArgs = call[1].match(/<arguments>([\s\S]*?)<\/arguments>/i)?.[1] ?? "{}";
    if (!name) return { error: "clara_call_tool block is missing <tool_name>" };
    try {
      return { name: "clara_call_tool", args: { tool_name: name, arguments: parseJsonLoose(rawArgs) } };
    } catch (e: any) {
      return { error: `Could not parse <arguments> as JSON: ${e.message}` };
    }
  }
  const del = content.match(/<delegate_to_opencode>([\s\S]*?)<\/delegate_to_opencode>/i);
  if (del) {
    const prompt = del[1].match(/<prompt>([\s\S]*?)<\/prompt>/i)?.[1]?.trim();
    const workdir = del[1].match(/<workdir>([\s\S]*?)<\/workdir>/i)?.[1]?.trim();
    if (!prompt) return { error: "delegate_to_opencode block is missing <prompt>" };
    return { name: "delegate_to_opencode", args: { prompt, workdir } };
  }
  return null;
}
