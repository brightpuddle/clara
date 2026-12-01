#!/usr/bin/env bun
/**
 * ~/.config/clara/scripts/assistant/chat_router.ts
 *
 * Webex (1:1 Bot DM) Conversational Router for Clara.
 *
 * Features:
 * 1. Webex 1:1 Bot DM, plus the Discord #notify channel:
 *    - Replies in the room/channel you messaged from. Other Discord channels are outbound-only.
 *
 * 2. Mobile Voice Message Dictation (Local Whisper STT):
 *    - Automatically transcribes voice messages via `ffmpeg` + `whisper-cli`
 *      using a custom technical vocabulary prompt.
 *
 * 3. Conversational Tool-Using Assistant (`gpt-6-luna` default):
 *    - Full access to Calendar, Reminders, Mail, Webex, Discord, Obsidian ZK,
 *      Minimized Chrome, Taskwarrior, SQLite, Shell, and headless `opencode`.
 *
 * Agent session management lives in the OpenCode app, not here.
 */

import { Database } from "bun:sqlite";
import { parseArgs } from "node:util";
import { homedir, tmpdir } from "node:os";
import { join } from "node:path";
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { callTool, readEvent, runID, triggerID } from "../clara.ts";
import { parseTextToolCall } from "./text_tools.ts";
const HOME = homedir();
const STATE_DIR = join(HOME, ".local/share/clara");
const MODELS_DIR = join(STATE_DIR, "models");
mkdirSync(STATE_DIR, { recursive: true });
mkdirSync(MODELS_DIR, { recursive: true });

const ASSISTANT_DB_PATH = join(STATE_DIR, "assistant_state.db");
const CLARA_DB_PATH = join(STATE_DIR, "clara.db");
const DEFAULT_WEBEX_ROOM_ID =
  "Y2lzY29zcGFyazovL3VzL1JPT00vYWY2MTJmYTAtNDhmNy0xMWYxLThiOGItZmRjMDNjNDQzZGYz";
// Default LLM configuration: Local-First on Apple Silicon via MLX (Qwen 2.5-Coder 7B)
// Fallback to Copilot API gateway (gpt-6-luna / claude-sonnet) if CLARA_USE_CLOUD_LLM=true or MLX is unavailable.
const LOCAL_MLX_URL = process.env.CLARA_LOCAL_LLM_URL || "http://127.0.0.1:8080/v1";
const LOCAL_MLX_MODEL =
  process.env.CLARA_LOCAL_LLM_MODEL || "tier-local";

// Cloud LLM endpoint routed via Bifrost on :8080
const CLOUD_LLM_URL = process.env.CLARA_CLOUD_LLM_URL || "http://127.0.0.1:8080/v1";
const CLOUD_LLM_MODEL = process.env.CLARA_CLOUD_CHAT_MODEL || "copilot-local/gpt-6-luna";
const LLM_API_KEY =
  process.env.CLARA_LLM_API_KEY || "sk-bf-251735cb-c452-4ef8-89a1-f0e6b43f7d50";

const PREFER_CLOUD = process.env.CLARA_USE_CLOUD_LLM === "true";
const LLM_BASE_URL = PREFER_CLOUD ? CLOUD_LLM_URL : LOCAL_MLX_URL;
const LLM_MODEL = PREFER_CLOUD ? CLOUD_LLM_MODEL : LOCAL_MLX_MODEL;
const WHISPER_MODEL_PATH = join(MODELS_DIR, "ggml-base.en.bin");

const { values } = parseArgs({
  args: Bun.argv.slice(2),
  options: {
    prompt: { type: "string" },
    backend: { type: "string" },
    "dry-run": { type: "boolean", default: false },
    room: { type: "string" },
  },
  allowPositionals: true,
});

type Platform = "webex" | "discord";

// Discord chat is limited to this channel; it is otherwise outbound-only.
const DISCORD_CHAT_CHANNEL = "notify";

// ==========================================
// SQLite State Store (Deduplication + Memory)
// ==========================================
const stateDb = new Database(ASSISTANT_DB_PATH);
stateDb.exec(`
  CREATE TABLE IF NOT EXISTS processed_messages (
    message_id TEXT PRIMARY KEY,
    room_id TEXT,
    person_email TEXT,
    text TEXT,
    processed_at INTEGER
  );

  CREATE TABLE IF NOT EXISTS chat_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    room_id TEXT NOT NULL,
    role TEXT NOT NULL,
    content TEXT NOT NULL,
    created_at INTEGER NOT NULL
  );

  CREATE TABLE IF NOT EXISTS work_items (
    id TEXT PRIMARY KEY,
    source TEXT NOT NULL,
    sender TEXT,
    title TEXT NOT NULL,
    details TEXT,
    status TEXT NOT NULL DEFAULT 'open',
    reminder_id TEXT,
    prep_note_path TEXT,
    missing_tools TEXT,
    estimated_minutes INTEGER DEFAULT 15,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
  );

  DROP TABLE IF EXISTS agy_prompt_mirror;
  DROP TABLE IF EXISTS agy_hook_dedup;
`);

