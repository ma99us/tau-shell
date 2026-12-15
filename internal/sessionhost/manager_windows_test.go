//go:build windows

package sessionhost

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/pprof"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ma99us/tau-shell/internal/session"
	"github.com/ma99us/tau-shell/internal/vault"
)

func TestSessionOutputWriterPreservesRawTerminalBytes(t *testing.T) {
	var got Event
	manager := &Manager{
		emit: func(event Event) {
			got = event
		},
	}
	input := []byte{0xf0, 0x9f, 0x8c, 0x8d, 0x1b, '[', '3', '1', 'm'}

	written, err := (sessionOutputWriter{manager: manager, id: "agent"}).Write(input)
	if err != nil {
		t.Fatal(err)
	}
	if written != len(input) {
		t.Fatalf("writer returned %d bytes, want %d", written, len(input))
	}
	decoded, err := base64.StdEncoding.DecodeString(got.DataBase64)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decoded, input) {
		t.Fatalf("event changed terminal bytes: got %v, want %v", decoded, input)
	}
}

func TestManagerKeepsConcurrentSessionIOIndependent(t *testing.T) {
	manager, factory, events := newLifecycleTestManager(t, "alpha", "beta")
	ctx := context.Background()
	for _, id := range []string{"alpha", "beta"} {
		if _, err := manager.Start(ctx, id, false, 80, 24); err != nil {
			t.Fatalf("start %s: %v", id, err)
		}
	}

	alpha := factory.process("alpha")
	beta := factory.process("beta")
	alphaOutput := []byte("alpha-🙂\x1b[31m")
	betaOutput := []byte("beta-🌍\x1b[32m")
	if _, err := alpha.outputWriter.Write(alphaOutput); err != nil {
		t.Fatal(err)
	}
	if _, err := beta.outputWriter.Write(betaOutput); err != nil {
		t.Fatal(err)
	}

	outputs := make(map[string][]byte)
	for len(outputs) < 2 {
		select {
		case event := <-events:
			if event.Kind != EventOutput {
				continue
			}
			data, err := base64.StdEncoding.DecodeString(event.DataBase64)
			if err != nil {
				t.Fatal(err)
			}
			outputs[event.SessionID] = append(outputs[event.SessionID], data...)
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for both session outputs: got %v", outputs)
		}
	}
	if !bytes.Equal(outputs["alpha"], alphaOutput) || !bytes.Equal(outputs["beta"], betaOutput) {
		t.Fatalf("session outputs crossed or changed: alpha=%q beta=%q", outputs["alpha"], outputs["beta"])
	}

	if err := manager.Write("alpha", []byte("alpha-input")); err != nil {
		t.Fatal(err)
	}
	if err := manager.Write("beta", []byte("beta-input")); err != nil {
		t.Fatal(err)
	}
	if err := manager.Resize("alpha", 100, 32); err != nil {
		t.Fatal(err)
	}
	if err := manager.Resize("beta", 120, 40); err != nil {
		t.Fatal(err)
	}
	if got := alpha.input(); got != "alpha-input" {
		t.Errorf("alpha input = %q, want alpha-input", got)
	}
	if got := beta.input(); got != "beta-input" {
		t.Errorf("beta input = %q, want beta-input", got)
	}
	if columns, rows := alpha.dimensions(); columns != 100 || rows != 32 {
		t.Errorf("alpha dimensions = %dx%d, want 100x32", columns, rows)
	}
	if columns, rows := beta.dimensions(); columns != 120 || rows != 40 {
		t.Errorf("beta dimensions = %dx%d, want 120x40", columns, rows)
	}

	if err := manager.StopAll(ctx); err != nil {
		t.Fatal(err)
	}
	for id, process := range map[string]*fakeSessionProcess{"alpha": alpha, "beta": beta} {
		if snapshot := manager.sessions[id].snapshot(); snapshot.Status != session.StatusStopped {
			t.Errorf("%s status = %q, want stopped (detail: %s)", id, snapshot.Status, snapshot.LastError)
		}
		if !process.isClosed() {
			t.Errorf("%s process was not closed", id)
		}
	}
}

func TestSlowStartDoesNotBlockOtherSessionIOOrStop(t *testing.T) {
	previousGracefulWait := gracefulExitWait
	gracefulExitWait = 10 * time.Millisecond
	t.Cleanup(func() { gracefulExitWait = previousGracefulWait })
	manager, _, _ := newLifecycleTestManager(t, "slow", "active")
	ctx := context.Background()
	if _, err := manager.Start(ctx, "active", false, 80, 24); err != nil {
		t.Fatal(err)
	}
	startEntered := make(chan struct{})
	releaseStart := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseStart) }) }
	t.Cleanup(release)
	originalStart := manager.startProcess
	manager.startProcess = func(columns, rows int, executable, directory string, env []string, args ...string) (sessionProcess, error) {
		if filepath.Base(directory) == "slow" {
			close(startEntered)
			<-releaseStart
		}
		return originalStart(columns, rows, executable, directory, env, args...)
	}
	startResult := make(chan error, 1)
	go func() {
		_, err := manager.Start(ctx, "slow", false, 80, 24)
		startResult <- err
	}()
	select {
	case <-startEntered:
	case <-time.After(3 * time.Second):
		release()
		t.Fatal("slow launch did not reach the blocked process factory")
	}
	if _, err := manager.Start(ctx, "slow", false, 80, 24); err == nil || !strings.Contains(err.Error(), "already starting") {
		release()
		t.Fatalf("duplicate start error = %v", err)
	}
	if err := manager.Delete(ctx, "slow"); err == nil || !strings.Contains(err.Error(), "is starting") {
		release()
		t.Fatalf("delete during start error = %v", err)
	}
	otherOperations := make(chan error, 1)
	go func() {
		if err := manager.Write("active", []byte("input")); err != nil {
			otherOperations <- err
			return
		}
		if err := manager.Resize("active", 100, 30); err != nil {
			otherOperations <- err
			return
		}
		otherOperations <- manager.Stop(ctx, "active")
	}()
	select {
	case err := <-otherOperations:
		if err != nil {
			release()
			t.Fatalf("other session operation while launch blocked: %v", err)
		}
	case <-time.After(3 * time.Second):
		release()
		t.Fatal("other session I/O/stop blocked behind slow launch")
	}
	release()
	if err := <-startResult; err != nil {
		t.Fatalf("slow session start: %v", err)
	}
}

