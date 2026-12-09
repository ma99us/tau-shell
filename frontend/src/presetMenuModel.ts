import type { PresetMenuData, ResolvedPreset } from "./bridge";
import type { SendFn } from "./harnessActions";

export const presetFilterThreshold = 8;
export const presetFoldKey = "taushell.preset-groups.v1";

export function readPresetFolds(storage: Pick<Storage, "getItem">): string[] {
  try {
    const value: unknown = JSON.parse(storage.getItem(presetFoldKey) ?? "[]");
    return Array.isArray(value) ? value.filter((item): item is string => typeof item === "string") : [];
  } catch (error) {
    console.error("TauShell could not read prompt group preferences.", error);
    return [];
  }
}

export function togglePresetFold(folds: string[], group: string): string[] {
  return folds.includes(group) ? folds.filter((item) => item !== group) : [...folds, group];
}

export function filterPresetGroups(menu: PresetMenuData, query: string, folds: string[]) {
  const needle = query.trim().toLowerCase();
  return menu.groups.flatMap((name) => {
    const entries = menu.entries.filter((item) => item.group === name &&
      (!needle || [item.name, item.description ?? "", name].some((part) => part.toLowerCase().includes(needle))));
    return entries.length ? [{ name, entries, folded: !needle && folds.includes(name) }] : [];
  });
}

export function presetKeyAction(key: string, ctrl: boolean, query: string, index: number, count: number, composing: boolean) {
  if (composing) return null;
  if (key === "Escape") return query ? { kind: "clear" } as const : null;
  if (!count) return null;
  if (key === "ArrowDown" || key === "ArrowUp") {
    const next = index < 0 ? (key === "ArrowDown" ? 0 : count - 1) : (index + (key === "ArrowDown" ? 1 : count - 1)) % count;
    return { kind: "move", index: next } as const;
  }
  return key === "Enter" && index >= 0 ? { kind: ctrl ? "queue" : "activate" } as const : null;
}

export function presetQueueAction(preset: Pick<ResolvedPreset, "submit" | "text">, blocked: boolean) {
  if (blocked || !preset.text.trim()) return null;
  return preset.submit ? { kind: "enqueue", text: preset.text.trim() } as const : { kind: "edit", text: preset.text } as const;
}

export function activatePreset(preset: ResolvedPreset, send: SendFn) {
  send(preset.text, preset.submit, `"${preset.name}"`, undefined, !preset.submit);
}

export function preparePresetInsertion(text: string, bracketedPaste: boolean) {
  const normalized = text.replace(/\r\n?/g, "\n");
  if (Array.from(normalized).some((character) => {
    const code = character.charCodeAt(0);
    return (code < 32 && character !== "\n" && character !== "\t") || (code >= 127 && code <= 159);
  })) return { error: "This preset contains terminal control characters. Nothing was inserted." } as const;
  const paste = /[\n\t]/.test(normalized);
  if (paste && !bracketedPaste) return { error: "This terminal cannot safely insert this preset's line breaks or tabs. Nothing was inserted." } as const;
  return { text: normalized, paste } as const;
}
