// Run with `npm test` (Node runs this TypeScript directly; no test framework).
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import type { Terminal } from "@xterm/xterm";
import { answerPlan, attentionEdge, combineSignal, composeInjection, controlSendPlan, copilotPermission, hasCueSignal, highlightedIsYes, nextActivity, planSend, promptKind, readDraft, readHarnessSignal, readQueueDraft, reportedState, staleWorkingMs, workingWindowMs } from "../src/attention.ts";
import { hasActivityReader, setHarnesses, type HarnessInfo } from "../src/harnesses.ts";

// The same JSON the host serves; a Go test keeps it equal to the built-in manifests.
setHarnesses(JSON.parse(readFileSync(new URL("./fixtures/harnesses.json", import.meta.url), "utf8")) as HarnessInfo[]);

test("cues and phone answers come from the manifests", () => {
  assert.equal(hasCueSignal("claude-code"), true);
  assert.equal(hasCueSignal("copilot-cli"), true);
  assert.equal(hasCueSignal("gsd"), false);
  assert.equal(hasActivityReader("gsd"), true);
  assert.equal(hasCueSignal("unknown-harness"), false);
  assert.equal(readHarnessSignal("gsd", fakeTerminal(["", "? help"]), "\u2733"), undefined);
  assert.match(answerPlan("gsd", undefined, "", "yes").reason, /only verified/);
});

test("Yes is sent only when the highlighted choice is Yes", () => {
  assert.equal(highlightedIsYes(["Enter to confirm · Esc to cancel", "  Yes, I trust this folder", "❯ No, exit"]), false);
  assert.equal(highlightedIsYes(["❯ 1. Yes", "  2. No"]), true);
  assert.equal(highlightedIsYes(["  1. Yes", "  2. No"]), false);
  assert.deepEqual(answerPlan("copilot-cli", undefined, "", "yes").keys, []);
});

test("Copilot permission boxes are recognised and Yes needs the plain first choice", () => {
  const box = (marked: number) => [
    "│ Do you want to create C:\\tmp\\hello.txt?                       │",
    `│ ${marked === 1 ? "❯" : " "} 1. Yes                                                  │`,
    `│ ${marked === 2 ? "❯" : " "} 2. Yes, and don't ask again for file operations         │`,
    `│ ${marked === 3 ? "❯" : " "} 3. No, and tell Copilot what to do differently (Esc to stop) │`,
    "│ ↑/↓ to navigate · enter to select · esc to cancel              │",
  ];
  assert.deepEqual(copilotPermission(box(1)), { permission: true, yesHighlighted: true });
  assert.deepEqual(copilotPermission(box(2)), { permission: true, yesHighlighted: false });
  assert.deepEqual(copilotPermission(box(3)), { permission: true, yesHighlighted: false });
  // A plain picker with the same footer is not a permission request.
  assert.equal(copilotPermission(["│ Pick a model │", "│ ❯ 1. Yes-model │", "│ enter to select · esc to cancel │"]).permission, false);
});

test("reportedState marks only harness cues as cue and stale working as unknown", () => {
  const busy = { working: true, input: false, unseen: false };
  const quiet = { working: false, input: false, unseen: false };
  assert.deepEqual(reportedState("idle", quiet), { state: "idle", source: "cue" });
  assert.deepEqual(reportedState("input", quiet), { state: "input", source: "cue" });
  assert.deepEqual(reportedState("working", busy), { state: "working", source: "cue" });
  assert.deepEqual(reportedState("working", quiet), { state: "unknown", source: "cue" });
  assert.deepEqual(reportedState(undefined, busy), { state: "working", source: "heuristic" });
  assert.deepEqual(reportedState(undefined, quiet), { state: "idle", source: "heuristic" });
});

test("controlSendPlan refuses unsafe control sends and allows explicit mobile sends during work", () => {
  assert.equal(controlSendPlan(undefined, false, "").allowed, false);
  assert.equal(controlSendPlan("input", false, "").allowed, false);
  assert.equal(controlSendPlan("working", true, "").allowed, false);
  assert.equal(controlSendPlan("idle", true, "half typed").allowed, false);
  assert.equal(controlSendPlan("idle", true, "").allowed, true);
  assert.equal(controlSendPlan("working", false, "draft").allowed, true);
  assert.equal(controlSendPlan("input", true, "", true).allowed, true);
  assert.equal(controlSendPlan("working", true, "", false, true).allowed, true);
  assert.equal(controlSendPlan("idle", true, "half typed", false, true).allowed, true);
  assert.equal(controlSendPlan("input", true, "", false, true).allowed, false);
});

