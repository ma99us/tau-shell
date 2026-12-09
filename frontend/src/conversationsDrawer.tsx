import { useEffect, useState } from "react";
import { ConfirmDialog } from "./dialogs";
import { app, Conversation, Session } from "./bridge";
import { Icon } from "./icons";
import { conversationDays, filterConversations } from "./conversations";
import { formatTokens } from "./usage";

export function NewConversationButton({ session, busy, onLaunch }: {
  session: Session;
  busy: boolean;
  onLaunch: (session: Session, mode: "fresh") => void;
}) {
  const [confirming, setConfirming] = useState(false);
  return <>
    <button className="text-button terminal-action icon-button" disabled={busy} aria-haspopup="dialog" aria-expanded={confirming} title="New conversation: close this session and start a fresh conversation (the current one stays in History)" aria-label="New conversation: close this session and start a fresh conversation" onClick={() => setConfirming(true)}><Icon name="newConversation" /></button>
    {confirming && <ConfirmDialog eyebrow="NEW CONVERSATION" title="Start a new conversation?" confirmLabel="New conversation"
      onConfirm={() => { setConfirming(false); onLaunch(session, "fresh"); }} onCancel={() => setConfirming(false)}>
      <p className="muted">{session.runningHere ? <><strong>{session.name}</strong> is running. It will be closed (the harness is asked to quit first) and restarted with an empty context.</> : <>This starts <strong>{session.name}</strong> with an empty context.</>} The current conversation stays in History, so you can return to it later.</p>
    </ConfirmDialog>}
  </>;
}

export function ConversationsDrawer({ session, busy, onResume, onClose, onError }: {
  session: Session;
  busy: boolean;
  onResume: (session: Session, harnessSessionId: string) => void;
  onClose: () => void;
  onError: (error: unknown) => void;
}) {
  const [list, setList] = useState<Conversation[] | null>(null);
  const [query, setQuery] = useState("");
  const [pending, setPending] = useState<Conversation | null>(null);
  const [note, setNote] = useState("");
  useEffect(() => {
    let cancelled = false;
    const load = (first: boolean) => app().ListConversations(session.id).then((items) => { if (!cancelled) setList(items ?? []); }).catch((error) => { if (!cancelled && first) { setList([]); onError(error); } });
    setList(null);
    void load(true);
    // A conversation the harness starts itself (for example /clear) shows up without reopening the panel.
    const timer = window.setInterval(() => void load(false), 6000);
    return () => { cancelled = true; window.clearInterval(timer); };
  }, [session.id, session.runningHere, onError]);
  const copyId = (id: string) => window.runtime.ClipboardSetText(id).then(() => setNote("Copied the conversation ID.")).catch(onError);
  const shown = filterConversations(list ?? [], query);
  return <aside className="file-drawer conversations-drawer" aria-label="Conversation history">
    <div className="file-drawer-head">
      <strong>History</strong>
    </div>
    <input className="conversation-search" type="search" placeholder="Filter by title, ID or model" value={query} onChange={(event) => setQuery(event.target.value)} />
    {session.runningHere && <div className="toolbar-popover-note">Resuming another conversation closes the running session first.</div>}
    <div className="file-tree">
      {list === null ? <div className="toolbar-popover-note">Loading...</div> : shown.length === 0 ? <div className="toolbar-popover-note">{list.length ? "No match." : "No conversations recorded yet."}</div> : shown.map((item) => <div className="conversation-row" key={item.harnessSessionId}>
        <div className="conversation-title" title={item.title || item.harnessSessionId}>{item.title || "(untitled)"}{item.current && <span className="conversation-badge">latest</span>}</div>
        <div className="conversation-meta">{conversationDays(item)}{item.model ? ` | ${item.model}` : ""}{item.tokens > 0 ? ` | ${formatTokens(item.tokens)}` : ""}</div>
        <div className="conversation-id" title={item.harnessSessionId}>{item.harnessSessionId}</div>
        {item.unavailable && <div className="conversation-warn">Cannot resume: {item.unavailable}</div>}
        <div className="conversation-actions">
          <button className="file-act" title="Copy the conversation ID" aria-label="Copy the conversation ID" onClick={() => void copyId(item.harnessSessionId)}><Icon name="copy" size={14} /></button>
          <button className="secondary-button" disabled={busy || (session.runningHere && item.current) || Boolean(item.unavailable)} title={session.runningHere && item.current ? "This conversation is running now" : session.runningHere ? "Close the running session and resume this conversation" : "Resume this conversation"} onClick={() => { if (item.current && !session.runningHere) { onResume(session, item.harnessSessionId); onClose(); } else setPending(item); }}>Resume</button>
        </div>
      </div>)}
    </div>
    {note && <div className="toolbar-popover-note">{note}</div>}
    {pending && <ConfirmDialog eyebrow="RESUME CONVERSATION" title={session.runningHere ? "Close the session and resume this conversation?" : "Resume this conversation?"} confirmLabel="Resume" confirmDisabled={busy}
      onConfirm={() => { const chosen = pending; setPending(null); onResume(session, chosen.harnessSessionId); onClose(); }} onCancel={() => setPending(null)}>
      {session.runningHere && <p className="muted"><strong>{session.name}</strong> is running. It will be closed (the harness is asked to quit first), then restarted on the chosen conversation.</p>}
      <p className="muted">It becomes the latest conversation for <strong>{session.name}</strong>: TauShell will resume it from now on. The current one stays in the history and can be chosen again.</p>
    </ConfirmDialog>}
  </aside>;
}
