import { Component, DragEvent, ErrorInfo, KeyboardEvent, MouseEvent, ReactNode, useEffect, useRef, useState } from "react";
import { useEscape } from "./useEscape";
import { createRoot } from "react-dom/client";
import "@xterm/xterm/css/xterm.css";
import { app, DialogRequest, InstallResult, Session, SessionEvent, ShutdownProgress, SkillsView, SystemStatus, ToolStatus, ToolUpdate, UpdateResult, WSLAction, WSLStatus } from "./bridge";
import { HomePanelId, PanelFeedbackState } from "./homePanel";
import "./theme/base.css";
import "./theme/dark.css";
import "./theme/light.css";
import "./style.css";
import { Activity, AttentionKind, answerPlan, attentionEdge, combineSignal, freshLogState, hasCueSignal, logActivityCache, nextActivity, promptKind, readDraft, readHarnessSignal, readScreen, reportedState } from "./attention";
import { moveId } from "./order";
import { appearanceNow, initAppearance, saveAppearance, setAppearance, useAppearance } from "./theme/appearance";
import { clampFontScale, fontScale, parseAppearance, themeChoices } from "./theme/appearanceModel";
import { CommandPalette, PaletteItem } from "./harnessActions";
import { GearIcon, HomeIcon } from "./harnessIcons";
import { hasActivityReader, isHarness, setHarnesses } from "./harnesses";
import appIcon from "./assets/appicon.png";
import { errorDetails, reportFrontendFailure, isStoppedSessionError } from "./errors";
import { AppDialog, ShutdownPopup, RenameDialog } from "./dialogs";
import { NotesDialog } from "./sessionNotesView";
import { sessionColorStyle, SessionMenu, statusLabel, StateIcon } from "./sessionVisuals";
import { Home, SkillsActions, toolUsable, Setup } from "./home";
import { terminalInstances, lastInputAt, terminalTitles, echoWindowMs, fitInstances, waitForTerminal, sendToSession, controlSend, interruptSession, queueHooks, TerminalPane } from "./terminalPane";
import { terminalStateNotice } from "./terminalState";
import { ToastStack, useToasts } from "./toast";
import { APP_SCOPE } from "./toasts";
import { clearQueue, queuedTotal, restoreQueues, runQueues, setQueueForceSender, setQueueKicker, setQueuePersister, subscribeQueues } from "./promptQueue";
import { CreateSession } from "./createSession";
import { WorktreeDeleteChoice, WorktreeDeleteOptions, noWorktreeChoice } from "./worktreeDelete";
import { duplicateAndLaunch } from "./sessionActions";
import { clearPollFailure, shouldReportPollFailure } from "./polling";
import { Workspace, WorkspaceGroup, flattenWorkspaces, groupSessions, moveGroup, readCollapsed, summarize, writeCollapsed } from "./workspaces";
import { GroupControls } from "./workspaceView";
import { SessionTree } from "./sessionTree";
import { readRecentFolders, readTabs, recentFoldersKey, savedTabsKey, Tab, writeStored } from "./storage";

function homePanelForError(source: string): HomePanelId | undefined {
  if (source.startsWith("ui.phone-")) return "phone";
  if (source.startsWith("ui.control-")) return "control";
  if (source.startsWith("ui.secret")) return "secrets";
  if (source.includes("harness")) return "harnesses";
  if (source.includes("skill")) return "skills";
  if (source.includes("tool") || source === "ui.refresh") return "tools";
  if (source.includes("session") || source.includes("auto-resume")) return "sessions";
  return undefined;
}

window.addEventListener("error", (event) => {
  const details = errorDetails(event.error ?? event.message);
  reportFrontendFailure("window.error", event.error ?? event.message, `${details.stack}\n${event.filename}:${event.lineno}:${event.colno}`);
});
window.addEventListener("unhandledrejection", (event) => {
  reportFrontendFailure("window.unhandledrejection", event.reason);
});

class AppErrorBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false };

  static getDerivedStateFromError() {
    return { failed: true };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    reportFrontendFailure("react.render", error, `${error.stack ?? ""}\n${info.componentStack ?? ""}`);
  }

  render() {
    if (this.state.failed) return <main className="main-content"><div className="error-banner">TauShell encountered a display error. Check the diagnostic log for details.</div></main>;
    return this.props.children;
  }
}

