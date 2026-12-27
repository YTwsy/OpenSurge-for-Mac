package mihomo

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"open-mihomo-gateway/internal/config"
)

// Validate full gateway YAML without running TUN. Only the private prepared
// core starts. Its DNS and node probes use loopback fixtures.
func TestSystemDNSRealCore(t *testing.T) {
	binary := os.Getenv("OMG_PREPARED_MIHOMO_BINARY")
	if binary == "" {
		t.Skip("set OMG_PREPARED_MIHOMO_BINARY for system DNS integration tests")
	}
	binary, err := filepath.Abs(binary)
	if err != nil {
		t.Fatal(err)
	}
	run := func(t *testing.T, source string, captured bool, resolvers []string) (config.Config, PreparedState) {
		t.Helper()
		cfg := config.Default()
		cfg.Transparent.Mode = config.TransparentModeTUN
		cfg.LocalSystemDNS.SnapshotCaptured = captured
		cfg.LocalSystemDNS.Resolvers = resolvers
		cfg.Runtime.Dir = t.TempDir()
		cfg.Mihomo.Binary = binary
		cfg.Mihomo.Config = filepath.Join(cfg.Runtime.Dir, "gateway.yaml")
		cfg.Mihomo.ProfileMode = config.MihomoProfileModeImported
		cfg.Mihomo.Profile = filepath.Join(cfg.Runtime.Dir, "source.yaml")
		if err := os.WriteFile(cfg.Mihomo.Profile, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := CheckComposedProfileDNS(cfg, []byte(source)); err != nil {
			t.Fatal(err)
		}
		final, err := RenderConfig(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfg.Mihomo.Config, []byte(final), 0600); err != nil {
			t.Fatal(err)
		}
		if err := validateConfigWithTimeout(5*time.Second, binary, cfg.Runtime.Dir, cfg.Mihomo.Config); err != nil {
			t.Fatal(err)
		}
		state, err := Prepare(t.Context(), cfg, final)
		t.Cleanup(func() {
			if err := StopPrepared(cfg); err != nil {
				t.Error(err)
			}
		})
		if err != nil {
			logPreparedFailure(t, cfg)
			t.Fatal(err)
		}
		apiCfg := PreparedConfig(cfg, state)
		if err := assertPreparedRuntimeNoIngress(t.Context(), apiCfg); err != nil {
			t.Fatal(err)
		}
		return apiCfg, state
	}
	for _, dep := range []struct{ name, field string }{
		{"respect-rules", "respect-rules: true"},
		{"node-policy", "proxy-server-nameserver-policy: {'+.node.example': [9.9.9.9]}"},
	} {
		for _, snapshot := range []struct {
			name     string
			captured bool
			servers  []string
		}{
			{"stopped", false, nil}, {"captured", true, []string{"192.0.2.53"}}, {"filtered", true, []string{"127.0.0.1"}},
		} {
			t.Run(dep.name+"/"+snapshot.name, func(t *testing.T) {
				source := "dns:\n  nameserver: [1.1.1.1]\n  proxy-server-nameserver: [dhcp://system]\n  " + dep.field + "\nrules: ['MATCH,DIRECT']\n"
				run(t, source, snapshot.captured, snapshot.servers)
			})
		}
	}
	for _, upstream := range []string{"tls://223.5.5.5", "https://[2001:db8::2]:8443/dns-query"} {
		t.Run("encrypted-bootstrap/"+upstream, func(t *testing.T) {
			run(t, fmt.Sprintf("dns:\n  nameserver: [%q]\n  proxy-server-nameserver: [system]\n  respect-rules: true\nrules: ['MATCH,DIRECT']\n", upstream), false, nil)
		})
	}
	t.Run("independent-resolver", func(t *testing.T) {
		upstream, lookups := controlledDNSFixture(t)
		var connects atomic.Int32
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodConnect {
				connects.Add(1)
			}
			// A CONNECT attempt is enough to prove node DNS resolution.
			w.WriteHeader(http.StatusForbidden)
		}))
		t.Cleanup(proxy.Close)
		_, port, err := net.SplitHostPort(proxy.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		source := fmt.Sprintf(`dns:
  enable: true
  listen: %q
  use-system-hosts: false
  nameserver: [rcode://name_error]
  proxy-server-nameserver: [system, %q]
x-opensurge-dns-services:
  - field: 'dns.proxy-server-nameserver[1]'
    target: %q
    service: independent
proxies:
  - {name: test-node, type: http, server: resolved.node.opensurge.test, port: %s}
proxy-groups:
  - {name: Choice, type: select, proxies: [test-node]}
rules: ['MATCH,DIRECT']
`, upstream, "udp://"+upstream, "udp://"+upstream, port)
		apiCfg, state := run(t, source, false, nil)
		if state.DNSAddr != "" {
			t.Fatal("independent resolver incorrectly created a self DNS listener")
		}
		MeasureProxyDelay(t.Context(), apiCfg, "test-node", "http://127.0.0.1:12345/generate_204", 3*time.Second)
		if lookups.Load() == 0 || connects.Load() == 0 {
			logPreparedFailure(t, apiCfg)
			t.Fatalf("independent DNS lookups=%d node CONNECTs=%d", lookups.Load(), connects.Load())
		}
	})
}
