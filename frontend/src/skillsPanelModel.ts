import type { SkillRow } from "./bridge";

export const skillFoldKey = "taushell.skill-groups.v1";
export const otherSkillGroup = "Other";

export type SkillFilter = "all" | "on" | "off" | "attention";

export type SkillNeed = { name: string; problem: "off" | "missing" };

export type SkillItem = { skill: SkillRow; needs: SkillNeed[] };

export type SkillGroup = {
  name: string;
  items: SkillItem[];
  enabled: number;
  total: number;
  folded: boolean;
};

export function readSkillFolds(storage: Pick<Storage, "getItem">): string[] {
  try {
    const value: unknown = JSON.parse(storage.getItem(skillFoldKey) ?? "[]");
    return Array.isArray(value) ? value.filter((item): item is string => typeof item === "string") : [];
  } catch (error) {
    console.error("TauShell could not read skill group preferences.", error);
    return [];
  }
}

export function toggleSkillFold(folds: string[], group: string): string[] {
  return folds.includes(group) ? folds.filter((item) => item !== group) : [...folds, group];
}

// Mirrors the host's requirement warnings: an enabled skill without a personal
// copy needs every skill it calls to be offered and on, or a personal copy.
export function skillNeeds(skill: SkillRow, byName: Map<string, SkillRow>): SkillNeed[] {
  if (!skill.enabled || skill.personal?.length) return [];
  return (skill.requires ?? []).flatMap((name): SkillNeed[] => {
    const needed = byName.get(name);
    if (!needed) return [{ name, problem: "missing" }];
    if (needed.personal?.length || needed.enabled) return [];
    return [{ name, problem: "off" }];
  });
}

function matchesFilter(item: SkillItem, filter: SkillFilter): boolean {
  switch (filter) {
    case "on": return item.skill.enabled;
    case "off": return !item.skill.enabled;
    case "attention": return item.needs.length > 0;
    default: return true;
  }
}

function matchesQuery(item: SkillItem, group: string, needle: string): boolean {
  if (!needle) return true;
  return [item.skill.name, item.skill.description, group].some((part) => part.toLowerCase().includes(needle));
}

// Groups keep the host's order (manifest group or stage order, Other last).
// Counts cover the whole group; a search or filter shows only matches and
// opens folded groups without changing the saved folds.
export function groupSkills(skills: SkillRow[], query: string, filter: SkillFilter, folds: string[]): SkillGroup[] {
  const byName = new Map(skills.map((skill) => [skill.name, skill]));
  const groups = new Map<string, SkillItem[]>();
  for (const skill of skills) {
    const name = skill.group?.trim() || otherSkillGroup;
    const items = groups.get(name) ?? [];
    items.push({ skill, needs: skillNeeds(skill, byName) });
    groups.set(name, items);
  }
  if (groups.has(otherSkillGroup)) {
    const other = groups.get(otherSkillGroup)!;
    groups.delete(otherSkillGroup);
    groups.set(otherSkillGroup, other);
  }
  const needle = query.trim().toLowerCase();
  const narrowed = !!needle || filter !== "all";
  return [...groups].flatMap(([name, all]) => {
    const items = all.filter((item) => matchesFilter(item, filter) && matchesQuery(item, name, needle));
    if (!items.length) return [];
    return [{
      name,
      items,
      enabled: all.filter((item) => item.skill.enabled).length,
      total: all.length,
      folded: !narrowed && folds.includes(name),
    }];
  });
}

export function skillsNeedingAttention(skills: SkillRow[]): number {
  const byName = new Map(skills.map((skill) => [skill.name, skill]));
  return skills.filter((skill) => skillNeeds(skill, byName).length > 0).length;
}

export function describeNeeds(needs: SkillNeed[]): string {
  const off = needs.filter((need) => need.problem === "off").map((need) => need.name);
  const missing = needs.filter((need) => need.problem === "missing").map((need) => need.name);
  return [
    off.length ? `Needs ${off.join(", ")} (turned off)` : "",
    missing.length ? `Needs ${missing.join(", ")} (not offered)` : "",
  ].filter(Boolean).join(". ");
}
