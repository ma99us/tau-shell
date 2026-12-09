import { KeyboardEvent, ReactNode, useEffect, useId, useRef, useState } from "react";
import { useEscape } from "./useEscape";
import { DialogRequest, Session, ShutdownProgress } from "./bridge";
import appIcon from "./assets/appicon.png";

const dialogLabels: Record<DialogRequest["kind"], string> = { question: "CONFIRM", warning: "WARNING", error: "PROBLEM", info: "NOTICE" };

export function AppDialog({ request, onAnswer }: { request: DialogRequest; onAnswer: (choice: string) => void }) {
  // Escape is the dialog's cancel button; a single-button dialog just closes with it.
  const cancel = request.cancelButton || (request.buttons.length === 1 ? request.buttons[0] : "");
  useEscape(() => onAnswer(cancel), cancel !== "");
  const initial = request.buttons.includes(request.defaultButton) ? request.defaultButton : request.buttons[0];
  return <div className="modal-backdrop" role="alertdialog" aria-modal="true" aria-labelledby="app-dialog-title"><div className="modal confirm-modal">
    <div className="modal-heading"><div><p className="eyebrow">{dialogLabels[request.kind] ?? "NOTICE"}</p><h2 id="app-dialog-title">{request.title}</h2></div></div>
    <p className="muted dialog-message">{request.message}</p>
    <div className="modal-actions">{request.buttons.map((button) =>
      <button key={button} autoFocus={button === initial} className={button === initial ? "primary-button" : "secondary-button"} onClick={() => onAnswer(button)}>{button}</button>)}</div>
  </div></div>;
}

const focusableSelector = 'button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), a[href], [tabindex]:not([tabindex="-1"])';

// Keeps Tab and Shift+Tab inside a modal dialog.
function trapTab(event: KeyboardEvent<HTMLElement>) {
  if (event.key !== "Tab") return;
  const items = [...event.currentTarget.querySelectorAll<HTMLElement>(focusableSelector)];
  if (items.length === 0) return;
  const first = items[0];
  const last = items[items.length - 1];
  if (event.shiftKey && (document.activeElement === first || !event.currentTarget.contains(document.activeElement))) {
    event.preventDefault();
    last.focus();
  } else if (!event.shiftKey && document.activeElement === last) {
    event.preventDefault();
    first.focus();
  }
}

// A yes/no confirmation in the WAI-ARIA alert dialog pattern: it is labelled by
// its title and described by its body, starts on the safe Cancel button, keeps
// Tab inside, cancels on Escape, and returns focus to where it was opened from.
// A backdrop click does not dismiss it, so a stray click cannot cancel or confirm.
export function ConfirmDialog({ eyebrow, title, children, details, confirmLabel, onConfirm, onCancel, confirmDisabled = false, danger = false }: {
  eyebrow: string;
  title: ReactNode;
  children: ReactNode;
  // Controls shown below the description, such as options for the action.
  details?: ReactNode;
  confirmLabel: string;
  onConfirm: () => void;
  onCancel: () => void;
  confirmDisabled?: boolean;
  danger?: boolean;
}) {
  const id = useId();
  const [opener] = useState(() => document.activeElement instanceof HTMLElement ? document.activeElement : null);
  const dialogRef = useRef<HTMLDivElement>(null);
  useEscape(onCancel);
  useEffect(() => {
    const node = dialogRef.current;
    return () => {
      if (node?.isConnected) return;
      const active = document.activeElement;
      if (opener && opener !== document.body && opener.isConnected && (!active || active === document.body)) opener.focus();
    };
  }, [opener]);
  return <div className="modal-backdrop" role="alertdialog" aria-modal="true" aria-labelledby={`${id}-title`} aria-describedby={`${id}-body`}>
    <div className="modal confirm-modal" ref={dialogRef} onKeyDown={trapTab}>
      <div className="modal-heading"><div><p className="eyebrow">{eyebrow}</p><h2 id={`${id}-title`}>{title}</h2></div></div>
      <div id={`${id}-body`} className="confirm-body">{children}</div>
      {details}
      <div className="modal-actions">
        <button className="secondary-button" autoFocus onClick={onCancel}>Cancel</button>
        <button className={danger ? "danger-button" : "primary-button"} disabled={confirmDisabled} onClick={onConfirm}>{confirmLabel}</button>
      </div>
    </div>
  </div>;
}

