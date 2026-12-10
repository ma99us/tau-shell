import { test } from "node:test";
import assert from "node:assert/strict";
import { claudeModifiedEnterInput, claudeShiftEnterCSIu, finishImagePaste, isQueueShortcut, pasteFromClipboard, type ClipboardAccess } from "../src/terminalKeys.ts";

test("only plain Ctrl+Enter is the queue shortcut, for every harness", () => {
  const key = (over: Partial<KeyboardEvent>) => ({ key: "Enter", ctrlKey: true, shiftKey: false, altKey: false, metaKey: false, ...over });
  assert.equal(isQueueShortcut(key({})), true);
  assert.equal(isQueueShortcut(key({ ctrlKey: false })), false);
  assert.equal(isQueueShortcut(key({ shiftKey: true })), false);
  assert.equal(isQueueShortcut(key({ altKey: true })), false);
  assert.equal(isQueueShortcut(key({ key: "a" })), false);
});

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

const emptyClipboardError = () => { throw new Error("The operation completed successfully."); };
const clipboard = (text: () => string, image: boolean): ClipboardAccess => ({ readText: async () => text(), hasImage: async () => image });

async function ctrlV(access: ClipboardAccess, imageInput?: string) {
  const sent: string[] = [];
  await pasteFromClipboard(access, imageInput, (text) => sent.push(`paste:${text}`), (data) => sent.push(`input:${data}`));
  return sent;
}

test("Ctrl+V pastes clipboard text unchanged, even when an image is also present", async () => {
  assert.deepEqual(await ctrlV(clipboard(() => "hello", false), "\x1bv"), ["paste:hello"]);
  assert.deepEqual(await ctrlV(clipboard(() => "hello", true), "\x1bv"), ["paste:hello"]);
  assert.deepEqual(await ctrlV(clipboard(() => "hello", true)), ["paste:hello"]);
});

test("Ctrl+V with an image and no text sends the harness image-paste key", async () => {
  assert.deepEqual(await ctrlV(clipboard(emptyClipboardError, true), "\x1bv"), ["input:\x1bv"]);
  assert.deepEqual(await ctrlV(clipboard(() => "", true), "\x16"), ["input:\x16"]);
});

test("Ctrl+V sends nothing without text, without an image, or without a harness image key", async () => {
  assert.deepEqual(await ctrlV(clipboard(emptyClipboardError, false), "\x1bv"), []);
  assert.deepEqual(await ctrlV(clipboard(emptyClipboardError, true)), []);
});

test("Ctrl+V reports real clipboard failures without sending anything", async () => {
  const sent: string[] = [];
  await assert.rejects(pasteFromClipboard(clipboard(() => { throw new Error("Access is denied."); }, true), "\x1bv", (text) => sent.push(text), (data) => sent.push(data)), /Access is denied/);
  assert.deepEqual(sent, []);
});

test("Right-click paste without text sends the image key, or xterm's empty paste when there is no image", async () => {
  const sent: string[] = [];
  await finishImagePaste({ hasImage: async () => true }, "\x1bv", (text) => sent.push(`paste:${text}`), (data) => sent.push(`input:${data}`));
  await finishImagePaste({ hasImage: async () => false }, "\x1bv", (text) => sent.push(`paste:${text}`), (data) => sent.push(`input:${data}`));
  assert.deepEqual(sent, ["input:\x1bv", "paste:"]);
});