function App() {
  useAppearance();
  const [sessions, setSessions] = useState<Session[]>([]);
  const [workspaceMap, setWorkspaceMap] = useState<Record<string, WorkspaceGroup>>({});
  const [collapsedGroups, setCollapsedGroups] = useState(() => readCollapsed(localStorage));
  const [stopGroup, setStopGroup] = useState<Workspace | null>(null);
  const [status, setStatus] = useState<SystemStatus | null>(null);
  const [wsl, setWsl] = useState<WSLStatus | null>(null);
  const [wslBusy, setWslBusy] = useState(false);
  const [tabs, setTabs] = useState<Tab[]>(() => readTabs(reportFrontendFailure));
  const [recentFolders, setRecentFolders] = useState<string[]>(() => readRecentFolders(reportFrontendFailure));
  const [selected, setSelected] = useState("");
  const [activity, setActivity] = useState<Record<string, Activity>>({});
  const activityRef = useRef<Record<string, Activity>>({});
  activityRef.current = activity;
  const workingSince = useRef(new Map<string, number>());
  const selectedRef = useRef("");
  selectedRef.current = selected;
  const outputAt = useRef(new Map<string, number>());
  const logPolling = useRef(new Set<string>());
  const sessionsRef = useRef<Session[]>([]);
  sessionsRef.current = sessions;
  useEffect(() => {
    // Prefers the harness's own cue (title / status row); falls back to output timing.
    const tick = () => {
      const now = Date.now();
      const watching = document.hasFocus();
      const previous = activityRef.current;
      let changed = false;
      const next = { ...previous };
      const alerts: Array<{ id: string; kind: AttentionKind }> = [];
      sessionsRef.current.forEach((session) => {
        if (!session.runningHere) return;
        const id = session.id;
        const at = outputAt.current.get(id);
        const screenSignal = readHarnessSignal(session.tool, terminalInstances.get(id), terminalTitles.get(id) ?? "");
        const log = logActivityCache.get(id);
        const signal = combineSignal(screenSignal, freshLogState(id, now));
        if (!logPolling.current.has(id) && now - (log?.at ?? 0) >= 1000) {
          logPolling.current.add(id);
          app().GetHarnessActivity(id)
            .then((state) => logActivityCache.set(id, { state, at: Date.now() }))
            .catch(() => logActivityCache.set(id, { state: "", at: Date.now() }))
            .finally(() => logPolling.current.delete(id));
        }
        if (signal === undefined && at === undefined) return;
        const old = previous[id] ?? { working: false, input: false, unseen: false };
        const { working, input, unseen } = nextActivity(old, signal, at, now, selectedRef.current === id && watching, hasCueSignal(session.tool), hasActivityReader(session.tool));
        // Go never sees terminal content, only this state and whether a draft is typed.
        const reported = reportedState(signal, { working, input, unseen });
        const terminal = terminalInstances.get(id);
        const hasDraft = reported.state === "idle" && reported.source === "cue" && !!terminal && readDraft(terminal).trim() !== "";
        const question = reported.state === "input" && reported.source === "cue" && !!terminal && promptKind(session.tool, terminal) === "question";
        app().ReportSessionState(id, reported.state, reported.source, hasDraft, question).catch((err) => showError("ui.report-state", err));
        if (working && !old.working) workingSince.current.set(id, now);
        const alert = attentionEdge(old, { working, input }, now - (workingSince.current.get(id) ?? now));
        if (alert) alerts.push({ id, kind: alert });
        if (working !== old.working || input !== old.input || unseen !== old.unseen) {
          next[id] = { working, input, unseen };
          changed = true;
        }
      });
      if (changed) {
        activityRef.current = next;
        setActivity(next);
      }
      // Go decides whether to flash/toast (only while TauShell is in the background) and never sees terminal content.
      alerts.forEach(({ id, kind }) => app().NotifyAttention(id, kind).catch((err) => showError("ui.attention", err)));
    };
    const timer = window.setInterval(tick, 500);
    window.addEventListener("focus", tick);
    return () => { window.clearInterval(timer); window.removeEventListener("focus", tick); };
  }, []);
  useEffect(() => {
    setActivity((previous) => selected && previous[selected]?.unseen ? { ...previous, [selected]: { ...previous[selected], unseen: false } } : previous);
  }, [selected]);
  const [sidebarCollapsed, setSidebarCollapsed] = useState(() => localStorage.getItem("taushell.sidebar-collapsed.v1") === "1");
  useEffect(() => {
    localStorage.setItem("taushell.sidebar-collapsed.v1", sidebarCollapsed ? "1" : "0");
  }, [sidebarCollapsed]);
  const [tabScroll, setTabScroll] = useState({ left: false, right: false });
  const tabListRef = useRef<HTMLDivElement>(null);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [closeRequest, setCloseRequest] = useState<Session | null>(null);
  const [deleteRequest, setDeleteRequest] = useState<Session | null>(null);
  useEscape(() => setDeleteRequest(null), deleteRequest !== null);
  useEscape(() => setCloseRequest(null), closeRequest !== null);
  useEscape(() => setStopGroup(null), stopGroup !== null);
  const [worktreeChoice, setWorktreeChoice] = useState<WorktreeDeleteChoice>(noWorktreeChoice);
  const [menu, setMenu] = useState<{ x: number; y: number; session: Session } | null>(null);
  const [dialogs, setDialogs] = useState<DialogRequest[]>([]);
  const [shutdown, setShutdown] = useState<ShutdownProgress | null>(null);
  const [renameRequest, setRenameRequest] = useState<Session | null>(null);
  const [notesRequest, setNotesRequest] = useState<Session | null>(null);
  const toasts = useToasts();
  const [homeFeedback, setHomeFeedback] = useState<Partial<Record<HomePanelId, PanelFeedbackState>>>({});
  const [palette, setPalette] = useState<PaletteItem[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [installing, setInstalling] = useState("");
  const [toolNotice, setToolNotice] = useState<InstallResult | null>(null);
  const [toolNoticeToolId, setToolNoticeToolId] = useState("");
  const [toolUpdates, setToolUpdates] = useState<Record<string, ToolUpdate>>({});
  const [refreshing, setRefreshing] = useState(false);
  const [skillsView, setSkillsView] = useState<SkillsView | null>(null);
  const [skillsUpdating, setSkillsUpdating] = useState(false);
  const [skillsSaving, setSkillsSaving] = useState(false);
  const skillsToggleInProgress = useRef(false);
  const backgroundPollFailures = useRef(new Set<string>());
  const [setupDismissed, setSetupDismissed] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const [autoResumeAll, setAutoResumeAll] = useState(false);
  const autoResumeRan = useRef(false);
  // A failure about one session passes its id so the toast shows on that session's panel, not on every tab.
  const showError = (source: string, failure: unknown, sessionId = APP_SCOPE) => {
    const message = reportFrontendFailure(source, failure);
    const panel = sessionId === APP_SCOPE ? homePanelForError(source) : undefined;
    if (panel) setHomeFeedback((current) => ({ ...current, [panel]: { tone: "error", message } }));
    else toasts.notify(sessionId, "error", message);
    return message;
  };
  const setPanelFeedback = (panel: HomePanelId, feedback?: PanelFeedbackState) => {
    setHomeFeedback((current) => ({ ...current, [panel]: feedback }));
  };
  const showPanelError = (panel: HomePanelId, source: string, failure: unknown) => {
    const message = reportFrontendFailure(source, failure);
    setPanelFeedback(panel, { tone: "error", message });
  };

  // Once per app launch, resume the sessions flagged for it (or all, when the global flag is on).
  useEffect(() => {
    if (!loaded || autoResumeRan.current) return;
    autoResumeRan.current = true;
    void (async () => {
      let all = false;
      try {
        all = await app().GetAutoResumeAll();
        setAutoResumeAll(all);
      } catch (err) {
        showError("ui.auto-resume", err);
      }
      let updated: UpdateResult | null = null;
      try {
        updated = await app().GetUpdateResult();
      } catch (err) {
        showError("ui.update-result", err);
      }
      const restore = new Set(updated?.sessions ?? []);
      try {
        for (const id of (await app().TakeSessionsClosedWithApp()) ?? []) restore.add(id);
      } catch (err) {
        showError("ui.auto-resume", err);
      }
      const targets = sessions.filter((session) => (all || session.autoResume || restore.has(session.id)) && !session.runningHere && session.hasResumeId && !session.resumeNote);
      if (updated) {
        const unresumed = (updated.sessions ?? []).length - targets.filter((session) => restore.has(session.id)).length;
        toasts.notify(APP_SCOPE, "info", `TauShell changed from ${updated.from} to ${updated.to}.${unresumed > 0 ? ` ${unresumed} session(s) could not be resumed automatically.` : ""}`);
      }
      for (const session of targets) await launch(session, "restore");
      if (targets.length > 0) setSelected("");
    })();
  }, [loaded]);

  const refresh = async (redetectTools = false): Promise<boolean> => {
    try {
      const [nextSessions, nextStatus, nextGroups, nextWsl] = await Promise.all([
        app().GetSessions(),
        status && !redetectTools ? Promise.resolve(status) : app().GetSystemStatus(),
        app().GetWorkspaces(),
        wsl && !redetectTools ? Promise.resolve(wsl) : app().GetWSLStatus().catch(() => null),
      ]);
      setWsl(nextWsl);
      setSessions(nextSessions);
      setWorkspaceMap(nextGroups ?? {});
      setTabs((current) => {
        const kept = current
          .filter((tab) => nextSessions.some((session) => session.id === tab.id))
          .map((tab) => ({ ...tab, name: nextSessions.find((session) => session.id === tab.id)!.name }));
        // A running session always has a tab; it can only leave by being stopped.
        const missing = nextSessions.filter((session) => session.runningHere && !kept.some((tab) => tab.id === session.id));
        return missing.length ? [...kept, ...missing.map((session) => ({ id: session.id, name: session.name }))] : kept;
      });
      setSelected((current) => nextSessions.some((session) => session.id === current) ? current : "");
      setStatus(nextStatus);
      toasts.clear(APP_SCOPE, "error");
      return true;
    } catch (err) {
      showError("ui.refresh", err);
      return false;
    } finally {
      setLoaded(true);
    }
  };

  useEffect(() => {
    void refreshAll(false);
    const runtime = window.runtime;
    if (!runtime) return;
    runtime.EventsOnMultiple("session-event", (event: SessionEvent) => {
      if (event.kind === "state" && event.session) {
        setSessions((current) => current.map((session) => session.id === event.sessionId ? event.session! : session));
        if (!event.session.runningHere) {
          outputAt.current.delete(event.sessionId);
          terminalTitles.delete(event.sessionId);
          setActivity((current) => { const { [event.sessionId]: _removed, ...rest } = current; return rest; });
        }
        const notice = terminalStateNotice(event.session);
        if (notice) terminalInstances.get(event.sessionId)?.writeln(notice);
      } else if (event.kind === "output" && event.dataBase64) {
        if (Date.now() - (lastInputAt.get(event.sessionId) ?? 0) > echoWindowMs) outputAt.current.set(event.sessionId, Date.now());
        const encoded = atob(event.dataBase64);
        const bytes = new Uint8Array(encoded.length);
        for (let index = 0; index < encoded.length; index++) bytes[index] = encoded.charCodeAt(index);
        terminalInstances.get(event.sessionId)?.write(bytes);
      }
    }, -1);
    return () => runtime.EventsOff("session-event");
  }, []);

  useEffect(() => {
    writeStored(savedTabsKey, tabs, reportFrontendFailure);
  }, [tabs]);

  // Go-side confirmations (shutdown, installs) render here instead of as native message boxes.
  useEffect(() => {
    const runtime = window.runtime;
    if (!runtime) return;
    const add = (request: DialogRequest) => setDialogs((current) => current.some((item) => item.id === request.id) ? current : [...current, request]);
    runtime.EventsOnMultiple("dialog-request", add, -1);
    runtime.EventsOnMultiple("focus-session", (sessionId: string) => {
      const target = sessionsRef.current.find((session) => session.id === sessionId);
      if (target) openTab(target);
    }, -1);
    runtime.EventsOnMultiple("settings-error", (message: string) => showError("settings", new Error(message + " (using default settings)")), -1);
    runtime.EventsOnMultiple("control-launch", (request: { id: string; mode: "start" | "restore" | "fresh" }) => {
      const target = sessionsRef.current.find((session) => session.id === request.id);
      if (target && !target.runningHere) void launch(target, request.mode);
    }, -1);
    runtime.EventsOnMultiple("control-send", (request: { id: string; text: string; submit: boolean; allowBusySubmit?: boolean }) => {
      const target = sessionsRef.current.find((session) => session.id === request.id);
      const refused = target ? controlSend(target, request.text, request.submit, request.allowBusySubmit) : "the session is gone";
      // The reason names no text; the sender sees success once the window has accepted the hand-off.
      if (refused) showError("control.send", new Error(`A control-channel send was refused: ${refused}.`));
    }, -1);
    runtime.EventsOnMultiple("control-screen", (request: { request: string; id: string; rows: number }) => {
      // Answered once per phone request; the text goes to Go only for that reply.
      const terminal = terminalInstances.get(request.id);
      app().ProvideScreen(request.request, terminal ? readScreen(terminal, request.rows) : []).catch((err) => showError("ui.screen", err));
    }, -1);
    runtime.EventsOnMultiple("control-answer", (request: { id: string; answer: string }) => {
      const target = sessionsRef.current.find((session) => session.id === request.id);
      const plan = target?.runningHere ? answerPlan(target.tool, terminalInstances.get(target.id), terminalTitles.get(target.id) ?? "", request.answer) : { keys: [], reason: "the session is gone" };
      if (plan.reason) showError("control.answer", new Error(`A phone answer was refused: ${plan.reason}.`));
      else if (target) interruptSession(target, plan.keys);
    }, -1);
    runtime.EventsOnMultiple("shutdown-progress", (progress: ShutdownProgress) => setShutdown(progress.phase === "done" ? null : progress), -1);
    app().DialogHostReady().then((pending) => pending.forEach(add)).catch((err) => showError("ui.dialog-host", err));
    // Prompt queues: one scheduler pass a second, and the queued count for the close warning.
    const runPass = () => runQueues(sessionsRef.current, queueHooks, Date.now());
    const queueTimer = window.setInterval(runPass, 1000);
    setQueueKicker(runPass);
    setQueueForceSender((target, text) => {
      const refused = controlSend(target as Session, text, true, true);
      if (!refused) queueHooks.sent(target);
      return refused;
    });
    setQueuePersister((id, texts) => { app().SavePromptQueue(id, texts).catch((err) => console.error("TauShell could not save the prompt queue.", err)); });
    app().LoadPromptQueues().then(restoreQueues).catch((err) => console.error("TauShell could not load the saved prompt queues.", err));
    const reportQueued = () => app().SetQueuedPrompts(queuedTotal()).catch((err) => console.error("TauShell could not report the prompt queue size.", err));
    const unsubscribeQueues = subscribeQueues(reportQueued);
    return () => { window.clearInterval(queueTimer); setQueueKicker(undefined); unsubscribeQueues(); runtime.EventsOff("dialog-request"); runtime.EventsOff("focus-session"); runtime.EventsOff("settings-error"); runtime.EventsOff("control-send"); runtime.EventsOff("control-answer"); runtime.EventsOff("control-screen"); runtime.EventsOff("control-launch"); runtime.EventsOff("shutdown-progress"); };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const answerDialog = (request: DialogRequest, choice: string) => {
    setDialogs((current) => current.filter((item) => item.id !== request.id));
    app().AnswerDialog(request.id, choice).catch((err) => showError("ui.dialog-answer", err));
  };

  useEffect(() => {
    writeStored(recentFoldersKey, recentFolders, reportFrontendFailure);
  }, [recentFolders]);

  useEffect(() => {
    const tabList = tabListRef.current;
    if (!tabList) return;
    const updateScrollState = () => setTabScroll({
      left: tabList.scrollLeft > 0,
      right: tabList.scrollLeft + tabList.clientWidth < tabList.scrollWidth - 1,
    });
    const observer = new ResizeObserver(updateScrollState);
    observer.observe(tabList);
    tabList.addEventListener("scroll", updateScrollState);
    updateScrollState();
    return () => {
      observer.disconnect();
      tabList.removeEventListener("scroll", updateScrollState);
    };
  }, [tabs]);

  useEffect(() => {
    const activeTab = document.getElementById(selected ? `tab-${selected}` : "tab-home");
    activeTab?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [selected, tabs]);

  const handleTabKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) return;
    event.preventDefault();
    const tabList = tabListRef.current;
    if (!tabList) return;
    const tabElements = Array.from(tabList.querySelectorAll<HTMLButtonElement>('[role="tab"]'));
    const currentIndex = tabElements.indexOf(event.currentTarget);
    const nextIndex = event.key === "Home"
      ? 0
      : event.key === "End"
        ? tabElements.length - 1
        : (currentIndex + (event.key === "ArrowRight" ? 1 : -1) + tabElements.length) % tabElements.length;
    const nextTab = tabElements[nextIndex];
    if (!nextTab) return;
    nextTab.focus();
    setSelected(nextTab.dataset.tabId ?? "");
  };

  const scrollTabs = (direction: -1 | 1) => {
    const tabList = tabListRef.current;
    if (tabList) tabList.scrollBy({ left: direction * Math.max(160, tabList.clientWidth * 0.75), behavior: "smooth" });
  };

  const activateTab = (id: string) => {
    setSelected(id);
    const focusTerminal = () => {
      if (selectedRef.current !== id || document.querySelector(".modal, [role='dialog']")) return;
      const panel = document.getElementById(`panel-${id}`);
      const terminal = terminalInstances.get(id);
      if (!panel || panel.classList.contains("hidden") || !terminal || document.activeElement === terminal.textarea) return;
      terminal.focus();
    };
    requestAnimationFrame(() => requestAnimationFrame(focusTerminal));
    // WebView2 can hand native focus over after the click when the window was not active.
    window.setTimeout(focusTerminal, 150);
  };

  const openTab = (session: Session) => {
    setTabs((current) => current.some((tab) => tab.id === session.id) ? current : [...current, { id: session.id, name: session.name }]);
    activateTab(session.id);
  };

  const launch = async (session: Session, mode: "start" | "restore" | "fresh" | "conversation", conversationId = "") => {
    setBusy(true);
    toasts.clear(APP_SCOPE, "error");
    toasts.clear(session.id, "error");
    try {
      openTab(session);
      const terminal = await waitForTerminal(session.id);
      await fitTerminalNow(session.id);
      const started = mode === "conversation"
        ? await app().ResumeConversation(session.id, conversationId, terminal.cols, terminal.rows)
        : mode === "restore"
        ? await app().RestoreSession(session.id, terminal.cols, terminal.rows)
        : mode === "fresh"
          ? await app().StartFresh(session.id, terminal.cols, terminal.rows)
          : await app().StartSession(session.id, terminal.cols, terminal.rows);
      openTab(started);
      // A queue was written for the previous conversation, so it is dropped when a different one starts.
      if (mode === "fresh" || mode === "conversation") clearQueue(session.id);
      // A resize sent while the harness is still initializing can be lost, so repeat it once it is up.
      for (const delay of [500, 2000]) {
        window.setTimeout(() => {
          const current = terminalInstances.get(started.id);
          if (current) void app().ResizeTerminal(started.id, current.cols, current.rows).catch((err) => { if (!isStoppedSessionError(err)) showError("ui.terminal-layout", err, started.id); });
        }, delay);
      }
      await refresh();
      if (started.launchNote) toasts.notify(started.id, "error", started.launchNote);
    } catch (err) {
      showError("ui.session-launch", err, session.id);
    } finally {
      setBusy(false);
    }
  };

  const removeTab = (id: string) => {
    const remainingTabs = orderedTabs.filter((tab) => tab.id !== id);
    setTabs((current) => current.filter((tab) => tab.id !== id));
    if (selected === id) {
      const nextSelected = remainingTabs[0]?.id ?? "";
      setSelected(nextSelected);
      requestAnimationFrame(() => document.getElementById(nextSelected ? `tab-${nextSelected}` : "tab-home")?.focus());
    }
  };
  const closeTab = (id: string) => {
    const session = sessions.find((current) => current.id === id);
    if (session?.runningHere) setCloseRequest(session);
    else removeTab(id);
  };
  const stopAndCloseTab = async (session: Session) => {
    setBusy(true);
    try {
      await app().StopSession(session.id);
      removeTab(session.id);
      setCloseRequest(null);
      await refresh();
    } catch (err) {
      showError("ui.stop-session", err, session.id);
    } finally {
      setBusy(false);
    }
  };
  const deleteSession = async (session: Session) => {
    setBusy(true);
    try {
      if (session.worktree) await app().DeleteSessionWithWorktree(session.id, worktreeChoice.removeFolder, worktreeChoice.deleteBranch, worktreeChoice.force);
      else await app().DeleteSession(session.id);
      clearQueue(session.id);
      removeTab(session.id);
      setDeleteRequest(null);
      await refresh();
    } catch (err) {
      setDeleteRequest(null);
      showError("ui.delete-session", err);
    } finally {
      setBusy(false);
    }
  };
  const terminalIds = tabs.map((tab) => tab.id);
  const openMenu = (event: MouseEvent, session: Session) => {
    event.preventDefault();
    setMenu({ x: event.clientX, y: event.clientY, session });
  };
  const updateSession = async (source: string, update: () => Promise<void>) => {
    try {
      await update();
      await refresh();
    } catch (err) {
      showError(source, err);
    }
  };
  const [dragId, setDragId] = useState("");
  const [dropMark, setDropMark] = useState<{ id: string; after: boolean } | null>(null);
  const workspaces = groupSessions(sessions, workspaceMap);
  const displaySessions = flattenWorkspaces(workspaces);
  const needsAttention = (session: Session) => !!activity[session.id]?.input;
  const sameGroup = (a: string, b: string) => (workspaceMap[a]?.key ?? "") === (workspaceMap[b]?.key ?? "");
  const toggleGroup = (key: string) => setCollapsedGroups((current) => {
    const next = new Set(current);
    if (!next.delete(key)) next.add(key);
    writeCollapsed(localStorage, next);
    return next;
  });
  const resumeGroup = async (workspace: Workspace) => {
    const resumable = summarize(workspace.sessions, needsAttention).resumable;
    for (const session of resumable) await launch(session, "restore");
    if (resumable.length) setSelected("");
  };
  const confirmStopGroup = async () => {
    const workspace = stopGroup;
    setStopGroup(null);
    if (!workspace) return;
    setBusy(true);
    for (const session of summarize(workspace.sessions, needsAttention).stoppable) {
      try {
        await app().StopSession(session.id);
        removeTab(session.id);
      } catch (err) {
        showError("ui.stop-group", err);
      }
    }
    await refresh();
    setBusy(false);
  };
  const groupControls: GroupControls = { collapsed: collapsedGroups, busy, needsAttention, onToggle: toggleGroup, onResume: (workspace) => void resumeGroup(workspace), onStop: setStopGroup };
  const dragProps = (id: string, horizontal = false) => ({
    draggable: true,
    onDragStart: (event: DragEvent<HTMLElement>) => { event.dataTransfer.effectAllowed = "move"; event.dataTransfer.setData("text/plain", id); setDragId(id); },
    onDragOver: (event: DragEvent<HTMLElement>) => {
      if (!dragId || dragId === id) return;
      event.preventDefault();
      const rect = event.currentTarget.getBoundingClientRect();
      const after = horizontal ? event.clientX > rect.left + rect.width / 2 : event.clientY > rect.top + rect.height / 2;
      setDropMark((current) => current?.id === id && current.after === after ? current : { id, after });
    },
    onDrop: (event: DragEvent<HTMLElement>) => {
      event.preventDefault();
      const mark = dropMark;
      setDragId("");
      setDropMark(null);
      if (!dragId || !mark || mark.id !== id) return;
      const currentIds = sessions.map((session) => session.id);
      // Inside a workspace the session moves; onto another workspace's session the whole group moves.
      const ordered = sameGroup(dragId, id)
        ? moveId(currentIds, dragId, id, mark.after)
        : moveGroup(workspaces, dragId, id, mark.after);
      if (ordered.join() === currentIds.join()) return;
      const previous = sessions;
      setSessions(ordered.map((sessionId) => previous.find((session) => session.id === sessionId)!));
      app().SetSessionOrder(ordered).catch((err) => { setSessions(previous); showError("ui.reorder-sessions", err); });
    },
    onDragEnd: () => { setDragId(""); setDropMark(null); },
  });
  const dropClass = (id: string) => dropMark?.id === id ? (dropMark.after ? "drop-after" : "drop-before") : "";
  const [cloneRequest, setCloneRequest] = useState<{ source: Session; launchArgs: string[] } | null>(null);
  const duplicateSession = async (session: Session) => {
    try {
      setCloneRequest({ source: session, launchArgs: await app().GetSessionLaunchArgs(session.id) });
    } catch (err) {
      showError("ui.duplicate-session", err);
    }
  };
  const cloneCreated = async (copy: Session) => {
    setCloneRequest(null);
    setBusy(true);
    try {
      await duplicateAndLaunch(async () => copy, refresh, (created) => launch(created, "start"));
    } catch (err) {
      showError("ui.duplicate-session", err);
    } finally {
      setBusy(false);
    }
  };
  const colorOf = (id: string) => sessions.find((current) => current.id === id)?.color;
  // Tabs follow the same order as the sidebar and Home tiles, not the order they were opened.
  const orderedTabs = [...tabs].sort((a, b) => displaySessions.findIndex((s) => s.id === a.id) - displaySessions.findIndex((s) => s.id === b.id));

  const toolFor = (session: Session) => status?.tools.find((tool) => tool.id === session.tool);
  const harnessFor = (session: Session) => {
    const tool = toolFor(session);
    return session.runningHere && tool?.widgets ? { widgets: tool.widgets, modelSupported: Boolean(tool.capabilities?.some((capability) => capability.option === "--model" && capability.available)) } : undefined;
  };
  const toastTtl = 6000;
  const notifySession = (sessionId: string, message: string) => toasts.notify(sessionId, "info", message, { ttl: toastTtl });
  const sendFor = (session: Session) => (text: string, submit: boolean, label: string, pickerEntry?: string) =>
    sendToSession(session, text, submit, label,
      (message) => notifySession(session.id, message),
      (message) => toasts.notify(session.id, "error", message, { ttl: toastTtl }), pickerEntry);

  const openPalette = async () => {
    const items: PaletteItem[] = [
      { id: "app:new", group: "App", label: "New session", run: () => setDialogOpen(true) },
      { id: "app:home", group: "App", label: "Go to Home", run: () => setSelected("") },
      { id: "app:refresh", group: "App", label: "Refresh sessions and tools", run: () => void refreshAll() },
      { id: "app:settings", group: "App", label: "Edit settings...", hint: "notifications", run: () => void app().OpenSettingsFile().catch((err) => showError("ui.open-settings", err)) },
      ...themeChoices.map((choice): PaletteItem => ({ id: `theme:${choice.id}`, group: "App", label: `Theme: ${choice.label}`, run: () => saveAppearance({ ...appearanceNow(), theme: choice.id }, showError) })),
      { id: "text:bigger", group: "App", label: "Text size: increase", run: () => saveAppearance({ ...appearanceNow(), fontScale: clampFontScale(appearanceNow().fontScale + fontScale.step) }, showError) },
      { id: "text:smaller", group: "App", label: "Text size: decrease", run: () => saveAppearance({ ...appearanceNow(), fontScale: clampFontScale(appearanceNow().fontScale - fontScale.step) }, showError) },
      { id: "text:reset", group: "App", label: "Text size: reset to 100%", run: () => saveAppearance({ ...appearanceNow(), fontScale: fontScale.default }, showError) },
    ];
    sessions.forEach((session) => {
      items.push({ id: `open:${session.id}`, group: "Session", label: `Open ${session.name}`, hint: session.runningHere ? "running" : statusLabel(session.status), run: () => openTab(session) });
      if (!session.runningHere) {
        const mode = session.hasResumeId ? "restore" : "start";
        items.push({ id: `launch:${session.id}`, group: "Session", label: `${mode === "restore" ? "Resume" : "Start"} ${session.name}`, run: () => void launch(session, mode) });
      }
    });
    const active = sessions.find((session) => session.id === selected);
    const harness = active && harnessFor(active);
    if (active && harness) {
      const send = sendFor(active);
      try {
        (await app().GetPresets(active.id) ?? []).forEach((preset) =>
          items.push({ id: `preset:${active.id}:${preset.name}`, group: "Prompt", label: preset.name, hint: preset.text.slice(0, 60), run: () => send(preset.text, true, `"${preset.name}"`) }));
      } catch (err) {
        showError("ui.presets", err);
      }
      harness.widgets.commands.forEach((command) =>
        items.push({ id: `command:${active.tool}:${command.text}`, group: "Command", label: command.label, hint: command.text, run: () => send(command.text, true, command.text) }));
      if (harness.modelSupported) {
        const picker = harness.widgets.modelPicker;
        items.push({ id: `model:${active.tool}:picker`, group: "Model", label: "Open the harness model picker", hint: picker ?? "/model", run: () => send(picker ?? "/model", true, picker ?? "/model") });
        harness.widgets.models.forEach((model) =>
          items.push({ id: `model:${active.tool}:${model}`, group: "Model", label: `Switch model to ${model}`, hint: picker ? `${picker} + search` : `/model ${model}`, run: () => picker ? send(picker, true, `model "${model}"`, model) : send(`/model ${model}`, true, `/model ${model}`) }));
      }
      items.push({ id: `interrupt:${active.tool}`, group: "Command", label: "Interrupt the harness", hint: "Esc", run: () => interruptSession(active, harness.widgets.interruptKeys) });
    }
    setPalette(items);
  };

  // Ctrl+1..9 selects the Nth open session tab, Ctrl+(Shift+)Tab cycles Home and tabs, Ctrl+Shift+P opens the palette.
  const shortcutState = useRef({ ids: [] as string[], selected: "", paletteOpen: false, openPalette });
  shortcutState.current = { ids: orderedTabs.map((tab) => tab.id), selected, paletteOpen: palette !== null, openPalette };
  useEffect(() => {
    const onKey = (event: globalThis.KeyboardEvent) => {
      if (!event.ctrlKey || event.altKey || event.metaKey) return;
      const state = shortcutState.current;
      const otherModalOpen = Boolean(document.querySelector(".modal, [role='dialog']:not(.palette)"));
      if (event.shiftKey && event.key.toLowerCase() === "p") {
        event.preventDefault();
        if (state.paletteOpen) setPalette(null);
        else if (!otherModalOpen) void state.openPalette();
        return;
      }
      if (otherModalOpen || state.paletteOpen) return;
      if (!event.shiftKey && /^[1-9]$/.test(event.key)) {
        event.preventDefault();
        const id = state.ids[Number(event.key) - 1];
        if (id) setSelected(id);
      } else if (event.key === "Tab") {
        event.preventDefault();
        const cycle = ["", ...state.ids];
        const next = (cycle.indexOf(state.selected) + (event.shiftKey ? -1 : 1) + cycle.length) % cycle.length;
        setSelected(cycle[next]);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
  const installTool = async (tool: ToolStatus) => {
    setInstalling(tool.id);
    setToolNotice(null);
    try {
      let result = await app().InstallTool(tool.id);
      if (result.outcome === "prerequisite-required" && result.prerequisiteId === "node") {
        const node = status?.tools.find((candidate) => candidate.id === "node");
        if (!node) throw new Error("Node.js / npm status was not returned by TauShell.");
        setInstalling(node.id);
        const nodeResult = await app().InstallTool(node.id);
        setToolNotice(nodeResult);
        setToolNoticeToolId(node.id);
        if (nodeResult.outcome !== "installed") return;
        await refresh(true);
        setInstalling(tool.id);
        result = await app().InstallTool(tool.id);
      }
      setToolNotice(result);
      setToolNoticeToolId(tool.id);
      if (result.outcome === "installed" || result.outcome === "failed") await refresh(true);
    } catch (err) {
      showPanelError(isHarness(tool.id) ? "harnesses" : "tools", "ui.install-tool", err);
    } finally {
      setInstalling("");
    }
  };
  const changeWSL = async (action: WSLAction, distro = "") => {
    setWslBusy(true);
    setPanelFeedback("tools", { tone: "progress", message: action === "update" ? "Updating WSL in a separate console..." : "Installing WSL components in a separate console..." });
    try {
      const result = await app().InstallWSL(action, distro);
      setWsl(result.status);
      setPanelFeedback("tools", result.outcome === "cancelled" ? undefined : { tone: result.outcome === "installed" ? "success" : result.outcome === "failed" ? "error" : "warning", message: result.message });
    } catch (err) {
      showPanelError("tools", "ui.install-wsl", err);
    } finally {
      setWslBusy(false);
    }
  };
  const updateTool = async (tool: ToolStatus) => {
    setInstalling(tool.id);
    setToolNotice(null);
    try {
      const result = await app().UpdateTool(tool.id);
      setToolNotice(result);
      setToolNoticeToolId(tool.id);
      if (result.outcome === "installed" || result.outcome === "failed") {
        await refresh(true);
        setToolUpdates(await app().GetToolUpdates());
      }
    } catch (err) {
      showPanelError(isHarness(tool.id) ? "harnesses" : "tools", "ui.update-tool", err);
    } finally {
      setInstalling("");
    }
  };
  useEffect(() => {
    let cancelled = false;
    const load = () => { void app().GetToolUpdates().then((value) => { if (!cancelled) { clearPollFailure(backgroundPollFailures.current, "tool-updates"); setToolUpdates(value ?? {}); } }).catch((err) => { if (!cancelled && shouldReportPollFailure(backgroundPollFailures.current, "tool-updates")) showError("ui.poll-tool-updates", err); }); };
    load();
    const timer = window.setInterval(load, 10 * 60 * 1000);
    return () => { cancelled = true; window.clearInterval(timer); };
  }, []);
  useEffect(() => {
    let cancelled = false;
    const load = () => { void app().GetSkills().then((value) => { if (!cancelled) { clearPollFailure(backgroundPollFailures.current, "skills"); setSkillsView(value); } }).catch((err) => { if (!cancelled && shouldReportPollFailure(backgroundPollFailures.current, "skills")) showError("ui.poll-skills", err); }); };
    load();
    const timer = window.setInterval(load, 10 * 60 * 1000);
    return () => { cancelled = true; window.clearInterval(timer); };
  }, []);
  const updateSkills = async () => {
    setSkillsUpdating(true);
    setPanelFeedback("skills", { tone: "progress", message: "Updating skills..." });
    try {
      const view = await app().UpdateSkills();
      setSkillsView(view);
      const warnings = [...(view.status.warnings ?? []), ...(view.unsupported ?? []).map((tool) => `Skills are not supported by ${tool}.`)];
      setPanelFeedback("skills", warnings.length
        ? { tone: "warning", message: warnings.join(" ") }
        : { tone: "success", message: view.status.message || "Skills updated." });
    } catch (err) {
      showError("ui.update-skills", err);
    } finally {
      setSkillsUpdating(false);
    }
  };
  const toggleSkill = async (name: string, enabled: boolean) => {
    if (skillsToggleInProgress.current) return;
    skillsToggleInProgress.current = true;
    setSkillsSaving(true);
    setPanelFeedback("skills", { tone: "progress", message: "Saving skill preferences..." });
    let saved = false;
    try {
      try {
        await app().SetSkillEnabled(name, enabled);
        saved = true;
      } catch (err) {
        showError("ui.set-skill-enabled", err);
      }
      try {
        setSkillsView(await app().GetSkills());
        if (saved) setPanelFeedback("skills", { tone: "success", message: `Skill ${name} ${enabled ? "enabled" : "disabled"}.` });
      } catch (err) {
        showError("ui.refresh-skills", err);
      }
    } finally {
      skillsToggleInProgress.current = false;
      setSkillsSaving(false);
    }
  };
  const skillActions: SkillsActions = { view: skillsView, refreshing, updating: skillsUpdating, saving: skillsSaving, onUpdate: () => void updateSkills(), onToggle: toggleSkill };
  const refreshAll = async (announce = true) => {
    if (refreshing) return;
    setRefreshing(true);
    if (announce) {
      setPanelFeedback("tools", { tone: "progress", message: "Refreshing tool inventory..." });
      setPanelFeedback("harnesses", { tone: "progress", message: "Refreshing harness inventory..." });
      setPanelFeedback("skills", { tone: "progress", message: "Checking skill updates..." });
    }
    try {
      const [sessionsReady, toolsReady, skillsReady] = await Promise.all([
        refresh(true),
        app().CheckToolUpdates().then((value) => { setToolUpdates(value ?? {}); return true; }).catch((err) => { showError("ui.check-tool-updates", err); return false; }),
        app().CheckSkills().then((value) => { setSkillsView(value); return true; }).catch((err) => { showError("ui.check-skills", err); return false; }),
      ]);
      if (announce && sessionsReady) {
        setPanelFeedback("harnesses", { tone: "success", message: "Harness inventory refreshed." });
      }
      if (announce && sessionsReady && toolsReady) setPanelFeedback("tools", { tone: "success", message: "Tool inventory refreshed." });
      if (announce && !sessionsReady) setPanelFeedback("harnesses", { tone: "error", message: "Could not refresh harness inventory. See Tools for the refresh error." });
      if (announce && skillsReady) setPanelFeedback("skills", { tone: "success", message: "Skills checked." });
    } catch (err) {
      showError("ui.refresh", err);
    } finally {
      setRefreshing(false);
    }
  };
  const openSetupPage = (tool: ToolStatus) => {
    app().OpenToolSetupPage(tool.id).catch((err) => showPanelError(isHarness(tool.id) ? "harnesses" : "tools", "ui.open-setup-page", err));
  };
  const powershell = status?.tools.find((tool) => tool.id === "powershell");
  // PowerShell 7 is only required when WSL cannot host sessions instead.
  const wslReady = Boolean(wsl?.installed && wsl.distros.length > 0);
  const showSetup = Boolean(powershell && !toolUsable(powershell) && !setupDismissed && !wslReady);
  const toolActions = { status, wsl, wslBusy, onWSLChange: (action: WSLAction, distro?: string) => void changeWSL(action, distro), installing, notice: toolNotice, noticeToolId: toolNoticeToolId, updates: toolUpdates, refreshing, onUpdate: (tool: ToolStatus) => void updateTool(tool), onInstall: (tool: ToolStatus) => void installTool(tool), onOpenSetup: openSetupPage, onDismissNotice: () => { setToolNotice(null); setToolNoticeToolId(""); }, onError: (tool: ToolStatus, err: unknown) => showPanelError(isHarness(tool.id) ? "harnesses" : "tools", "ui.open-tool-config", err) };

  return (
    <div className="app">
      <div className="workspace">
        <aside className={`sidebar ${sidebarCollapsed ? "collapsed" : ""}`}>
          <div className="sidebar-brand"><img className="brand-mark" src={appIcon} alt="" /><span className="brand-text"><strong>TauShell</strong><small>Your AI sessions</small></span></div>
          <button className={`nav-row ${selected ? "" : "active"}`} title="Home" aria-label="Home" onClick={() => setSelected("")}><HomeIcon /><span className="nav-label">SESSIONS</span></button>
          <SessionTree workspaces={workspaces} openIds={new Set(tabs.map((tab) => tab.id))} selected={selected} collapsed={sidebarCollapsed} activity={activity} groupControls={groupControls} dragId={dragId} dragProps={dragProps} dropClass={dropClass} onOpen={openTab} onMenu={openMenu} onDelete={setDeleteRequest} />
          <div className="sidebar-foot"><button className="sidebar-toggle" aria-label="TauShell settings" title="TauShell settings (opens config.yaml)" onClick={() => void app().OpenSettingsFile().catch((err) => showError("ui.open-settings", err))}><GearIcon /></button><button className="sidebar-toggle" aria-label={sidebarCollapsed ? "Expand sidebar" : "Collapse sidebar"} title={sidebarCollapsed ? "Expand sidebar" : "Collapse sidebar"} onClick={() => setSidebarCollapsed((value) => !value)}>{sidebarCollapsed ? ">>" : "<<"}</button></div>
        </aside>
        <main className="main">
          <div className="tab-strip">
            <button className="tab-scroll-button" aria-label="Scroll tabs left" disabled={!tabScroll.left} onClick={() => scrollTabs(-1)}>&lt;</button>
            <div className="tabs" role="tablist" aria-label="Workspace tabs" ref={tabListRef}>
              <button
                id="tab-home"
                className={`tab home-tab ${selected === "" ? "active" : ""}`}
                role="tab"
                aria-selected={selected === ""}
                aria-controls="panel-home"
                data-tab-id=""
                tabIndex={selected === "" ? 0 : -1}
                onKeyDown={handleTabKeyDown}
                aria-label="Home"
                title="Home"
                onClick={() => setSelected("")}
              ><HomeIcon /></button>
              {orderedTabs.map((tab) => (
                <div className={`tab-item ${selected === tab.id ? "active" : ""} ${dragId === tab.id ? "dragging" : ""} ${dropClass(tab.id)}`} key={tab.id} role="presentation" {...dragProps(tab.id, true)} style={sessionColorStyle(colorOf(tab.id))} data-colored={colorOf(tab.id) ? "" : undefined} onContextMenu={(event) => { const session = sessions.find((current) => current.id === tab.id); if (session) openMenu(event, session); }}>
                  <button
                    id={`tab-${tab.id}`}
                    className="tab tab-label"
                    role="tab"
                    aria-selected={selected === tab.id}
                    aria-controls={`panel-${tab.id}`}
                    data-tab-id={tab.id}
                    tabIndex={selected === tab.id ? 0 : -1}
                    onKeyDown={handleTabKeyDown}
                    onClick={() => activateTab(tab.id)}
                  >{sessions.find((current) => current.id === tab.id) && <StateIcon session={sessions.find((current) => current.id === tab.id)!} activity={activity[tab.id]} />}<span className="tab-name" data-text={tab.name}>{tab.name}</span></button>
                  <button className="tab-close" aria-label={`Close ${tab.name}`} onClick={() => closeTab(tab.id)}>x</button>
                </div>
              ))}
            </div>
            <button className="tab-scroll-button" aria-label="Scroll tabs right" disabled={!tabScroll.right} onClick={() => scrollTabs(1)}>&gt;</button>
            <button className="add-button" aria-label="New session" title="New session" onClick={() => setDialogOpen(true)}>+</button>
          </div>
          <ToastStack toasts={toasts} scope={APP_SCOPE} />
          <section className="main-content">
            <div id="panel-home" className={`home-container ${selected ? "hidden" : ""}`} role="tabpanel" aria-labelledby="tab-home" tabIndex={0}>
              {showSetup && powershell ? <Setup powershell={powershell} actions={toolActions} onRecheck={() => void refresh(true)} onContinue={() => setSetupDismissed(true)} feedback={homeFeedback.tools} onDismissFeedback={() => setPanelFeedback("tools", undefined)} /> :
                <Home sessions={displaySessions} workspaces={workspaces} groupControls={groupControls} loaded={loaded} autoResumeAll={autoResumeAll} onAutoResumeAll={(enabled) => { setAutoResumeAll(enabled); void app().SetAutoResumeAll(enabled).catch((err) => { setAutoResumeAll(!enabled); showError("ui.auto-resume-all", err); }); }} onAutoResume={(session, enabled) => void updateSession("ui.auto-resume", () => app().SetSessionAutoResume(session.id, enabled))} status={status} busy={busy} tools={toolActions} skills={skillActions} onNew={() => setDialogOpen(true)} onRefresh={() => void refreshAll()} onHome={() => setSelected("")} onLaunch={launch} onDelete={setDeleteRequest} onDuplicate={duplicateSession} onError={showError} panelFeedback={homeFeedback} onDismissPanelFeedback={(panel) => setPanelFeedback(panel, undefined)} onPanelFeedback={setPanelFeedback} dragProps={dragProps} dropClass={dropClass} dragId={dragId} />}
            </div>
            {terminalIds.map((id) => {
              const tab = tabs.find((current) => current.id === id);
              const session = sessions.find((current) => current.id === id);
              if (!tab && !session?.runningHere) return null;
              return (
                <div id={`panel-${id}`} className={`terminal-tab-content ${tab && selected === id ? "" : "hidden"}`} role="tabpanel" aria-labelledby={`tab-${id}`} tabIndex={0} key={id}>
                  <TerminalPane session={session} visible={Boolean(tab && selected === id)} busy={busy} harness={session ? harnessFor(session) : undefined} onSend={session ? sendFor(session) : undefined} onNotice={(message) => notifySession(id, message)} onInterrupt={() => { const harness = session && harnessFor(session); if (session && harness) interruptSession(session, harness.widgets.interruptKeys); }} onLaunch={launch} onResumeConversation={(target, conversationId) => void launch(target, "conversation", conversationId)} onError={(failure) => showError("ui.terminal", failure, id)} toasts={<ToastStack toasts={toasts} scope={id} />} />
                </div>
              );
            })}
          </section>
        </main>
      </div>
      {dialogOpen && <CreateSession recentFolders={recentFolders} wsl={wsl} powershellUsable={!powershell || toolUsable(powershell)} tools={status?.tools} onClose={() => setDialogOpen(false)} onCreated={(session) => {
        setSessions((current) => [...current, session]);
        setRecentFolders((current) => [session.workingDir, ...current.filter((folder) => folder.toLowerCase() !== session.workingDir.toLowerCase())].slice(0, 5));
        setDialogOpen(false);
        void launch(session, "start");
      }} onError={(failure) => showError("ui.create-session", failure)} />}
      {cloneRequest && <CreateSession recentFolders={recentFolders} tools={status?.tools} clone={cloneRequest} onClose={() => setCloneRequest(null)} onCreated={(copy) => void cloneCreated(copy)} onError={(failure) => showError("ui.duplicate-session", failure)} />}
      {menu && <SessionMenu x={menu.x} y={menu.y} session={menu.session} onClose={() => setMenu(null)}
        onDuplicate={() => { const target = menu.session; setMenu(null); void duplicateSession(target); }}
        onEditFile={() => { const target = menu.session; setMenu(null); app().OpenSessionFile(target.id).catch((err) => showError("ui.open-session-file", err)); }}
        onRename={() => { setRenameRequest(menu.session); setMenu(null); }}
        onNotes={() => { setNotesRequest(menu.session); setMenu(null); }}
        onColor={(color) => { const id = menu.session.id; setMenu(null); void updateSession("ui.set-session-color", () => app().SetSessionColor(id, color)); }} />}
      {renameRequest && <RenameDialog session={renameRequest} onClose={() => setRenameRequest(null)}
        onRename={(name) => { const id = renameRequest.id; setRenameRequest(null); void updateSession("ui.rename-session", () => app().RenameSession(id, name)); }} />}
      {notesRequest && <NotesDialog session={notesRequest} onClose={() => setNotesRequest(null)}
        onSave={({ link, notes, tags }) => { const id = notesRequest.id; setNotesRequest(null); void updateSession("ui.set-session-notes", async () => { await app().SetSessionLink(id, link); await app().SetSessionNotes(id, notes); await app().SetSessionTags(id, tags); }); }} />}
      {deleteRequest && <div className="modal-backdrop"><div className="modal confirm-modal">
        <div className="modal-heading"><div><p className="eyebrow">DELETE SESSION</p><h2>Delete {deleteRequest.name}?</h2></div></div>
        {deleteRequest.runningHere ?
          <p className="muted">This session is running. Close its tab and stop it before deleting.</p> :
          <div className="muted">
            <p><strong>Warning: this cannot be undone.</strong></p>
            <p>Will be removed from TauShell:</p>
            <ul>
              <li>the session definition file (YAML), including its name, color, arguments and presets</li>
              <li>the saved runtime state{deleteRequest.hasResumeId && ", so its harness conversation can no longer be resumed from TauShell"}</li>
              <li>this session's own token and cost total (past usage still counts in the monthly totals)</li>
            </ul>
            <p>Not touched: your project folder, and the harness's own conversation history files.</p>
          </div>}
        {!deleteRequest.runningHere && deleteRequest.worktree && <WorktreeDeleteOptions sessionId={deleteRequest.id} onChange={setWorktreeChoice} />}
        <div className="modal-actions">
          <button className="secondary-button" onClick={() => setDeleteRequest(null)}>Cancel</button>
          <button className="danger-button" disabled={busy || deleteRequest.runningHere || (!!deleteRequest.worktree && worktreeChoice.blocked)} onClick={() => void deleteSession(deleteRequest)}>{busy ? "Deleting..." : "Delete session"}</button>
        </div>
      </div></div>}
      {stopGroup && <div className="modal-backdrop"><div className="modal confirm-modal">
        <div className="modal-heading"><div><p className="eyebrow">STOP GROUP</p><h2>Stop {summarize(stopGroup.sessions, needsAttention).stoppable.length} running session(s) in {stopGroup.group.name}?</h2></div></div>
        <p className="muted">Each session's PowerShell and harness process is interrupted and stopped. Work in progress is not saved by TauShell. A graceful stop helps resume, but does not guarantee it.</p>
        <ul className="muted">{summarize(stopGroup.sessions, needsAttention).stoppable.map((session) => <li key={session.id}>{session.name}</li>)}</ul>
        <div className="modal-actions">
          <button className="secondary-button" onClick={() => setStopGroup(null)}>Cancel</button>
          <button className="primary-button" onClick={() => void confirmStopGroup()}>Stop group</button>
        </div>
      </div></div>}
      {closeRequest && <div className="modal-backdrop"><div className="modal confirm-modal">
        <div className="modal-heading"><div><p className="eyebrow">CLOSE SESSION TAB</p><h2>{closeRequest.name} is running</h2></div></div>
        <p className="muted">Closing this tab will interrupt the session and stop its PowerShell and harness process. Continue?</p>
        <div className="modal-actions">
          <button className="secondary-button" onClick={() => setCloseRequest(null)}>Cancel</button>
          <button className="primary-button" disabled={busy} onClick={() => void stopAndCloseTab(closeRequest)}>{busy ? "Stopping..." : "Interrupt and close"}</button>
        </div>
      </div></div>}
      {dialogs[0] && <AppDialog request={dialogs[0]} onAnswer={(choice) => answerDialog(dialogs[0], choice)} />}
      {shutdown && <ShutdownPopup progress={shutdown} />}
      {palette && <CommandPalette items={palette} onClose={() => setPalette(null)} />}
    </div>
  );
}

// xterm reports a 0x0 cell until it first renders, so fit() right after open() is a silent no-op and cols/rows stay 80x24.
async function fitTerminalNow(id: string) {
  await document.fonts.ready;
  for (let attempt = 0; attempt < 20; attempt++) {
    await new Promise((resolve) => requestAnimationFrame(resolve));
    const fit = fitInstances.get(id);
    if (!fit) return;
    if (fit.proposeDimensions()) {
      fit.fit();
      return;
    }
  }
}

// The harness list (cues, brand marks, names) comes from the host, so load it
// before the first render.
async function boot() {
  initAppearance();
  try {
    setAppearance(parseAppearance(await app().GetAppearance()));
  } catch (error) {
    console.error("load appearance failed", error);
  }
  try {
    const catalog = await app().GetHarnesses();
    setHarnesses(catalog.harnesses ?? []);
  } catch (error) {
    console.error("load harnesses failed", error);
  }
  createRoot(document.getElementById("root")!).render(<AppErrorBoundary><App /></AppErrorBoundary>);
}
void boot();
