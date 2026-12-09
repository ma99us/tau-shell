import { useEffect, useId, useRef, useState, type KeyboardEvent } from "react";
import { createPortal } from "react-dom";
import { app, type PresetMenuData, type ResolvedPreset } from "./bridge";
import { activatePreset, filterPresetGroups, presetFilterThreshold, presetFoldKey, presetKeyAction, presetQueueAction, readPresetFolds, togglePresetFold } from "./presetMenuModel";
import { useDismiss } from "./useDismiss";
import type { SendFn } from "./harnessActions";

function PresetContextMenu({ x, y, preset, queueBlocked, onActivate, onQueue, onClose }: {
  x: number;
  y: number;
  preset: ResolvedPreset;
  queueBlocked: string;
  onActivate: () => void;
  onQueue: () => void;
  onClose: (restoreFocus?: boolean) => void;
}) {
  const ref = useRef<HTMLDivElement>(null);
  useDismiss(ref, () => onClose(), true, { resize: true });
  useEffect(() => { ref.current?.querySelector("button")?.focus(); }, []);
  const items = () => Array.from(ref.current?.querySelectorAll<HTMLButtonElement>("button:not(:disabled)") ?? []);
  return <div className="context-menu" role="menu" ref={ref} style={{ left: Math.max(0, Math.min(x, window.innerWidth - 216)), top: Math.max(0, Math.min(y, window.innerHeight - 90)) }}
    onContextMenu={(event) => event.preventDefault()}
    onKeyDown={(event) => {
      if (event.key === "Escape") { event.stopPropagation(); onClose(true); }
      if (event.key === "ArrowDown" || event.key === "ArrowUp") {
        event.preventDefault();
        const buttons = items();
        buttons.find((button) => button !== document.activeElement)?.focus();
      }
    }}>
    <button role="menuitem" className="context-menu-item" onClick={onActivate}>{preset.submit ? "Send now" : "Insert for editing"}</button>
    <button role="menuitem" className="context-menu-item" disabled={queueBlocked !== ""} title={queueBlocked || (preset.submit ? "Add to the queue" : "Edit before adding to the queue")} onClick={onQueue}>Queue</button>
  </div>;
}