function isMessageProcessed(msgId: string): boolean {
  if (!msgId || msgId === "unknown" || msgId.startsWith("cli-")) return false;
  const row = stateDb
    .query("SELECT 1 FROM processed_messages WHERE message_id = ?")
    .get(msgId);
  return Boolean(row);
}

function markMessageProcessed(
  msgId: string,
  roomId: string,
  sender: string,
  text: string
) {
  if (!msgId || msgId === "unknown") return;
  stateDb
    .query(
      "INSERT OR IGNORE INTO processed_messages (message_id, room_id, person_email, text, processed_at) VALUES (?, ?, ?, ?, ?)"
    )
    .run(msgId, roomId, sender, text, Date.now());
}

function getRecentChatHistory(
  roomId: string,
  limit = 14
): Array<{ role: string; content: string }> {
  const rows = stateDb
    .query(
      `SELECT role, content FROM (
         SELECT id, role, content FROM chat_history
         WHERE room_id = ?
         ORDER BY id DESC LIMIT ?
       ) ORDER BY id ASC`
    )
    .all(roomId, limit) as Array<{ role: string; content: string }>;
  return rows || [];
}

function appendChatHistory(roomId: string, role: string, content: string) {
  stateDb
    .query(
      "INSERT INTO chat_history (room_id, role, content, created_at) VALUES (?, ?, ?, ?)"
    )
    .run(roomId, role, content, Date.now());
}

function clearChatHistory(roomId: string) {
  stateDb.query("DELETE FROM chat_history WHERE room_id = ?").run(roomId);
}

// ==========================================
// Reply Helper (Webex)
// ==========================================
function splitDiscordChunks(text: string, maxLen = 1900): string[] {
  if (text.length <= maxLen) return [text];
  const chunks: string[] = [];
  let remaining = text;
  while (remaining.length > maxLen) {
    let splitIdx = remaining.lastIndexOf("\n", maxLen);
    if (splitIdx < 400) splitIdx = maxLen;
    chunks.push(remaining.slice(0, splitIdx));
    remaining = remaining.slice(splitIdx).trimStart();
  }
  if (remaining.length > 0) chunks.push(remaining);
  return chunks;
}

async function sendReply(
  platform: Platform,
  targetId: string,
  markdown: string,
  isDryRun = false
) {
  console.log(`\n--- Reply [${platform}:${targetId}] ---\n${markdown}\n-----------------------\n`);
  if (isDryRun) return;

  if (platform === "discord") {
    for (const chunk of splitDiscordChunks(markdown)) {
      await callTool("discord.message.send" as any, { channel_id: targetId, content: chunk });
    }
    return;
  }

  try {
    await callTool("webex.notification.send" as any, {
      room_id: targetId,
      markdown,
    });
  } catch {
    await callTool("notify.send" as any, {
      message: markdown,
    });
  }
}

// ==========================================
// Local Whisper Voice Message Transcription
// ==========================================
async function ensureWhisperModel(): Promise<string> {
  if (existsSync(WHISPER_MODEL_PATH)) return WHISPER_MODEL_PATH;
  console.log("[chat_router] Downloading ggml-base.en.bin for local voice transcription...");
  const url =
    "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-base.en.bin";
  const resp = await fetch(url);
  if (!resp.ok) {
    throw new Error(`Failed to download Whisper model: ${resp.status}`);
  }
  const buf = new Uint8Array(await resp.arrayBuffer());
  writeFileSync(WHISPER_MODEL_PATH, buf);
  return WHISPER_MODEL_PATH;
}

