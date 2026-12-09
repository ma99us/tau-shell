import { Fragment, ReactNode, useEffect, useMemo, useRef, useState } from "react";
import { app, CommandItem, HarnessWidgets, ResolvedPreset, Session } from "./bridge";
import { hasCueSignal, type SendPlan } from "./attention";
import { QueuePanel, useQueueLength } from "./queuePanel";
import { enqueuePrompt } from "./promptQueue";
import { Icon } from "./icons";
import { useDismiss } from "./useDismiss";
import { costBadge, fallbackMenu, rankingStatus, scoreBadge, splitModels, topModelCount } from "./modelMenu";
import type { ModelMenu, ModelOption } from "./bridge";

// What to do with text bound for the harness, given what its own UI is showing.
//  - "blocked": a permission/selection prompt is open; typed text could answer it.
//  - "submit": the prompt is empty, so type the text and press Enter.
//  - "insert": type the text only; the user presses Enter when ready.
export function sendNotice(plan: SendPlan, label: string): string {
  if (plan === "blocked") return "Not sent: the harness is waiting for an answer. Answer it in the terminal first.";
  if (plan === "submit") return `Sent ${label}. TauShell cannot confirm the harness applied it.`;
  return `Inserted ${label}; press Enter in the terminal when ready.`;
}

// pickerEntry, when set, is typed into the picker that `text` opens, then confirmed with Enter.
export type SendFn = (text: string, submit: boolean, label: string, pickerEntry?: string) => void;

export type PaletteItem = {
  id: string;
  group: string;
  label: string;
  hint?: string;
  run: () => void;
};

const mruKey = "taushell.palette-mru.v1";

export function readMru(): string[] {
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(mruKey) ?? "[]");
    return Array.isArray(parsed) ? parsed.filter((id): id is string => typeof id === "string").slice(0, 20) : [];
  } catch {
    return [];
  }
}

function writeMru(id: string) {
  try {
    localStorage.setItem(mruKey, JSON.stringify([id, ...readMru().filter((current) => current !== id)].slice(0, 20)));
  } catch (error) {
    console.error("TauShell could not save the command palette history.", error);
  }
}

// Subsequence match; lower score is better, -1 means no match.
export function fuzzyScore(query: string, text: string): number {
  if (!query) return 0;
  const haystack = text.toLowerCase();
  const direct = haystack.indexOf(query);
  if (direct >= 0) return direct;
  let position = 0;
  let gaps = 0;
  for (const character of query) {
    const found = haystack.indexOf(character, position);
    if (found < 0) return -1;
    gaps += found - position;
    position = found + 1;
  }
  return 100 + gaps;
}

