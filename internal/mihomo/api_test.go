package mihomo

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"open-mihomo-gateway/internal/config"
)

func TestFetchVersion(t *testing.T) {
	cfg := config.Default()
	cfg.Mihomo.APIAddr = "127.0.0.1:9090"
	cfg.Mihomo.Secret = "test-secret"

	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != "http://127.0.0.1:9090/version" {
			t.Fatalf("URL = %q", req.URL.String())
		}
		if got := req.Header.Get("Authorization"); got != "Bearer test-secret" {
			t.Fatalf("Authorization = %q", got)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Body:       io.NopCloser(strings.NewReader(`{"version":"v1.2.3","meta":true}`)),
			Header:     make(http.Header),
		}, nil
	})}

	version, err := fetchVersionWithClient(context.Background(), cfg, client)
	if err != nil {
		t.Fatalf("fetchVersionWithClient() error = %v", err)
	}
	if version.Version != "v1.2.3" {
		t.Fatalf("Version = %q", version.Version)
	}
	if !version.Meta {
		t.Fatalf("Meta = false")
	}
}

func TestFetchTUNRuntimeState(t *testing.T) {
	cfg := config.Default()
	cfg.Mihomo.APIAddr = "127.0.0.1:9090"
	cfg.Mihomo.Secret = "test-secret"
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != "http://127.0.0.1:9090/configs" {
			t.Fatalf("URL = %q", req.URL.String())
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Body:       io.NopCloser(strings.NewReader(`{"tun":{"enable":true,"device":"utun123","inet4-address":["198.18.0.1/30"],"inet6-address":["fdfe:dcba:9877::1/126"]}}`)),
			Header:     make(http.Header),
		}, nil
	})}

	state, err := fetchTUNRuntimeStateWithClient(context.Background(), cfg, client)
	if err != nil {
		t.Fatal(err)
	}
	if !state.Enabled || state.Device != "utun123" ||
		!reflect.DeepEqual(state.IPv4Addresses, []string{"198.18.0.1/30"}) ||
		!reflect.DeepEqual(state.IPv6Addresses, []string{"fdfe:dcba:9877::1/126"}) {
		t.Fatalf("state = %#v", state)
	}
}

