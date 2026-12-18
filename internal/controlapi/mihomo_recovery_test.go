package controlapi

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"open-mihomo-gateway/internal/config"
	"open-mihomo-gateway/internal/gateway"
)

func TestAutoMihomoRecoveryBackoffPerIncident(t *testing.T) {
	server := newTestServer(t)
	if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryGatewayActive, Required: true}); err != nil {
		t.Fatal(err)
	}
	status := gateway.Status{Gateway: "degraded", RuntimeState: "active", Mihomo: "stopped", RuntimeStartedAt: time.Now()}
	server.gatewayStatus = func(context.Context, config.Config) (gateway.Status, error) { return status, nil }
	runner := &countingActionRunner{}
	server.runner = runner
	now := time.Now()
	server.mihomoRecovery.now = func() time.Time { return now }
	check := func(advance time.Duration, want int) {
		t.Helper()
		now = now.Add(advance)
		server.evaluateMihomoRecovery(t.Context())
		server.lifecycleMu.Lock() // join the operation, including its completion checkpoint
		server.lifecycleMu.Unlock()
		if got := runner.Count(); got != want {
			t.Fatalf("at %v: calls=%d, want %d", now, got, want)
		}
	}
	check(0, 1)
	check(10*time.Second-time.Nanosecond, 1)
	check(time.Nanosecond, 2)
	// Restarting the Control Service must not renew the same gateway's budget.
	server.mihomoRecovery = newMihomoRecoveryController(server.store)
	server.mihomoRecovery.now = func() time.Time { return now }
	check(30*time.Second-time.Nanosecond, 2)
	check(time.Nanosecond, 3)
	check(time.Hour, 3)
	if got := server.mihomoRecovery.snapshot(); got.State != mihomoRecoveryFailed {
		t.Fatalf("exhausted recovery=%#v", got)
	}
	status.Mihomo = "running (test)"
	status.TUN = "ready"
	check(time.Second, 3)
	if got := server.mihomoRecovery.snapshot(); got.State != mihomoRecoveryRecovering {
		t.Fatalf("first healthy sample=%#v", got)
	}
	check(5*time.Second, 3)
	status.Mihomo = "stopped"
	check(5*time.Second, 4)
}

func TestAutoMihomoRecoveryDoesNotRearmOnPartialStatus(t *testing.T) {
	for _, tc := range []struct {
		name, versionErr, tun, tunErr string
	}{
		{"version timed out", "context deadline exceeded", "ready", ""},
		{"configs timed out", "", "unknown", "context deadline exceeded"},
		{"both timed out", "context deadline exceeded", "unknown", "context deadline exceeded"},
		{"disabled TUN", "", "failed", "mihomo runtime config reports TUN disabled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := newTestServer(t)
			if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryGatewayActive, Required: true}); err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			server.mihomoRecovery.now = func() time.Time { return now }
			status := gateway.Status{RuntimeState: "active", RuntimeStartedAt: now, Mihomo: "stopped"}
			server.gatewayStatus = func(context.Context, config.Config) (gateway.Status, error) { return status, nil }
			runner := &countingActionRunner{}
			server.runner = runner
			poll := func() {
				now = now.Add(time.Minute)
				server.evaluateMihomoRecovery(t.Context())
				server.lifecycleMu.Lock()
				server.lifecycleMu.Unlock()
			}
			for range 4 {
				poll()
			}
			if runner.Count() != 3 || server.mihomoRecovery.snapshot().State != mihomoRecoveryFailed {
				t.Fatal("expected exhausted recovery budget")
			}
			status.Mihomo, status.MihomoError = "running", tc.versionErr
			status.TUN, status.TUNError = tc.tun, tc.tunErr
			poll()
			poll()
			if got := server.mihomoRecovery.snapshot(); got.State != mihomoRecoveryFailed {
				t.Fatalf("partial status cleared the failure: %#v", got)
			}
			status.Mihomo, status.MihomoError = "stopped", ""
			status.TUN, status.TUNError = "stopped", ""
			poll()
			if got := runner.Count(); got != 3 {
				t.Fatalf("restarted %d times without a confirmed recovery", got)
			}
		})
	}
}

