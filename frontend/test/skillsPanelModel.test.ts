import assert from "node:assert/strict";
import { test } from "node:test";
import type { SkillRow } from "../src/bridge.ts";
import { describeNeeds, groupSkills, readSkillFolds, skillFoldKey, skillsNeedingAttention, toggleSkillFold } from "../src/skillsPanelModel.ts";

const row = (name: string, group: string, extra: Partial<SkillRow> = {}): SkillRow =>
  ({ name, description: `${name} does things`, source: "cookbook", enabled: true, group, ...extra });

const skills: SkillRow[] = [
  row("loose", ""),
  row("plan-only", "Plan"),
  row("pr-to-main", "Ship", { requires: ["github-pr-flow", "gone"] }),
  row("github-pr-flow", "Ship", { enabled: false }),
  row("jira-flow", "Jira", { personal: ["copilot-cli"], requires: ["github-pr-flow"] }),
];

test("groups keep host order with Other last and count the whole group", () => {
  const groups = groupSkills(skills, "", "all", []);
  assert.deepEqual(groups.map((group) => group.name), ["Plan", "Ship", "Jira", "Other"]);
  const ship = groups[1];
  assert.equal(ship.enabled, 1);
  assert.equal(ship.total, 2);
  assert.deepEqual(ship.items[0].needs, [{ name: "github-pr-flow", problem: "off" }, { name: "gone", problem: "missing" }]);
  assert.equal(describeNeeds(ship.items[0].needs), "Needs github-pr-flow (turned off). Needs gone (not offered)");
});

test("a personal copy or a turned-off caller needs nothing", () => {
  const groups = groupSkills(skills, "", "attention", []);
  assert.deepEqual(groups.flatMap((group) => group.items.map((item) => item.skill.name)), ["pr-to-main"]);
  assert.equal(skillsNeedingAttention(skills), 1);
  const off = skills.map((skill) => skill.name === "pr-to-main" ? { ...skill, enabled: false } : skill);
  assert.equal(skillsNeedingAttention(off), 0);
});

test("search and filters show matches inside folded groups and keep full counts", () => {
  const folds = toggleSkillFold([], "Ship");
  assert.equal(groupSkills(skills, "", "all", folds)[1].folded, true);
  const found = groupSkills(skills, "GITHUB", "all", folds);
  assert.deepEqual(found.map((group) => [group.name, group.folded, group.items.length, group.total]), [["Ship", false, 1, 2]]);
  assert.deepEqual(groupSkills(skills, "", "off", folds).map((group) => group.name), ["Ship"]);
  assert.deepEqual(groupSkills(skills, "nothing here", "all", []), []);
  assert.deepEqual(groupSkills(skills, "plan", "all", []).map((group) => group.name), ["Plan"]);
});

test("fold preferences round-trip and ignore junk", () => {
  const folds = toggleSkillFold(toggleSkillFold([], "Plan"), "Jira");
  assert.deepEqual(readSkillFolds({ getItem: (key) => key === skillFoldKey ? JSON.stringify(folds) : null }), ["Plan", "Jira"]);
  assert.deepEqual(toggleSkillFold(folds, "Plan"), ["Jira"]);
  assert.deepEqual(readSkillFolds({ getItem: () => "[1, \"Ship\"]" }), ["Ship"]);
  const error = console.error;
  console.error = () => {};
  try {
    assert.deepEqual(readSkillFolds({ getItem: () => "{" }), []);
  } finally {
    console.error = error;
  }
});