func TestStopAllWaitsForInFlightStartAndHonorsContext(t *testing.T) {
	manager, _, _ := newLifecycleTestManager(t, "slow-close")
	startEntered := make(chan struct{})
	releaseStart := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseStart) }) }
	t.Cleanup(release)
	originalStart := manager.startProcess
	manager.startProcess = func(columns, rows int, executable, directory string, env []string, args ...string) (sessionProcess, error) {
		if filepath.Base(directory) == "slow-close" {
			close(startEntered)
			<-releaseStart
		}
		return originalStart(columns, rows, executable, directory, env, args...)
	}
	startResult := make(chan error, 1)
	go func() {
		_, err := manager.Start(context.Background(), "slow-close", false, 80, 24)
		startResult <- err
	}()
	select {
	case <-startEntered:
	case <-time.After(3 * time.Second):
		release()
		t.Fatal("launch did not block at the process factory")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	err := manager.StopAll(ctx)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		release()
		t.Fatalf("StopAll error = %v, want context deadline", err)
	}
	release()
	if err := <-startResult; err != nil {
		t.Fatalf("in-flight start after canceled shutdown = %v", err)
	}
	if err := manager.Close(context.Background()); err != nil {
		t.Fatalf("Close after start completion: %v", err)
	}
}

func TestManagerReportsForcedTermination(t *testing.T) {
	manager, factory, _ := newLifecycleTestManager(t, "forced")
	if _, err := manager.Start(context.Background(), "forced", false, 80, 24); err != nil {
		t.Fatal(err)
	}
	process := factory.process("forced")
	process.setInterruptError(errors.New("interrupt unavailable"))

	if err := manager.Stop(context.Background(), "forced"); err != nil {
		t.Fatal(err)
	}
	snapshot := manager.sessions["forced"].snapshot()
	if snapshot.Status != session.StatusStopped {
		t.Fatalf("status = %q, want stopped", snapshot.Status)
	}
	if !strings.Contains(snapshot.LastError, "force-terminated") {
		t.Fatalf("forced termination was not reported: %q", snapshot.LastError)
	}
	if !process.isClosed() {
		t.Fatal("force-terminated process was not closed")
	}
}