func TestAutoMihomoRecoveryObservationErrorsDoNotResetIncident(t *testing.T) {
	server := newTestServer(t)
	if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryGatewayActive, Required: true}); err != nil {
		t.Fatal(err)
	}
	status := gateway.Status{Gateway: "degraded", RuntimeState: "active", Mihomo: "stopped"}
	var statusErr error
	server.gatewayStatus = func(context.Context, config.Config) (gateway.Status, error) {
		return status, statusErr
	}
	runner := &countingActionRunner{}
	server.runner = runner

	server.evaluateMihomoRecovery(t.Context())
	waitForRunnerCount(t, runner, 1)
	waitForRecoveryOperationCompletion(t, server)

	statusErr = errors.New("temporary status read failure")
	server.evaluateMihomoRecovery(t.Context())
	server.evaluateMihomoRecovery(t.Context())
	if got := server.mihomoRecovery.snapshot(); got.State != mihomoRecoveryRecovering {
		t.Fatalf("unknown observations changed recovery state=%#v", got)
	}

	statusErr = nil
	server.evaluateMihomoRecovery(t.Context())
	time.Sleep(30 * time.Millisecond)
	if got := runner.Count(); got != 1 {
		t.Fatalf("observation errors allowed %d restarts for one incident", got)
	}
	if got := server.mihomoRecovery.snapshot(); got.State != mihomoRecoveryRecovering {
		t.Fatalf("continued failure during cooldown=%#v", got)
	}
}

func TestAutoMihomoRecoveryUnknownBreaksHealthyConfirmationSequence(t *testing.T) {
	controller := newMihomoRecoveryController(nil)
	controller.beginManual(time.Time{})
	controller.finish(nil)

	controller.observeHealthy()
	controller.observeUnknown()
	controller.observeHealthy()
	if got := controller.snapshot(); got.State != mihomoRecoveryRecovering {
		t.Fatalf("non-consecutive healthy observations completed recovery=%#v", got)
	}
	controller.observeHealthy()
	if got := controller.snapshot(); got.State != mihomoRecoveryIdle {
		t.Fatalf("two fresh healthy observations did not complete recovery=%#v", got)
	}
}

func TestAutoMihomoRecoveryConfirmsControllerRefusalTwice(t *testing.T) {
	server := newTestServer(t)
	if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryClientValidated, Required: true}); err != nil {
		t.Fatal(err)
	}
	server.gatewayStatus = func(context.Context, config.Config) (gateway.Status, error) {
		return gateway.Status{
			Gateway:      "running",
			RuntimeState: "active",
			Mihomo:       "running",
			MihomoError:  `Get "http://127.0.0.1:9090/version": dial tcp 127.0.0.1:9090: connect: connection refused`,
		}, nil
	}
	runner := &countingActionRunner{}
	server.runner = runner

	server.evaluateMihomoRecovery(t.Context())
	if got := runner.Count(); got != 0 {
		t.Fatalf("automatic restart count after first refusal=%d, want 0", got)
	}
	if got := server.mihomoRecovery.snapshot(); got.State != mihomoRecoveryObserving || got.Reason != mihomoFailureControllerRefused {
		t.Fatalf("recovery status after first refusal=%#v", got)
	}
	server.evaluateMihomoRecovery(t.Context())
	waitForRunnerCount(t, runner, 1)
}

func TestAutoMihomoRecoveryNeverUsesInterruptedRuntime(t *testing.T) {
	server := newTestServer(t)
	server.gatewayStatus = func(context.Context, config.Config) (gateway.Status, error) {
		return gateway.Status{Gateway: "degraded", RuntimeState: "interrupted", Mihomo: "stopped"}, nil
	}
	runner := &countingActionRunner{}
	server.runner = runner

	server.evaluateMihomoRecovery(t.Context())
	if got := runner.Count(); got != 0 {
		t.Fatalf("interrupted runtime triggered %d automatic restarts", got)
	}
	if got := server.mihomoRecovery.snapshot(); got.State != mihomoRecoveryIdle {
		t.Fatalf("interrupted runtime recovery status=%#v", got)
	}
}