export function PresetMenu({ sessionId, send, queueBlocked, onEnqueue, onEditQueue, onError, close }: {
  sessionId: string;
  send: SendFn;
  queueBlocked: string;
  onEnqueue: (text: string) => void;
  onEditQueue: (text: string) => void;
  onError: (error: unknown) => void;
  close: () => void;
}) {
  const [menu, setMenu] = useState<PresetMenuData | null>(null);
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [selected, setSelected] = useState("");
  const [folds, setFolds] = useState(() => readPresetFolds(localStorage));
  const [context, setContext] = useState<{ preset: ResolvedPreset; button: HTMLButtonElement; x: number; y: number } | null>(null);
  const [focusedHint, setFocusedHint] = useState<{ preset: ResolvedPreset; top: number; left: number } | null>(null);
  const [hoverHint, setHoverHint] = useState<typeof focusedHint>(null);
  const hint = context ? null : hoverHint ?? focusedHint;
  const hintId = useId();
  const rows = useRef(new Map<string, HTMLButtonElement>());
  const filter = useRef<HTMLInputElement>(null);
  const results = useRef<HTMLDivElement>(null);
  const edit = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    let current = true;
    app().GetPresetMenu(sessionId).then(
      (result) => { if (current) setMenu(result); },
      (failure) => { if (current) setError(failure instanceof Error ? failure.message : String(failure)); },
    );
    return () => { current = false; };
  }, [sessionId]);
  const groups = menu ? filterPresetGroups(menu, query, folds) : [];
  const visible = groups.flatMap((group) => group.folded ? [] : group.entries);
  const index = visible.findIndex((entry) => entry.id === selected);
  useEffect(() => {
    if (menu) (filter.current ?? rows.current.values().next().value ?? results.current?.querySelector("button") ?? edit.current)?.focus();
  }, [menu]);

  const activate = (preset: ResolvedPreset) => { activatePreset(preset, send); close(); };
  const queue = (preset: ResolvedPreset) => {
    const action = presetQueueAction(preset, queueBlocked !== "");
    if (!action) return;
    close();
    if (action.kind === "enqueue") onEnqueue(action.text);
    else onEditQueue(action.text);
  };
  const showHint = (preset: ResolvedPreset, element: HTMLButtonElement) => {
    const rect = element.getBoundingClientRect();
    return { preset, top: Math.max(4, Math.min(rect.top, window.innerHeight - 235)), left: Math.max(4, rect.left - Math.min(320, window.innerWidth - 8) - 8) };
  };
  const openContext = (preset: ResolvedPreset, button: HTMLButtonElement, x: number, y: number) => {
    setHoverHint(null);
    setFocusedHint(null);
    setContext({ preset, button, x, y });
  };
  const handleKeys = (event: KeyboardEvent<HTMLInputElement | HTMLButtonElement>, rowId?: string) => {
    if (event.defaultPrevented || context) return;
    const current = rowId ? visible.findIndex((entry) => entry.id === rowId) : index;
    const action = presetKeyAction(event.key, event.ctrlKey, query, current, visible.length, event.nativeEvent.isComposing);
    if (!action) return;
    event.preventDefault();
    event.stopPropagation();
    if (action.kind === "clear") {
      setQuery("");
      setSelected("");
      filter.current?.focus();
    } else if (action.kind === "move") {
      const item = visible[action.index];
      setSelected(item.id);
      const row = rows.current.get(item.id);
      if (!rowId) {
        row?.scrollIntoView({ block: "nearest" });
        if (row) setFocusedHint(showHint(item, row));
      } else row?.focus();
    } else if (action.kind === "queue") {
      queue(visible[current]);
    } else {
      activate(visible[current]);
    }
  };
  return <>
    {error && <div className="toolbar-popover-note error" role="alert">{error}</div>}
    {!menu && !error && <div className="toolbar-popover-note" role="status">Loading...</div>}
    {menu && menu.entries.length > presetFilterThreshold && <div className="toolbar-popover-form preset-filter">
      <input ref={filter} type="text" value={query} onChange={(event) => { setQuery(event.target.value); setSelected(""); setFocusedHint(null); setHoverHint(null); }}
        onBlur={() => setFocusedHint(null)} onKeyDown={(event) => handleKeys(event)} placeholder="Filter prompts" aria-label="Filter prompts" />
      <span className="preset-filter-status" role="status">{index >= 0 ? visible[index].name : `${visible.length} visible prompts`}</span>
    </div>}
    <div className="preset-results" ref={results} onScroll={() => setHoverHint(null)}>
      {menu && !groups.length && <div className="toolbar-popover-note">{query.trim() ? "No matching prompts." : "No presets yet."}</div>}
      {groups.map(({ name, entries, folded }) => <section key={name} className="preset-group" aria-label={name}>
        <button type="button" className="preset-group-toggle" aria-expanded={!folded} disabled={!!query.trim()} onClick={() => {
          const next = togglePresetFold(folds, name);
          setFolds(next);
          try { localStorage.setItem(presetFoldKey, JSON.stringify(next)); }
          catch (failure) { console.error("TauShell could not save prompt group preferences.", failure); }
        }}><span aria-hidden="true">{folded ? "+" : "-"}</span> {name}</button>
        {!folded && entries.map((preset) => <button type="button" className={`preset-row${selected === preset.id ? " preset-highlighted" : ""}`} key={preset.id}
          ref={(button) => { if (button) rows.current.set(preset.id, button); else rows.current.delete(preset.id); }}
          aria-describedby={hint?.preset.id === preset.id ? hintId : undefined}
          onFocus={(event) => { setSelected(preset.id); setFocusedHint(showHint(preset, event.currentTarget)); }}
          onBlur={() => setFocusedHint(null)}
          onMouseEnter={(event) => setHoverHint(showHint(preset, event.currentTarget))}
          onMouseLeave={() => setHoverHint(null)}
          onClick={() => activate(preset)}
          onKeyDown={(event) => {
            if (event.key === "ContextMenu" || (event.shiftKey && event.key === "F10")) {
              event.preventDefault();
              const rect = event.currentTarget.getBoundingClientRect();
              openContext(preset, event.currentTarget, rect.left, rect.bottom);
            } else handleKeys(event, preset.id);
          }}
          onContextMenu={(event) => { event.preventDefault(); openContext(preset, event.currentTarget, event.clientX, event.clientY); }}>
          <span className="preset-row-heading"><span>{preset.name}</span>{!preset.submit && <small>Edit first</small>}</span>
          {preset.description && <small className="preset-description">{preset.description}</small>}
        </button>)}
      </section>)}
    </div>
    <hr />
    <button type="button" ref={edit} onClick={() => { app().OpenPresetsFile().catch(onError); close(); }}>Edit presets...</button>
    {hint && createPortal(<div role="tooltip" id={hintId} className="preset-hint" style={{ left: hint.left, top: hint.top }}>
      {hint.preset.description && <div>{hint.preset.description}</div>}
      <div>{hint.preset.submit ? "Sends when the harness accepts a new prompt." : "Inserts for editing without pressing Enter."}</div>
      <div className="preset-hint-text">{hint.preset.text}</div>
    </div>, document.body)}
    {context && <PresetContextMenu {...context} queueBlocked={queueBlocked} onActivate={() => activate(context.preset)}
      onQueue={() => queue(context.preset)} onClose={(restoreFocus) => {
        setContext(null);
        if (restoreFocus) context.button.focus();
      }} />}
  </>;
}