async function transcribeVoiceAttachment(attachmentUrl: string): Promise<string> {
  const modelPath = await ensureWhisperModel();
  const id = `${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
  const rawPath = join(tmpdir(), `clara-voice-${id}.audio`);
  const wavPath = join(tmpdir(), `clara-voice-${id}.wav`);

  try {
    const resp = await fetch(attachmentUrl);
    if (!resp.ok) throw new Error(`Download audio failed: ${resp.status}`);
    writeFileSync(rawPath, new Uint8Array(await resp.arrayBuffer()));

    // Convert to 16kHz mono PCM WAV via ffmpeg
    const ff = Bun.spawn(
      [
        "/opt/homebrew/bin/ffmpeg",
        "-y",
        "-i",
        rawPath,
        "-ar",
        "16000",
        "-ac",
        "1",
        "-c:a",
        "pcm_s16le",
        wavPath,
      ],
      { stdout: "pipe", stderr: "pipe" }
    );
    await ff.exited;

    const whisper = Bun.spawn(
      [
        "/opt/homebrew/bin/whisper-cli",
        "-m",
        modelPath,
        "-f",
        wavPath,
        "--no-timestamps",
        "-nt",
        "--prompt",
        "Clara, opencode, tmux, Webex, Discord, Obsidian, Cisco, CML, Mac mini, MyPerformance, timesheet",
      ],
      { stdout: "pipe", stderr: "pipe" }
    );
    const out = await new Response(whisper.stdout).text();
    await whisper.exited;

    return out
      .split("\n")
      .map((l) => l.trim())
      .filter((l) => l && !l.startsWith("["))
      .join(" ")
      .trim();
  } finally {
    try {
      rmSync(rawPath, { force: true });
      rmSync(wavPath, { force: true });
    } catch {}
  }
}

// ==========================================
// Fast-Path Built-in Commands
// ==========================================
async function handleStatusCommand(): Promise<string> {
  let triggerRuns24h = 0;
  let failedRuns24h = 0;
  try {
    const db = new Database(CLARA_DB_PATH, { readonly: true });
    const since = Date.now() - 24 * 60 * 60 * 1000;
    const row = db
      .query(
        `SELECT count(*) as total,
                sum(case when status != 'success' then 1 else 0 end) as failed
         FROM trigger_runs WHERE started_at >= ?`
      )
      .get(since) as any;
    triggerRuns24h = Number(row?.total || 0);
    failedRuns24h = Number(row?.failed || 0);
    db.close();
  } catch {}

  let triggers: any[] = [];
  try {
    const proc = Bun.spawn(["clara", "trigger", "list", "--output", "json"], {
      stdout: "pipe",
      stderr: "pipe",
    });
    const out = await new Response(proc.stdout).text();
    const parsed = JSON.parse(out);
    if (Array.isArray(parsed)) triggers = parsed;
  } catch {}

  let tmuxSessions: any[] = [];
  try {
    const res = await callTool("tmux.session.list" as any, {});
    if (Array.isArray(res)) tmuxSessions = res;
  } catch {}

  let laptopStatus = "Offline (queued mode)";
  try {
    const proc = Bun.spawn(["clara", "mcp", "list", "--output", "json"], {
      stdout: "pipe",
      stderr: "pipe",
    });
    const out = await new Response(proc.stdout).text();
    const parsed = JSON.parse(out);
    const managed = parsed?.managed || [];
    const laptop = managed.find((m: any) => m.name === "laptop");
    if (laptop) {
      laptopStatus =
        laptop.status === "RUNNING" ? "Connected (VPN Ready)" : `${laptop.status}`;
    }
  } catch {}

  let mlxStatus = "Offline";
  try {
    const res = await fetch(`${LOCAL_MLX_URL}/chat/completions`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        Authorization: `Bearer ${LLM_API_KEY}`,
      },
      body: JSON.stringify({
        model: LOCAL_MLX_MODEL,
        messages: [{ role: "user", content: "ping" }],
        max_tokens: 1,
      }),
    });
    if (res.ok) mlxStatus = `Online (\`${LOCAL_MLX_MODEL.split("/")[1] || LOCAL_MLX_MODEL}\`)`;
  } catch {}

  const enabledCount = triggers.filter((t) => t.enabled !== false).length;
  const sessionNames =
    tmuxSessions.length > 0
      ? tmuxSessions.map((s) => `\`${s.name}\``).join(", ")
      : "None";

  return [
    `### Clara System Status`,
    `- **Coordinator Node:** Mac mini (64GB) — Online`,
    `- **Active Assistant Engine:** ${PREFER_CLOUD ? `Cloud (${CLOUD_LLM_MODEL})` : `Local MLX (${LOCAL_MLX_MODEL.split("/")[1] || LOCAL_MLX_MODEL})`}`,
    `- **Local MLX Apple Silicon Model:** ${mlxStatus}`,
    `- **Laptop VPN Satellite:** ${laptopStatus}`,
    `- **Active Triggers:** ${enabledCount} enabled (${triggers.length} total)`,
    `- **24h Automation Runs:** ${triggerRuns24h} total (${failedRuns24h} failed)`,
    `- **Active Tmux Sessions:** ${sessionNames}`,
  ].join("\n");
}

async function handleRunsCommand(): Promise<string> {
  try {
    const db = new Database(CLARA_DB_PATH, { readonly: true });
    const rows = db
      .query(
        `SELECT id, trigger_id, status, duration_ms, started_at, stderr
         FROM trigger_runs
         ORDER BY started_at DESC
         LIMIT 8`
      )
      .all() as any[];
    db.close();

    if (!rows || rows.length === 0) {
      return "No recent trigger runs recorded.";
    }

    let md = `### Recent Execution Runs\n`;
    for (const r of rows) {
      const icon = r.status === "success" ? "✅" : "❌";
      const timeStr = new Date(Number(r.started_at)).toLocaleTimeString("en-US", {
        hour: "numeric",
        minute: "2-digit",
      });
      const dur = r.duration_ms ? `${(Number(r.duration_ms) / 1000).toFixed(1)}s` : "-";
      md += `- ${icon} **${r.trigger_id}** (${dur} at ${timeStr}) — \`${r.id.slice(0, 8)}\`\n`;
      if (r.status !== "success" && r.stderr) {
        const snippet = String(r.stderr).trim().split("\n").slice(-1)[0]?.slice(0, 100);
        if (snippet) md += `  - *Error:* \`${snippet}\`\n`;
      }
    }
    return md;
  } catch (err: any) {
    return `Failed to query runs: ${err.message}`;
  }
}