func TestAutoMihomoRecoveryFailureStopsUntilManualFallbackOrHealth(t *testing.T) {
	server := newTestServer(t)
	if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryGatewayActive, Required: true}); err != nil {
		t.Fatal(err)
	}
	server.gatewayStatus = func(context.Context, config.Config) (gateway.Status, error) {
		return gateway.Status{Gateway: "degraded", RuntimeState: "active", Mihomo: "stopped"}, nil
	}
	runner := &countingActionRunner{err: errors.New("replacement did not become ready")}
	server.runner = runner

	now := time.Now()
	server.mihomoRecovery.now = func() time.Time { return now }
	for i, delay := range []time.Duration{0, 10 * time.Second, 30 * time.Second, time.Hour} {
		now = now.Add(delay)
		server.evaluateMihomoRecovery(t.Context())
		server.lifecycleMu.Lock()
		server.lifecycleMu.Unlock()
		if got := runner.Count(); got != min(i+1, 3) {
			t.Fatalf("attempts after step %d=%d", i, got)
		}
	}
	if server.mihomoRecovery.snapshot().State != mihomoRecoveryFailed {
		t.Fatalf("expected manual fallback after three failures")
	}
	status := server.mihomoRecovery.snapshot()
	if status.Reason != mihomoFailureProcessMissing || status.Error != "replacement did not become ready" {
		t.Fatalf("failed recovery status=%#v", status)
	}
}

func TestAutoMihomoRecoveryWaitsForLifecycleOperation(t *testing.T) {
	server := newTestServer(t)
	if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryGatewayActive, Required: true}); err != nil {
		t.Fatal(err)
	}
	server.gatewayStatus = func(context.Context, config.Config) (gateway.Status, error) {
		return gateway.Status{Gateway: "degraded", RuntimeState: "active", Mihomo: "stopped"}, nil
	}
	runner := &countingActionRunner{}
	server.runner = runner
	server.lifecycleMu.Lock()
	server.evaluateMihomoRecovery(t.Context())
	if got := runner.Count(); got != 0 {
		t.Fatalf("busy lifecycle triggered %d automatic restarts", got)
	}
	server.lifecycleMu.Unlock()
	server.evaluateMihomoRecovery(t.Context())
	waitForRunnerCount(t, runner, 1)
}

func TestAutoMihomoRecoveryWaitsForExternalLifecycleOperation(t *testing.T) {
	server := newTestServer(t)
	if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryGatewayActive, Required: true}); err != nil {
		t.Fatal(err)
	}
	server.gatewayStatus = func(context.Context, config.Config) (gateway.Status, error) {
		return gateway.Status{Gateway: "degraded", RuntimeState: "active", Mihomo: "stopped"}, nil
	}
	runner := &countingActionRunner{}
	server.runner = runner

	cfg, err := config.LoadRuntime(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfg.Runtime.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	lockFile, err := os.OpenFile(filepath.Join(cfg.Runtime.Dir, ".gateway-lifecycle.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer lockFile.Close()
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	defer syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)

	server.evaluateMihomoRecovery(t.Context())
	if got := runner.Count(); got != 0 {
		t.Fatalf("external lifecycle operation triggered %d automatic restarts", got)
	}
	if got := server.mihomoRecovery.snapshot(); got.State != mihomoRecoveryIdle {
		t.Fatalf("external lifecycle operation changed recovery state=%#v", got)
	}
}

func TestAutoMihomoRecoveryStopCancelsPendingRetries(t *testing.T) {
	for _, source := range []string{"http", "cli-cleanup-pending", "cli-stopped"} {
		t.Run(source, func(t *testing.T) {
			server := newTestServer(t)
			if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryGatewayActive}); err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			status := gateway.Status{RuntimeState: "active", Mihomo: "stopped", RuntimeStartedAt: now}
			server.gatewayStatus = func(context.Context, config.Config) (gateway.Status, error) { return status, nil }
			server.mihomoRecovery.now = func() time.Time { return now }
			runner := &countingActionRunner{err: errors.New("operation failed")}
			server.runner = runner
			server.evaluateMihomoRecovery(t.Context())
			server.lifecycleMu.Lock()
			server.lifecycleMu.Unlock()
			want := 1
			switch source {
			case "http":
				resp := performAuthorized(server, http.MethodPost, "/api/v1/gateway/stop", nil)
				if resp.Code != http.StatusAccepted {
					t.Fatalf("stop: %s", resp.Body.String())
				}
				server.lifecycleMu.Lock()
				server.lifecycleMu.Unlock()
				want++ // stop also used the runner, and the failed stop retained an active runtime
			case "cli-cleanup-pending":
				status.StopRequested = true
			case "cli-stopped":
				status.RuntimeState = "none"
			}
			now = now.Add(time.Minute)
			server.evaluateMihomoRecovery(t.Context())
			server.lifecycleMu.Lock()
			server.lifecycleMu.Unlock()
			if got := server.mihomoRecovery.snapshot(); got.State != mihomoRecoveryIdle || runner.Count() != want {
				t.Fatalf("after stop: recovery=%#v calls=%d", got, runner.Count())
			}
			status = gateway.Status{RuntimeState: "active", RuntimeStartedAt: now, Mihomo: "stopped"}
			server.evaluateMihomoRecovery(t.Context())
			server.lifecycleMu.Lock()
			server.lifecycleMu.Unlock()
			if runner.Count() != want+1 {
				t.Fatal("fresh gateway inherited the canceled incident")
			}
		})
	}
}