function ToolbarMenu({ label, title, heading, disabled, up, className, onOpen, children }: {
  label: ReactNode;
  title: string;
  heading?: string;
  disabled?: boolean;
  up?: boolean;
  className?: string;
  onOpen?: () => void;
  children: (close: () => void) => ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  // No close on window blur: the queue panel's draft would be lost on Alt+Tab.
  useDismiss(root, () => setOpen(false), open);
  return <div className="toolbar-menu" ref={root}>
    <button className={`text-button terminal-action icon-button${className ? ` ${className}` : ""}`} aria-haspopup="menu" aria-expanded={open} disabled={disabled} title={title} aria-label={title}
      onClick={() => { if (!open) onOpen?.(); setOpen(!open); }}>{label}</button>
    {open && <div className={`toolbar-popover ${up ? "up" : ""}`} role="menu">{heading && <div className="toolbar-popover-head"><strong>{heading}</strong></div>}{children(() => setOpen(false))}</div>}
  </div>;
}

// Right-click menu for a prompt preset: send it now or add it to the session's prompt queue.
function PresetContextMenu({ x, y, queueBlocked, onSend, onQueue, onClose }: {
  x: number;
  y: number;
  queueBlocked: string;
  onSend: () => void;
  onQueue: () => void;
  onClose: () => void;
}) {
  const ref = useRef<HTMLDivElement>(null);
  useDismiss(ref, onClose);
  useEffect(() => { ref.current?.querySelector<HTMLButtonElement>("button:not(:disabled)")?.focus(); }, []);
  return <div className="context-menu" role="menu" ref={ref} style={{ left: Math.min(x, window.innerWidth - 216), top: Math.min(y, window.innerHeight - 90) }}
    onContextMenu={(event) => event.preventDefault()}
    onKeyDown={(event) => { if (event.key === "Escape") { event.stopPropagation(); onClose(); } }}>
    <button role="menuitem" className="context-menu-item" onClick={onSend}>Send now</button>
    <button role="menuitem" className="context-menu-item" disabled={queueBlocked !== ""} title={queueBlocked || "Add to the queue; it is sent when the harness is confirmed idle"} onClick={onQueue}>Queue</button>
  </div>;
}

export function InterruptButton({ interrupt }: { interrupt: () => void }) {
  return <button className="text-button terminal-action icon-button interrupt-button" title="Interrupt: stop the harness (Esc)" aria-label="Interrupt: stop the harness (Esc)" onClick={interrupt}><Icon name="interrupt" size={14} /></button>;
}

export function HarnessToolbar({ session, widgets, modelSupported, send, onError }: {
  session: Session;
  widgets: HarnessWidgets;
  modelSupported: boolean;
  send: SendFn;
  onError: (error: unknown) => void;
}) {
  const [presets, setPresets] = useState<ResolvedPreset[] | null>(null);
  const [presetError, setPresetError] = useState("");
  const [commands, setCommands] = useState<CommandItem[] | null>(null);
  const loadCommands = () => { app().GetCommands(session.id).then((list) => setCommands(list ?? null)).catch(() => setCommands(null)); };
  const [customModel, setCustomModel] = useState("");
  const [modelMenu, setModelMenu] = useState<ModelMenu | null>(null);
  const [modelNote, setModelNote] = useState("");
  const modelTimer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(modelTimer.current), []);
  const queued = useQueueLength(session.id);
  const [presetMenu, setPresetMenu] = useState<{ preset: ResolvedPreset; x: number; y: number } | null>(null);
  const queueBlocked = hasCueSignal(session.tool) ? "" : "This harness gives no idle signal, so prompts cannot be queued";
  const loadPresets = () => {
    setPresetMenu(null);
    app().GetPresets(session.id)
      .then((list) => { setPresets(list ?? []); setPresetError(""); })
      .catch((error) => { setPresets([]); setPresetError(error instanceof Error ? error.message : String(error)); });
  };
  const sendModel = (model: string, close: () => void) => {
    const id = model.trim();
    if (!id || (!widgets.modelPicker && /\s/.test(id))) { onError(new Error("Model IDs cannot contain spaces.")); return; }
    if (widgets.modelPicker) send(widgets.modelPicker, true, `model "${id}"`, id);
    else send(`/model ${id}`, true, `/model ${id}`);
    close();
  };
  const loadModels = (refresh = false) => {
    window.clearTimeout(modelTimer.current);
    const request = refresh ? app().RefreshModels(session.tool) : app().ListModels(session.tool);
    request
      .then((menu) => {
        setModelMenu(menu);
        setModelNote(refresh ? "Refreshed." : "");
        if (menu.probing) modelTimer.current = window.setTimeout(() => loadModels(), 3000);
      })
      .catch(() => { setModelMenu(fallbackMenu(widgets.models)); setModelNote(refresh ? "Refresh failed; showing the built-in list." : ""); });
  };
  const modelRow = (option: ModelOption, close: () => void) => <button role="menuitem" key={option.id} onClick={() => sendModel(option.id, close)}
    title={option.ranked ? `${option.meiName ?? option.label}: MEI rank ${option.rank}, score ${option.score.toFixed(1)}, cost ${option.cost}x. ${option.confidence ?? ""} Relative ranking; small gaps are not meaningful.` : option.id}>
    <span className="model-name">{option.label}</span>
    {option.ranked && <small className="model-badges"><span className="model-score">{scoreBadge(option)}</span>{costBadge(option) && <span className="model-cost">{costBadge(option)}</span>}</small>}
  </button>;
  return <div className="harness-actions">
    <ToolbarMenu heading="Prompt presets" label={<Icon name="prompts" />} title={queueBlocked ? "Prompts: send a saved prompt" : "Prompts: send a saved prompt (right-click to queue)"} onOpen={loadPresets}>
      {(close) => <>
        {presetError && <div className="toolbar-popover-note error">{presetError}</div>}
        {presets === null && <div className="toolbar-popover-note">Loading...</div>}
        {presets?.length === 0 && !presetError && <div className="toolbar-popover-note">No presets yet.</div>}
        {[presets?.filter((preset) => !preset.remote), presets?.filter((preset) => preset.remote)].map((group, index) => group && group.length > 0 && <Fragment key={index}>
          {index === 1 && presets?.some((preset) => !preset.remote) && <hr />}
          {group.map((preset) => <button role="menuitem" key={preset.name} title={preset.text}
            onClick={() => { send(preset.text, true, `"${preset.name}"`); close(); }}
            onContextMenu={(event) => { event.preventDefault(); setPresetMenu({ preset, x: event.clientX, y: event.clientY }); }}>{preset.name}</button>)}
        </Fragment>)}
        <hr />
        <button role="menuitem" onClick={() => { app().OpenPresetsFile().catch(onError); close(); }}>Edit presets...</button>
        {presetMenu && <PresetContextMenu x={presetMenu.x} y={presetMenu.y} queueBlocked={queueBlocked} onClose={() => setPresetMenu(null)}
          onSend={() => { send(presetMenu.preset.text, true, `"${presetMenu.preset.name}"`); setPresetMenu(null); close(); }}
          onQueue={() => { const text = presetMenu.preset.text.trim(); if (text) enqueuePrompt(session.id, text); setPresetMenu(null); close(); }} />}
      </>}
    </ToolbarMenu>
    {hasCueSignal(session.tool) && <ToolbarMenu heading="Queued prompts" className={queued > 0 ? "queue-nonempty" : undefined} label={<><Icon name="queue" />{queued > 0 && <span className="icon-badge">{queued}</span>}</>} title={queued > 0 ? `Queue (${queued}): prompts to send when the harness is idle` : "Queue: prompts to send when the harness is idle"}>
      {() => <QueuePanel session={session} />}
    </ToolbarMenu>}
    <ToolbarMenu heading="Command shortcuts" label={<Icon name="commands" />} title="Commands: send a harness slash command" onOpen={loadCommands}>
      {(close) => <>
        {(commands ?? widgets.commands.map((command): CommandItem => ({ ...command, submit: true }))).map((command) => <button role="menuitem" key={command.label} title={command.text}
          onClick={() => { send(command.text, command.submit, command.text); close(); }}>{command.label}<small>{command.text}</small></button>)}
        <hr />
        <button role="menuitem" title="Opens ~/.tau_shell/config.yaml. Add harness commands under commands:; changes show the next time this menu opens." onClick={() => { app().OpenCommandsFile().catch(onError); close(); }}>Edit commands...</button>
      </>}
    </ToolbarMenu>
    {modelSupported && <ToolbarMenu heading="Popular models" label={<Icon name="model" />} title="Model: ask the harness to switch model (sends /model)" onOpen={() => loadModels()}>
      {(close) => <>
        <button role="menuitem" onClick={() => { send(widgets.modelPicker ?? "/model", true, widgets.modelPicker ?? "/model"); close(); }}>Open the harness model picker<small>{widgets.modelPicker ?? "/model"}</small></button>
        <hr />
        {(() => {
          const menu = modelMenu ?? fallbackMenu(widgets.models);
          const { top, other, hidden } = splitModels(menu.options, topModelCount);
          return <>
            {top.length > 0 && <div className="toolbar-popover-note">Top coding models (MEI)</div>}
            {top.map((option) => modelRow(option, close))}
            {top.length > 0 && other.length > 0 && <div className="toolbar-popover-note">Other models</div>}
            {other.map((option) => modelRow(option, close))}
            {hidden > 0 && <div className="toolbar-popover-note">{hidden} more; use the custom ID below.</div>}
            <div className="toolbar-popover-note model-status">{menu.probing ? "Checking installed models... " : ""}{rankingStatus(menu)}{modelNote ? ` ${modelNote}` : ""}</div>
            <button role="menuitem" onClick={() => loadModels(true)}>Refresh ranking and models</button>
          </>;
        })()}
        <form className="toolbar-popover-form" onSubmit={(event) => { event.preventDefault(); sendModel(customModel, close); }}>
          <input value={customModel} onChange={(event) => setCustomModel(event.target.value)} placeholder={widgets.modelPicker ? "Search text" : "Custom model ID"} aria-label={widgets.modelPicker ? "Model search text" : "Custom model ID"} />
          <button type="submit" disabled={!customModel.trim()}>Send</button>
        </form>
      </>}
    </ToolbarMenu>}
    <button className="text-button terminal-action icon-button" title="Compact: compact the conversation" aria-label="Compact: compact the conversation" onClick={() => send(widgets.compactText, true, widgets.compactText)}><Icon name="compact" /></button>
      </div>;
}