async function handleTriggersCommand(): Promise<string> {
  try {
    const proc = Bun.spawn(["clara", "trigger", "list", "--output", "json"], {
      stdout: "pipe",
      stderr: "pipe",
    });
    const out = await new Response(proc.stdout).text();
    const triggers = JSON.parse(out) as any[];
    if (!Array.isArray(triggers) || triggers.length === 0) {
      return "No triggers registered.";
    }
    let md = `### Configured Triggers (${triggers.length})\n`;
    for (const t of triggers) {
      const state = t.enabled !== false ? "🟢" : "⚪";
      const info = t.schedule ? `\`${t.schedule}\`` : t.type;
      md += `- ${state} **${t.id}** (${info}) — ${t.name || t.description || ""}\n`;
    }
    return md;
  } catch (err: any) {
    return `Failed to list triggers: ${err.message}`;
  }
}

function getHelpMarkdown(): string {
  return [
    `### Clara Chat`,
    `**Commands (typed as slash commands):**`,
    `- \`/status\` (or \`status\`) — System health, triggers, and Laptop (\`sophia\`) VPN status`,
    `- \`/runs\` / \`/triggers\` / \`/run <id>\` — Inspect or trigger Clara workflows`,
    `- \`/code <prompt>\` — Run headless \`opencode\` task in \`~/.config/clara\``,
    `- \`/new\` — Reset chat memory for this channel`,
    `- Anything else is handled by the conversational assistant. Voice messages are transcribed.`,
    `Agent sessions are managed in the OpenCode app.`,
  ].join("\n");
}

// ==========================================
// Tool-Calling Agent Loop
// ==========================================
const AGENT_TOOLS = [
  {
    type: "function",
    function: {
      name: "clara_call_tool",
      description:
        "Invoke any Clara MCP tool by its fully-qualified name. Common tools:\n" +
        "- macos.events_list: { start_date: ISO, end_date: ISO }\n" +
        "- macos.reminders_list: { completed?: boolean, list_name?: string }\n" +
        "- macos.reminders_create: { title: string, list_name?: string, due_date?: ISO, priority?: number, notes?: string }\n" +
        "- macos.reminders_complete: { identifier: string }\n" +
        "- macos.mail_list_messages: { account?: string, mailbox?: string, unread_only?: boolean, limit?: number }\n" +
        "- macos.mail_get_message: { message_id: string }\n" +
        "- macos.mail_create_draft: { to: string[], subject: string, body: string }\n" +
        "- webex.rooms.list: { max?: number }\n" +
        "- webex.messages.list: { room_id: string, max?: number }\n" +
        "- webex.message.get: { message_id: string }\n" +
        "- webex.message.reply: { room_id: string, markdown: string }\n" +
        "- webex.interactive.request: { room_id: string, title: string, description: string, options?: string[], allow_text?: boolean }\n" +
        "- discord.channels.list: {}\n" +
        "- discord.channel.create: { name: string, topic?: string, category?: string }\n" +
        "- discord.channel.delete: { channel_id?: string, name?: string }\n" +
        "- discord.message.send: { channel_id: string, content: string }\n" +
        "- discord.interactive.request: { channel_id: string, title: string, description: string, options?: string[], allow_text?: boolean }\n" +
        "- zk.note_list: { folder?: string, tags?: string[] }\n" +
        "- zk.note_get: { note: string }\n" +
        "- zk.note_create: { title: string, folder?: string, content: string }\n" +
        "- zk.note_search: { query: string }\n" +
        "- chrome_nathan.navigate: { url: string, background?: boolean, foreground?: boolean }\n" +
        "- chrome_nathan.wait_for_load: { tab_id: number }\n" +
        "- chrome_nathan.read_page: { tab_id: number }\n" +
        "- chrome_nathan.cleanup_tabs: {}\n" +
        "- tmux.session.list: {}\n" +
        "- tmux.session.create: { name: string, command: string }\n" +
        "- tmux.pane.send_keys: { name: string, text?: string, enter?: boolean, raw_key?: string }\n" +
        "- tmux.pane.capture: { name: string, limit?: number }\n" +
        "- task.pending.list: { project?: string }\n" +
        "- task.create: { description: string, project?: string, priority?: string, due?: string }\n" +
        "- fs.read_file: { path: string }\n" +
        "- fs.write_file: { path: string, content: string }\n" +
        "- fs.list_directory: { path: string }\n" +
        "- shell.run: { command: string }",
      parameters: {
        type: "object",
        properties: {
          tool_name: {
            type: "string",
            description: "The Clara MCP tool name, e.g. 'macos.reminders_list' or 'discord.channels.list'",
          },
          arguments: {
            type: "object",
            description: "Arguments object for the tool",
          },
        },
        required: ["tool_name", "arguments"],
      },
    },
  },
  {
    type: "function",
    function: {
      name: "delegate_to_opencode",
      description:
        "Delegate a multi-file coding, workflow creation, or deep sysadmin task to headless `opencode run` with full repository and MCP access.",
      parameters: {
        type: "object",
        properties: {
          prompt: {
            type: "string",
            description: "Detailed task instructions for opencode",
          },
          workdir: {
            type: "string",
            description:
              "Working directory (defaults to ~/.config/clara; use /Users/nathan/src/clara/main for Clara core Go changes)",
          },
        },
        required: ["prompt"],
      },
    },
  },
];