test("promptKind separates permission prompts from questions on verified harnesses only", () => {
  const permission = fakeTerminal(["Do you want to proceed?", "Esc to cancel · Tab to amend", ""]);
  const picker = fakeTerminal(["1. Red", "2. Blue", "Enter to select · ↑/↓ to navigate · Esc to cancel"]);
  assert.equal(promptKind("claude-code", permission), "permission");
  assert.equal(promptKind("claude-code", picker), "question");
  assert.equal(promptKind("copilot-cli", fakeTerminal(["Do you want to run ls?", "❯ 1. Yes", "  2. Yes, and don't ask again", "  3. No, and tell Copilot", "enter to select · esc to cancel"])), "permission");
  assert.equal(promptKind("copilot-cli", picker), "question");
  assert.equal(promptKind("gsd", picker), "unknown");
});

// Minimal xterm buffer: only what the signal reader touches.
function fakeTerminal(rows: string[], wrapped = new Set<number>(), baseY = 0): Terminal {
  return {
    rows: rows.length,
    buffer: { active: { baseY, getLine: (index: number) => {
      const y = index - baseY;
      return rows[y] === undefined ? undefined : { translateToString: () => rows[y], isWrapped: wrapped.has(y) };
    } } },
  } as unknown as Terminal;
}

// Cell-level fake for the draft readers; `dim` marks rows drawn as placeholder text.
function cellTerminal(rows: string[], dim = new Set<number>()): Terminal {
  const line = (y: number) => {
    const chars = Array.from(rows[y]);
    return {
      length: chars.length,
      translateToString: () => rows[y].replace(/\s+$/, ""),
      getCell: (x: number) => chars[x] === undefined ? undefined : { getChars: () => chars[x], isDim: () => dim.has(y), isInverse: () => false },
    };
  };
  return {
    rows: rows.length,
    buffer: { active: { baseY: 0, getNullCell: () => ({}), getLine: (y: number) => rows[y] === undefined ? undefined : line(y) } },
  } as unknown as Terminal;
}

const rule = "\u2500".repeat(60);
const copilotScreen = (input: string[], height = 40) => {
  const footer = [rule, ...input, rule, " Interactive \u00B7 Manual Approval \u00B7 @ files/sessions"];
  return [...Array<string>(height - footer.length).fill(""), ...footer];
};

test("Copilot drafts are read across wrapped rows, even when taller than 12 rows", () => {
  const wrapped = cellTerminal(copilotScreen(["\u276F review the changes on this", "  branch and list any bugs"]));
  assert.deepEqual(readQueueDraft(wrapped), { text: "review the changes on this branch and list any bugs", clipped: false });
  const tall = cellTerminal(copilotScreen(["\u276F row 0", ...Array.from({ length: 14 }, (_, index) => `  row ${index + 1}`)]));
  assert.equal(readDraft(tall), Array.from({ length: 15 }, (_, index) => `row ${index}`).join(" "));
  assert.equal(readQueueDraft(tall).clipped, false);
  assert.equal(readDraft(cellTerminal(copilotScreen(["\u276F"]))), "");
});

test("a Copilot input box at its height cap is flagged as possibly clipped", () => {
  // At 40 rows Copilot stops growing the box at 18 rows and scrolls the draft.
  const capped = cellTerminal(copilotScreen(["\u276F part", ...Array<string>(17).fill("  more")]));
  assert.equal(readQueueDraft(capped).clipped, true);
  // Other checks must still see a draft, so the queue and preset sends wait.
  assert.notEqual(readDraft(capped), "");
});

test("suggestion popups above the Copilot input are not read as the draft", () => {
  const popup = cellTerminal(copilotScreen(["\u276F review the changes in @"]).map((row, index, all) =>
    index === all.length - 8 ? "  \u276F @C:\\work\\project\\" : row));
  assert.equal(readDraft(popup), "review the changes in @");
});

test("without the ruled layout the single-row reader still applies", () => {
  const plain = cellTerminal(["", "> fix the tests", "", "  ? for shortcuts"]);
  assert.deepEqual(readQueueDraft(plain), { text: "fix the tests", clipped: false });
  const placeholder = cellTerminal(["", "> Try \"edit file\"", ""], new Set([1]));
  assert.equal(readDraft(placeholder), "");
});

