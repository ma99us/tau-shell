import type { Session } from "./bridge.ts";

export function startupResumeTargets(sessions: Session[], all: boolean, interrupted: ReadonlySet<string>): Session[] {
  return sessions.filter((session) =>
    (all || session.autoResume || interrupted.has(session.id)) &&
    !session.runningHere && session.status !== "running" && session.status !== "starting" &&
    session.hasResumeId && !session.resumeNote);
}
