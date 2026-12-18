package dhcp

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"open-mihomo-gateway/internal/config"
	"open-mihomo-gateway/internal/runtime"
)

func TestDNSMasqArgsUseProductionForegroundMode(t *testing.T) {
	got := dnsmasqArgs("/tmp/dnsmasq.conf", "/tmp/dnsmasq.log")
	want := []string{"--keep-in-foreground", "--log-facility=/tmp/dnsmasq.log", "--conf-file=/tmp/dnsmasq.conf"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("dnsmasqArgs() = %#v, want %#v", got, want)
	}
}

func TestManagerStartResolvesRelativeConfigAndLogPaths(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)

	fakeDNSMasq := filepath.Join(workDir, "fake-dnsmasq")
	argsFile := fakeDNSMasq + ".args"
	// Publish only complete arguments. A failed write must terminate the
	// fixture instead of leaving a seemingly healthy sleep process.
	const script = `#!/bin/sh
set -eu
printf '%s\n' "$@" > "$0.args.tmp"
/bin/mv "$0.args.tmp" "$0.args"
exec /bin/sleep 30
`
	if err := os.WriteFile(fakeDNSMasq, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.DHCP.Enabled = true
	cfg.DHCP.Binary = fakeDNSMasq
	cfg.Runtime.Dir = filepath.Join(".", "relative-runtime")
	paths := runtime.NewPaths(cfg)
	if err := runtime.Ensure(paths); err != nil {
		t.Fatal(err)
	}
	manager := New(cfg, paths)
	t.Cleanup(func() {
		if t.Failed() {
			if log, err := os.ReadFile(paths.DNSMasqLog); err == nil && len(log) > 0 {
				t.Logf("fake dnsmasq output: %s", log)
			}
		}
	})
	pid, err := manager.Start()
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() {
		if err := manager.Stop(pid); err != nil {
			t.Errorf("Stop() error = %v", err)
		}
	})

	var data []byte
	deadline := time.Now().Add(10 * time.Second)
	for {
		data, err = os.ReadFile(argsFile)
		if err == nil {
			break
		}
		running := manager.Running(pid)
		if !os.IsNotExist(err) || !running || time.Now().After(deadline) {
			t.Fatalf("fake dnsmasq did not publish arguments (pid=%d, running=%t): %v", pid, running, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	wantConfig, err := filepath.Abs(paths.DNSMasqConf)
	if err != nil {
		t.Fatal(err)
	}
	wantLog, err := filepath.Abs(paths.DNSMasqLog)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSpace(string(data)), "\n")
	want := []string{"--keep-in-foreground", "--log-facility=" + wantLog, "--conf-file=" + wantConfig}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("dnsmasq process args = %#v, want %#v", args, want)
	}
}
