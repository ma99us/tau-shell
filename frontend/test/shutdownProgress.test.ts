import assert from "node:assert/strict";
import test from "node:test";
import { visibleShutdown } from "../src/shutdownProgress.ts";
import type { ShutdownProgress } from "../src/bridge.ts";

const progress = (phase: ShutdownProgress["phase"], states: ShutdownProgress["sessions"][number]["state"][], error?: string): ShutdownProgress =>
  ({ phase, elapsedSeconds: 1, error, sessions: states.map((state, index) => ({ name: `S${index}`, state })) });

test("a clean finish hides the shutdown popup", () => {
  assert.equal(visibleShutdown(progress("done", ["stopped", "stopped"])), null);
});

test("force-stopped sessions keep the finished popup visible", () => {
  const forced = progress("done", ["stopped", "force-stopped"]);
  assert.equal(visibleShutdown(forced), forced);
});

test("stopping and failed phases stay visible", () => {
  const stopping = progress("stopping", ["stopping"]);
  const failed = progress("failed", ["failed"], "one session did not stop");
  assert.equal(visibleShutdown(stopping), stopping);
  assert.equal(visibleShutdown(failed), failed);
});