const idle = { working: false, input: false, unseen: false };
const busy = { working: true, input: false, unseen: false };

test("Copilot cues stay within the footer, not earlier output across a blank boundary", () => {
  assert.equal(readHarnessSignal("copilot-cli", fakeTerminal(["Working (3s) esc to cancel", "", "x"]), ""), undefined);
  assert.equal(readHarnessSignal("copilot-cli", fakeTerminal(["", "Working (3s) esc to cancel", "x"]), ""), "working");
  assert.equal(readHarnessSignal("copilot-cli", fakeTerminal(["", "x", "? help"]), ""), "idle");
  assert.equal(readHarnessSignal("copilot-cli", fakeTerminal(["", "navigate · enter to select · esc to cancel", "? help"]), ""), "input");
  // The ask_user form uses a different footer than the selection prompt.
  assert.equal(readHarnessSignal("copilot-cli", fakeTerminal(["", "↑/↓ select · enter accept · tab next · ctrl+d decline · esc cancel", ""]), ""), "input");
});

test("work controls survive mode, approval, status verb and whitespace changes", () => {
  const statuses = [
    "Autopilot · Allow All · Working · 286 B esc esc interrupt",
    "Interactive · Manual Approval · Thinking (2m) · ESC to interrupt",
    "Plan · Suggest · Reasoning · control + c to stop",
    "Fleet · Executing tools · CTRL-C interrupt · shift+tab cycle mode",
    "Compacting · Escape to stop · 3 agents",
    "Thinking\u00a0·\u00a0Ctrl\u200b+\u200bC\u00a0to\u00a0interrupt",
  ];
  for (const tool of ["copilot-cli", "claude-code"]) {
    for (const status of statuses) {
      assert.equal(readHarnessSignal(tool, fakeTerminal([status, "shift+tab to cycle mode", ""]), "\u2733 Claude Code"), "working", `${tool}: ${status}`);
    }
  }
  // The legacy Copilot footer used cancel rather than interrupt.
  assert.equal(readHarnessSignal("copilot-cli", fakeTerminal(["Working (3s) esc to cancel"]), ""), "working");
});

test("wrapped footer controls are reassembled without mixing separate rows", () => {
  for (const tool of ["copilot-cli", "claude-code"]) {
    for (const [parts, wrap] of [
      [["Working · ctrl+", "c to interrupt", ""], 1],
      [["Working · ctrl+c to ", "interrupt", ""], 1],
      [["Enter to ", "select · Escape to cancel", ""], 1],
    ] as const) {
      const state = parts[0].startsWith("Enter") ? "input" : "working";
      assert.equal(readHarnessSignal(tool, fakeTerminal([...parts], new Set([wrap]), 150), ""), state);
    }
    assert.equal(readHarnessSignal(tool, fakeTerminal(["Use ctrl+c to", "interrupt is a word in this output"]), ""), undefined);
    assert.equal(readHarnessSignal(tool, fakeTerminal(["ctrl+c to interrupt"], new Set([0])), ""), undefined);
  }
});

test("permission controls precede work and idle titles despite mode suffixes or reordered hints", () => {
  for (const tool of ["copilot-cli", "claude-code"]) {
    for (const footer of [
      "Plan · enter confirm · escape cancel · shift+tab cycle mode",
      "esc to cancel · Enter to select · Auto accept",
      "enter to accept · esc decline · tab next",
      "Esc back · Enter to submit · Shift+Tab previous",
    ]) {
      const terminal = fakeTerminal(["2 background agents running · ctrl+c interrupt", footer]);
      assert.equal(readHarnessSignal(tool, terminal, "\u25D1 Claude Code"), "input", `${tool}: ${footer}`);
      assert.equal(controlSendPlan(readHarnessSignal(tool, terminal, ""), true, "").allowed, false);
      assert.deepEqual(answerPlan(tool, terminal, "", "yes").keys, [], "broader detection must not broaden remote permission approval");
    }
  }
});

test("explicit active background work vetoes idle but completed tasks and mode labels do not", () => {
  for (const tool of ["copilot-cli", "claude-code"]) {
    for (const status of ["2 background agents running", "1 task active", "background agents: 12 working", "Running 3 background tasks"]) {
      assert.equal(readHarnessSignal(tool, fakeTerminal([status, "? help"]), "\u2733 Claude Code"), "working", status);
    }
    for (const status of ["0 background agents running", "2 background agents completed", "12 tasks inactive", "Manual Approval · Plan", "Working directory: C:\\work", "ctrl+c to exit", "shift+tab cycle modes"]) {
      assert.equal(readHarnessSignal(tool, fakeTerminal([status]), ""), undefined, `${tool}: ${status}`);
    }
  }
  assert.equal(readHarnessSignal("copilot-cli", fakeTerminal(["Plan · Manual Approval · ? for shortcuts"]), ""), "idle");
});