const shutdownStateLabel = { stopping: "Stopping...", stopped: "Stopped", "force-stopped": "Force-stopped", failed: "Not stopped" } as const;

// The popup also reports how closing ended: failures keep TauShell open and
// stay until dismissed, and force-stopped sessions are marked on each row.
export function ShutdownPopup({ progress, onDismiss }: { progress: ShutdownProgress; onDismiss: () => void }) {
  const failed = progress.phase === "failed";
  useEscape(onDismiss, failed);
  const total = progress.sessions.length;
  const finished = progress.sessions.filter((session) => session.state === "stopped" || session.state === "force-stopped").length;
  const forced = progress.sessions.some((session) => session.state === "force-stopped");
  const message = failed
    ? `TauShell stayed open because closing did not finish.\n\n${progress.error || "See the diagnostics log for details."}`
    : progress.phase === "done" && forced
      ? "Sessions marked force-stopped did not exit in time, so TauShell ended their processes."
      : "Asking each session to exit cleanly. Anything still running after a short wait is force-stopped.";
  return <div className="modal-backdrop shutdown-backdrop" role="alertdialog" aria-modal="true" aria-labelledby="shutdown-title" aria-describedby="shutdown-message"><div className="modal shutdown-modal">
    <div className="shutdown-heading"><img className="shutdown-mark" src={appIcon} alt="" />
      <div><p className="eyebrow">{failed ? "PROBLEM" : "SHUTTING DOWN"}</p><h2 id="shutdown-title">{failed ? "Unable to close TauShell" : "Closing TauShell"}</h2></div></div>
    <p id="shutdown-message" className="muted dialog-message" aria-live="polite">{message}</p>
    <div className="shutdown-bar" role="progressbar" aria-valuemin={0} aria-valuemax={total} aria-valuenow={finished}><div className="shutdown-bar-fill" style={{ width: `${total ? (finished / total) * 100 : 0}%` }} /></div>
    <p className="muted shutdown-count">{finished} of {total} stopped - {progress.elapsedSeconds}s</p>
    <div className="shutdown-list">{progress.sessions.map((session, index) => <div key={`${session.name}-${index}`} className="shutdown-row">
      <span className="shutdown-marker">{session.state === "stopping" ? <span className="spinner" aria-hidden="true" /> : <span className={`status-dot ${session.state === "stopped" ? "online" : session.state === "failed" ? "failed" : "warn"}`} />}</span>
      <strong>{session.name}</strong><span className={`shutdown-state ${session.state === "force-stopped" ? "status-warn-text" : session.state === "failed" ? "status-failed-text" : ""}`}>{shutdownStateLabel[session.state]}</span>
    </div>)}</div>
    {failed && <div className="modal-actions"><button autoFocus className="primary-button" onClick={onDismiss}>Keep TauShell open</button></div>}
  </div></div>;
}
export function RenameDialog({ session, onClose, onRename }: { session: Session; onClose: () => void; onRename: (name: string) => void }) {
  const [name, setName] = useState(session.name);
  const trimmed = name.trim();
  useEscape(onClose);
  return <div className="modal-backdrop" onMouseDown={(event) => event.target === event.currentTarget && onClose()}><div className="modal confirm-modal">
    <div className="modal-heading"><div><p className="eyebrow">RENAME SESSION</p><h2>{session.name}</h2></div></div>
    <form onSubmit={(event) => { event.preventDefault(); if (trimmed) onRename(trimmed); }}>
      <label>Session name<input autoFocus maxLength={80} value={name} onFocus={(event) => event.target.select()} onChange={(event) => setName(event.target.value)} /></label>
      <div className="modal-actions"><button type="button" className="secondary-button" onClick={onClose}>Cancel</button><button className="primary-button" disabled={!trimmed || trimmed === session.name}>Rename</button></div>
    </form>
  </div></div>;
}