async function runOpenCodeHeadless(prompt: string, workdir?: string): Promise<string> {
  const dir = workdir || join(HOME, ".config/clara");
  const proc = Bun.spawn(
    [
      "/opt/homebrew/bin/opencode",
      "run",
      "--dir",
      dir,
      "--dangerously-skip-permissions",
      prompt,
    ],
    {
      cwd: dir,
      stdout: "pipe",
      stderr: "pipe",
      env: {
        ...process.env,
        PATH: `/opt/homebrew/bin:/usr/local/bin:${HOME}/.go/bin:${process.env.PATH || ""}`,
      },
    }
  );

  const timeoutMs = 150_000;
  const timer = setTimeout(() => {
    try {
      proc.kill();
    } catch {}
  }, timeoutMs);

  const [stdout, stderr] = await Promise.all([
    new Response(proc.stdout).text(),
    new Response(proc.stderr).text(),
  ]);
  clearTimeout(timer);

  const cleanOut = stdout.replace(/\x1b\[[0-9;]*m/g, "").trim();
  const cleanErr = stderr.replace(/\x1b\[[0-9;]*m/g, "").trim();
  return cleanOut || cleanErr || "opencode completed with no output.";
}

// ==========================================
// Chat backend: "gateway" (OpenAI tool calling, default) or "llm" (Clara llm.generate
// with a text tool protocol, e.g. agy over ACP). Switch without a restart: the
// router runs once per message, so write the backend name to CHAT_BACKEND_FILE
// (or pass --backend / set CLARA_CHAT_BACKEND). Delete the file to go back.
// ==========================================
const CHAT_BACKEND_FILE = join(STATE_DIR, "chat_backend");
const CHAT_LLM_CATEGORY = process.env.CLARA_CHAT_LLM_CATEGORY || "fast";
const MAX_TOOL_RESULT_CHARS = 12000;

function chatBackend(): "gateway" | "llm" {
  let v = String(values.backend || process.env.CLARA_CHAT_BACKEND || "").trim();
  if (!v && existsSync(CHAT_BACKEND_FILE)) {
    try {
      v = readFileSync(CHAT_BACKEND_FILE, "utf8").trim();
    } catch {}
  }
  return v.toLowerCase() === "llm" ? "llm" : "gateway";
}

const TEXT_TOOL_PROTOCOL = `

## Tool use protocol (plain text)
You cannot call functions natively, and you must NOT use any built-in tools of your own. To use a Clara tool, reply with ONLY this block and nothing else:
<clara_call_tool>
<tool_name>zk.note_search</tool_name>
<arguments>{"query": "budget"}</arguments>
</clara_call_tool>
To hand a coding or workflow task to headless opencode, reply with ONLY:
<delegate_to_opencode>
<prompt>detailed instructions</prompt>
<workdir>optional working directory</workdir>
</delegate_to_opencode>
Make one tool call per reply. The result arrives in the next user message beginning with "TOOL_RESULT". When you have what you need, reply with the final answer in Markdown and no tool block.

Available Clara tools:
${(AGENT_TOOLS[0] as any).function.description}`;

async function runLlmAgent(
  historyKey: string,
  systemPrompt: string,
  history: Array<{ role: string; content: string }>,
  userMessage: string
): Promise<string> {
  const messages: Array<{ role: string; content: string }> = [
    { role: "system", content: systemPrompt + TEXT_TOOL_PROTOCOL },
    ...history,
    { role: "user", content: userMessage },
  ];

  for (let turn = 0; turn < 10; turn++) {
    const res: any = await callTool("llm.generate" as any, {
      category: CHAT_LLM_CATEGORY,
      messages,
    });
    const content = String(res?.message?.content ?? "").trim();
    if (!content) throw new Error("llm.generate returned no content");

    const parsed = parseTextToolCall(content);
    if (!parsed) {
      const finalContent = content.replace(/^\[assistant\]\s*/i, "").trim();
      appendChatHistory(historyKey, "user", userMessage);
      appendChatHistory(historyKey, "assistant", finalContent);
      return finalContent || "Done.";
    }

    messages.push({ role: "assistant", content });
    if ("error" in parsed) {
      messages.push({ role: "user", content: `TOOL_RESULT (error):\n${parsed.error}` });
      continue;
    }

    let result = "";
    let label = parsed.name as string;
    try {
      if (parsed.name === "clara_call_tool") {
        label = String(parsed.args.tool_name || "");
        console.log(`[chat_router] (llm) Calling Clara tool: ${label}`, JSON.stringify(parsed.args.arguments));
        const r = await callTool(label as any, parsed.args.arguments || {});
        result = typeof r === "string" ? r : JSON.stringify(r);
      } else {
        console.log(`[chat_router] (llm) Delegating to opencode: ${parsed.args.prompt}`);
        result = await runOpenCodeHeadless(parsed.args.prompt, parsed.args.workdir);
      }
    } catch (err: any) {
      result = JSON.stringify({ error: err.message });
    }
    if (result.length > MAX_TOOL_RESULT_CHARS) {
      result = result.slice(0, MAX_TOOL_RESULT_CHARS) + "\n...[truncated]";
    }
    messages.push({ role: "user", content: `TOOL_RESULT (${label}):\n${result}` });
  }
  return "Reached maximum tool-execution turns. Check `runs` or ask me to continue.";
}

async function runConversationalAgent(
  platform: Platform,
  targetId: string,
  userMessage: string,
  extraContext = "",
  channelName = ""
): Promise<string> {
  const historyKey = `${platform}:${targetId}`;
  const history = getRecentChatHistory(historyKey, 12);
  const nowStr = new Date().toLocaleString("en-US", {
    weekday: "long",
    year: "numeric",
    month: "long",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
    timeZoneName: "short",
  });

  const systemPrompt = `You are Clara, Nathan's autonomous personal AI assistant and supervisor daemon running on his 64GB M4 Mac mini (host: eve).
Current local time: ${nowStr}.
Active chat platform: ${platform} (channel/room: ${channelName ? `#${channelName} (${targetId})` : targetId}).
${extraContext}

Your capabilities & operating principles:
1. You have direct access to Nathan's Apple Calendar, Apple Reminders, Apple Mail (Exchange & Google), Webex spaces/messages, Discord server channels, Obsidian Vault (~/notes), Minimized Chrome browser automation (chrome_nathan.*), Tmux sessions (tmux.*), Taskwarrior (task.*), and local shell/filesystem via \`clara_call_tool\`.
   - To list tmux sessions, use \`tmux.session.list\`.
   - To capture pane output, use \`tmux.pane.capture\`.
2. When scraping Webex meeting transcripts or authenticated web pages, use \`chrome_nathan.navigate\` (which defaults to a minimized background worker window using Nathan's logged-in Chrome profile), \`chrome_nathan.wait_for_load\`, \`chrome_nathan.read_page\`, and then \`chrome_nathan.cleanup_tabs\`.
3. When Nathan asks to modify or build Clara scripts/triggers in \`~/.config/clara\` or Go code in \`/Users/nathan/src/clara/main\`, either inspect/edit directly via \`fs.*\` / \`shell.run\` or call \`delegate_to_opencode\`.
4. Keep responses concise, well-formatted in Markdown, and action-oriented. Once a tool has returned data, provide the final answer directly without calling the same tool again.`;

  if (chatBackend() === "llm") {
    try {
      return await runLlmAgent(historyKey, systemPrompt, history, userMessage);
    } catch (err: any) {
      console.warn(`[chat_router] llm backend failed (${err.message}); falling back to gateway`);
    }
  }

  const messages: any[] = [
    { role: "system", content: systemPrompt },
    ...history,
    { role: "user", content: userMessage },
  ];

  for (let turn = 0; turn < 10; turn++) {
    let resp: Response;
    try {
      resp = await fetch(`${LLM_BASE_URL}/chat/completions`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${LLM_API_KEY}`,
        },
        body: JSON.stringify({
          model: LLM_MODEL,
          messages,
          tools: AGENT_TOOLS,
          tool_choice: "auto",
        }),
      });
    } catch (fetchErr: any) {
      // If local MLX fails to connect, gracefully fall back to cloud Copilot endpoint
      if (LLM_BASE_URL === LOCAL_MLX_URL && CLOUD_LLM_URL) {
        console.warn(`[chat_router] Local MLX failed (${fetchErr.message}), falling back to cloud LLM...`);
        resp = await fetch(`${CLOUD_LLM_URL}/chat/completions`, {
          method: "POST",
          headers: {
            "Content-Type": "application/json",
            Authorization: `Bearer ${LLM_API_KEY}`,
          },
          body: JSON.stringify({
            model: CLOUD_LLM_MODEL,
            messages,
            tools: AGENT_TOOLS,
            tool_choice: "auto",
          }),
        });
      } else {
        throw fetchErr;
      }
    }

    if (!resp.ok) {
      const errText = await resp.text();
      // If local model returns HTTP error, attempt cloud fallback
      if (LLM_BASE_URL === LOCAL_MLX_URL && CLOUD_LLM_URL) {
        console.warn(`[chat_router] Local MLX returned ${resp.status}, falling back to cloud LLM...`);
        const fallbackResp = await fetch(`${CLOUD_LLM_URL}/chat/completions`, {
          method: "POST",
          headers: {
            "Content-Type": "application/json",
            Authorization: `Bearer ${LLM_API_KEY}`,
          },
          body: JSON.stringify({
            model: CLOUD_LLM_MODEL,
            messages,
            tools: AGENT_TOOLS,
            tool_choice: "auto",
          }),
        });
        if (!fallbackResp.ok) {
          throw new Error(`LLM API error (${fallbackResp.status}): ${(await fallbackResp.text()).slice(0, 300)}`);
        }
        resp = fallbackResp;
      } else {
        throw new Error(`LLM API error (${resp.status}): ${errText.slice(0, 300)}`);
      }
    }

    const data = (await resp.json()) as any;
    const msg = data.choices?.[0]?.message;
    if (!msg) {
      throw new Error("Empty response from LLM");
    }

    // Parse potential inline tool calls (e.g. ```json { "name": ... } ```, <tools>..., or <clara_call_tool>...)
    // if the local model rendered them into message.content instead of message.tool_calls
    if ((!msg.tool_calls || msg.tool_calls.length === 0) && msg.content) {
      const contentStr = String(msg.content);
      const jsonBlockMatch = contentStr.match(/```(?:json)?\s*(\{[\s\S]*?"name"[\s\S]*?\})\s*```/i);
      const toolTagMatch = contentStr.match(/<tools?>\s*(\{[\s\S]*?"name"[\s\S]*?\})\s*<\/tools?>/i);
      const xmlTagMatch = contentStr.match(/<clara_call_tool>[\s\S]*?<tool_name>([\s\S]*?)<\/tool_name>[\s\S]*?(?:<arguments>([\s\S]*?)<\/arguments>)?[\s\S]*?<\/clara_call_tool>/i);

      if (xmlTagMatch) {
        const toolName = xmlTagMatch[1].trim();
        let rawArgs = (xmlTagMatch[2] || "{}").trim();
        msg.tool_calls = [
          {
            id: `call_${Date.now()}`,
            type: "function",
            function: {
              name: "clara_call_tool",
              arguments: JSON.stringify({
                tool_name: toolName,
                arguments: rawArgs && rawArgs !== "{}" ? JSON.parse(rawArgs) : {},
              }),
            },
          },
        ];
      } else {
        const matchedJson = jsonBlockMatch?.[1] || toolTagMatch?.[1];
        if (matchedJson) {
          try {
            const parsedCall = JSON.parse(matchedJson);
            if (parsedCall.name) {
              msg.tool_calls = [
                {
                  id: `call_${Date.now()}`,
                  type: "function",
                  function: {
                    name: parsedCall.name,
                    arguments: typeof parsedCall.arguments === "string" ? parsedCall.arguments : JSON.stringify(parsedCall.arguments || {}),
                  },
                },
              ];
            }
          } catch {}
        }
      }
    }

    messages.push(msg);

    if (!msg.tool_calls || msg.tool_calls.length === 0) {
      const finalContent = String(msg.content || "").trim();
      appendChatHistory(historyKey, "user", userMessage);
      appendChatHistory(historyKey, "assistant", finalContent);
      return finalContent || "Done.";
    }

    for (const tc of msg.tool_calls) {
      const fnName = tc.function?.name;
      let fnArgs: any = {};
      try {
        fnArgs = JSON.parse(tc.function?.arguments || "{}");
      } catch {}

      let toolResultStr = "";
      try {
        if (fnName === "clara_call_tool") {
          const targetTool = String(fnArgs.tool_name || "");
          const targetArgs = fnArgs.arguments || {};
          console.log(`[chat_router] Calling Clara tool: ${targetTool}`, JSON.stringify(targetArgs));
          const res = await callTool(targetTool as any, targetArgs);
          toolResultStr = typeof res === "string" ? res : JSON.stringify(res);
        } else if (fnName.includes(".")) {
          // Model called the tool name directly (e.g. "tmux.session.list")
          console.log(`[chat_router] Calling Clara tool directly: ${fnName}`, JSON.stringify(fnArgs));
          const res = await callTool(fnName as any, fnArgs);
          toolResultStr = typeof res === "string" ? res : JSON.stringify(res);
        } else if (fnName === "delegate_to_opencode") {
          console.log(`[chat_router] Delegating to opencode: ${fnArgs.prompt}`);
          toolResultStr = await runOpenCodeHeadless(fnArgs.prompt, fnArgs.workdir);
        } else {
          toolResultStr = JSON.stringify({ error: `Unknown function: ${fnName}` });
        }
      } catch (err: any) {
        toolResultStr = JSON.stringify({ error: err.message });
      }

      if (toolResultStr.length > 16000) {
        toolResultStr = toolResultStr.slice(0, 16000) + "\n...[truncated]";
      }

      messages.push({
        role: "tool",
        tool_call_id: tc.id,
        content: toolResultStr,
      });
    }
  }

  return "Reached maximum tool-execution turns. Check `runs` or ask me to continue.";
}

// ==========================================
// Main Entrypoint
// ==========================================
async function main() {
  const isDryRun = Boolean(values["dry-run"]);
  let platform: Platform = "webex";
  let targetId = values.room || DEFAULT_WEBEX_ROOM_ID;
  let text = values.prompt || "";
  let messageId = `cli-${Date.now()}`;
  let sender = "nathan@local";
  let channelName = "";
  let channelTopic = "";
  let attachmentUrl = "";
  let attachmentType = "";

  if (!text) {
    const ev = await readEvent<any>();
    const d = ev?.data || {};
    messageId = d.message_id || ev.id || messageId;

    if (ev?.source === "discord" || d.channel_id) {
      // Discord chat is limited to the notify channel.
      if (String(d.channel_name || "").toLowerCase() !== DISCORD_CHAT_CHANNEL) return;
      platform = "discord";
      targetId = d.channel_id;
      sender = d.user || "discord-user";
      text = String(d.content || "").trim();
      channelName = d.channel_name || "";
      channelTopic = d.channel_topic || "";
      attachmentUrl = d.attachment_url || "";
      attachmentType = d.attachment_type || "";
    } else {
      targetId = d.room_id || targetId;
      sender = d.person_email || "";
      text = String(d.text || "").trim();
      // Only the 1:1 bot DM is handled; group spaces are ignored.
      if (d.room_type === "group") return;
    }
  }

  // Never respond to bot's own messages
  if (
    sender.toLowerCase().endsWith("@webex.bot") ||
    sender.toLowerCase().endsWith("@sparkbot.io")
  ) {
    return;
  }

  // Handle Voice Note / Audio Attachment Transcription
  if (
    attachmentUrl &&
    (attachmentType.startsWith("audio/") ||
      attachmentType.includes("ogg") ||
      /\.(ogg|mp3|m4a|wav|aac|opus)(\?|$)/i.test(attachmentUrl))
  ) {
    if (isMessageProcessed(messageId)) return;
    markMessageProcessed(messageId, targetId, sender, `[voice:${attachmentUrl}]`);
    try {
      const transcript = await transcribeVoiceAttachment(attachmentUrl);
      if (!transcript) {
        await sendReply(platform, targetId, "🎙️ Could not detect speech in audio note.", isDryRun);
        return;
      }
      await sendReply(platform, targetId, `🎙️ *Transcribed:* "${transcript}"`, isDryRun);
      text = text ? `${text}\n${transcript}` : transcript;
    } catch (err: any) {
      await sendReply(
        platform,
        targetId,
        `⚠️ Voice transcription failed: \`${err.message}\``,
        isDryRun
      );
      return;
    }
  } else {
    if (!text) return;
    if (isMessageProcessed(messageId)) return;
    markMessageProcessed(messageId, targetId, sender, text);
  }

  console.log(
    `[chat_router] Processing [${platform}:${channelName || targetId}] (id=${messageId}, sender=${sender}, run=${runID()}, trigger=${triggerID()}): ${text}`
  );

  const normalized = text.trim().replace(/^@?(?:clara|oswin)[,:]?\s+/i, "").trim();
  const lower = normalized.toLowerCase();

  try {
    // ========================================================
    // 1. Global Fast-Path Commands (Webex)
    // Supports commands starting with `/` or no prefix.
    // ========================================================
    const strippedLower = lower.replace(/^\//, "");

    if (strippedLower === "help" || strippedLower === "?") {
      await sendReply(platform, targetId, getHelpMarkdown(), isDryRun);
      return;
    }

    if (strippedLower === "status") {
      const out = await handleStatusCommand();
      await sendReply(platform, targetId, out, isDryRun);
      return;
    }

    if (strippedLower === "runs") {
      const out = await handleRunsCommand();
      await sendReply(platform, targetId, out, isDryRun);
      return;
    }

    if (strippedLower === "triggers") {
      const out = await handleTriggersCommand();
      await sendReply(platform, targetId, out, isDryRun);
      return;
    }

    if (strippedLower === "new" || strippedLower === "reset") {
      clearChatHistory(`${platform}:${targetId}`);
      await sendReply(platform, targetId, "Conversational context cleared.", isDryRun);
      return;
    }

    if (strippedLower.startsWith("run ")) {
      const targetTrigger = normalized.replace(/^[./]?run\s+/i, "").trim();
      await sendReply(platform, targetId, `Starting trigger \`${targetTrigger}\`...`, isDryRun);
      const proc = Bun.spawn(["clara", "trigger", "run", targetTrigger], {
        stdout: "pipe",
        stderr: "pipe",
      });
      const [stdout, stderr] = await Promise.all([
        new Response(proc.stdout).text(),
        new Response(proc.stderr).text(),
      ]);
      const code = await proc.exited;
      const summary =
        code === 0
          ? `✅ Trigger \`${targetTrigger}\` completed.\n\`\`\`text\n${stdout.trim().slice(-800)}\n\`\`\``
          : `❌ Trigger \`${targetTrigger}\` failed (exit ${code}):\n\`\`\`text\n${(stderr || stdout).trim().slice(-800)}\n\`\`\``;
      await sendReply(platform, targetId, summary, isDryRun);
      return;
    }

    if (strippedLower.startsWith("code ")) {
      const codePrompt = normalized.replace(/^[./]?code\s+/i, "").trim();
      await sendReply(platform, targetId, `Running \`opencode\` on: *${codePrompt}*...`, isDryRun);
      const out = await runOpenCodeHeadless(codePrompt);
      await sendReply(platform, targetId, out.slice(0, 3500), isDryRun);
      return;
    }

    // ========================================================
    // 2. Default: Conversational Tool-Using Agent Loop
    // ========================================================
    const answer = await runConversationalAgent(platform, targetId, normalized, "", channelName);
    await sendReply(platform, targetId, answer, isDryRun);
  } catch (err: any) {
    console.error(`[chat_router] Error:`, err);
    await sendReply(
      platform,
      targetId,
      `⚠️ **Clara Chat Router Error:** \`${err.message}\``,
      isDryRun
    );
  }
}

await main();