test("ruled drafts, transcript and tall input are excluded from footer status", () => {
  for (const tool of ["copilot-cli", "claude-code"]) {
    const title = tool === "claude-code" ? "\u2733 Claude Code" : "";
    const rows = [
      "Working · ctrl+c interrupt",
      "",
      rule,
      "\u276F explain ctrl+c interrupt and enter to select · esc to cancel",
      "  2 background agents running",
      rule,
      "? help",
    ];
    assert.equal(readHarnessSignal(tool, fakeTerminal(rows), title), "idle");
    assert.equal(readHarnessSignal(tool, fakeTerminal(copilotScreen(["\u276F example", ...Array<string>(16).fill("ctrl+c interrupt")])), title), tool === "claude-code" ? "idle" : undefined);
    const busyFooter = [rule, "\u276F", rule, "Interactive · Thinking · ctrl+c interrupt", "shift+tab cycle mode", ""];
    assert.equal(readHarnessSignal(tool, fakeTerminal(busyFooter), title), "working");
    const claudeSpinner = ["Synthesizing · esc to interrupt", rule, "\u276F", rule, "accept edits on · shift+tab cycle mode"];
    assert.equal(readHarnessSignal(tool, fakeTerminal(claudeSpinner), title), "working");
  }
});

test("footer scanning is bounded to visible rows even with large scrollback", () => {
  const reads: number[] = [];
  const baseY = 100_000;
  const terminal = fakeTerminal([...Array<string>(30).fill(""), "Working · ctrl+c interrupt", ...Array<string>(9).fill("")], new Set(), baseY);
  const getLine = terminal.buffer.active.getLine;
  terminal.buffer.active.getLine = (index: number) => {
    reads.push(index);
    return getLine(index);
  };
  assert.equal(readHarnessSignal("copilot-cli", terminal, ""), undefined);
  assert.equal(reads.length, 8, "one bounded footer read is reused across manifest rules");
  assert.ok(reads.every((index) => index >= baseY + terminal.rows - 8 && index < baseY + terminal.rows));
});

test("Claude cues come from the title, with the confirm footer meaning input", () => {
  const plain = fakeTerminal(["", ""]);
  assert.equal(readHarnessSignal("claude-code", plain, "\u2810 Claude Code"), "working");
  assert.equal(readHarnessSignal("claude-code", plain, "\u25D1 Claude Code"), "working");
  assert.equal(readHarnessSignal("claude-code", plain, "\u2733 Claude Code"), "idle");
  assert.equal(readHarnessSignal("claude-code", fakeTerminal(["Enter to confirm · Esc to cancel", ""]), "\u2733 Claude Code"), "input");
  assert.equal(readHarnessSignal("claude-code", fakeTerminal(["Do you want to proceed?", "Esc to cancel · Tab to amend", "", ""]), "\u2733 Claude Code"), "input");
  assert.equal(readHarnessSignal("claude-code", fakeTerminal(["Enter to select · ↑/↓ to navigate · Esc to cancel", "", ""]), "\u2733 Claude Code"), "input");
  assert.equal(readHarnessSignal("claude-code", fakeTerminal(["ctrl+g to edit in Notepad · ~\\.claude\\plans\\x.md  ⎿  /plan to preview"]), "\u2733 Claude Code"), "input");
  assert.equal(readHarnessSignal("unknown-tool", plain, "\u2810"), undefined);
});

test("Copilot Fusion Working footer keeps activity busy when log events lag", () => {
  const footer = "Working · 3m 47s ctrl+c interrupt";
  const screen = readHarnessSignal("copilot-cli", fakeTerminal(["", footer]), "");
  assert.equal(screen, "working");
  assert.equal(readHarnessSignal("copilot-cli", fakeTerminal([footer, "", "? help"]), ""), "idle");
  assert.equal(readHarnessSignal("copilot-cli", fakeTerminal(["", "Working directory: C:\\work"]), ""), undefined);
  for (const log of ["idle", "", undefined]) {
    const signal = combineSignal(screen, log);
    const activity = nextActivity(idle, signal, undefined, 100_000, true, true, true);
    assert.equal(activity.working, true);
    assert.equal(reportedState(signal, activity).state, "working");
    assert.equal(controlSendPlan(signal, true, "").allowed, false);
    assert.equal(attentionEdge(busy, activity, 10_000), undefined);
  }
});

