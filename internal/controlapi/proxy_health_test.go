package controlapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"open-mihomo-gateway/internal/config"
	"open-mihomo-gateway/internal/mihomo"
	"open-mihomo-gateway/internal/runtime"
)

func runningProviderAPI(t *testing.T, coreURL string) (*Server, PolicyWorkspaceInput) {
	t.Helper()
	server := newTestServer(t)
	cfg, err := config.LoadRuntime(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Mihomo.APIAddr = coreURL
	if err := writeAtomic(server.configPath, []byte(config.Render(cfg)), 0o600); err != nil {
		t.Fatal(err)
	}
	paths := runtime.NewPaths(cfg)
	if err := runtime.Ensure(paths); err != nil {
		t.Fatal(err)
	}
	if err := runtime.SaveState(paths.StateFile, runtime.State{StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	input := PolicyWorkspaceInput{
		Request:              PolicyWorkspaceRequest{Action: "read"},
		ExpectedGatewayState: policyWorkspaceGatewayRunning,
		Revision:             fileDigest(server.configPath),
	}
	return server, input
}

func TestProviderOnlyGroupProbesThroughWorkspaceAndHealthAPI(t *testing.T) {
	const provider, name = "订阅 / Home", "香港 / 01"
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.EscapedPath() {
		case "/proxies":
			w.Write([]byte(`{"proxies":{"Asia":{"type":"Selector","all":["香港 / 01","slow"]}}}`))
		case "/providers/proxies":
			w.Write([]byte(`{"providers":{"订阅 / Home":{"proxies":[
				{"name":"香港 / 01","type":"Trojan","udp":true,"history":[{"time":"2026-07-15T09:05:00Z","delay":81}]},
				{"name":"slow","type":"Http","alive":true},{"name":"filtered","type":"Http"}
			]}}}`))
		case "/providers/proxies/" + url.PathEscape(provider) + "/" + url.PathEscape(name) + "/healthcheck":
			if r.URL.Query().Get("url") != mihomo.DefaultProxyDelayTestURL || r.URL.Query().Get("timeout") != "5000" {
				t.Errorf("unexpected probe parameters: %s", r.URL.RawQuery)
			}
			w.Write([]byte(`{"delay":81}`))
		case "/providers/proxies/" + url.PathEscape(provider) + "/slow/healthcheck":
			http.Error(w, "timeout", http.StatusGatewayTimeout)
		default:
			t.Errorf("unexpected request: %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer core.Close()
	server, input := runningProviderAPI(t, core.URL)
	input.Request = PolicyWorkspaceRequest{Action: "test", Names: []string{name, "slow"}}
	streamed := map[string]string{}
	ctx := withPolicyWorkspaceResults(t.Context(), func(result mihomo.ProxyDelayResult) {
		streamed[result.Name] = result.Status
	})
	workspace, err := runPolicyWorkspace(ctx, server.configPath, input)
	if err != nil {
		t.Fatal(err)
	}
	if !workspaceProxyProbeable(workspace, name) || !workspaceProxyProbeable(workspace, "slow") ||
		streamed[name] != "reachable" || streamed["slow"] != "timeout" {
		t.Fatalf("workspace=%+v streamed=%v", workspace, streamed)
	}
	response := performAuthorized(server, http.MethodPost, "/api/v1/proxy-health/tests", []byte(`{"names":["香港 / 01","slow"]}`))
	var batch ProxyHealthTestResponse
	if err := json.Unmarshal(response.Body.Bytes(), &batch); err != nil || len(batch.Results) != 2 ||
		batch.Results[0].Status != "timeout" || batch.Results[1].DelayMS != 81 {
		t.Fatalf("health test response: %s", response.Body)
	}
	response = performAuthorized(server, http.MethodPost, "/api/v1/proxy-health/tests", []byte(`{"names":["filtered"]}`))
	if response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("accepted non-member: %s", response.Body)
	}
}

func TestProviderScopedTestsMatchExactMembersOnBothAPIs(t *testing.T) {
	const name, other = " HK / % ", "HK / %"
	var removed atomic.Bool
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.EscapedPath() {
		case "/proxies":
			w.Write([]byte(`{"proxies":{
				"Asia":{"type":"Selector","all":[" HK / % "," HK / % ","HK / %"],"allProviders":["B","A",""],"now":" HK / % ","nowProvider":"B"},
				"HK / %":{"type":"Http"}
			}}`))
		case "/providers/proxies":
			if removed.Load() {
				w.Write([]byte(`{"providers":{"A":{"proxies":[{"name":" HK / % ","type":"Http"}]}}}`))
				return
			}
			w.Write([]byte(`{"providers":{
				"A":{"proxies":[{"name":" HK / % ","type":"Http"}]},
				"B":{"proxies":[{"name":" HK / % ","type":"Trojan"}]},
				"C":{"proxies":[{"name":" HK / % ","type":"Vless"}]}
			}}`))
		case "/providers/proxies/A/" + url.PathEscape(name) + "/healthcheck":
			w.Write([]byte(`{"delay":11}`))
		case "/providers/proxies/B/" + url.PathEscape(name) + "/healthcheck":
			w.Write([]byte(`{"delay":22}`))
		case "/proxies/" + url.PathEscape(other) + "/delay":
			w.Write([]byte(`{"delay":33}`))
		default:
			t.Errorf("unexpected request: %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer core.Close()
	server, input := runningProviderAPI(t, core.URL)
	snapshot, err := runPolicyWorkspace(t.Context(), server.configPath, input)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Groups) != 1 || len(snapshot.Groups[0].OptionProbeIDs) != 3 || len(snapshot.Health.Proxies) != 4 {
		t.Fatalf("wrong members: %+v", snapshot)
	}
	group := snapshot.Groups[0]
	b, a := group.OptionProbeIDs[0], group.OptionProbeIDs[1]
	if b == a || a == "" || b == "" || group.SelectedProbeID != b || group.OptionProbeIDs[2] != "" {
		t.Fatalf("wrong IDs: %+v", group)
	}
	post := func(names ...string) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(ProxyHealthTestRequest{Names: names})
		if err != nil {
			t.Fatal(err)
		}
		return performAuthorized(server, http.MethodPost, "/api/v1/proxy-health/tests", body)
	}
	checkResults := func(results []mihomo.ProxyDelayResult) {
		t.Helper()
		want := map[string]int{a: 11, b: 22, other: 33}
		for _, result := range results {
			key := result.ProbeID
			if key == "" {
				key = result.Name
			} else if result.Name != name {
				t.Fatalf("name changed: %+v", result)
			}
			if result.Status != "reachable" || result.DelayMS != want[key] {
				t.Fatalf("incorrect or duplicate probe: %+v", result)
			}
			delete(want, key)
		}
		if len(want) != 0 {
			t.Fatalf("missing probes: %v", want)
		}
	}
	names := []string{a, b, other, a}
	response := post(names...)
	var batch ProxyHealthTestResponse
	if err := json.Unmarshal(response.Body.Bytes(), &batch); err != nil || response.Code != http.StatusOK {
		t.Fatalf("health API: %s", response.Body)
	}
	checkResults(batch.Results)
	input.Request = PolicyWorkspaceRequest{Action: "test", Names: names}
	var streamed []mihomo.ProxyDelayResult
	ctx := withPolicyWorkspaceResults(t.Context(), func(result mihomo.ProxyDelayResult) { streamed = append(streamed, result) })
	tested, err := runPolicyWorkspace(ctx, server.configPath, input)
	if err != nil {
		t.Fatal(err)
	}
	checkResults(streamed)
	checkResults(tested.Results)
	if r := post(name); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("ambiguous name must not resolve to trimmed name: %s", r.Body)
	}
	removed.Store(true)
	if r := post(b); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("stale ID must not be redirected: %s", r.Body)
	}
	if _, err := runPolicyWorkspace(t.Context(), server.configPath, input); err == nil {
		t.Fatal("workspace accepted stale provider ID")
	}
	response = post(a, name)
	if err := json.Unmarshal(response.Body.Bytes(), &batch); err != nil || len(batch.Results) != 1 || batch.Results[0].ProbeID != a {
		t.Fatalf("unique exact name and ID must probe once: %s", response.Body)
	}
}

func TestProxyHealthEndpointsExposeAndTestCurrentNodes(t *testing.T) {
	server := newTestServer(t)
	server.fetchProxyHealth = func(context.Context, config.Config) (mihomo.ProxyHealthSnapshot, error) {
		return mihomo.ProxyHealthSnapshot{TestURL: mihomo.DefaultProxyDelayTestURL, Proxies: []mihomo.ProxyHealth{
			{Name: "DIRECT", Type: "Direct", Status: "reachable", Probeable: true},
			{Name: "HK", Type: "Hysteria2", Status: "untested", UDP: true, Probeable: true},
			{Name: "REJECT", Type: "Reject", Status: "not_applicable", Probeable: false},
			{Name: mihomo.LocalRoutingGlobalGroup, Type: "Selector", Status: "untested", Probeable: true},
		}}, nil
	}
	server.measureProxyDelay = func(_ context.Context, _ config.Config, proxy mihomo.ProxyHealth, testURL string, timeout time.Duration) mihomo.ProxyDelayResult {
		if testURL != mihomo.DefaultProxyDelayTestURL || timeout != 5*time.Second {
			t.Fatalf("testURL=%q timeout=%s", testURL, timeout)
		}
		return mihomo.ProxyDelayResult{Name: proxy.Name, Status: "reachable", DelayMS: 88, TestedAt: "2026-07-15T10:00:00Z", TestURL: testURL}
	}

	response := performAuthorized(server, http.MethodGet, "/api/v1/proxy-health", nil)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"name":"HK"`) || !strings.Contains(response.Body.String(), `"probeable":true`) || strings.Contains(response.Body.String(), mihomo.LocalRoutingGlobalGroup) {
		t.Fatalf("GET status=%d body=%s", response.Code, response.Body.String())
	}

	response = performAuthorized(server, http.MethodPost, "/api/v1/proxy-health/tests", []byte(`{"names":["HK","HK"]}`))
	if response.Code != http.StatusOK {
		t.Fatalf("POST status=%d body=%s", response.Code, response.Body.String())
	}
	var result ProxyHealthTestResponse
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Results) != 1 || result.Results[0].DelayMS != 88 || result.Results[0].Status != "reachable" {
		t.Fatalf("result = %#v", result)
	}
}

func TestProxyHealthTestsRejectUnknownAndNonProbeableNames(t *testing.T) {
	server := newTestServer(t)
	server.fetchProxyHealth = func(context.Context, config.Config) (mihomo.ProxyHealthSnapshot, error) {
		return mihomo.ProxyHealthSnapshot{TestURL: mihomo.DefaultProxyDelayTestURL, Proxies: []mihomo.ProxyHealth{{Name: "REJECT", Type: "Reject", Status: "not_applicable", Probeable: false}}}, nil
	}
	for _, body := range []string{`{"names":["missing"]}`, `{"names":["REJECT"]}`, `{"names":[]}`} {
		response := performAuthorized(server, http.MethodPost, "/api/v1/proxy-health/tests", []byte(body))
		if response.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body=%s status=%d response=%s", body, response.Code, response.Body.String())
		}
	}
}

func TestProxyHealthTestsUseExitNodeTargetAndSlowPathBudget(t *testing.T) {
	server := newTestServer(t)
	server.fetchProxyHealth = func(context.Context, config.Config) (mihomo.ProxyHealthSnapshot, error) {
		return mihomo.ProxyHealthSnapshot{TestURL: mihomo.DefaultProxyDelayTestURL, Proxies: []mihomo.ProxyHealth{
			{Name: config.TailscaleProxyName, Type: "Tailscale", Role: "exit_node", Status: "untested", Probeable: true},
		}}, nil
	}
	var gotURL string
	var gotTimeout time.Duration
	server.measureProxyDelay = func(_ context.Context, _ config.Config, proxy mihomo.ProxyHealth, testURL string, timeout time.Duration) mihomo.ProxyDelayResult {
		gotURL, gotTimeout = testURL, timeout
		return mihomo.ProxyDelayResult{Name: proxy.Name, Status: "reachable", DelayMS: 9200, TestURL: testURL}
	}

	response := performAuthorized(server, http.MethodPost, "/api/v1/proxy-health/tests", []byte(`{"names":["open-surge/tailscale"]}`))
	if response.Code != http.StatusOK {
		t.Fatalf("POST status=%d body=%s", response.Code, response.Body.String())
	}
	if gotURL != mihomo.DefaultTailscaleExitNodeTestURL || gotTimeout != mihomo.DefaultTailscaleExitNodeTestTimeout {
		t.Fatalf("testURL=%q timeout=%s", gotURL, gotTimeout)
	}
}