func TestFetchTUNRuntimeStack(t *testing.T) {
	for _, tc := range []struct{ json, want string }{
		{`{"enable":true,"stack":"gVisor"}`, "gvisor"},
		{`{"enable":true,"stack":"Mixed"}`, "mixed"},
		{`{"enable":true,"stack":"System"}`, "system"},
		{`{"enable":false,"stack":"Mixed"}`, ""},
		{`{"enable":true,"stack":"other"}`, ""},
		{`{"enable":true}`, ""},
	} {
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"tun":` + tc.json + `}`))}, nil
		})}
		state, err := fetchTUNRuntimeStateWithClient(t.Context(), config.Default(), client)
		if err != nil || state.Stack != tc.want {
			t.Fatalf("%s: got stack %q, err %v, want %q", tc.json, state.Stack, err, tc.want)
		}
	}
}

func TestFetchTUNRuntimeStateRejectsMissingState(t *testing.T) {
	cfg := config.Default()
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(strings.NewReader(`{}`)), Header: make(http.Header)}, nil
	})}
	if _, err := fetchTUNRuntimeStateWithClient(context.Background(), cfg, client); err == nil {
		t.Fatal("missing TUN state should fail")
	}
}

func TestFetchProxyGroups(t *testing.T) {
	cfg := config.Default()
	cfg.Mihomo.APIAddr = "127.0.0.1:9090"
	cfg.Mihomo.Secret = "test-secret"

	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != "http://127.0.0.1:9090/proxies" {
			t.Fatalf("URL = %q", req.URL.String())
		}
		if got := req.Header.Get("Authorization"); got != "Bearer test-secret" {
			t.Fatalf("Authorization = %q", got)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Body: io.NopCloser(strings.NewReader(`{
			  "proxies": {
			    "DIRECT": {"name":"DIRECT","type":"Direct"},
			    "Proxy": {"name":"Proxy","type":"Selector","now":"HK","all":["DIRECT","HK"]},
			    "Fallback": {"type":"Fallback","now":"JP","all":["JP","US"]}
			  }
			}`)),
			Header: make(http.Header),
		}, nil
	})}

	groups, err := fetchProxyGroupsWithClient(context.Background(), cfg, client)
	if err != nil {
		t.Fatalf("fetchProxyGroupsWithClient() error = %v", err)
	}
	if len(groups) != 2 {
		t.Fatalf("len(groups) = %d, want 2: %#v", len(groups), groups)
	}
	if groups[0].Name != "Fallback" || groups[0].Selected != "JP" || strings.Join(groups[0].Options, ",") != "JP,US" {
		t.Fatalf("groups[0] = %#v", groups[0])
	}
	if groups[1].Name != "Proxy" || groups[1].Selected != "HK" || strings.Join(groups[1].Options, ",") != "DIRECT,HK" {
		t.Fatalf("groups[1] = %#v", groups[1])
	}
}

func TestFetchProxyHealthKeepsLeafStatusAndLatestDelay(t *testing.T) {
	cfg := config.Default()
	cfg.Mihomo.APIAddr = "127.0.0.1:9090"
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/proxies" {
			t.Fatalf("unexpected lookup for a complete proxy snapshot: %s", req.URL)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Body: io.NopCloser(strings.NewReader(`{
			  "proxies": {
			    "DIRECT": {"name":"DIRECT","type":"Direct","alive":true,"udp":true},
			    "REJECT": {"name":"REJECT","type":"Reject","alive":true},
			    "HK": {"name":"HK","type":"Hysteria2","provider":"demo","alive":true,"udp":true,"history":[
			      {"time":"2026-07-15T09:00:00Z","delay":91},
			      {"time":"2026-07-15T09:05:00Z","delay":84}
			    ]},
			    "JP": {"name":"JP","type":"Vless","alive":false,"history":[{"time":"2026-07-15T09:05:00Z","delay":0}]},
			    "Proxy": {"name":"Proxy","type":"Selector","alive":true,"now":"HK","all":["HK","JP"]}
			  }
			}`)),
			Header: make(http.Header),
		}, nil
	})}

	snapshot, err := fetchProxyHealthWithClient(context.Background(), cfg, client)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.TestURL != DefaultProxyDelayTestURL || len(snapshot.Proxies) != 5 {
		t.Fatalf("snapshot = %#v", snapshot)
	}
	byName := map[string]ProxyHealth{}
	for _, proxy := range snapshot.Proxies {
		byName[proxy.Name] = proxy
	}
	if got := byName["HK"]; got.Status != "reachable" || got.DelayMS != 84 || got.TestedAt != "2026-07-15T09:05:00Z" || !got.UDP || got.Provider != "demo" {
		t.Fatalf("HK = %#v", got)
	}
	if got := byName["JP"]; got.Status != "unreachable" || !got.Probeable {
		t.Fatalf("JP = %#v", got)
	}
	if got := byName["REJECT"]; got.Status != "not_applicable" || got.Probeable {
		t.Fatalf("REJECT = %#v", got)
	}
	if byName["DIRECT"].Status != "untested" || byName["Proxy"].Status != "untested" {
		t.Fatalf("initial alive flag counted as a measurement: %#v", byName)
	}
	if got := byName["Proxy"]; got.Selected != "HK" || !got.Probeable {
		t.Fatalf("Proxy = %#v", got)
	}
}

func TestProxyHealthResolvesOnlyUnambiguousMissingGroupMembers(t *testing.T) {
	cfg := config.Default()
	cfg.Mihomo.Secret = "test-secret"
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Authorization") != "Bearer test-secret" {
			t.Fatal("missing controller authorization")
		}
		var body string
		switch req.URL.Path {
		case "/proxies":
			body = `{"proxies":{
				"Mixed":{"type":"Selector","all":["local","shared","new","failed","pass","ambiguous","unknown"]},
				"Auto":{"type":"Fallback","all":["shared"]},
				"local":{"type":"Http","provider":"metadata"}
			}}`
		case "/providers/proxies":
			body = `{"providers":{
				"home":{"proxies":[
					{"name":"local","type":"Vless"},
					{"name":"shared","type":"Trojan","udp":true,"history":[{"delay":0},{"time":"latest","delay":91}]},
					{"name":"new","type":"Http","alive":true},
					{"name":"failed","type":"Http","history":[{"time":"latest","delay":0}]},
					{"name":"pass","type":"PassRule"},
					{"name":"ambiguous","type":"Vless"},
					{"name":"unused","type":"Http"}
				]},
				"work":{"proxies":[{"name":"ambiguous","type":"Trojan"}]},
				"synthetic":{"vehicleType":"Compatible","proxies":[{"name":"shared","type":"Trojan"}]}
			}}`
		case "/proxies/local/delay":
			body = `{"delay":42}`
		default:
			t.Fatalf("unexpected URL: %s", req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	snapshot, err := fetchProxyHealthWithClient(t.Context(), cfg, client)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Proxies) != 7 {
		t.Fatalf("unexpected or duplicate members: %+v", snapshot.Proxies)
	}
	byName := make(map[string]ProxyHealth)
	for _, proxy := range snapshot.Proxies {
		byName[proxy.Name] = proxy
	}
	if p := byName["shared"]; !p.Probeable || p.Provider != "home" || !p.UDP || p.DelayMS != 91 || p.TestedAt != "latest" || p.Status != "reachable" {
		t.Fatalf("shared member: %+v", p)
	}
	if byName["new"].Status != "untested" || byName["failed"].Status != "unreachable" ||
		byName["pass"].Probeable || byName["pass"].Status != "not_applicable" {
		t.Fatalf("unexpected provider status: %+v", byName)
	}
	local := byName["local"]
	if local.Type != "Http" || measureProxyDelayWithClient(t.Context(), cfg, client, local, "https://example.com", time.Second).DelayMS != 42 {
		t.Fatalf("top-level proxy replaced by provider: %+v", local)
	}
}

func TestProxyHealthKeepsTopLevelAndOnlyVerifiedProviderRoutes(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Path {
		case "/proxies":
			body = `{"proxies":{
				"local":{"type":"Http"},
				"Main":{"type":"Selector","all":["local","local","stale","repeated","unscoped"],"allProviders":["","A","missing","A",""]},
				"Bad":{"type":"Selector","all":["truncated","other"],"allProviders":["A"]}
			}}`
		case "/providers/proxies":
			body = `{"providers":{"A":{"proxies":[
				{"name":"local","type":"Trojan"},{"name":"stale","type":"Http"},
				{"name":"repeated","type":"Http"},{"name":"repeated","type":"Http"},
				{"name":"unscoped","type":"Http"},{"name":"truncated","type":"Http"}
			]}}}`
		default:
			t.Fatalf("unexpected request: %s", req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	snapshot, err := fetchProxyHealthWithClient(t.Context(), config.Default(), client)
	if err != nil {
		t.Fatal(err)
	}
	nodes := map[string]ProxyHealth{}
	for _, node := range snapshot.Proxies {
		nodes[node.ProbeKey()] = node
	}
	scoped := nodes[providerMember{"A", "local"}.probeID()]
	if len(snapshot.Proxies) != 4 || nodes["local"].Type != "Http" || nodes["local"].providerOnly ||
		!scoped.providerOnly || scoped.Type != "Trojan" || scoped.Provider != "A" {
		t.Fatalf("misidentified member: %+v", snapshot.Proxies)
	}
}

func TestProxyHealthKeepsTopLevelNodesWhenProvidersUnavailable(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/providers/proxies" {
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody}, nil
		}
		const body = `{"proxies":{"A":{"type":"Selector","all":["missing","local"]},"local":{"type":"Http"}}}`
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	snapshot, err := fetchProxyHealthWithClient(t.Context(), config.Default(), client)
	if err != nil || len(snapshot.Proxies) != 2 || snapshot.Proxies[1].Name != "local" || !snapshot.Proxies[1].Probeable {
		t.Fatalf("unexpected snapshot: %+v, err=%v", snapshot, err)
	}
}

func TestFetchProxyHealthUsesRoleSpecificTailscaleStatus(t *testing.T) {
	response := func() *http.Response {
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Body:       io.NopCloser(strings.NewReader(`{"proxies":{"open-surge/tailscale":{"name":"open-surge/tailscale","type":"Tailscale","alive":false,"udp":true}}}`)),
			Header:     make(http.Header),
		}
	}
	cfg := config.Default()
	cfg.Tailscale.Enabled = true
	cfg.Tailscale.DisplayName = "Home Tailnet"
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return response(), nil })}

	tailnet, err := fetchProxyHealthWithClient(context.Background(), cfg, client)
	if err != nil {
		t.Fatal(err)
	}
	if got := tailnet.Proxies[0]; got.DisplayName != "Home Tailnet" || got.Role != "tailnet" || got.Status != "available_on_demand" || got.Probeable {
		t.Fatalf("Tailnet-only health = %#v", got)
	}

	cfg.Tailscale.ExitNode = "100.90.3.4"
	exit, err := fetchProxyHealthWithClient(context.Background(), cfg, client)
	if err != nil {
		t.Fatal(err)
	}
	if got := exit.Proxies[0]; got.Role != "exit_node" || got.Status != "unreachable" || !got.Probeable {
		t.Fatalf("Exit Node health = %#v", got)
	}
}

func TestFetchProxyHealthLabelsTailscaleExitGroup(t *testing.T) {
	cfg := config.Default()
	cfg.Tailscale.Enabled = true
	cfg.Tailscale.DisplayName = "Home Tailnet"
	cfg.Tailscale.ExitNode = "100.90.3.4"
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Body:       io.NopCloser(strings.NewReader(`{"proxies":{"open-surge/tailscale-exit":{"name":"open-surge/tailscale-exit","type":"Selector","now":"open-surge/tailscale","all":["open-surge/tailscale"]}}}`)),
			Header:     make(http.Header),
		}, nil
	})}
	snapshot, err := fetchProxyHealthWithClient(context.Background(), cfg, client)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Proxies) != 1 || snapshot.Proxies[0].DisplayName != "Home Tailnet · Exit Node" || snapshot.Proxies[0].Role != "exit_node" || snapshot.Proxies[0].Selected != config.TailscaleProxyName {
		t.Fatalf("Tailscale Exit group health = %#v", snapshot.Proxies)
	}
}

func TestTailscaleWarmupUsesRoleSpecificTarget(t *testing.T) {
	for _, tt := range []struct {
		name        string
		exitNode    string
		wantURL     string
		wantTimeout time.Duration
	}{
		{name: "tailnet", wantURL: DefaultTailscaleWarmupURL, wantTimeout: defaultTailscaleTailnetWarmupTimeout},
		{name: "exit node", exitNode: "100.90.3.4", wantURL: DefaultTailscaleExitNodeTestURL, wantTimeout: DefaultTailscaleExitNodeTestTimeout},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.Default()
			cfg.Tailscale.Enabled = true
			cfg.Tailscale.ExitNode = tt.exitNode
			if got := tailscaleWarmupURL(cfg); got != tt.wantURL {
				t.Fatalf("warm-up URL = %q, want %q", got, tt.wantURL)
			}
			if got := tailscaleWarmupTimeout(cfg); got != tt.wantTimeout {
				t.Fatalf("warm-up timeout = %s, want %s", got, tt.wantTimeout)
			}
		})
	}
}

func TestMeasureProxyDelay(t *testing.T) {
	cfg := config.Default()
	cfg.Mihomo.APIAddr = "127.0.0.1:9090"
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/proxies/HK%20Node/delay" && req.URL.EscapedPath() != "/proxies/HK%20Node/delay" {
			t.Fatalf("path = %q escaped=%q", req.URL.Path, req.URL.EscapedPath())
		}
		if req.URL.Query().Get("url") != "https://example.com/generate_204" || req.URL.Query().Get("timeout") != "3500" {
			t.Fatalf("query = %q", req.URL.RawQuery)
		}
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(strings.NewReader(`{"delay":137}`)), Header: make(http.Header)}, nil
	})}

	result := measureProxyDelayWithClient(context.Background(), cfg, client, ProxyHealth{Name: "HK Node"}, "https://example.com/generate_204", 3500*time.Millisecond)
	if result.Status != "reachable" || result.DelayMS != 137 || result.Name != "HK Node" || result.Error != "" {
		t.Fatalf("result = %#v", result)
	}
}

func TestMeasureProxyDelayKeepsTimeoutSeparateFromLatency(t *testing.T) {
	cfg := config.Default()
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusGatewayTimeout, Status: "504 Gateway Timeout", Body: io.NopCloser(strings.NewReader("context deadline exceeded")), Header: make(http.Header)}, nil
	})}

	result := measureProxyDelayWithClient(context.Background(), cfg, client, ProxyHealth{Name: "slow"}, DefaultProxyDelayTestURL, 5*time.Second)
	if result.Status != "timeout" || result.DelayMS != 0 || result.Error != "context deadline exceeded" {
		t.Fatalf("result = %#v", result)
	}
}

func TestSelectProxyGroup(t *testing.T) {
	cfg := config.Default()
	cfg.Mihomo.APIAddr = "http://127.0.0.1:9090/"
	cfg.Mihomo.Secret = "test-secret"

	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodPut {
			t.Fatalf("Method = %q", req.Method)
		}
		if req.URL.String() != "http://127.0.0.1:9090/proxies/Proxy%20Group" {
			t.Fatalf("URL = %q", req.URL.String())
		}
		if got := req.Header.Get("Authorization"); got != "Bearer test-secret" {
			t.Fatalf("Authorization = %q", got)
		}
		if got := req.Header.Get("Content-Type"); got != "application/json" {
			t.Fatalf("Content-Type = %q", got)
		}
		var body map[string]string
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["name"] != "DIRECT" {
			t.Fatalf("body name = %q", body["name"])
		}
		return &http.Response{
			StatusCode: http.StatusNoContent,
			Status:     "204 No Content",
			Body:       io.NopCloser(strings.NewReader("")),
			Header:     make(http.Header),
		}, nil
	})}

	if err := selectProxyGroupWithClient(context.Background(), cfg, client, "Proxy Group", "DIRECT"); err != nil {
		t.Fatalf("selectProxyGroupWithClient() error = %v", err)
	}
}

func TestFetchConnections(t *testing.T) {
	cfg := config.Default()
	cfg.Mihomo.APIAddr = "127.0.0.1:9090"
	cfg.Mihomo.Secret = "test-secret"

	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != "http://127.0.0.1:9090/connections" {
			t.Fatalf("URL = %q", req.URL.String())
		}
		if got := req.Header.Get("Authorization"); got != "Bearer test-secret" {
			t.Fatalf("Authorization = %q", got)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Body: io.NopCloser(strings.NewReader(`{
			  "downloadTotal": 2048,
			  "uploadTotal": 1024,
			  "connections": [
			    {
			      "id": "abc",
			      "upload": 10,
			      "download": 20,
			      "start": "2026-07-09T10:00:00Z",
			      "chains": ["Proxy", "demo-proxy"],
			      "rule": "Domain",
			      "rulePayload": "example.com",
			      "metadata": {
			        "host": "example.com",
			        "destinationIP": "93.184.216.34",
			        "destinationPort": "443"
			      }
			    }
			  ]
			}`)),
			Header: make(http.Header),
		}, nil
	})}

	snapshot, err := fetchConnectionsWithClient(context.Background(), cfg, client)
	if err != nil {
		t.Fatalf("fetchConnectionsWithClient() error = %v", err)
	}
	if snapshot.UploadTotal != 1024 || snapshot.DownloadTotal != 2048 {
		t.Fatalf("totals = %d/%d", snapshot.UploadTotal, snapshot.DownloadTotal)
	}
	if len(snapshot.Connections) != 1 {
		t.Fatalf("connections = %#v", snapshot.Connections)
	}
	connection := snapshot.Connections[0]
	if connection.ID != "abc" || connection.RulePayload != "example.com" || strings.Join(connection.Chains, ",") != "Proxy,demo-proxy" {
		t.Fatalf("connection = %#v", connection)
	}
	if connection.Metadata["host"] != "example.com" {
		t.Fatalf("metadata = %#v", connection.Metadata)
	}
}

func TestCloseConnectionsDeletesEachUniqueConnection(t *testing.T) {
	cfg := config.Default()
	cfg.Mihomo.APIAddr = "127.0.0.1:9090"
	cfg.Mihomo.Secret = "test-secret"

	requested := []string{}
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodDelete {
			t.Fatalf("method = %q", req.Method)
		}
		if got := req.Header.Get("Authorization"); got != "Bearer test-secret" {
			t.Fatalf("Authorization = %q", got)
		}
		requested = append(requested, req.URL.EscapedPath())
		statusCode, status := http.StatusNoContent, "204 No Content"
		if req.URL.EscapedPath() == "/connections/failing" {
			statusCode, status = http.StatusBadGateway, "502 Bad Gateway"
		}
		return &http.Response{
			StatusCode: statusCode,
			Status:     status,
			Body:       io.NopCloser(strings.NewReader("")),
			Header:     make(http.Header),
		}, nil
	})}

	closed, err := closeConnectionsWithClient(context.Background(), cfg, client, []string{"abc/123", "abc/123", "", "failing"})
	if closed != 1 || err == nil || !strings.Contains(err.Error(), "failing") {
		t.Fatalf("closeConnectionsWithClient() = %d, %v", closed, err)
	}
	if !reflect.DeepEqual(requested, []string{"/connections/abc%2F123", "/connections/failing"}) {
		t.Fatalf("requested paths = %#v", requested)
	}
}

func TestFetchProviders(t *testing.T) {
	cfg := config.Default()
	cfg.Mihomo.APIAddr = "127.0.0.1:9090"
	cfg.Mihomo.Secret = "test-secret"

	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if got := req.Header.Get("Authorization"); got != "Bearer test-secret" {
			t.Fatalf("Authorization = %q", got)
		}
		switch req.URL.String() {
		case "http://127.0.0.1:9090/providers/proxies":
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Body: io.NopCloser(strings.NewReader(`{
				  "providers": {
				    "demo": {
				      "name": "demo",
				      "type": "Proxy",
				      "vehicleType": "File",
				      "testUrl": "https://www.gstatic.com/generate_204",
				      "expectedStatus": "*",
				      "updatedAt": "2026-07-10T07:42:26+08:00",
				      "proxies": [
				        {"name":"HK","type":"Http","alive":true},
				        {"name":"JP","type":"Socks5","alive":false}
				      ]
				    },
				    "default": {
				      "name": "default",
				      "type": "Proxy",
				      "vehicleType": "Compatible",
				      "proxies": [{"name":"DIRECT","type":"Direct","alive":true}]
				    }
				  }
				}`)),
				Header: make(http.Header),
			}, nil
		case "http://127.0.0.1:9090/providers/rules":
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Body: io.NopCloser(strings.NewReader(`{
				  "providers": {
				    "cn": {
				      "name": "cn",
				      "type": "Rule",
				      "vehicleType": "File",
				      "behavior": "classical",
				      "updatedAt": "2026-07-10T08:00:00+08:00",
				      "rules": ["DOMAIN,example.com,DIRECT", "DOMAIN,example.org,DIRECT"]
				    }
				  }
				}`)),
				Header: make(http.Header),
			}, nil
		default:
			t.Fatalf("URL = %q", req.URL.String())
			return nil, nil
		}
	})}

	providers, err := fetchProvidersWithClient(context.Background(), cfg, client)
	if err != nil {
		t.Fatalf("fetchProvidersWithClient() error = %v", err)
	}
	if len(providers.ProxyProviders) != 2 {
		t.Fatalf("proxy providers = %#v", providers.ProxyProviders)
	}
	if providers.ProxyProviders[0].Name != "default" || providers.ProxyProviders[0].ProxyCount != 1 {
		t.Fatalf("proxy providers[0] = %#v", providers.ProxyProviders[0])
	}
	demo := providers.ProxyProviders[1]
	if demo.Name != "demo" || demo.VehicleType != "File" || demo.ProxyCount != 2 || demo.Proxies[0].Name != "HK" || !demo.Proxies[0].Alive {
		t.Fatalf("demo provider = %#v", demo)
	}
	if len(providers.RuleProviders) != 1 || providers.RuleProviders[0].Name != "cn" || providers.RuleProviders[0].RuleCount != 2 {
		t.Fatalf("rule providers = %#v", providers.RuleProviders)
	}
}

func TestUpdateProxyProvider(t *testing.T) {
	cfg := config.Default()
	cfg.Mihomo.APIAddr = "http://127.0.0.1:9090/"
	cfg.Mihomo.Secret = "test-secret"

	var sawUpdate bool
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if got := req.Header.Get("Authorization"); got != "Bearer test-secret" {
			t.Fatalf("Authorization = %q", got)
		}
		switch {
		case req.Method == http.MethodPut && req.URL.String() == "http://127.0.0.1:9090/providers/proxies/Demo%20Provider":
			sawUpdate = true
			return &http.Response{
				StatusCode: http.StatusNoContent,
				Status:     "204 No Content",
				Body:       io.NopCloser(strings.NewReader("")),
				Header:     make(http.Header),
			}, nil
		case req.Method == http.MethodGet && req.URL.String() == "http://127.0.0.1:9090/providers/proxies":
			if !sawUpdate {
				t.Fatalf("provider list fetched before update")
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Body: io.NopCloser(strings.NewReader(`{
				  "providers": {
				    "Demo Provider": {
				      "name": "Demo Provider",
				      "type": "Proxy",
				      "vehicleType": "File",
				      "proxies": [{"name":"Updated","type":"Http","alive":true}]
				    }
				  }
				}`)),
				Header: make(http.Header),
			}, nil
		default:
			t.Fatalf("%s %s", req.Method, req.URL.String())
			return nil, nil
		}
	})}

	provider, err := updateProxyProviderWithClient(context.Background(), cfg, client, "Demo Provider")
	if err != nil {
		t.Fatalf("updateProxyProviderWithClient() error = %v", err)
	}
	if provider.Name != "Demo Provider" || provider.ProxyCount != 1 || provider.Proxies[0].Name != "Updated" {
		t.Fatalf("provider = %#v", provider)
	}
}

func TestUpdateProxyProviderRequiresName(t *testing.T) {
	cfg := config.Default()
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected request: %s %s", req.Method, req.URL.String())
		return nil, nil
	})}

	_, err := updateProxyProviderWithClient(context.Background(), cfg, client, " ")
	if err == nil || !strings.Contains(err.Error(), "proxy provider is required") {
		t.Fatalf("updateProxyProviderWithClient() error = %v", err)
	}
}

func TestImportedProfilePolicySwitchFixture(t *testing.T) {
	cfg := config.Default()
	cfg.Mihomo.ProfileMode = config.MihomoProfileModeImported
	cfg.Mihomo.Profile = filepath.Join("..", "..", "examples", "mihomo-profile.example.yaml")
	cfg.Mihomo.APIAddr = "127.0.0.1:9090"

	rendered, err := RenderConfig(cfg)
	if err != nil {
		t.Fatalf("RenderConfig() error = %v", err)
	}
	for _, want := range []string{
		"profile:",
		"  store-selected: true",
		"  store-fake-ip: true",
		"- name: \"Proxy\"",
		"- \"demo-proxy\"",
		"- DIRECT",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("rendered imported fixture missing %q:\n%s", want, rendered)
		}
	}

	selected := "demo-proxy"
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch {
		case req.Method == http.MethodGet && req.URL.Path == "/proxies":
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Body: io.NopCloser(strings.NewReader(`{
				  "proxies": {
				    "DIRECT": {"name":"DIRECT","type":"Direct"},
				    "demo-proxy": {"name":"demo-proxy","type":"Http"},
				    "Proxy": {"name":"Proxy","type":"Selector","now":"` + selected + `","all":["demo-proxy","DIRECT"]}
				  }
				}`)),
				Header: make(http.Header),
			}, nil
		case req.Method == http.MethodPut && req.URL.EscapedPath() == "/proxies/Proxy":
			var body map[string]string
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			selected = body["name"]
			return &http.Response{
				StatusCode: http.StatusNoContent,
				Status:     "204 No Content",
				Body:       io.NopCloser(strings.NewReader("")),
				Header:     make(http.Header),
			}, nil
		default:
			t.Fatalf("unexpected request %s %s", req.Method, req.URL.String())
			return nil, nil
		}
	})}

	groups, err := fetchProxyGroupsWithClient(context.Background(), cfg, client)
	if err != nil {
		t.Fatalf("initial fetchProxyGroupsWithClient() error = %v", err)
	}
	if len(groups) != 1 || groups[0].Name != "Proxy" || groups[0].Selected != "demo-proxy" {
		t.Fatalf("initial groups = %#v", groups)
	}

	if err := selectProxyGroupWithClient(context.Background(), cfg, client, "Proxy", "DIRECT"); err != nil {
		t.Fatalf("selectProxyGroupWithClient() error = %v", err)
	}

	groups, err = fetchProxyGroupsWithClient(context.Background(), cfg, client)
	if err != nil {
		t.Fatalf("second fetchProxyGroupsWithClient() error = %v", err)
	}
	if len(groups) != 1 || groups[0].Selected != "DIRECT" {
		t.Fatalf("selected groups = %#v", groups)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}
