import assert from "node:assert/strict";
import { test } from "node:test";
import { composeInjection } from "../src/attention.ts";
import type { ResolvedPreset } from "../src/bridge.ts";
import { activatePreset, filterPresetGroups, preparePresetInsertion, presetFoldKey, presetKeyAction, presetQueueAction, readPresetFolds, togglePresetFold } from "../src/presetMenuModel.ts";

const template: ResolvedPreset = { id: "bug", kind: "template", group: "Templates", name: "Investigation", description: "Find the root cause", text: "Explain <bug>", submit: false };
const saved: ResolvedPreset = { id: "overview", kind: "local", group: "My prompts", name: "Overview", text: "Describe this repo", submit: true };

test("search respects group order and shows matches inside folded groups", () => {
  const menu = { entries: [template, saved], groups: ["My prompts", "Templates", "Other"] };
  const folds = togglePresetFold([], "Templates");
  assert.deepEqual(readPresetFolds({ getItem: (key) => key === presetFoldKey ? JSON.stringify(folds) : null }), folds);
  assert.deepEqual(filterPresetGroups(menu, "", folds).map(({ name, folded }) => [name, folded]), [["My prompts", false], ["Templates", true]]);
  for (const query of [" ROOT ", "investigation", "templates"]) {
    assert.deepEqual(filterPresetGroups(menu, query, folds), [{ name: "Templates", entries: [template], folded: false }]);
  }
  assert.deepEqual(filterPresetGroups(menu, "<bug>", folds), []);
});

test("keyboard actions wrap across visible results and do not act during composition", () => {
  assert.deepEqual(presetKeyAction("ArrowUp", false, "", -1, 2, false), { kind: "move", index: 1 });
  assert.deepEqual(presetKeyAction("ArrowDown", false, "", 1, 2, false), { kind: "move", index: 0 });
  assert.deepEqual(presetKeyAction("Escape", false, "plan", 0, 1, false), { kind: "clear" });
  assert.equal(presetKeyAction("Escape", false, "", 0, 1, false), null);
  assert.equal(presetKeyAction("Enter", false, "plan", 0, 1, true), null);
  assert.equal(presetKeyAction("Enter", false, "plan", -1, 1, false), null);
  assert.deepEqual(presetKeyAction("Enter", true, "plan", 0, 1, false), { kind: "queue" });
});

test("edit-first presets request insert-only delivery and a draft, never immediate queuing", () => {
  activatePreset(template, (text, submit, label, picker, verbatim) => {
    assert.deepEqual([text, submit, label, picker, verbatim], [template.text, false, '"Investigation"', undefined, true]);
  });
  assert.deepEqual(presetQueueAction(template, false), { kind: "edit", text: template.text });
  assert.deepEqual(presetQueueAction(saved, false), { kind: "enqueue", text: saved.text });
  assert.equal(presetQueueAction(template, true), null);
  assert.equal(composeInjection("", "Use the tracker skill to ", false, false), "Use the tracker skill to ");
  assert.equal(composeInjection("Context", "Use the tracker skill to ", false, false), ". Use the tracker skill to ");
  assert.ok(preparePresetInsertion("First\r\nsecond", false).error);
  assert.ok(preparePresetInsertion("First\x1b[201~", true).error);
  assert.deepEqual(preparePresetInsertion("First\r\nsecond", true), { text: "First\nsecond", paste: true });
});
