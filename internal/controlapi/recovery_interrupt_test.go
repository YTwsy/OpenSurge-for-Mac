package controlapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"open-mihomo-gateway/internal/config"
	"open-mihomo-gateway/internal/macosnetwork"
	"open-mihomo-gateway/internal/runtime"
)

func stopForRecoveryTest(t *testing.T, s *Server, outcome string) {
	t.Helper()
	r := performAuthorized(s, "POST", "/api/v1/gateway/stop", nil)
	var op Operation
	if r.Code != http.StatusAccepted || json.Unmarshal(r.Body.Bytes(), &op) != nil {
		t.Fatal(r.Code, r.Body.String())
	}
	waitForStoredOperation(t, s, op.ID, outcome)
	s.lifecycleMu.Lock()
	s.lifecycleMu.Unlock()
}

func TestRecoveryStopIsIdempotent(t *testing.T) {
	for _, stage := range []string{"idle", "prepared", "applying_static", "mac_static", "router_dhcp_disabled_confirmed", "complete", "complete_static", "router_dhcp_restored", "gateway_stopped_waiting_router_dhcp", "client_validated", "gateway_active", "client_validation_skipped"} {
		t.Run(stage, func(t *testing.T) {
			s := newTestServer(t)
			before := RecoveryState{StaticIntentTracked: true, Stage: stage, Required: stage != "idle" && stage != "complete" && stage != "complete_static", RecoveryNotes: "saved"}
			if stage != "idle" {
				before.NetworkSnapshot = &macosnetwork.Snapshot{NetworkService: "Wi-Fi", Interface: "en0"}
			}
			if err := s.store.SaveRecovery(before); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				stopForRecoveryTest(t, s, "succeeded")
				got, err := s.store.Recovery()
				want := stage
				switch stage {
				case "gateway_active", "client_validated", "client_validation_skipped":
					want = RecoveryGatewayStopped
				}
				if err != nil || got.Stage != want || got.Required != before.Required || got.RecoveryNotes != "saved" || (got.NetworkSnapshot == nil) != (before.NetworkSnapshot == nil) {
					t.Fatalf("after stop %d: %+v %v", i, got, err)
				}
			}
		})
	}
}

func TestInterruptedStaticSurvivesRestart(t *testing.T) {
	s, network := newTestServerWithNetwork(t)
	if r := performAuthorized(s, "POST", "/api/v1/recovery/prepare", nil); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	s.pingRouter = func(context.Context, string) error { return errors.New("upstream unavailable") }
	if r := performAuthorized(s, "POST", "/api/v1/network/apply-static", nil); r.Code != 502 {
		t.Fatal(r.Body.String())
	}
	if network.manual.IPv4 == "" {
		t.Fatal("manual write never executed")
	}
	s.store = NewStore(s.store.Dir())
	for _, url := range []string{"/api/v1/recovery/discard", "/api/v1/recovery/prepare"} {
		if r := performAuthorized(s, "POST", url, nil); r.Code != 409 {
			t.Fatalf("%s: %d", url, r.Code)
		}
	}
	if r := performAuthorized(s, "PUT", "/api/v1/config", nil); r.Code != 409 {
		t.Fatal(r.Code)
	}
	state, err := s.store.Recovery()
	if err != nil || state.Stage != "applying_static" || !state.Required || state.NetworkSnapshot == nil {
		t.Fatalf("%+v %v", state, err)
	}
	if _, err := s.store.RecoveryCard(); err != nil {
		t.Fatal(err)
	}
	discover := s.discoverNetwork
	s.discoverNetwork = func(ctx context.Context, svc, iface string) (macosnetwork.Snapshot, error) {
		current, err := discover(ctx, svc, iface)
		current.Router = "192.168.99.1"
		return current, err
	}
	if r := performAuthorized(s, "POST", "/api/v1/network/apply-static", nil); r.Code != 409 {
		t.Fatal("replayed previous network settings on a different LAN", r.Code)
	}
	s.discoverNetwork = discover
	s.pingRouter = func(context.Context, string) error { return nil }
	if r := performAuthorized(s, "POST", "/api/v1/network/apply-static", nil); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	if r := performAuthorized(s, "POST", "/api/v1/recovery/abandon-takeover", nil); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
}

