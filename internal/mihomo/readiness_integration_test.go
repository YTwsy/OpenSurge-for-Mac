package mihomo

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Exercise the actual gateway engine starter with a delayed real core, using
// only a random loopback controller. No DNS, proxy, TUN or host takeover ports.
func TestStartupReadinessRealCore(t *testing.T) {
	binary := os.Getenv("OMG_PREPARED_MIHOMO_BINARY")
	if binary == "" {
		t.Skip("set OMG_PREPARED_MIHOMO_BINARY for the isolated delayed-start gate")
	}
	binary, err := filepath.Abs(binary)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()
	quotedBinary := "'" + strings.ReplaceAll(binary, "'", "'\"'\"'") + "'"
	m := readinessManager(t, "http://"+addr, "sleep 2.5\nexec "+quotedBinary+" \"$@\"")
	m.cfg.Mihomo.Secret = "isolated-readiness-test"
	yaml := fmt.Sprintf("external-controller: %q\nsecret: %q\nport: 0\nsocks-port: 0\nmixed-port: 0\nredir-port: 0\ntproxy-port: 0\nallow-lan: false\nipv6: false\ndns: {enable: false}\ntun: {enable: false}\nrules: ['MATCH,DIRECT']\n", addr, m.cfg.Mihomo.Secret)
	if err := os.WriteFile(m.paths.MihomoConfig, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	pid, err := m.StartContext(t.Context())
	stopped := false
	if pid > 0 {
		t.Cleanup(func() {
			if !stopped {
				_ = m.Stop(pid)
			}
		})
	}
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed < 2500*time.Millisecond || elapsed > apiStartupTimeout+time.Second {
		t.Fatalf("unexpected delayed start duration: %s", elapsed)
	}
	version, err := FetchVersion(t.Context(), m.cfg)
	if err != nil || version.Version == "" {
		t.Fatalf("real controller unavailable: version=%+v err=%v", version, err)
	}
	t.Logf("delayed real core %s ready after %s", version.Version, time.Since(started).Round(time.Millisecond))
	if err := m.Stop(pid); err != nil {
		t.Fatal(err)
	}
	stopped = true
	conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		t.Fatal("real controller listener survived stop")
	}
}

// All listeners are ephemeral loopback endpoints. An unrelated API even
// returns a valid version so HTTP success alone cannot pass this gate.
func TestGatewayListenerOwnershipRealCore(t *testing.T) {
	binary := os.Getenv("OMG_PREPARED_MIHOMO_BINARY")
	if binary == "" {
		t.Skip("set OMG_PREPARED_MIHOMO_BINARY for isolated listener tests")
	}
	for _, busy := range []string{"controller", "mixed-tcp", "mixed-udp", "DNS-tcp", "DNS-udp", "none"} {
		t.Run(busy, func(t *testing.T) {
			controller, mixed, dns := loopbackListenerAddresses(t)
			occupied := map[string]string{"controller": controller, "mixed-tcp": mixed, "mixed-udp": mixed, "DNS-tcp": dns, "DNS-udp": dns}[busy]
			if busy == "controller" {
				other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, `{"version":"other-mihomo"}`) }))
				defer other.Close()
				controller = other.Listener.Addr().String()
				occupied = controller
			} else if strings.HasSuffix(busy, "-udp") {
				pc, err := net.ListenPacket("udp4", occupied)
				if err != nil {
					t.Fatal(err)
				}
				defer pc.Close()
			} else if occupied != "" {
				l, err := net.Listen("tcp4", occupied)
				if err != nil {
					t.Fatal(err)
				}
				defer l.Close()
			}
			m := readinessManager(t, controller, "exit 1")
			m.cfg.Mihomo.Binary = binary
			rendered := writeLoopbackConfig(t, &m, mixed, dns)
			pid, err := m.StartContext(t.Context())
			if pid > 0 {
				defer m.Stop(pid)
			}
			if occupied != "" {
				_, wantPort, _ := net.SplitHostPort(occupied)
				if pid != 0 || err == nil || !strings.Contains(err.Error(), wantPort) {
					t.Fatalf("borrowed %s: pid=%d err=%v", occupied, pid, err)
				}
				return
			}
			if err != nil || pid == 0 {
				data, _ := os.ReadFile(m.paths.MihomoLog)
				t.Fatalf("start: pid=%d err=%v log=%s", pid, err, data)
			}
			if probe, err := finalDNSProbeName(rendered); err != nil || probe == "" {
				t.Fatalf("ordinary DNS lacks probe: %q %v", probe, err)
			}
		})
	}
}

func loopbackListenerAddresses(t *testing.T) (string, string, string) {
	t.Helper()
	reserve := func() (string, func()) {
		addr, release, err := reservePreparedDNS()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(release)
		return addr, release
	}
	controller, freeAPI := reserve()
	mixed, freeMixed := reserve()
	dns, freeDNS := reserve()
	freeAPI()
	freeMixed()
	freeDNS()
	return controller, mixed, dns
}

func writeLoopbackConfig(t *testing.T, m *Manager, mixed, dns string) string {
	t.Helper()
	_, port, _ := net.SplitHostPort(mixed)
	m.cfg.Mihomo.MixedPort, _ = strconv.Atoi(port)
	rendered, err := RenderConfig(m.cfg)
	if err != nil {
		t.Fatal(err)
	}
	rendered = strings.NewReplacer("0.0.0.0:1053", dns, "allow-lan: true", "allow-lan: false", `bind-address: "*"`, `bind-address: "127.0.0.1"`).Replace(rendered)
	if err := os.WriteFile(m.paths.MihomoConfig, []byte(rendered), 0600); err != nil {
		t.Fatal(err)
	}
	return rendered
}
