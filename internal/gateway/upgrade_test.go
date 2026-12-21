package gateway

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"open-mihomo-gateway/internal/config"
	"open-mihomo-gateway/internal/runtime"
)

func TestUpgradeChecksLiveDHCPBeforeCleanup(t *testing.T) {
	state := runtime.State{BootSessionID: "now", PIDDNSMasq: 13, DNSMasqProcessFingerprint: "original"}
	var alive bool
	var probeErr error
	probes := 0
	m := Manager{cfg: gatewayTestConfig(), deps: gatewayDeps{
		geteuid:        func() int { return 0 },
		loadState:      func(string) (runtime.State, bool, error) { return state, true, nil },
		currentBoot:    func() (runtime.BootSession, error) { return runtime.BootSession{ID: "now"}, nil },
		processMatches: func(_ int, _ string) (bool, error) { probes++; return alive, probeErr },
	}}
	m.cfg.Gateway.Mode = config.GatewayModeSameWiFiDHCP
	m.cfg.DHCP.Enabled = true
	if err := m.checkUpgrade(); err != nil {
		t.Fatal("dead DHCP daemon blocked upgrade", err)
	}
	alive = true
	if err := m.checkUpgrade(); err == nil {
		t.Fatal("missed DHCP startup between preflight and stop")
	}
	probeErr = errors.New("cannot inspect process")
	if err := m.checkUpgrade(); err == nil {
		t.Fatal("inconclusive identity permitted")
	}
	state.BootSessionID = "old"
	if err := m.checkUpgrade(); err != nil || probes != 3 {
		t.Fatal("stale pid inspected", err, probes)
	}
	state.BootSessionID = ""
	if err := m.checkUpgrade(); err == nil {
		t.Fatal("missing boot ownership permitted")
	}
	state.BootSessionID = "now"
	m.cfg.DHCP.Enabled = false
	m.cfg.Gateway.Mode = config.GatewayModeSameLAN
	if err := m.checkUpgrade(); err != nil {
		t.Fatal("DNS-only mode blocked", err)
	}
	state.DNSMasqProcessFingerprint = ""
	if err := m.checkUpgrade(); err == nil {
		t.Fatal("unidentified live PID permitted")
	}
}

func TestUpgradeCheckUsesInstalledRuntimeWithoutOldCLI(t *testing.T) {
	dir := t.TempDir()
	cfg := gatewayTestConfig()
	cfg.Runtime.Dir = filepath.Join(dir, "runtime")
	cfg.Mihomo.Config = filepath.Join(cfg.Runtime.Dir, "mihomo.yaml")
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(config.Render(cfg)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := CheckUpgradeConfig(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	lock, err := runtime.AcquireLifecycleLock(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckUpgradeConfig(t.Context(), path); !errors.Is(err, ErrLifecycleOperationInProgress) {
		t.Fatalf("concurrent operation: %v", err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"state.json", "prepared-mihomo/state.json"} {
		file := filepath.Join(cfg.Runtime.Dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := CheckUpgradeConfig(t.Context(), path); err == nil {
			t.Fatalf("unreadable %s accepted", name)
		}
		if data, _ := os.ReadFile(file); string(data) != "{" {
			t.Fatal("preflight changed journal")
		}
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
}
