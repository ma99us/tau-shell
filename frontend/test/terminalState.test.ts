import { test } from "node:test";
import assert from "node:assert/strict";
import { terminalStateNotice } from "../src/terminalState.ts";

test("running state updates never write to the terminal", () => {
  assert.equal(terminalStateNotice({ status: "running" }), undefined);
  assert.equal(terminalStateNotice({ status: "running", lastError: "previous detail" }), undefined);
});

test("stopped and interrupted state notices retain their details", () => {
  assert.equal(terminalStateNotice({ status: "stopped" }), "\r\n[session stopped]\r\n");
  assert.equal(terminalStateNotice({ status: "failed", lastError: "launch failed" }), "\r\n[session interrupted: launch failed]\r\n");
  assert.equal(
    terminalStateNotice({ status: "stopped", lastError: "session process tree was force-terminated." }),
    "\r\n[session stopped: session process tree was force-terminated.]\r\n",
  );
});
