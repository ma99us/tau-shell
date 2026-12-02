import { test } from "node:test";
import assert from "node:assert/strict";
import { claudeModifiedEnterInput, claudeShiftEnterCSIu } from "../src/terminalKeys.ts";

type KeyEvent = Pick<globalThis.KeyboardEvent, "type" | "key" | "shiftKey" | "ctrlKey" | "altKey" | "metaKey">;

const key = (overrides: Partial<KeyEvent>): KeyEvent => ({
  type: "keydown",
  key: "Enter",
  shiftKey: false,
  ctrlKey: false,
  altKey: false,
  metaKey: false,
  ...overrides,
});

test("Claude Shift+Enter maps to CSI-u once on keydown", () => {
  assert.equal(claudeModifiedEnterInput(key({ shiftKey: true }), "claude-code"), claudeShiftEnterCSIu);
  assert.equal(claudeModifiedEnterInput(key({ type: "keyup", shiftKey: true }), "claude-code"), "");
  assert.equal(claudeModifiedEnterInput(key({ type: "keypress", shiftKey: true }), "claude-code"), "");
});

test("non-Claude sessions keep default Enter handling", () => {
  assert.equal(claudeModifiedEnterInput(key({ shiftKey: true }), "copilot-cli"), null);
});

test("modified combinations except plain Shift+Enter are not remapped", () => {
  assert.equal(claudeModifiedEnterInput(key({}), "claude-code"), null);
  assert.equal(claudeModifiedEnterInput(key({ shiftKey: true, ctrlKey: true }), "claude-code"), null);
  assert.equal(claudeModifiedEnterInput(key({ shiftKey: true, altKey: true }), "claude-code"), null);
  assert.equal(claudeModifiedEnterInput(key({ shiftKey: true, metaKey: true }), "claude-code"), null);
});