func TestMihomoRecoveryReservationSurvivesServiceInterruption(t *testing.T) {
	store := NewStore(t.TempDir())
	now := time.Now()
	status := gateway.Status{RuntimeState: "active", RuntimeStartedAt: now.Add(-time.Hour)}
	c := newMihomoRecoveryController(store)
	c.now = func() time.Time { return now }
	if !c.observeRuntime(status) || !c.beginIfDue(mihomoFailureProcessMissing) {
		t.Fatal("first restart not reserved")
	}
	now = now.Add(time.Minute)
	c = newMihomoRecoveryController(store)
	c.now = func() time.Time { return now }
	if !c.observeRuntime(status) || c.beginIfDue(mihomoFailureProcessMissing) {
		t.Fatal("in-flight reservation bypassed cooldown")
	}
	now = now.Add(10 * time.Second)
	if !c.beginIfDue(mihomoFailureProcessMissing) {
		t.Fatal("next attempt not eligible")
	}
	budget, err := store.loadMihomoRecoveryBudget()
	if err != nil || budget.Attempts != 2 {
		t.Fatalf("budget=%+v err=%v", budget, err)
	}
}

func TestMihomoRecoveryUnreadableBudgetClearsAtConfirmedStop(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := os.WriteFile(filepath.Join(store.Dir(), mihomoRecoveryBudgetFile), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	c := newMihomoRecoveryController(store)
	active := gateway.Status{RuntimeState: "active", RuntimeStartedAt: time.Now()}
	if c.observeRuntime(active) || c.snapshot().State != mihomoRecoveryFailed {
		t.Fatal("unreadable budget allowed recovery")
	}
	c.observeRuntime(gateway.Status{RuntimeState: "none"})
	active.RuntimeStartedAt = active.RuntimeStartedAt.Add(time.Second)
	if !c.observeRuntime(active) || !c.beginIfDue(mihomoFailureProcessMissing) {
		t.Fatal("clean stop did not clear damaged budget")
	}
}

func TestMihomoRecoveryStopBeforeFirstObservation(t *testing.T) {
	c := newMihomoRecoveryController(nil)
	now := time.Now()
	active := gateway.Status{RuntimeState: "active", RuntimeStartedAt: now.Add(-time.Minute)}
	c.now = func() time.Time { return now }
	c.cancelForStop()
	if c.observeRuntime(active) {
		t.Fatal("old runtime still eligible after stop")
	}
	active.RuntimeStartedAt = now.Add(time.Minute)
	if !c.observeRuntime(active) {
		t.Fatal("new runtime blocked after stop/start between polls")
	}
}

type countingActionRunner struct {
	mu    sync.Mutex
	count int
	err   error
}

func (r *countingActionRunner) Run(context.Context, string, string) error {
	r.mu.Lock()
	r.count++
	err := r.err
	r.mu.Unlock()
	return err
}

func (r *countingActionRunner) StartPolicyWorkspace(ctx context.Context, _ string, _ PolicyWorkspaceInput) error {
	return r.Run(ctx, "start", "")
}

func (r *countingActionRunner) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.count
}

func waitForRunnerCount(t *testing.T, runner *countingActionRunner, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if runner.Count() >= want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("runner count=%d, want at least %d", runner.Count(), want)
}

func waitForRecoveryState(t *testing.T, server *Server, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if server.mihomoRecovery.snapshot().State == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("recovery status=%#v, want state %q", server.mihomoRecovery.snapshot(), want)
}

func waitForRecoveryOperationCompletion(t *testing.T, server *Server) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		server.mihomoRecovery.mu.Lock()
		active := server.mihomoRecovery.operationActive
		server.mihomoRecovery.mu.Unlock()
		if !active {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("mihomo recovery operation did not complete")
}
