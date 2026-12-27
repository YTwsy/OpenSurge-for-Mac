package mihomo

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"open-mihomo-gateway/internal/config"
)

// Reuse the same directory, group and declared path across all starts. The
// counters identify the exit actually used by the request, even if the
// controller reports a plausible selection from an unrelated cache.
func TestHTTPProviderCacheSwitchRealCore(t *testing.T) {
	binary := os.Getenv("OMG_PREPARED_MIHOMO_BINARY")
	if binary == "" {
		t.Skip("set OMG_PREPARED_MIHOMO_BINARY for the HTTP cache isolation gate")
	}
	var a, b, failed atomic.Int32
	proxy := func(hits *atomic.Int32) int {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			if r.Method != http.MethodConnect {
				w.WriteHeader(204)
				return
			}
			conn, rw, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
			fmt.Fprint(rw, "HTTP/1.1 200 Connection Established\r\n\r\n")
			_ = rw.Flush()
			if _, err := http.ReadRequest(rw.Reader); err != nil {
				return
			}
			fmt.Fprint(rw, "HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n")
			_ = rw.Flush()
		}))
		t.Cleanup(server.Close)
		return server.Listener.Addr().(*net.TCPAddr).Port
	}
	ports := map[string]int{"/A": proxy(&a), "/B": proxy(&b)}
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		port, ok := ports[r.URL.Path]
		if !ok {
			failed.Add(1)
			http.Error(w, "offline", 503)
			return
		}
		fmt.Fprintf(w, "proxies: [{name: Node%s, type: http, server: 127.0.0.1, port: %d}]\n", r.URL.Path[1:], port)
	}))
	defer origin.Close()
	dir := t.TempDir()
	// The managed IPv4 loopback rule intentionally bypasses Main.
	target := httptest.NewUnstartedServer(http.NotFoundHandler())
	_ = target.Listener.Close()
	listener, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Fatal(err)
	}
	target.Listener = listener
	target.Start()
	defer target.Close()
	for _, sub := range []string{"A", "offline", "B"} {
		t.Run(sub, func(t *testing.T) {
			api, mixed, dns := loopbackListenerAddresses(t)
			manager := readinessManager(t, api, "exit 1")
			cfg := &manager.cfg
			cfg.Mihomo.Binary = binary
			cfg.Mihomo.ProfileMode = config.MihomoProfileModeImported
			cfg.Mihomo.Profile = filepath.Join(dir, sub+".yaml")
			cfg.DNS.IPv6 = true
			cfg.DHCP.Enabled = false
			body := fmt.Sprintf("proxy-providers:\n  sub: {type: http, url: %q, path: ./nodes.yaml, interval: 86400, proxy: DIRECT}\nproxy-groups:\n  - {name: Main, type: select, use: [sub], empty-fallback: REJECT}\nrules: ['MATCH,Main']\n", origin.URL+"/"+sub)
			if err := os.WriteFile(cfg.Mihomo.Profile, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			writeLoopbackConfig(t, &manager, mixed, dns)
			pid, err := manager.StartContext(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := manager.Stop(pid); err != nil {
					t.Error(err)
				}
			}()
			a.Store(0)
			b.Store(0)
			addr, _ := url.Parse("http://" + mixed)
			client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(addr), DisableKeepAlives: true}, Timeout: 3 * time.Second}
			res, err := client.Get(target.URL)
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
			switch sub {
			case "A":
				if a.Load() == 1 && b.Load() == 0 && res.StatusCode == 204 {
					return
				}
			case "offline":
				if failed.Load() > 0 && a.Load() == 0 && b.Load() == 0 && res.StatusCode == http.StatusBadGateway {
					return
				}
			case "B":
				if a.Load() == 0 && b.Load() == 1 && res.StatusCode == 204 {
					return
				}
			}
			logData, _ := os.ReadFile(manager.paths.MihomoLog)
			t.Log(string(logData))
			t.Fatalf("status %d, exit A=%d B=%d, offline requests=%d", res.StatusCode, a.Load(), b.Load(), failed.Load())
		})
	}
}