test("signal conflicts prefer permission prompts then work, and allow a real idle transition", () => {
  assert.equal(combineSignal("working", "idle"), "working");
  assert.equal(combineSignal("idle", "working"), "working");
  assert.equal(combineSignal("input", "working"), "input");
  assert.equal(combineSignal("input", "idle"), "input");
  assert.equal(combineSignal("idle", "idle"), "idle");
  assert.equal(combineSignal(undefined, "idle"), "idle");
  assert.equal(combineSignal("idle", undefined), "idle");
  assert.equal(combineSignal(undefined, ""), undefined);
});

test("harness cue wins over output timing", () => {
  const now = 100_000;
  assert.equal(nextActivity(idle, "idle", now - 10, now, false).working, false);
  assert.equal(nextActivity(idle, "working", now - 1000, now, false).working, true);
});

test("a working cue with no recent output is stale", () => {
  const now = 100_000;
  assert.equal(nextActivity(busy, "working", now - staleWorkingMs, now, false).working, true);
  assert.equal(nextActivity(busy, "working", now - staleWorkingMs - 1, now, false).working, false);
  assert.equal(nextActivity(idle, "working", undefined, now, false).working, false);
});

test("cue tools ignore output timing when the cue is missing", () => {
  const now = 100_000;
  assert.equal(nextActivity(idle, undefined, now - 10, now, false, true).working, false);
  assert.equal(nextActivity(idle, undefined, now - 10, now, false, false).working, true);
});

test("activity readers ignore idle redraws and trust their working state", () => {
  const now = 100_000;
  assert.equal(nextActivity(idle, undefined, now - 10, now, false, false, true).working, false);
  assert.equal(nextActivity(idle, "working", undefined, now, false, false, true).working, true);
});

test("without a cue, recent output means working", () => {
  const now = 100_000;
  assert.equal(nextActivity(idle, undefined, now - workingWindowMs + 1, now, false).working, true);
  assert.equal(nextActivity(idle, undefined, now - workingWindowMs, now, false).working, false);
  assert.equal(nextActivity(idle, undefined, undefined, now, false).working, false);
});

test("finishing or prompting while unseen glows until seen", () => {
  const now = 100_000;
  assert.equal(nextActivity(busy, "idle", now, now, false).unseen, true);
  assert.equal(nextActivity(idle, "input", now, now, false).unseen, true);
  assert.equal(nextActivity(busy, "idle", now, now, true).unseen, false);
  assert.equal(nextActivity({ ...idle, unseen: true }, "idle", now, now, true).unseen, false);
  assert.equal(nextActivity({ ...idle, unseen: true }, "idle", now, now, false).unseen, true);
});

test("alerts fire once on edges", () => {
  assert.equal(attentionEdge(idle, { working: false, input: true }, 0), "input");
  assert.equal(attentionEdge({ ...idle, input: true }, { working: false, input: true }, 0), undefined);
  assert.equal(attentionEdge(busy, { working: false, input: false }, 5000), "done");
  assert.equal(attentionEdge(busy, { working: false, input: false }, 1000), undefined);
});

test("injected text joins the draft", () => {
  assert.equal(planSend("idle", true, "existing prompt"), "insert");
  assert.equal(planSend("idle", true, ""), "submit");
  assert.equal(planSend("working", true, ""), "submit");
  assert.equal(planSend(undefined, true, ""), "submit");
  assert.equal(planSend(undefined, true, "draft"), "insert");
  assert.equal(planSend(undefined, false, ""), "insert");
  assert.equal(planSend("input", true, ""), "blocked");
  assert.equal(composeInjection("", "/compact", true), "/compact");
  assert.equal(composeInjection("existing prompt", "/compact", false), "existing prompt /compact");
  assert.equal(composeInjection("existing prompt", "/model gpt-6-luna", true), "existing prompt /model gpt-6-luna");
  assert.equal(composeInjection("existing prompt ", "/compact", false), "existing prompt /compact");
  assert.equal(composeInjection("fix it", "add tests", true), ". add tests");
  assert.equal(composeInjection("", "review", false), "review. ");
});
