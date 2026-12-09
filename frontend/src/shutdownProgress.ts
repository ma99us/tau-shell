import type { ShutdownProgress } from "./bridge";

// How long a finished popup with force-stopped rows stays up if the window does not close.
export const forcedShutdownLingerMs = 5000;

// Which shutdown progress the popup should show: a clean finish hides it, but
// failures and force-stopped sessions stay visible so they are not missed.
export function visibleShutdown(progress: ShutdownProgress): ShutdownProgress | null {
  if (progress.phase !== "done") return progress;
  return progress.sessions.some((session) => session.state === "force-stopped") ? progress : null;
}
