import type { Session } from "./bridge";

export function statusLabel(status: string): string {
  return status === "failed" ? "interrupted" : status;
}

export function terminalStateNotice(session: Pick<Session, "status" | "lastError">): string | undefined {
  if (session.status === "running") return undefined;
  return `\r\n[session ${statusLabel(session.status)}${session.lastError ? `: ${session.lastError}` : ""}]\r\n`;
}
