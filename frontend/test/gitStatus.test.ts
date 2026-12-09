import test from "node:test";
import assert from "node:assert/strict";
import type { GitStatus } from "../src/bridge.ts";
import { createGitStatusCache, gitStatusMaxAgeMs } from "../src/gitStatus.ts";

const status = (branch: string) => ({ branch }) as GitStatus;

function harness() {
  let clock = 0;
  const calls: { id: string; resolve: (value: GitStatus | null) => void; reject: (error: Error) => void }[] = [];
  const read = createGitStatusCache((id) => new Promise((resolve, reject) => calls.push({ id, resolve, reject })), () => clock);
  return { read, calls, advance: (ms: number) => { clock += ms; } };
}

test("concurrent reads of one session share a single request", async () => {
  const { read, calls } = harness();
  const first = read("a");
  const second = read("a");
  read("b").catch(() => undefined);
  assert.deepEqual(calls.map((call) => call.id), ["a", "b"]);
  calls[0].resolve(status("main"));
  assert.equal((await first)?.branch, "main");
  assert.equal((await second)?.branch, "main");
});

test("recent results are reused and refreshed once they age out", async () => {
  const { read, calls, advance } = harness();
  const first = read("a");
  calls[0].resolve(status("main"));
  await first;
  advance(gitStatusMaxAgeMs - 1);
  assert.equal((await read("a"))?.branch, "main");
  assert.equal(calls.length, 1);
  advance(1);
  const next = read("a");
  assert.equal(calls.length, 2);
  calls[1].resolve(status("dev"));
  assert.equal((await next)?.branch, "dev");
});

test("a fresh read skips the cache and an older request cannot overwrite it", async () => {
  const { read, calls } = harness();
  const stale = read("a");
  const fresh = read("a", true);
  assert.equal(calls.length, 2);
  calls[1].resolve(status("after-sync"));
  await fresh;
  calls[0].resolve(status("before-sync"));
  assert.equal((await stale)?.branch, "before-sync");
  assert.equal((await read("a"))?.branch, "after-sync");
  assert.equal(calls.length, 2);
});

test("failures reach every waiter and are not cached", async () => {
  const { read, calls } = harness();
  const first = read("a");
  const second = read("a");
  calls[0].reject(new Error("git failed"));
  await assert.rejects(first, /git failed/);
  await assert.rejects(second, /git failed/);
  const retry = read("a");
  assert.equal(calls.length, 2);
  calls[1].resolve(null);
  assert.equal(await retry, null);
});
