import { useId, useState, useSyncExternalStore, type KeyboardEvent } from "react";
import type { Session } from "./bridge";
import { clearQueue, enqueuePrompt, getQueue, queuesVersion, removeQueued, resumeQueue, sendNextNow, subscribeQueues, updateQueued } from "./promptQueue";
import { Icon } from "./icons";

// Enter submits, Shift+Enter keeps the newline; IME composition is left alone.
function submitOnEnter(event: KeyboardEvent<HTMLTextAreaElement>, submit: () => void) {
  if (event.key !== "Enter" || event.shiftKey || event.nativeEvent.isComposing) return;
  event.preventDefault();
  submit();
}

export function useQueueLength(sessionId: string): number {
  useSyncExternalStore(subscribeQueues, queuesVersion);
  return getQueue(sessionId).items.length;
}

export function QueuePanel({ session, prefill, onDiscardPrefill }: {
  session: Session;
  prefill: { text: string } | null;
  onDiscardPrefill: () => void;
}) {
  useSyncExternalStore(subscribeQueues, queuesVersion);
  const queue = getQueue(session.id);
  const [text, setText] = useState("");
  const [editing, setEditing] = useState<number | null>(null);
  const [sendNote, setSendNote] = useState("");
  const [draft, setDraft] = useState("");
  const copy = (value: string) => { window.runtime.ClipboardSetText(value).catch((error) => console.error("TauShell could not copy the queued prompt.", error)); };
  const saveEdit = (itemId: number) => {
    const prompt = draft.trim();
    if (prompt) updateQueued(session.id, itemId, prompt);
    setEditing(null);
  };
  const add = (body: string) => {
    const prompt = body.trim();
    if (!prompt) return;
    enqueuePrompt(session.id, prompt);
    setText("");
  };
  return <div className="queue-panel">
    <div className="toolbar-popover-note">
      TauShell sends one prompt at a time when it confirms the harness is idle.
      The queue is saved on this PC. After restarting TauShell, click Send to resume.
      Use Ctrl+Enter in the terminal to queue your draft. Here, Enter adds a prompt and Shift+Enter starts a new line.
    </div>
    {queue.items.map((item, index) => editing === item.id ? <form className="queue-edit" key={item.id} onSubmit={(event) => { event.preventDefault(); saveEdit(item.id); }}>
      <textarea rows={3} autoFocus value={draft} onChange={(event) => setDraft(event.target.value)} onKeyDown={(event) => submitOnEnter(event, () => saveEdit(item.id))} aria-label="Edit queued prompt" />
      <div className="queue-edit-actions"><button type="submit" disabled={!draft.trim()}>Save</button><button type="button" onClick={() => setEditing(null)}>Cancel</button></div>
    </form> : <div className="queue-item" key={item.id}>
      <span className="queue-position">{index + 1}</span><span className="queue-text" title={item.text}>{item.text}</span>
      <button className="queue-remove" aria-label="Copy prompt" title="Copy" onClick={() => copy(item.text)}><Icon name="copy" size={13} /></button>
      <button className="queue-remove" aria-label="Edit prompt" title="Edit" onClick={() => { setEditing(item.id); setDraft(item.text); }}><Icon name="edit" size={13} /></button>
      <button className="queue-remove" aria-label="Remove from queue" title="Remove" onClick={() => removeQueued(session.id, item.id)}>x</button>
    </div>)}
    {queue.paused && <div className="toolbar-popover-note error">Paused: {queue.paused}. <button className="queue-link" onClick={() => resumeQueue(session.id)}>Resume queue</button></div>}
    {sendNote && <div className="toolbar-popover-note error">Not sent: {sendNote}.</div>}
    <div className="queue-actions">
      <button className="queue-send" disabled={queue.items.length === 0} title="Send the next prompt now and keep sending the rest as usual" onClick={() => setSendNote(sendNextNow({ id: session.id, tool: session.tool, runningHere: session.runningHere }, Date.now()))}>Send</button>
      {queue.items.length > 0 && <button className="queue-link" onClick={() => clearQueue(session.id)}>Clear queue</button>}
    </div>
    <hr />
    {prefill && <PresetQueueDraft prefill={prefill} onCancel={onDiscardPrefill}
      onAdd={(value) => { enqueuePrompt(session.id, value.trim()); onDiscardPrefill(); }} />}
    {!prefill && <form className="toolbar-popover-form queue-prompt-form" onSubmit={(event) => { event.preventDefault(); add(text); }}>
      <textarea rows={3} value={text} onChange={(event) => setText(event.target.value)} onKeyDown={(event) => submitOnEnter(event, () => add(text))} placeholder="Prompt to queue (Enter adds, Shift+Enter new line)" aria-label="Prompt to queue" />
      <button type="submit" disabled={!text.trim()}>Add</button>
    </form>}
  </div>;
}

function PresetQueueDraft({ prefill, onAdd, onCancel }: {
  prefill: { text: string };
  onAdd: (value: string) => void;
  onCancel: () => void;
}) {
  const [text, setText] = useState(prefill.text);
  const inputId = useId();
  return <form className="queue-edit" onSubmit={(event) => { event.preventDefault(); if (text.trim()) onAdd(text); }}>
    <label className="toolbar-popover-note" htmlFor={inputId}>Edit this preset before adding it to the queue.</label>
    <textarea id={inputId} rows={3} autoFocus value={text} onChange={(event) => setText(event.target.value)} />
    <div className="queue-edit-actions"><button type="submit" disabled={!text.trim()}>Add</button><button type="button" onClick={onCancel}>Cancel</button></div>
  </form>;
}
