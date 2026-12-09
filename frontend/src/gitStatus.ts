import type { GitStatus } from "./bridge";

// Shares GetGitStatus between the sidebar and the session top bar, which poll
// the same sessions: one request in flight per session, and results reused for
// a short time. Reads after a git change pass fresh to skip the cache.
export const gitStatusMaxAgeMs = 2000;

type Entry = { at: number; value?: GitStatus | null; pending?: Promise<GitStatus | null>; generation: number };

export function createGitStatusCache(fetch: (id: string) => Promise<GitStatus | null>, now: () => number = Date.now) {
  const entries = new Map<string, Entry>();
  return (id: string, fresh = false): Promise<GitStatus | null> => {
    const entry = entries.get(id) ?? { at: 0, generation: 0 };
    entries.set(id, entry);
    if (!fresh) {
      if (entry.pending) return entry.pending;
      if (entry.value !== undefined && now() - entry.at < gitStatusMaxAgeMs) return Promise.resolve(entry.value);
    }
    const generation = ++entry.generation;
    const request = fetch(id).then((value) => {
      // An older request that finishes late must not replace a newer answer.
      if (entry.generation === generation) { entry.value = value; entry.at = now(); }
      return value;
    }).finally(() => { if (entry.pending === request) entry.pending = undefined; });
    entry.pending = request;
    return request;
  };
}

// Resolved at call time so tests can import this module without the Wails bridge.
export const gitStatus = createGitStatusCache((id) => window.go.main.App.GetGitStatus(id));