export function CommandPalette({ items, onClose }: { items: PaletteItem[]; onClose: () => void }) {
  const [query, setQuery] = useState("");
  const [index, setIndex] = useState(0);
  const mru = useMemo(readMru, []);
  const visible = useMemo(() => {
    const needle = query.trim().toLowerCase();
    return items
      .map((item) => ({ item, score: fuzzyScore(needle, `${item.group} ${item.label}`) }))
      .filter((entry) => entry.score >= 0)
      .sort((a, b) => {
        if (!needle) {
          const left = mru.indexOf(a.item.id);
          const right = mru.indexOf(b.item.id);
          if (left !== right) return (left < 0 ? 1e6 : left) - (right < 0 ? 1e6 : right);
          return 0;
        }
        return a.score - b.score;
      })
      .map((entry) => entry.item)
      .slice(0, 40);
  }, [items, query, mru]);
  useEffect(() => setIndex(0), [query]);
  const list = useRef<HTMLDivElement>(null);
  useEffect(() => { list.current?.querySelector(".active")?.scrollIntoView({ block: "nearest" }); }, [index]);
  const choose = (item: PaletteItem | undefined) => {
    if (!item) return;
    writeMru(item.id);
    onClose();
    item.run();
  };
  return <div className="modal-backdrop palette-backdrop" onMouseDown={(event) => { if (event.target === event.currentTarget) onClose(); }}>
    <div className="palette" role="dialog" aria-modal="true" aria-label="Command palette">
      <input autoFocus value={query} placeholder="Type a command, prompt or session..." aria-label="Command palette search"
        onChange={(event) => setQuery(event.target.value)}
        onKeyDown={(event) => {
          if (event.key === "Escape") { event.preventDefault(); onClose(); }
          else if (event.key === "ArrowDown") { event.preventDefault(); setIndex((current) => Math.min(current + 1, visible.length - 1)); }
          else if (event.key === "ArrowUp") { event.preventDefault(); setIndex((current) => Math.max(current - 1, 0)); }
          else if (event.key === "Enter") { event.preventDefault(); choose(visible[index]); }
        }} />
      <div className="palette-list" ref={list} role="listbox">
        {visible.length === 0 && <div className="palette-empty">No matches.</div>}
        {visible.map((item, position) => <button key={item.id} role="option" aria-selected={position === index} className={position === index ? "active" : ""}
          onMouseEnter={() => setIndex(position)} onClick={() => choose(item)}>
          <span className="palette-group">{item.group}</span><span className="palette-label">{item.label}</span>{item.hint && <small>{item.hint}</small>}
        </button>)}
      </div>
    </div>
  </div>;
}