func TestBrokenRecoveryRequiresExplicitArchiveAfterStop(t *testing.T) {
	for _, original := range []string{`{"stage":"gateway_stopped_waiting_router_dhcp","required":true}`, `{"stage":`, `{"stage":"future"}`} {
		t.Run(original, func(t *testing.T) {
			s, n := newTestServerWithNetwork(t)
			path := filepath.Join(s.store.Dir(), "recovery.json")
			if err := os.WriteFile(path, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			overview, err := s.overview(context.Background())
			if err != nil || overview.Recovery.Stage != "review_required" || !overview.Recovery.Required {
				t.Fatalf("%+v %v", overview.Recovery, err)
			}
			stopForRecoveryTest(t, s, "succeeded")
			cfg, err := config.LoadRecovery(s.configPath)
			if err != nil {
				t.Fatal(err)
			}
			file := runtime.NewPaths(cfg).StateFile
			if err := os.MkdirAll(cfg.Runtime.Dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := runtime.SaveState(file, runtime.State{BootSessionID: "old"}); err != nil {
				t.Fatal(err)
			}
			archive := func(body string) int {
				return performAuthorized(s, "POST", "/api/v1/recovery/archive", []byte(body)).Code
			}
			if code := archive(`{"confirmed":true}`); code != 409 {
				t.Fatal(code)
			}
			if err := runtime.RemoveState(file); err != nil {
				t.Fatal(err)
			}
			if code := archive(`{"confirmed":false}`); code != 422 {
				t.Fatal(code)
			}
			if b, _ := os.ReadFile(path); string(b) != original {
				t.Fatalf("overwritten: %s", b)
			}
			if code := archive(`{"confirmed":true}`); code != 200 {
				t.Fatal(code)
			}
			backups, _ := filepath.Glob(filepath.Join(s.store.Dir(), "recovery-archive-*", "recovery.json"))
			if len(backups) != 1 {
				t.Fatal(backups)
			}
			if b, _ := os.ReadFile(backups[0]); string(b) != original {
				t.Fatalf("bad backup: %s", b)
			}
			state, err := s.store.Recovery()
			if err != nil || state.Stage != RecoveryIdle || state.Required || n.dhcpRestored || n.probeCount != 0 {
				t.Fatal(state, err)
			}
			if code := archive(`{"confirmed":true}`); code != 409 {
				t.Fatal(code)
			}
		})
	}
}

func TestRecoveryAfterExternalStopRequiresCleanRuntime(t *testing.T) {
	s, n := newTestServerWithNetwork(t)
	snap := &macosnetwork.Snapshot{Interface: "en0", NetworkService: "Wi-Fi"}
	state := RecoveryState{Stage: RecoveryClientValidated, Required: true, NetworkSnapshot: snap, RecoveryNotes: "evidence"}
	if err := s.store.SaveRecovery(state); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadRecovery(s.configPath)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := runtime.AcquireLifecycleLock(cfg)
	if err != nil {
		t.Fatal(err)
	}
	check := func(stage string) {
		t.Helper()
		if err := s.resumeStoppedTakeover(context.Background()); err != nil {
			t.Fatal(err)
		}
		got, err := s.store.Recovery()
		if err != nil || got.Stage != stage || got.NetworkSnapshot == nil || got.RecoveryNotes != "evidence" || !got.Required || n.dhcpRestored || n.probeCount != 0 {
			t.Fatal(got, err)
		}
	}
	check(RecoveryClientValidated)
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	file := runtime.NewPaths(cfg).StateFile
	if err := os.WriteFile(file, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	check(RecoveryClientValidated)
	if err := runtime.SaveState(file, runtime.State{BootSessionID: "old"}); err != nil {
		t.Fatal(err)
	}
	check(RecoveryClientValidated)
	if err := runtime.RemoveState(file); err != nil {
		t.Fatal(err)
	}
	check(RecoveryGatewayStopped)
	check(RecoveryGatewayStopped)
}

func TestLegacyPreparedCannotDiscardOrOverwrite(t *testing.T) {
	s := newTestServer(t)
	path := filepath.Join(s.store.Dir(), "recovery.json")
	original := []byte(`{"stage":"prepared","required":true,"network_snapshot":{"interface":"en0","network_service":"Wi-Fi"}}`)
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{"discard", "prepare"} {
		if r := performAuthorized(s, "POST", "/api/v1/recovery/"+url, nil); r.Code != 409 {
			t.Fatalf("%s: %d", url, r.Code)
		}
	}
	if got, _ := os.ReadFile(path); string(got) != string(original) {
		t.Fatal("legacy recovery modified")
	}
	if r := performAuthorized(s, "POST", "/api/v1/recovery/archive", []byte(`{"confirmed":true}`)); r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
}

type interruptedManualRunner struct {
	NetworkRunner
	set func() error
}

func (r interruptedManualRunner) SetManual(context.Context, string, macosnetwork.ManualConfig) error {
	return r.set()
}

func TestRecoveryIntentPrecedesManualWrite(t *testing.T) {
	s, n := newTestServerWithNetwork(t)
	if r := performAuthorized(s, "POST", "/api/v1/recovery/prepare", nil); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	called := false
	s.networkRunner = interruptedManualRunner{n, func() error {
		called = true
		state, err := NewStore(s.store.Dir()).Recovery()
		if err != nil || state.Stage != RecoveryApplyingStatic || state.NetworkSnapshot == nil {
			t.Fatal(state, err)
		}
		for _, url := range []string{"/api/v1/recovery/discard", "/api/v1/gateway/stop", "/api/v1/recovery/prepare"} {
			if r := performAuthorized(s, "POST", url, nil); r.Code != 409 {
				t.Fatalf("%s: %d", url, r.Code)
			}
		}
		return errors.New("lost reply")
	}}
	if r := performAuthorized(s, "POST", "/api/v1/network/apply-static", nil); r.Code != 502 || !called {
		t.Fatal(r.Code, r.Body.String())
	}
}

func TestStopSurfacesRecoveryPersistenceFailure(t *testing.T) {
	s := newTestServer(t)
	if err := s.store.SaveRecovery(RecoveryState{Stage: RecoveryGatewayActive, Required: true, NetworkSnapshot: &macosnetwork.Snapshot{Interface: "en0", NetworkService: "Wi-Fi"}}); err != nil {
		t.Fatal(err)
	}
	s.runner = actionRunnerFunc(func(context.Context, string, string) error {
		// This simulates an I/O failure between the successful privileged action
		// and the control service updating its journal.
		path := filepath.Join(s.store.Dir(), "recovery.json")
		if err := os.Rename(path, path+".original"); err != nil {
			return err
		}
		return os.Mkdir(path, 0700)
	})
	stopForRecoveryTest(t, s, "failed")
}
