import { test } from "node:test";
import assert from "node:assert/strict";
import type { Session } from "../src/bridge.ts";
import { startupResumeTargets } from "../src/startupResume.ts";

const session = (id: string, extra: Partial<Session> = {}): Session => ({
  id, name: id, tool: "copilot-cli", workingDir: "C:\\work",
  status: "stopped", runningHere: false, hasResumeId: true, autoResume: false, ...extra,
});

test("previously active sessions resume without either auto-resume setting", () => {
  const sessions = [session("closed"), session("crashed", { status: "failed" }), session("manually-stopped")];
  assert.deepEqual(startupResumeTargets(sessions, false, new Set(["closed", "crashed"])).map(s => s.id), ["closed", "crashed"]);
});

test("startup resume preserves safety guards and opt-in behavior", () => {
  const sessions = [
    session("local", { runningHere: true }), session("other-window", { status: "running" }),
    session("starting", { status: "starting" }), session("missing", { hasResumeId: false }),
    session("unsupported", { resumeNote: "Conversation unavailable" }),
    session("opted-in", { autoResume: true }), session("stopped"),
  ];
  assert.deepEqual(startupResumeTargets(sessions, false, new Set(sessions.map(s => s.id))).map(s => s.id), ["opted-in", "stopped"]);
  assert.deepEqual(startupResumeTargets(sessions, false, new Set()).map(s => s.id), ["opted-in"]);
  assert.deepEqual(startupResumeTargets(sessions, true, new Set()).map(s => s.id), ["opted-in", "stopped"]);
});