func TestManagerPassesSessionEnvironmentOutsideTheCommandLine(t *testing.T) {
	manager, factory, _ := newLifecycleTestManager(t)
	workingDir := filepath.Join(t.TempDir(), "env")
	if err := os.MkdirAll(workingDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := session.SaveConfig(manager.configDirectory, session.Config{
		ID:          "env",
		Name:        "env",
		Tool:        session.ClaudeCode,
		WorkingDir:  workingDir,
		Environment: map[string]string{"TAU_SECRET_PROBE": "s3cret value"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Start(context.Background(), "env", false, 80, 24); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(factory.lastEnv, "TAU_SECRET_PROBE=s3cret value") {
		t.Fatalf("child environment is missing the session value: %d entries", len(factory.lastEnv))
	}
	for _, arg := range factory.lastArgs {
		if strings.Contains(arg, "s3cret") {
			t.Fatalf("session value leaked into the command line: %q", arg)
		}
	}
}

func TestManagerAdvertisesTheThemeThroughCOLORFGBG(t *testing.T) {
	manager, _, _ := newLifecycleTestManager(t)
	scheme := "light"
	manager.SetColorScheme(func() string { return scheme })
	environment, err := manager.launchEnvironment(session.Config{ID: "c"})
	if err != nil || environment["COLORFGBG"] != "0;15" {
		t.Fatalf("light: %v %v", environment, err)
	}
	scheme = "dark"
	if environment, _ = manager.launchEnvironment(session.Config{ID: "c"}); environment["COLORFGBG"] != "15;0" {
		t.Fatalf("dark: %v", environment)
	}
	if environment, _ = manager.launchEnvironment(session.Config{ID: "c", Environment: map[string]string{"COLORFGBG": "7;0"}}); environment["COLORFGBG"] != "7;0" {
		t.Fatalf("a user value must win: %v", environment)
	}
	scheme = ""
	if environment, _ = manager.launchEnvironment(session.Config{ID: "c"}); environment["COLORFGBG"] != "" {
		t.Fatalf("unknown theme must not set a hint: %v", environment)
	}
}

func TestManagerInjectsVaultSecretsAndFailsWhenMissing(t *testing.T) {
	manager, factory, _ := newLifecycleTestManager(t)
	workingDir := filepath.Join(t.TempDir(), "vault")
	if err := os.MkdirAll(workingDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := session.SaveConfig(manager.configDirectory, session.Config{
		ID: "vault", Name: "vault", Tool: session.ClaudeCode, WorkingDir: workingDir,
		Secrets: map[string]string{"API_KEY": "my-key"},
	}); err != nil {
		t.Fatal(err)
	}
	store := vault.NewMemory()
	manager.SetVault(store)
	_, err := manager.Start(context.Background(), "vault", false, 80, 24)
	if err == nil || !strings.Contains(err.Error(), `"my-key"`) {
		t.Fatalf("expected an error naming the missing secret, got %v", err)
	}
	if runtime, _ := manager.store.Runtime(context.Background(), "vault"); runtime.Status != session.StatusNeverStarted {
		t.Fatalf("a failed secret lookup changed session state: %+v", runtime)
	}
	if err := store.Set("my-key", "v4ult-value"); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Start(context.Background(), "vault", false, 80, 24); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(factory.lastEnv, "API_KEY=v4ult-value") {
		t.Fatal("child environment is missing the vault secret")
	}
	for _, arg := range factory.lastArgs {
		if strings.Contains(arg, "v4ult") {
			t.Fatalf("secret leaked into the command line: %q", arg)
		}
	}
}

func TestManagerCloseWaitsForSupervisorsAndIsIdempotent(t *testing.T) {
	manager, factory, _ := newLifecycleTestManager(t, "alpha", "beta")
	supervisorsBefore := countManagerSupervisorGoroutines()
	for _, id := range []string{"alpha", "beta"} {
		if _, err := manager.Start(context.Background(), id, false, 80, 24); err != nil {
			t.Fatalf("start %s: %v", id, err)
		}
	}

	if err := manager.Close(context.Background()); err != nil {
		t.Fatalf("close manager: %v", err)
	}
	for _, id := range []string{"alpha", "beta"} {
		current := manager.sessions[id]
		select {
		case <-current.done:
		default:
			t.Errorf("%s supervisor was still running after Close returned", id)
		}
		if !factory.process(id).isClosed() {
			t.Errorf("%s process resources were not closed", id)
		}
		process := factory.process(id)
		if _, err := process.outputReader.Read(make([]byte, 1)); !errors.Is(err, os.ErrClosed) {
			t.Errorf("%s output reader is not closed: %v", id, err)
		}
		if _, err := process.outputWriter.Write([]byte{0}); !errors.Is(err, os.ErrClosed) {
			t.Errorf("%s output writer is not closed: %v", id, err)
		}
	}
	deadline := time.Now().Add(time.Second)
	for countManagerSupervisorGoroutines() != supervisorsBefore && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := countManagerSupervisorGoroutines(); got != supervisorsBefore {
		t.Errorf("manager supervisor goroutines = %d after Close, want baseline %d", got, supervisorsBefore)
	}
	if err := manager.Close(context.Background()); err != nil {
		t.Fatalf("second close: %v", err)
	}
	if _, err := manager.Start(context.Background(), "alpha", false, 80, 24); err == nil {
		t.Fatal("Start succeeded after manager.Close")
	}
}

func TestManagerCloseCanRetryStoreCloseFailure(t *testing.T) {
	manager, _, _ := newLifecycleTestManager(t, "retry-close")
	closeErr := errors.New("database close failed")
	originalClose := manager.closeStore
	calls := 0
	manager.closeStore = func() error {
		calls++
		if calls == 1 {
			return closeErr
		}
		return originalClose()
	}

	if err := manager.Close(context.Background()); !errors.Is(err, closeErr) {
		t.Fatalf("first Close error = %v, want %v", err, closeErr)
	}
	if manager.storeClosed {
		t.Fatal("store was marked closed after its close operation failed")
	}
	if _, err := manager.Start(context.Background(), "retry-close", false, 80, 24); err == nil {
		t.Fatal("Start succeeded after manager shutdown began")
	}
	if err := manager.Close(context.Background()); err != nil {
		t.Fatalf("retry Close: %v", err)
	}
	if !manager.storeClosed || calls != 2 {
		t.Fatalf("storeClosed=%v, close calls=%d; want true and two calls", manager.storeClosed, calls)
	}
}

func TestManagerStopAllCanRetryAfterContextTimeout(t *testing.T) {
	manager, factory, _ := newLifecycleTestManager(t, "retry")
	if _, err := manager.Start(context.Background(), "retry", false, 80, 24); err != nil {
		t.Fatal(err)
	}
	process := factory.process("retry")
	process.setIgnoreInterrupt(true)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := manager.StopAll(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("StopAll error = %v, want context deadline exceeded", err)
	}
	if !manager.sessions["retry"].isRunning() {
		t.Fatal("timed-out graceful stop unexpectedly changed the running state")
	}
	if process.isClosed() {
		t.Fatal("timed-out graceful stop closed a still-running process")
	}

	process.setIgnoreInterrupt(false)
	if err := manager.StopAll(context.Background()); err != nil {
		t.Fatalf("retry StopAll: %v", err)
	}
	select {
	case <-manager.sessions["retry"].done:
	default:
		t.Fatal("supervisor was still running after retry StopAll")
	}
	if !process.isClosed() {
		t.Fatal("process was not closed after retry StopAll")
	}
}

func TestStopAllReturnsWhenSessionStopLockIsHeldPastDeadline(t *testing.T) {
	manager, factory, _ := newLifecycleTestManager(t, "locked-stop")
	if _, err := manager.Start(context.Background(), "locked-stop", false, 80, 24); err != nil {
		t.Fatal(err)
	}
	process := factory.process("locked-stop")
	process.setIgnoreInterrupt(true)
	current := manager.sessions["locked-stop"]
	current.stopMu.Lock()
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(current.stopMu.Unlock) }
	t.Cleanup(release)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- manager.StopAll(ctx) }()
	select {
	case err := <-result:
		if !errors.Is(err, context.DeadlineExceeded) {
			release()
			t.Fatalf("StopAll error = %v, want context deadline exceeded", err)
		}
	case <-time.After(time.Second):
		release()
		err := <-result
		process.setIgnoreInterrupt(false)
		t.Fatalf("StopAll did not honor its context while waiting for a session stop lock: %v", err)
	}
	release()
	process.exit(0)
}

func TestManagerRecordsHarnessProcessExit(t *testing.T) {
	manager, factory, _ := newLifecycleTestManager(t, "exited")
	if _, err := manager.Start(context.Background(), "exited", false, 80, 24); err != nil {
		t.Fatal(err)
	}
	process := factory.process("exited")
	process.exit(7)

	select {
	case <-manager.sessions["exited"].done:
	case <-time.After(2 * time.Second):
		t.Fatal("session supervisor did not finish after process exit")
	}
	snapshot := manager.sessions["exited"].snapshot()
	if snapshot.Status != session.StatusFailed || !strings.Contains(snapshot.LastError, "code 7") {
		t.Fatalf("exit snapshot = %+v, want failed status and exit code", snapshot)
	}
	if !process.isClosed() {
		t.Fatal("exited process was not closed")
	}
}

func TestManagerReconcilesRunningStateWithoutProcessID(t *testing.T) {
	manager, _, _ := newLifecycleTestManager(t, "stale")
	ctx := context.Background()
	if _, err := manager.store.BeginFresh(ctx, "stale", session.ClaudeCode); err != nil {
		t.Fatal(err)
	}
	if err := manager.store.MarkRunning(ctx, "stale", 0); err != nil {
		t.Fatal(err)
	}

	snapshots, err := manager.List(ctx)
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	if len(snapshots) != 1 {
		t.Fatalf("got %d snapshots, want one", len(snapshots))
	}
	if snapshots[0].Status != session.StatusFailed || snapshots[0].LastError == "" {
		t.Fatalf("stale runtime snapshot = %+v, want observable failed state", snapshots[0])
	}
	if !snapshots[0].HasResumeID {
		t.Fatal("stale-runtime recovery discarded the harness resume ID")
	}
}

func TestManagerResumesInterruptedSessionsWithoutPreferences(t *testing.T) {
	manager, factory, _ := newLifecycleTestManager(t, "closed", "stopped", "crashed", "other-window")
	ctx := context.Background()
	for _, id := range []string{"closed", "stopped"} {
		if _, err := manager.Start(ctx, id, false, 80, 24); err != nil {
			t.Fatal(err)
		}
	}
	if err := manager.Stop(ctx, "stopped"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"crashed", "other-window"} {
		if _, err := manager.store.BeginFresh(ctx, id, session.ClaudeCode); err != nil {
			t.Fatal(err)
		}
		pid := 0
		if id == "other-window" {
			pid = os.Getpid()
		}
		if err := manager.store.MarkRunning(ctx, id, pid); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if _, err := manager.List(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := manager.StopAll(ctx); err != nil {
		t.Fatal(err)
	}
	if !factory.process("closed").isClosed() {
		t.Fatal("shutdown left the managed process open")
	}
	ids, err := manager.TakeClosedWithApp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"closed", "crashed"}) {
		t.Fatalf("startup resume IDs = %v, want closed and crashed only", ids)
	}
	if ids, err := manager.TakeClosedWithApp(ctx); err != nil || len(ids) != 0 {
		t.Fatalf("consumed startup resume IDs = %v, %v", ids, err)
	}
}

func TestManagerReconcilesRunningStateWithExitedProcessID(t *testing.T) {
	manager, _, _ := newLifecycleTestManager(t, "exited-process")
	ctx := context.Background()
	runtime, err := manager.store.BeginFresh(ctx, "exited-process", session.ClaudeCode)
	if err != nil {
		t.Fatal(err)
	}
	const exitedProcessID = int(^uint32(0) >> 1)
	if err := manager.store.MarkRunning(ctx, "exited-process", exitedProcessID); err != nil {
		t.Fatal(err)
	}

	snapshots, err := manager.List(ctx)
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	if len(snapshots) != 1 {
		t.Fatalf("got %d snapshots, want one", len(snapshots))
	}
	if snapshots[0].Status != session.StatusFailed || snapshots[0].LastError == "" {
		t.Fatalf("exited-process runtime snapshot = %+v, want observable failed state", snapshots[0])
	}
	if !snapshots[0].HasResumeID || snapshots[0].RunningHere {
		t.Fatalf("exited-process recovery lost resume state or appears live: %+v (original ID %q)", snapshots[0], runtime.HarnessSessionID)
	}
}

func TestManagerKeepsRecentStartingStateDuringRecovery(t *testing.T) {
	manager, _, _ := newLifecycleTestManager(t, "recent-start")
	ctx := context.Background()
	original, err := manager.store.BeginFresh(ctx, "recent-start", session.ClaudeCode)
	if err != nil {
		t.Fatal(err)
	}

	snapshots, err := manager.List(ctx)
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	if len(snapshots) != 1 || snapshots[0].Status != session.StatusStarting {
		t.Fatalf("recent-start snapshots = %+v, want one starting session", snapshots)
	}
	if !snapshots[0].HasResumeID || snapshots[0].RunningHere {
		t.Fatalf("recent-start state lost resume ID or appears live: %+v (original ID %q)", snapshots[0], original.HarnessSessionID)
	}
}

func TestManagerPreservesLiveProcessFromAnotherWindow(t *testing.T) {
	manager, _, _ := newLifecycleTestManager(t, "other-window")
	ctx := context.Background()
	runtime, err := manager.store.BeginFresh(ctx, "other-window", session.ClaudeCode)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.store.MarkRunning(ctx, "other-window", os.Getpid()); err != nil {
		t.Fatal(err)
	}

	snapshots, err := manager.List(ctx)
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	if len(snapshots) != 1 {
		t.Fatalf("got %d snapshots, want one", len(snapshots))
	}
	snapshot := snapshots[0]
	if snapshot.Status != session.StatusRunning || snapshot.RunningHere {
		t.Fatalf("other-window snapshot = %+v, want running but not managed here", snapshot)
	}
	if !snapshot.HasResumeID {
		t.Fatalf("live runtime lost its harness session ID %q", runtime.HarnessSessionID)
	}
}

func TestManagerReconcilesAbandonedStartingState(t *testing.T) {
	root := t.TempDir()
	configDirectory := filepath.Join(root, "sessions")
	workingDirectory := filepath.Join(root, "work")
	for _, directory := range []string{configDirectory, workingDirectory} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := session.SaveConfig(configDirectory, session.Config{
		ID:         "abandoned",
		Name:       "Abandoned",
		Tool:       session.ClaudeCode,
		WorkingDir: workingDirectory,
	}); err != nil {
		t.Fatal(err)
	}
	databasePath := filepath.Join(root, "state.db")
	manager, err := New(configDirectory, databasePath, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := manager.Close(context.Background()); err != nil {
			t.Errorf("close manager: %v", err)
		}
	})
	ctx := context.Background()
	original, err := manager.store.BeginFresh(ctx, "abandoned", session.ClaudeCode)
	if err != nil {
		t.Fatal(err)
	}
	database, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	_, updateErr := database.ExecContext(ctx, `UPDATE session_runtime SET updated_at = ? WHERE session_id = ?`,
		time.Now().Add(-session.StartupRecoveryDelay-time.Second).UTC().Format(time.RFC3339Nano), "abandoned")
	closeErr := database.Close()
	if updateErr != nil || closeErr != nil {
		t.Fatalf("age abandoned starting state: %v", errors.Join(updateErr, closeErr))
	}

	snapshots, err := manager.List(ctx)
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	if len(snapshots) != 1 || snapshots[0].Status != session.StatusFailed {
		t.Fatalf("abandoned startup snapshots = %+v, want one failed session", snapshots)
	}
	if !strings.Contains(snapshots[0].LastError, "stopped while starting") {
		t.Fatalf("abandoned startup error = %q", snapshots[0].LastError)
	}
	if !snapshots[0].HasResumeID || snapshots[0].RunningHere {
		t.Fatalf("abandoned startup lost resume state or appears live: %+v (original ID %q)", snapshots[0], original.HarnessSessionID)
	}
}

func TestManagerRestoreFailurePreservesResumeID(t *testing.T) {
	manager, factory, _ := newLifecycleTestManager(t, "restore")
	ctx := context.Background()
	original, err := manager.store.BeginFresh(ctx, "restore", session.ClaudeCode)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.store.Finish(ctx, "restore", session.StatusStopped, ""); err != nil {
		t.Fatal(err)
	}
	claudeHome := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claudeHome)
	transcripts := filepath.Join(claudeHome, "projects", "p")
	if err := os.MkdirAll(transcripts, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(transcripts, original.HarnessSessionID+".jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	factory.setStartError(errors.New("fake ConPTY launch failure"))

	_, err = manager.Start(ctx, "restore", true, 80, 24)
	if err == nil || !strings.Contains(err.Error(), "fake ConPTY launch failure") {
		t.Fatalf("restore error = %v, want fake ConPTY launch failure", err)
	}
	runtime, err := manager.store.Runtime(ctx, "restore")
	if err != nil {
		t.Fatal(err)
	}
	if runtime.Status != session.StatusFailed {
		t.Errorf("restore status = %q, want failed", runtime.Status)
	}
	if runtime.HarnessSessionID != original.HarnessSessionID {
		t.Errorf("failed restore changed resume ID: got %q, want %q", runtime.HarnessSessionID, original.HarnessSessionID)
	}
}

func TestManagerRestoreWithoutRecordedConversationStartsFresh(t *testing.T) {
	manager, _, _ := newLifecycleTestManager(t, "norecord")
	ctx := context.Background()
	original, err := manager.store.BeginFresh(ctx, "norecord", session.ClaudeCode)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.store.Finish(ctx, "norecord", session.StatusStopped, ""); err != nil {
		t.Fatal(err)
	}
	// A transcript store exists but holds no conversation for this ID.
	claudeHome := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claudeHome)
	if err := os.MkdirAll(filepath.Join(claudeHome, "projects", "p"), 0o755); err != nil {
		t.Fatal(err)
	}
	snapshot, err := manager.Start(ctx, "norecord", true, 80, 24)
	if err != nil {
		t.Fatalf("restore without a conversation should start fresh: %v", err)
	}
	if !snapshot.RunningHere || !strings.Contains(snapshot.LaunchNote, "Started a new conversation") {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	runtime, err := manager.store.Runtime(ctx, "norecord")
	if err != nil {
		t.Fatal(err)
	}
	if runtime.HarnessSessionID == "" || runtime.HarnessSessionID == original.HarnessSessionID {
		t.Errorf("resume ID = %q, want a new one (was %q)", runtime.HarnessSessionID, original.HarnessSessionID)
	}
	if err := manager.Stop(ctx, "norecord"); err != nil {
		t.Fatal(err)
	}
}

func TestManagerStartFailureReleasesReservationForRetry(t *testing.T) {
	manager, factory, _ := newLifecycleTestManager(t, "retry-start")
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	factory.setStartError(errors.New("injected process start failure"))
	if _, err := manager.Start(context.Background(), "retry-start", false, 80, 24); err == nil || !strings.Contains(err.Error(), "injected process start failure") {
		t.Fatalf("first start error = %v", err)
	}
	snapshot, err := manager.Start(context.Background(), "retry-start", true, 80, 24)
	if err != nil || !snapshot.RunningHere {
		t.Fatalf("retry start = %+v, %v", snapshot, err)
	}
	if err := manager.Stop(context.Background(), "retry-start"); err != nil {
		t.Fatalf("stop retry: %v", err)
	}
}

func TestManagerMarkRunningFailureClosesChildAndReleasesReservation(t *testing.T) {
	manager, factory, _ := newLifecycleTestManager(t, "persist-start")
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	databasePath := filepath.Join(filepath.Dir(manager.configDirectory), "state.db")
	database, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`CREATE TRIGGER fail_mark_running BEFORE UPDATE OF status ON session_runtime WHEN NEW.status = 'running' BEGIN SELECT RAISE(FAIL, 'injected mark-running failure'); END`); err != nil {
		database.Close()
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Start(context.Background(), "persist-start", false, 80, 24); err == nil || !strings.Contains(err.Error(), "injected mark-running failure") {
		t.Fatalf("start error = %v", err)
	}
	if process := factory.process("persist-start"); !process.isClosed() {
		t.Fatal("child process was not closed after MarkRunning failure")
	}
	database, err = sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`DROP TRIGGER fail_mark_running`); err != nil {
		database.Close()
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	snapshot, err := manager.Start(context.Background(), "persist-start", true, 80, 24)
	if err != nil || !snapshot.RunningHere {
		t.Fatalf("retry after MarkRunning failure = %+v, %v", snapshot, err)
	}
	if err := manager.Stop(context.Background(), "persist-start"); err != nil {
		t.Fatalf("stop retry: %v", err)
	}
}

func TestManagerStartFreshReplacesResumeID(t *testing.T) {
	manager, _, _ := newLifecycleTestManager(t, "fresh")
	ctx := context.Background()
	original, err := manager.store.BeginFresh(ctx, "fresh", session.ClaudeCode)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.store.Finish(ctx, "fresh", session.StatusStopped, ""); err != nil {
		t.Fatal(err)
	}
	snapshot, err := manager.StartFresh(ctx, "fresh", 80, 24)
	if err != nil {
		t.Fatalf("start fresh over an existing resume ID: %v", err)
	}
	if !snapshot.RunningHere {
		t.Fatalf("fresh start is not running: %+v", snapshot)
	}
	runtime, err := manager.store.Runtime(ctx, "fresh")
	if err != nil {
		t.Fatal(err)
	}
	if runtime.HarnessSessionID == "" || runtime.HarnessSessionID == original.HarnessSessionID {
		t.Errorf("fresh start resume ID = %q, want a new ID (was %q)", runtime.HarnessSessionID, original.HarnessSessionID)
	}
}

func TestManagerDeleteRemovesConfigAndRuntime(t *testing.T) {
	manager, _, _ := newLifecycleTestManager(t, "gone", "kept")
	ctx := context.Background()
	if _, err := manager.store.BeginFresh(ctx, "gone", session.ClaudeCode); err != nil {
		t.Fatal(err)
	}
	if err := manager.store.Finish(ctx, "gone", session.StatusStopped, ""); err != nil {
		t.Fatal(err)
	}
	if err := manager.Delete(ctx, "gone"); err != nil {
		t.Fatal(err)
	}
	snapshots, err := manager.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshots) != 1 || snapshots[0].ID != "kept" {
		t.Fatalf("sessions after delete = %+v, want only kept", snapshots)
	}
	runtime, err := manager.store.Runtime(ctx, "gone")
	if err != nil {
		t.Fatal(err)
	}
	if runtime.HarnessSessionID != "" || runtime.Status != session.StatusNeverStarted {
		t.Errorf("runtime after delete = %+v, want cleared", runtime)
	}
	if err := manager.Delete(ctx, "gone"); err == nil {
		t.Error("deleting a missing session succeeded")
	}
}

func TestManagerDeleteRestoresConfigWhenUsageTombstoneFails(t *testing.T) {
	root := t.TempDir()
	configDirectory := filepath.Join(root, "sessions")
	workingDirectory := filepath.Join(root, "project")
	if err := os.MkdirAll(workingDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	config := session.Config{ID: "delete-failure", Name: "Delete failure", Tool: session.ClaudeCode, WorkingDir: workingDirectory}
	configPath, err := session.SaveConfig(configDirectory, config)
	if err != nil {
		t.Fatal(err)
	}
	databasePath := filepath.Join(root, "state.db")
	manager, err := New(configDirectory, databasePath, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := manager.Close(context.Background()); err != nil {
			t.Errorf("close manager: %v", err)
		}
	}()

	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		CREATE TRIGGER fail_usage_delete BEFORE DELETE ON usage_files BEGIN SELECT RAISE(FAIL, 'injected usage failure'); END;
		INSERT INTO usage_files (path, session_id, harness_session_id, offset, carry)
		VALUES ('fixture.log', 'delete-failure', 'fixture-conversation', 0, '');
	`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	if err := manager.Delete(context.Background(), config.ID); err == nil {
		t.Fatal("expected usage tombstone failure")
	}
	if _, err := session.FindConfig(configDirectory, config.ID); err != nil {
		t.Fatalf("session config was not restored: %v", err)
	}
	runtime, err := manager.store.Runtime(context.Background(), config.ID)
	if err != nil || runtime.Status != session.StatusNeverStarted {
		t.Fatalf("runtime changed despite delete rollback: %+v, %v", runtime, err)
	}
	if pending, err := manager.store.PendingDeletions(context.Background()); err != nil || len(pending) != 0 {
		t.Fatalf("pending delete journal after rollback = %v, %v", pending, err)
	}
	if _, err := os.Stat(configPath); err != nil {
		t.Fatalf("original config path missing: %v", err)
	}
}

func TestManagerResumeConversationRefusesForeignConversation(t *testing.T) {
	manager, _, _ := newLifecycleTestManager(t, "history")
	ctx := context.Background()
	if _, err := manager.Start(ctx, "history", false, 80, 24); err != nil {
		t.Fatal(err)
	}
	if err := manager.Stop(ctx, "history"); err != nil {
		t.Fatal(err)
	}
	list, err := manager.Conversations(ctx, "history")
	if err != nil || len(list) != 1 || !list[0].Current {
		t.Fatalf("conversations = %+v, %v", list, err)
	}
	if _, err := manager.ResumeConversation(ctx, "history", "not-this-sessions", 80, 24); err == nil {
		t.Fatal("expected a conversation from elsewhere to be refused")
	}
	runtime, _ := manager.store.Runtime(ctx, "history")
	if runtime.HarnessSessionID != list[0].HarnessSessionID {
		t.Fatalf("saved conversation changed to %q", runtime.HarnessSessionID)
	}
}

func TestManagerDeleteRefusesRunningSession(t *testing.T) {
	manager, _, _ := newLifecycleTestManager(t, "live")
	ctx := context.Background()
	if _, err := manager.Start(ctx, "live", false, 80, 24); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Stop(context.Background(), "live") })
	if err := manager.Delete(ctx, "live"); err == nil || !strings.Contains(err.Error(), "running") {
		t.Fatalf("delete running error = %v, want running refusal", err)
	}
	if _, err := session.FindConfig(manager.configDirectory, "live"); err != nil {
		t.Errorf("config removed despite refusal: %v", err)
	}
}

func useCopilotSession(t *testing.T, manager *Manager, id string) {
	t.Helper()
	config, err := session.FindConfig(manager.configDirectory, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(manager.configDirectory, id+".yaml")); err != nil {
		t.Fatal(err)
	}
	config.Tool = session.CopilotCLI
	if _, err := session.SaveConfig(manager.configDirectory, config); err != nil {
		t.Fatal(err)
	}
}

func TestManagerStopUsesHarnessGracefulExit(t *testing.T) {
	manager, factory, _ := newLifecycleTestManager(t, "copilot")
	useCopilotSession(t, manager, "copilot")
	ctx := context.Background()
	if _, err := manager.Start(ctx, "copilot", false, 80, 24); err != nil {
		t.Fatal(err)
	}
	process := factory.process("copilot")
	// The fake quits only when it receives the /exit command, not on interrupt.
	process.setIgnoreInterrupt(true)
	go func() {
		for !strings.Contains(process.input(), "/exit\r") {
			time.Sleep(10 * time.Millisecond)
		}
		process.exit(0)
	}()
	if err := manager.Stop(ctx, "copilot"); err != nil {
		t.Fatal(err)
	}
	if input := process.input(); input != "\x03/exit\r" {
		t.Errorf("graceful exit input = %q, want Ctrl+C then /exit", input)
	}
	if current := manager.get("copilot"); current != nil && current.wasForced() {
		t.Error("graceful exit was recorded as forced")
	}
}

func TestManagerStopFallsBackWhenGracefulExitIgnored(t *testing.T) {
	previous := gracefulExitWait
	gracefulExitWait = 100 * time.Millisecond
	t.Cleanup(func() { gracefulExitWait = previous })
	manager, factory, _ := newLifecycleTestManager(t, "stubborn")
	useCopilotSession(t, manager, "stubborn")
	ctx := context.Background()
	if _, err := manager.Start(ctx, "stubborn", false, 80, 24); err != nil {
		t.Fatal(err)
	}
	factory.process("stubborn").setIgnoreInterrupt(true)
	if err := manager.Stop(ctx, "stubborn"); err != nil {
		t.Fatal(err)
	}
	if current := manager.get("stubborn"); current == nil || !current.wasForced() {
		t.Error("ignored graceful exit did not fall back to forced termination")
	}
}

func countManagerSupervisorGoroutines() int {
	var dump bytes.Buffer
	if err := pprof.Lookup("goroutine").WriteTo(&dump, 2); err != nil {
		panic(err)
	}
	return strings.Count(dump.String(), "github.com/ma99us/tau-shell/internal/sessionhost.(*Manager).supervise")
}

func newLifecycleTestManager(t *testing.T, ids ...string) (*Manager, *fakeProcessFactory, <-chan Event) {
	t.Helper()
	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	configDir := filepath.Join(root, "sessions")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, executable := range []string{"claude.exe", "copilot.exe", "pwsh.exe"} {
		if err := os.WriteFile(filepath.Join(binDir, executable), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, id := range ids {
		workingDir := filepath.Join(root, "work", id)
		if err := os.MkdirAll(workingDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := session.SaveConfig(configDir, session.Config{
			ID:         id,
			Name:       id,
			Tool:       session.ClaudeCode,
			WorkingDir: workingDir,
		}); err != nil {
			t.Fatal(err)
		}
	}
	eventChannel := make(chan Event, 32)
	manager, err := New(configDir, filepath.Join(root, "state.db"), func(event Event) {
		eventChannel <- event
	})
	if err != nil {
		t.Fatal(err)
	}
	factory := &fakeProcessFactory{processes: make(map[string]*fakeSessionProcess)}
	manager.startProcess = factory.start
	t.Cleanup(func() {
		if err := manager.Close(context.Background()); err != nil {
			t.Errorf("close manager: %v", err)
		}
	})
	return manager, factory, eventChannel
}

type fakeProcessFactory struct {
	mu        sync.Mutex
	processes map[string]*fakeSessionProcess
	startErr  error
	lastEnv   []string
	lastArgs  []string
}

func (factory *fakeProcessFactory) start(_, _ int, _, directory string, env []string, args ...string) (sessionProcess, error) {
	factory.mu.Lock()
	defer factory.mu.Unlock()
	factory.lastEnv = env
	factory.lastArgs = args
	if factory.startErr != nil {
		err := factory.startErr
		factory.startErr = nil
		return nil, err
	}
	process, err := newFakeSessionProcess()
	if err != nil {
		return nil, err
	}
	factory.processes[filepath.Base(directory)] = process
	return process, nil
}

func (factory *fakeProcessFactory) process(id string) *fakeSessionProcess {
	factory.mu.Lock()
	defer factory.mu.Unlock()
	process := factory.processes[id]
	if process == nil {
		panic(fmt.Sprintf("no fake process for session %q", id))
	}
	return process
}

func (factory *fakeProcessFactory) setStartError(err error) {
	factory.mu.Lock()
	factory.startErr = err
	factory.mu.Unlock()
}

type fakeSessionProcess struct {
	outputReader    *os.File
	outputWriter    *os.File
	done            chan struct{}
	exitOnce        sync.Once
	closeOnce       sync.Once
	mu              sync.Mutex
	exitCode        uint32
	inputData       []byte
	columns         int
	rows            int
	interruptErr    error
	ignoreInterrupt bool
	closed          bool
}

func newFakeSessionProcess() (*fakeSessionProcess, error) {
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	return &fakeSessionProcess{
		outputReader: reader,
		outputWriter: writer,
		done:         make(chan struct{}),
	}, nil
}

func (process *fakeSessionProcess) PID() int {
	return os.Getpid()
}

func (process *fakeSessionProcess) Output() *os.File {
	return process.outputReader
}

func (process *fakeSessionProcess) Write(data []byte) error {
	process.mu.Lock()
	process.inputData = append(process.inputData, data...)
	process.mu.Unlock()
	return nil
}

func (process *fakeSessionProcess) Resize(columns, rows int) error {
	process.mu.Lock()
	process.columns, process.rows = columns, rows
	process.mu.Unlock()
	return nil
}

func (process *fakeSessionProcess) Interrupt() error {
	process.mu.Lock()
	err := process.interruptErr
	ignore := process.ignoreInterrupt
	process.mu.Unlock()
	if err != nil {
		return err
	}
	if !ignore {
		process.exit(0)
	}
	return nil
}

func (process *fakeSessionProcess) Terminate() error {
	process.exit(1)
	return nil
}

func (process *fakeSessionProcess) CloseConsole() {
	process.closeWriter()
}

func (process *fakeSessionProcess) Wait(timeout time.Duration) (bool, uint32, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-process.done:
		process.mu.Lock()
		code := process.exitCode
		process.mu.Unlock()
		return true, code, nil
	case <-timer.C:
		return false, 0, nil
	}
}

func (process *fakeSessionProcess) Close() error {
	process.closeWriter()
	_ = process.outputReader.Close()
	process.mu.Lock()
	process.closed = true
	process.mu.Unlock()
	return nil
}

func (process *fakeSessionProcess) exit(code uint32) {
	process.exitOnce.Do(func() {
		process.mu.Lock()
		process.exitCode = code
		process.mu.Unlock()
		close(process.done)
		process.closeWriter()
	})
}

func (process *fakeSessionProcess) closeWriter() {
	process.closeOnce.Do(func() {
		_ = process.outputWriter.Close()
	})
}

func (process *fakeSessionProcess) setInterruptError(err error) {
	process.mu.Lock()
	process.interruptErr = err
	process.mu.Unlock()
}

func (process *fakeSessionProcess) setIgnoreInterrupt(ignore bool) {
	process.mu.Lock()
	process.ignoreInterrupt = ignore
	process.mu.Unlock()
}

func (process *fakeSessionProcess) input() string {
	process.mu.Lock()
	defer process.mu.Unlock()
	return string(process.inputData)
}

func (process *fakeSessionProcess) dimensions() (int, int) {
	process.mu.Lock()
	defer process.mu.Unlock()
	return process.columns, process.rows
}

func (process *fakeSessionProcess) isClosed() bool {
	process.mu.Lock()
	defer process.mu.Unlock()
	return process.closed
}

func TestSetOrderAndPlaceAfter(t *testing.T) {
	manager, _, _ := newLifecycleTestManager(t, "a", "b", "c")
	ctx := context.Background()
	ids := func() string {
		list, err := manager.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, snapshot := range list {
			out = append(out, snapshot.ID)
		}
		return strings.Join(out, ",")
	}
	if err := manager.SetOrder(ctx, []string{"c", "a"}); err != nil {
		t.Fatal(err)
	}
	if got := ids(); got != "c,a,b" {
		t.Fatalf("order = %s, want c,a,b", got)
	}
	if err := manager.SetOrder(ctx, []string{"nope"}); err == nil {
		t.Fatal("unknown id accepted")
	}
	if err := manager.PlaceAfter(ctx, "b", "c"); err != nil {
		t.Fatal(err)
	}
	if got := ids(); got != "c,b,a" {
		t.Fatalf("order = %s, want c,b,a", got)
	}
	if err := manager.PlaceLast(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if got := ids(); got != "c,b,a" {
		t.Fatalf("order after PlaceLast(a) = %s, want c,b,a", got)
	}
	if err := manager.PlaceLast(ctx, "c"); err != nil {
		t.Fatal(err)
	}
	if got := ids(); got != "b,a,c" {
		t.Fatalf("order after PlaceLast(c) = %s, want b,a,c", got)
	}
}

// A session that was never reordered must still land after existing sessions
// instead of at its alphabetical position.
func TestPlaceLastKeepsNewSessionAfterUnorderedOnes(t *testing.T) {
	manager, _, _ := newLifecycleTestManager(t, "b", "c", "a")
	ctx := context.Background()
	if err := manager.PlaceLast(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	list, err := manager.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, snapshot := range list {
		out = append(out, snapshot.ID)
	}
	if got := strings.Join(out, ","); got != "b,c,a" {
		t.Fatalf("order = %s, want b,c,a", got)
	}
}
