package controlapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"open-mihomo-gateway/internal/config"
	"open-mihomo-gateway/internal/device"
	"open-mihomo-gateway/internal/doctor"
	"open-mihomo-gateway/internal/gateway"
	"open-mihomo-gateway/internal/macosnetwork"
	"open-mihomo-gateway/internal/mihomo"
	"open-mihomo-gateway/internal/runtime"
)

func TestDoctorChecksForControlHidesRootPrivileges(t *testing.T) {
	checks := []doctor.Check{
		{Name: "root privileges", OK: false, Message: "start/stop require sudo"},
		{Name: "dnsmasq", OK: true},
	}

	visible := doctorChecksForControl(checks)
	if len(visible) != 1 || visible[0].Name != "dnsmasq" {
		t.Fatalf("doctorChecksForControl() = %#v", visible)
	}
	if !doctorHealthyForControl(visible) {
		t.Fatal("root privileges must not make the GUI control-plane health check fail")
	}
}

func TestOverviewAndMenuBarExposeUnifiedTakeoverStates(t *testing.T) {
	server := newTestServer(t)

	overviewResponse := performAuthorized(server, http.MethodGet, "/api/v1/overview", nil)
	if overviewResponse.Code != http.StatusOK {
		t.Fatalf("overview status=%d body=%s", overviewResponse.Code, overviewResponse.Body.String())
	}
	var overview Overview
	if err := json.Unmarshal(overviewResponse.Body.Bytes(), &overview); err != nil {
		t.Fatal(err)
	}
	if overview.Status.IPv4Takeover != "stopped" || overview.Status.IPv6Takeover != "disabled" {
		t.Fatalf("overview takeover states = ipv4:%q ipv6:%q", overview.Status.IPv4Takeover, overview.Status.IPv6Takeover)
	}

	menuResponse := performAuthorized(server, http.MethodGet, "/api/v1/menubar", nil)
	if menuResponse.Code != http.StatusOK {
		t.Fatalf("menubar status=%d body=%s", menuResponse.Code, menuResponse.Body.String())
	}
	var menu MenuBarStatus
	if err := json.Unmarshal(menuResponse.Body.Bytes(), &menu); err != nil {
		t.Fatal(err)
	}
	if menu.IPv4Takeover != overview.Status.IPv4Takeover || menu.IPv6Takeover != overview.Status.IPv6Takeover {
		t.Fatalf("menubar takeover states = ipv4:%q ipv6:%q", menu.IPv4Takeover, menu.IPv6Takeover)
	}
}

func TestInspectSourceInventory(t *testing.T) {
	data := []byte(`proxies:
  - name: edge
    type: http
proxy-groups:
  - name: Main
    type: select
    proxies: [DIRECT, edge]
proxy-providers:
  subscription: {type: http, url: "https://example.com/sub"}
rule-providers:
  media: {type: http, behavior: domain, url: "https://example.com/rules"}
rules:
  - RULE-SET,media,Main
  - MATCH,DIRECT
`)
	inv, err := inspectSource(data, "mihomo_profile")
	if err != nil {
		t.Fatalf("inspectSource() error = %v", err)
	}
	if !inv.TerminalMatch || inv.RuleCount != 2 || len(inv.ProxyGroups) != 1 || inv.ProxyGroups[0] != "Main" {
		t.Fatalf("inventory = %#v", inv)
	}
}

func TestInspectSourceFlowStyleInventoryMatchesRendererValidation(t *testing.T) {
	data := []byte(`'proxy-groups': [{name: Zeta, type: select, proxies: [DIRECT]}, {name: Alpha, type: select, proxies: [DIRECT]}]
'rule-providers': {zeta: {type: inline, behavior: domain, payload: [zeta.example]}, alpha: {type: inline, behavior: domain, payload: [alpha.example]}}
'rules': ['RULE-SET,zeta,Zeta', 'MATCH,Zeta']
`)
	inv, err := inspectSource(data, "mihomo_profile")
	if err != nil {
		t.Fatalf("inspectSource() error = %v", err)
	}
	if !inv.TerminalMatch || inv.RuleCount != 2 ||
		!reflect.DeepEqual(inv.ProxyGroups, []string{"Zeta", "Alpha"}) ||
		!reflect.DeepEqual(inv.RuleProviders, []string{"zeta", "alpha"}) ||
		len(inv.Warnings) != 0 {
		t.Fatalf("inventory = %#v", inv)
	}
}

func TestInspectSourceInvalidTopLevelReturnsEmptyCollections(t *testing.T) {
	inventory, err := inspectSource([]byte("c3M6Ly9leGFtcGxlLmNvbQo="), "mihomo_profile")
	if err == nil || !strings.Contains(err.Error(), "top-level YAML must be a mapping") {
		t.Fatalf("inspectSource() error = %v", err)
	}
	if inventory.Proxies == nil || inventory.ProxyProviders == nil || inventory.ProxyGroups == nil || inventory.RuleProviders == nil || inventory.Warnings == nil {
		t.Fatalf("invalid source inventory contains nil collections: %#v", inventory)
	}
}

func TestInspectSourceRejectsReservedNamespace(t *testing.T) {
	tests := map[string]string{
		"device group": `proxy-groups:
  - name: device/phone/default
    type: select
    proxies: [DIRECT]
rules: ["MATCH,DIRECT"]
`,
		"local routing proxy": `proxies:
  - name: open-surge/mac-mode-tcp
    type: direct
rules: ["MATCH,DIRECT"]
`,
	}
	for name, profile := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := inspectSource([]byte(profile), "mihomo_profile")
			if err == nil || !strings.Contains(err.Error(), "reserved") {
				t.Fatalf("inspectSource() error = %v", err)
			}
		})
	}
}

func TestLocalRoutingEndpointUsesDedicatedController(t *testing.T) {
	server := newTestServer(t)
	server.fetchLocalRouting = func(_ context.Context, cfg config.Config) (mihomo.LocalRoutingSnapshot, error) {
		if !cfg.Transparent.TUNEnabled() {
			t.Fatal("local routing endpoint did not load TUN runtime config")
		}
		return mihomo.LocalRoutingSnapshot{
			Mode:               mihomo.LocalRoutingModeRule,
			AvailableModes:     []string{mihomo.LocalRoutingModeRule, mihomo.LocalRoutingModeGlobal, mihomo.LocalRoutingModeDirect},
			UDPBehavior:        "rules",
			Transports:         []string{"tun", "loopback_explicit_proxy"},
			NewConnectionsOnly: true,
			Consistent:         true,
		}, nil
	}
	response := performAuthorized(server, http.MethodGet, "/api/v1/local-routing", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("GET local routing status=%d body=%s", response.Code, response.Body.String())
	}
	var fetched LocalRoutingResponse
	if err := json.Unmarshal(response.Body.Bytes(), &fetched); err != nil {
		t.Fatal(err)
	}
	if fetched.SchemaVersion != SchemaVersion || fetched.Mode != mihomo.LocalRoutingModeRule || !fetched.Consistent {
		t.Fatalf("GET local routing = %#v", fetched)
	}

	var mode, policy string
	server.setLocalRouting = func(_ context.Context, _ config.Config, requestedMode, requestedPolicy string) (mihomo.LocalRoutingSnapshot, error) {
		mode, policy = requestedMode, requestedPolicy
		return mihomo.LocalRoutingSnapshot{
			Mode:               requestedMode,
			AvailableModes:     []string{mihomo.LocalRoutingModeRule, mihomo.LocalRoutingModeGlobal, mihomo.LocalRoutingModeDirect},
			GlobalGroup:        &mihomo.ProxyGroup{Name: mihomo.LocalRoutingGlobalGroup, Selected: requestedPolicy, Options: []string{"Proxy-A", "Proxy-B"}},
			UDPBehavior:        "proxy",
			Transports:         []string{"tun", "loopback_explicit_proxy"},
			NewConnectionsOnly: true,
			Consistent:         true,
		}, nil
	}
	response = performAuthorized(server, http.MethodPost, "/api/v1/local-routing", []byte(`{"mode":"global","global_policy":"Proxy-B"}`))
	if response.Code != http.StatusOK {
		t.Fatalf("POST local routing status=%d body=%s", response.Code, response.Body.String())
	}
	if mode != mihomo.LocalRoutingModeGlobal || policy != "Proxy-B" {
		t.Fatalf("set local routing arguments = %q/%q", mode, policy)
	}
	var updated LocalRoutingResponse
	if err := json.Unmarshal(response.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Mode != mihomo.LocalRoutingModeGlobal || updated.GlobalGroup == nil || updated.GlobalGroup.Selected != "Proxy-B" {
		t.Fatalf("POST local routing = %#v", updated)
	}
}

func TestGenericPolicySelectionRejectsLocalRoutingGroups(t *testing.T) {
	server := newTestServer(t)
	response := performAuthorized(server, http.MethodPost, "/api/v1/policies/open-surge%2Fmac-mode-tcp/selection", []byte(`{"policy":"DIRECT"}`))
	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), "reserved_policy_group") {
		t.Fatalf("reserved policy selection status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestProviderRefreshRejectsLocalRoutingGroups(t *testing.T) {
	server := newTestServer(t)
	response := performAuthorized(server, http.MethodPost, "/api/v1/providers/open-surge%2Fmac-global/refresh", nil)
	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), "reserved_provider") {
		t.Fatalf("reserved provider refresh status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestSourceRequestUsesMihomoCompatibleUserAgent(t *testing.T) {
	request, err := newSourceRequest(t.Context(), "https://example.com/subscription")
	if err != nil {
		t.Fatal(err)
	}
	if got := request.Header.Get("User-Agent"); got != "clash.meta" {
		t.Fatalf("User-Agent = %q, want clash.meta", got)
	}
}

func TestBootstrapIsOneTimeAndCreatesSession(t *testing.T) {
	server := newTestServer(t)
	bootstrap := server.BootstrapURL()
	request := httptest.NewRequest(http.MethodGet, bootstrap, nil)
	request.Host = "127.0.0.1:61767"
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusFound || len(response.Result().Cookies()) == 0 {
		t.Fatalf("first bootstrap status=%d cookies=%v", response.Code, response.Result().Cookies())
	}

	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("second bootstrap status=%d", response.Code)
	}
}

func TestAuthenticatedWebSessionSlidesIdleExpiry(t *testing.T) {
	server := newTestServer(t)
	const session = "browser-session"
	server.sessions[session] = time.Now().Add(time.Minute)
	started := time.Now()

	request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:61767/api/test", nil)
	request.AddCookie(&http.Cookie{Name: "opensurge_session", Value: session})
	response := httptest.NewRecorder()
	server.auth(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})).ServeHTTP(response, request)

	if response.Code != http.StatusNoContent {
		t.Fatalf("session request status=%d body=%s", response.Code, response.Body.String())
	}
	server.mu.Lock()
	expires := server.sessions[session]
	server.mu.Unlock()
	if expires.Before(started.Add(webSessionIdleTimeout - time.Minute)) {
		t.Fatalf("session expiry was not renewed: %s", expires)
	}
	cookies := response.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "opensurge_session" || cookies[0].Value != session {
		t.Fatalf("renewal cookies=%v", cookies)
	}
	if cookies[0].MaxAge != int(webSessionIdleTimeout/time.Second) || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("renewal cookie=%#v", cookies[0])
	}
}

func TestExpiredWebSessionIsRejectedWithoutRenewal(t *testing.T) {
	server := newTestServer(t)
	called := false
	request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:61767/api/test", nil)
	request.AddCookie(&http.Cookie{Name: "opensurge_session", Value: "expired"})
	response := httptest.NewRecorder()
	server.auth(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		called = true
	})).ServeHTTP(response, request)

	if response.Code != http.StatusUnauthorized || called {
		t.Fatalf("expired session status=%d handler_called=%t", response.Code, called)
	}
	if cookies := response.Result().Cookies(); len(cookies) != 0 {
		t.Fatalf("expired session was renewed: %v", cookies)
	}
	server.mu.Lock()
	_, exists := server.sessions["expired"]
	server.mu.Unlock()
	if exists {
		t.Fatal("expired session was not removed")
	}
}

func TestBootstrapAllowsOnlyKnownWebPaths(t *testing.T) {
	server := newTestServer(t)
	request := httptest.NewRequest(http.MethodGet, server.bootstrapURLFor("recovery"), nil)
	request.Host = "127.0.0.1:61767"
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Header().Get("Location") != "/network" {
		t.Fatalf("recovery bootstrap location=%q", response.Header().Get("Location"))
	}

	request = httptest.NewRequest(http.MethodGet, server.bootstrapURLFor("//evil.example"), nil)
	request.Host = "127.0.0.1:61767"
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Header().Get("Location") != "/dashboard" {
		t.Fatalf("unknown bootstrap location=%q", response.Header().Get("Location"))
	}
}

func TestRecoveryTransitionsPersist(t *testing.T) {
	server := newTestServer(t)
	response := performAuthorized(server, http.MethodPost, "/api/v1/recovery/prepare", []byte(`{"network_service":"Wi-Fi"}`))
	if response.Code != http.StatusOK {
		t.Fatalf("recovery status=%d body=%s", response.Code, response.Body.String())
	}
	state, err := server.store.Recovery()
	if err != nil || state.Stage != RecoveryPrepared || !state.Required {
		t.Fatalf("recovery=%#v err=%v", state, err)
	}
	if state.NetworkSnapshot == nil || state.NetworkSnapshot.Router != "192.168.1.1" {
		t.Fatalf("snapshot=%#v", state.NetworkSnapshot)
	}
	cardPath := filepath.Join(server.store.Dir(), "WIFI-DHCP-RECOVERY-CARD.txt")
	if _, err := os.Stat(cardPath); err != nil {
		t.Fatalf("recovery card: %v", err)
	}
	card, err := os.ReadFile(cardPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"同一 LAN DHCP 恢复卡", "原始 IPv4：192.168.1.20", "原始路由器：192.168.1.1", "原始 DNS：192.168.1.1", "恢复自动获取的路径必须先确认路由器 DHCP 已恢复并通过 OFFER 探测", "跳过 OFFER 探测并恢复 Mac 自动 DHCP", "保留静态 IP 并结束"} {
		if !strings.Contains(string(card), want) {
			t.Fatalf("recovery card missing %q:\n%s", want, card)
		}
	}

	response = performAuthorized(server, http.MethodGet, "/api/v1/recovery/card", nil)
	if response.Code != http.StatusOK || !strings.HasPrefix(response.Header().Get("Content-Disposition"), "inline;") || !strings.Contains(response.Body.String(), "恢复顺序") {
		t.Fatalf("inline recovery card: status=%d disposition=%q body=%s", response.Code, response.Header().Get("Content-Disposition"), response.Body.String())
	}
	response = performAuthorized(server, http.MethodGet, "/api/v1/recovery/card?download=1", nil)
	if response.Code != http.StatusOK || !strings.HasPrefix(response.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("download recovery card: status=%d disposition=%q", response.Code, response.Header().Get("Content-Disposition"))
	}
}

func TestGatewayPlanWarnsOnlyForCompetingIPv6DefaultRoute(t *testing.T) {
	server := newTestServer(t)
	selfOnly := true
	server.discoverNetwork = func(context.Context, string, string) (macosnetwork.Snapshot, error) {
		return macosnetwork.Snapshot{
			NetworkService:      "Wi-Fi",
			Interface:           "en0",
			IPv4:                "192.168.1.20",
			SubnetMask:          "255.255.255.0",
			Router:              "192.168.1.1",
			DNS:                 []string{"192.168.1.1"},
			IPv6Default:         true,
			IPv6DefaultSelfOnly: selfOnly,
		}, nil
	}

	response := performAuthorized(server, http.MethodPost, "/api/v1/gateway/plan", []byte(`{}`))
	if response.Code != http.StatusOK {
		t.Fatalf("self-only plan status=%d body=%s", response.Code, response.Body.String())
	}
	var plan GatewayPlan
	if err := json.Unmarshal(response.Body.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan.Warnings) != 0 || !plan.Snapshot.IPv6DefaultSelfOnly {
		t.Fatalf("self-only plan = %#v", plan)
	}

	selfOnly = false
	plan = GatewayPlan{}
	response = performAuthorized(server, http.MethodPost, "/api/v1/gateway/plan", []byte(`{}`))
	if response.Code != http.StatusOK {
		t.Fatalf("competing plan status=%d body=%s", response.Code, response.Body.String())
	}
	if err := json.Unmarshal(response.Body.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan.Warnings) != 1 || !strings.Contains(plan.Warnings[0], "per-device IPv4 policy can be bypassed") {
		t.Fatalf("competing plan = %#v", plan)
	}
}

func TestGatewayPlanWarnsWhenConfiguredPrefixDiffersFromLiveMask(t *testing.T) {
	server := newTestServer(t)
	server.discoverNetwork = func(context.Context, string, string) (macosnetwork.Snapshot, error) {
		return macosnetwork.Snapshot{
			NetworkService: "Wi-Fi",
			Interface:      "en0",
			IPv4:           "192.168.1.20",
			SubnetMask:     "255.255.252.0",
			Router:         "192.168.1.1",
			DNS:            []string{"192.168.1.1"},
		}, nil
	}

	response := performAuthorized(server, http.MethodPost, "/api/v1/gateway/plan", []byte(`{}`))
	if response.Code != http.StatusOK {
		t.Fatalf("plan status=%d body=%s", response.Code, response.Body.String())
	}
	var plan GatewayPlan
	if err := json.Unmarshal(response.Body.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan.Warnings) != 1 || !strings.Contains(plan.Warnings[0], "gateway.lan_prefix_len") {
		t.Fatalf("plan = %#v", plan)
	}
	if len(plan.Blockers) != 0 {
		t.Fatalf("a stale prefix must stay a warning: %#v", plan.Blockers)
	}
}

func TestNetworkInterfacesReturnsSelectableMacInterfaces(t *testing.T) {
	server := newTestServer(t)
	response := performAuthorized(server, http.MethodGet, "/api/v1/network/interfaces", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("interfaces status=%d body=%s", response.Code, response.Body.String())
	}
	var payload NetworkInterfacesResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.SchemaVersion != SchemaVersion || len(payload.Interfaces) != 2 {
		t.Fatalf("interfaces response = %#v", payload)
	}
	if payload.Interfaces[0].Interface != "en0" || payload.Interfaces[0].NetworkService != "Wi-Fi" || payload.Interfaces[0].IPv6LinkLocal != "fe80::100" {
		t.Fatalf("first interface = %#v", payload.Interfaces[0])
	}
}

func TestNetworkDefaultsUseCurrentDefaultNetworkForSameLANModes(t *testing.T) {
	server := newTestServer(t)
	servers := []string{"192.168.1.9", "2606:4700:4700::1111"}
	server.discoverDefault = func(context.Context) (macosnetwork.Snapshot, error) {
		return macosnetwork.Snapshot{
			NetworkService: "USB LAN",
			Interface:      "en7",
			IPv4Mode:       macosnetwork.IPv4ModeDHCP,
			IPv4:           "192.168.1.190",
			SubnetMask:     "255.255.255.0",
			Router:         "192.168.1.1",
			DNS:            servers,
		}, nil
	}

	response := performAuthorized(server, http.MethodGet, "/api/v1/network/defaults?mode=same_wifi_dhcp", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("defaults status=%d body=%s", response.Code, response.Body.String())
	}
	var takeover NetworkDefaultsResponse
	if err := json.Unmarshal(response.Body.Bytes(), &takeover); err != nil {
		t.Fatal(err)
	}
	if takeover.GatewayIPv4 != "192.168.1.190" || takeover.Snapshot.Interface != "en7" || takeover.DHCPRangeStart != "192.168.1.100" || takeover.DHCPRangeEnd != "192.168.1.189" || takeover.BypassGateway != "192.168.1.1" || !reflect.DeepEqual(takeover.BypassDNS, servers[:1]) || !reflect.DeepEqual(takeover.Snapshot.DNS, servers) || len(takeover.Blockers) != 0 {
		t.Fatalf("takeover defaults = %#v", takeover)
	}

	servers = servers[1:]
	response = performAuthorized(server, http.MethodGet, "/api/v1/network/defaults?mode=same_wifi_dhcp", nil)
	if err := json.Unmarshal(response.Body.Bytes(), &takeover); err != nil || !reflect.DeepEqual(takeover.BypassDNS, []string{"192.168.1.1"}) || !reflect.DeepEqual(takeover.Snapshot.DNS, servers) {
		t.Fatalf("IPv6-only fallback = %#v, err=%v", takeover, err)
	}
	response = performAuthorized(server, http.MethodGet, "/api/v1/network/defaults?mode=same_lan", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("same-LAN defaults status=%d body=%s", response.Code, response.Body.String())
	}
	var bypass NetworkDefaultsResponse
	if err := json.Unmarshal(response.Body.Bytes(), &bypass); err != nil {
		t.Fatal(err)
	}
	if bypass.GatewayIPv4 != "192.168.1.190" || bypass.DHCPRangeStart != "" || bypass.DHCPRangeEnd != "" || len(bypass.Warnings) != 1 {
		t.Fatalf("bypass defaults = %#v", bypass)
	}
}

func TestNetworkDefaultsDoNotSupportIsolatedLAN(t *testing.T) {
	server := newTestServer(t)
	response := performAuthorized(server, http.MethodGet, "/api/v1/network/defaults?mode=isolated_lan", nil)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "network_defaults_mode_unsupported") {
		t.Fatalf("isolated defaults status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestPreparedRecoveryCanBeDiscardedBeforeNetworkChanges(t *testing.T) {
	server := newTestServer(t)
	if response := performAuthorized(server, http.MethodPost, "/api/v1/recovery/prepare", []byte(`{"network_service":"Wi-Fi"}`)); response.Code != http.StatusOK {
		t.Fatalf("prepare: %d %s", response.Code, response.Body.String())
	}
	response := performAuthorized(server, http.MethodPost, "/api/v1/recovery/discard", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("discard: %d %s", response.Code, response.Body.String())
	}
	state, err := server.store.Recovery()
	if err != nil || state.Stage != RecoveryIdle || state.Required || state.NetworkSnapshot != nil {
		t.Fatalf("recovery=%#v err=%v", state, err)
	}
	if _, err := os.Stat(filepath.Join(server.store.Dir(), "WIFI-DHCP-RECOVERY-CARD.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recovery card still exists: %v", err)
	}
	missing := performAuthorized(server, http.MethodGet, "/api/v1/recovery/card", nil)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing card status=%d body=%s", missing.Code, missing.Body.String())
	}
}

func TestRecoveryPrepareRollsBackWhenOfflineCardCannotBeWritten(t *testing.T) {
	server := newTestServer(t)
	cardPath := filepath.Join(server.store.Dir(), "WIFI-DHCP-RECOVERY-CARD.txt")
	if err := os.Mkdir(cardPath, 0o700); err != nil {
		t.Fatal(err)
	}
	response := performAuthorized(server, http.MethodPost, "/api/v1/recovery/prepare", []byte(`{"network_service":"Wi-Fi"}`))
	if response.Code != http.StatusInternalServerError || !strings.Contains(response.Body.String(), "recovery_card_failed") {
		t.Fatalf("prepare status=%d body=%s", response.Code, response.Body.String())
	}
	state, err := server.store.Recovery()
	if err != nil || state.Stage != RecoveryIdle || state.Required || state.NetworkSnapshot != nil {
		t.Fatalf("recovery=%#v err=%v", state, err)
	}
}

func TestPreparedRecoveryDiscardIsRejectedAfterNetworkChangesBegin(t *testing.T) {
	server, _ := newTestServerWithNetwork(t)
	if response := performAuthorized(server, http.MethodPost, "/api/v1/recovery/prepare", []byte(`{"network_service":"Wi-Fi"}`)); response.Code != http.StatusOK {
		t.Fatalf("prepare: %d %s", response.Code, response.Body.String())
	}
	if response := performAuthorized(server, http.MethodPost, "/api/v1/network/apply-static", nil); response.Code != http.StatusOK {
		t.Fatalf("apply static: %d %s", response.Code, response.Body.String())
	}
	response := performAuthorized(server, http.MethodPost, "/api/v1/recovery/discard", nil)
	if response.Code != http.StatusConflict {
		t.Fatalf("discard status=%d body=%s", response.Code, response.Body.String())
	}
	state, _ := server.store.Recovery()
	if state.Stage != RecoveryMacStatic || !state.Required {
		t.Fatalf("recovery=%#v", state)
	}
}

func TestGenericRecoveryPostCannotSkipSafetyChecks(t *testing.T) {
	server := newTestServer(t)
	body, _ := json.Marshal(RecoveryUpdate{Stage: RecoveryRouterDHCPDisabledConfirmed})
	response := performAuthorized(server, http.MethodPost, "/api/v1/recovery", body)
	if response.Code != http.StatusOK {
		t.Fatalf("recovery status=%d body=%s", response.Code, response.Body.String())
	}
	state, _ := server.store.Recovery()
	if state.Stage != RecoveryIdle {
		t.Fatalf("generic update advanced to %s", state.Stage)
	}
}

func TestSameWiFiNetworkRecoveryFlow(t *testing.T) {
	server, network := newTestServerWithNetwork(t)
	if response := performAuthorized(server, http.MethodPost, "/api/v1/recovery/prepare", []byte(`{"network_service":"Wi-Fi"}`)); response.Code != http.StatusOK {
		t.Fatalf("prepare: %d %s", response.Code, response.Body.String())
	}
	if response := performAuthorized(server, http.MethodPost, "/api/v1/network/apply-static", nil); response.Code != http.StatusOK {
		t.Fatalf("static: %d %s", response.Code, response.Body.String())
	}
	if network.manual.IPv4 != "192.168.1.20" {
		t.Fatalf("manual=%#v", network.manual)
	}
	network.servers = []string{}
	if response := performAuthorized(server, http.MethodPost, "/api/v1/network/dhcp-probe", nil); response.Code != http.StatusOK {
		t.Fatalf("probe: %d %s", response.Code, response.Body.String())
	}
	state, _ := server.store.Recovery()
	if state.Stage != RecoveryRouterDHCPDisabledConfirmed {
		t.Fatalf("stage=%s", state.Stage)
	}
	state.Stage = RecoveryGatewayStopped
	_ = server.store.SaveRecovery(state)
	network.servers = []string{"192.168.1.1"}
	if response := performAuthorized(server, http.MethodPost, "/api/v1/recovery/router-restored", nil); response.Code != http.StatusOK {
		t.Fatalf("router restored: %d %s", response.Code, response.Body.String())
	}
	if response := performAuthorized(server, http.MethodPost, "/api/v1/network/restore-dhcp", nil); response.Code != http.StatusOK {
		t.Fatalf("restore DHCP: %d %s", response.Code, response.Body.String())
	}
	state, _ = server.store.Recovery()
	if state.Stage != RecoveryComplete || state.Required || !network.dhcpRestored {
		t.Fatalf("final state=%#v network=%#v", state, network)
	}
}

func TestAbandonTakeoverRestoresMacDHCPWhenServerAnswers(t *testing.T) {
	server, network := newTestServerWithNetwork(t)
	state := RecoveryState{
		SchemaVersion: 1,
		Stage:         RecoveryMacStatic,
		Topology:      config.GatewayModeSameWiFiDHCP,
		Required:      true,
		NetworkSnapshot: &macosnetwork.Snapshot{
			NetworkService: "Wi-Fi",
			Interface:      "en0",
		},
	}
	if err := server.store.SaveRecovery(state); err != nil {
		t.Fatal(err)
	}
	network.servers = []string{"192.168.1.1"}

	response := performAuthorized(server, http.MethodPost, "/api/v1/recovery/abandon-takeover", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("abandon status=%d body=%s", response.Code, response.Body.String())
	}
	state, _ = server.store.Recovery()
	if state.Stage != RecoveryComplete || state.Required || !network.dhcpRestored {
		t.Fatalf("state=%#v network=%#v", state, network)
	}
	if !strings.Contains(state.RecoveryNotes, "takeover abandoned") {
		t.Fatalf("notes=%q", state.RecoveryNotes)
	}
}

func TestAbandonTakeoverFinishesStaticWhenNoServerAnswers(t *testing.T) {
	server, network := newTestServerWithNetwork(t)
	state := RecoveryState{
		SchemaVersion: 1,
		Stage:         RecoveryRouterDHCPDisabledConfirmed,
		Topology:      config.GatewayModeSameWiFiDHCP,
		Required:      true,
		NetworkSnapshot: &macosnetwork.Snapshot{
			NetworkService: "Wi-Fi",
			Interface:      "en0",
		},
	}
	if err := server.store.SaveRecovery(state); err != nil {
		t.Fatal(err)
	}
	network.servers = []string{}

	response := performAuthorized(server, http.MethodPost, "/api/v1/recovery/abandon-takeover", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("abandon status=%d body=%s", response.Code, response.Body.String())
	}
	state, _ = server.store.Recovery()
	if state.Stage != RecoveryCompleteStatic || state.Required || network.dhcpRestored {
		t.Fatalf("state=%#v network=%#v", state, network)
	}
	if !strings.Contains(state.RecoveryNotes, "remains on fixed IPv4") {
		t.Fatalf("notes=%q", state.RecoveryNotes)
	}
}

func TestFailedSameWiFiStartPreservesRetryOrAbandonRecovery(t *testing.T) {
	server := newTestServer(t)
	state := RecoveryState{
		SchemaVersion: 1,
		Stage:         RecoveryRouterDHCPDisabledConfirmed,
		Topology:      config.GatewayModeSameWiFiDHCP,
		Required:      true,
		NetworkSnapshot: &macosnetwork.Snapshot{
			NetworkService: "Wi-Fi",
			Interface:      "en0",
		},
	}
	if err := server.store.SaveRecovery(state); err != nil {
		t.Fatal(err)
	}
	server.recordStartRecoveryFailure(config.GatewayModeSameWiFiDHCP, state, errors.New("TUN route conflict via utun42"))
	state, _ = server.store.Recovery()
	if state.Stage != RecoveryRouterDHCPDisabledConfirmed || !state.Required || !strings.Contains(state.RecoveryNotes, "retry") || !strings.Contains(state.RecoveryNotes, "utun42") {
		t.Fatalf("state=%#v", state)
	}
}

func TestApplyStaticWarnsWhenMacStillUsesDHCP(t *testing.T) {
	server, network := newTestServerWithNetwork(t)
	if response := performAuthorized(server, http.MethodPost, "/api/v1/recovery/prepare", []byte(`{"network_service":"Wi-Fi"}`)); response.Code != http.StatusOK {
		t.Fatalf("prepare: %d %s", response.Code, response.Body.String())
	}
	server.discoverNetwork = func(context.Context, string, string) (macosnetwork.Snapshot, error) {
		return macosnetwork.Snapshot{NetworkService: "Wi-Fi", Interface: "en0", IPv4Mode: macosnetwork.IPv4ModeDHCP, IPv4: "192.168.1.10", SubnetMask: "255.255.255.0", Router: "192.168.1.1"}, nil
	}

	response := performAuthorized(server, http.MethodPost, "/api/v1/network/apply-static", nil)
	if response.Code != http.StatusBadGateway || !strings.Contains(response.Body.String(), "static_ipv4_not_applied") || !strings.Contains(response.Body.String(), "Mac 仍未使用预期的固定 IPv4 192.168.1.20") {
		t.Fatalf("apply static status=%d body=%s", response.Code, response.Body.String())
	}
	if network.manual.IPv4 != "192.168.1.20" {
		t.Fatalf("manual setup was not attempted: %#v", network.manual)
	}
	state, _ := server.store.Recovery()
	if state.Stage != RecoveryApplyingStatic {
		t.Fatalf("unverified fixed IPv4 lost the pending transition: %s", state.Stage)
	}
}

func TestManualRecoveryFinishRequiresExplicitConfirmation(t *testing.T) {
	server, network := newTestServerWithNetwork(t)
	state := RecoveryState{
		Stage: RecoveryGatewayStopped, Required: true,
		NetworkSnapshot: &macosnetwork.Snapshot{NetworkService: "Wi-Fi", Interface: "en0"},
	}
	if err := server.store.SaveRecovery(state); err != nil {
		t.Fatal(err)
	}

	response := performAuthorized(server, http.MethodPost, "/api/v1/recovery/manual-finish", []byte(`{"router_dhcp_restored_confirmed":false}`))
	if response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("manual finish status=%d body=%s", response.Code, response.Body.String())
	}
	state, _ = server.store.Recovery()
	if state.Stage != RecoveryGatewayStopped || !state.Required || network.dhcpRestored {
		t.Fatalf("manual fallback advanced without confirmation: state=%#v network=%#v", state, network)
	}
}

func TestManualRecoveryFinishRestoresMacDHCPAndRecordsOverride(t *testing.T) {
	server, network := newTestServerWithNetwork(t)
	state := RecoveryState{
		Stage: RecoveryGatewayStopped, Required: true, RecoveryNotes: "client evidence saved",
		NetworkSnapshot: &macosnetwork.Snapshot{NetworkService: "Wi-Fi", Interface: "en0"},
	}
	if err := server.store.SaveRecovery(state); err != nil {
		t.Fatal(err)
	}

	response := performAuthorized(server, http.MethodPost, "/api/v1/recovery/manual-finish", []byte(`{"router_dhcp_restored_confirmed":true}`))
	if response.Code != http.StatusOK {
		t.Fatalf("manual finish status=%d body=%s", response.Code, response.Body.String())
	}
	state, _ = server.store.Recovery()
	if state.Stage != RecoveryComplete || state.Required || !network.dhcpRestored {
		t.Fatalf("manual finish state=%#v network=%#v", state, network)
	}
	if !strings.Contains(state.RecoveryNotes, "OFFER evidence skipped") || !strings.Contains(state.RecoveryNotes, "client evidence saved") {
		t.Fatalf("manual finish notes=%q", state.RecoveryNotes)
	}
}

func TestRecoveryCanFinishWithStaticIPv4WithoutDHCPActions(t *testing.T) {
	for _, stage := range []string{RecoveryGatewayStopped, RecoveryRouterDHCPRestored} {
		t.Run(stage, func(t *testing.T) {
			server, network := newTestServerWithNetwork(t)
			state := RecoveryState{
				Stage: stage, Required: true, RecoveryNotes: "gateway stopped",
				NetworkSnapshot: &macosnetwork.Snapshot{NetworkService: "Wi-Fi", Interface: "en0"},
			}
			if err := server.store.SaveRecovery(state); err != nil {
				t.Fatal(err)
			}

			response := performAuthorized(server, http.MethodPost, "/api/v1/recovery/keep-static", []byte(`{"keep_static_confirmed":false}`))
			if response.Code != http.StatusUnprocessableEntity {
				t.Fatalf("unconfirmed keep-static status=%d body=%s", response.Code, response.Body.String())
			}
			response = performAuthorized(server, http.MethodPost, "/api/v1/recovery/keep-static", []byte(`{"keep_static_confirmed":true}`))
			if response.Code != http.StatusOK {
				t.Fatalf("keep-static status=%d body=%s", response.Code, response.Body.String())
			}
			state, _ = server.store.Recovery()
			if state.Stage != RecoveryCompleteStatic || state.Required || network.dhcpRestored || network.probeCount != 0 {
				t.Fatalf("keep-static state=%#v network=%#v", state, network)
			}
			if !strings.Contains(state.RecoveryNotes, "Mac kept static IPv4") || !strings.Contains(state.RecoveryNotes, "gateway stopped") {
				t.Fatalf("keep-static notes=%q", state.RecoveryNotes)
			}
		})
	}
}

func TestRecoveryPrepareRejectsGatewayIPv4OutsideRouterSubnet(t *testing.T) {
	server, _ := newTestServerWithNetwork(t)
	cfg, err := config.Load(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Gateway.LANIP = "192.168.50.1"
	cfg.DNS.Listen = cfg.Gateway.LANIP
	cfg.DHCP.RangeStart, cfg.DHCP.RangeEnd = "192.168.50.100", "192.168.50.199"
	if err := os.WriteFile(server.configPath, []byte(config.Render(cfg)), 0o600); err != nil {
		t.Fatal(err)
	}

	response := performAuthorized(server, http.MethodPost, "/api/v1/recovery/prepare", []byte(`{"network_service":"Wi-Fi"}`))
	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), "configured Mac LAN IPv4 192.168.50.1") {
		t.Fatalf("prepare status=%d body=%s", response.Code, response.Body.String())
	}
	state, _ := server.store.Recovery()
	if state.Stage != RecoveryIdle || state.Required {
		t.Fatalf("recovery state=%#v", state)
	}
	if _, err := os.Stat(filepath.Join(server.store.Dir(), "WIFI-DHCP-RECOVERY-CARD.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("prepared recovery card was not cleared: %v", err)
	}
}

func TestRecoveryPrepareRequiresSavedSameWiFiTopology(t *testing.T) {
	server, _ := newTestServerWithNetwork(t)
	cfg, err := config.Load(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Gateway.Mode = config.GatewayModeIsolatedLAN
	if err := os.WriteFile(server.configPath, []byte(config.Render(cfg)), 0o600); err != nil {
		t.Fatal(err)
	}

	response := performAuthorized(server, http.MethodPost, "/api/v1/recovery/prepare", []byte(`{"network_service":"Wi-Fi"}`))
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "same_wifi_config_required") {
		t.Fatalf("prepare status=%d body=%s", response.Code, response.Body.String())
	}
	state, _ := server.store.Recovery()
	if state.Stage != RecoveryIdle || state.Required {
		t.Fatalf("recovery state=%#v", state)
	}
}

func TestControlConfigCanCorrectPreparedRecoveryBeforeNetworkChanges(t *testing.T) {
	server, _ := newTestServerWithNetwork(t)
	if response := performAuthorized(server, http.MethodPost, "/api/v1/recovery/prepare", []byte(`{"network_service":"Wi-Fi"}`)); response.Code != http.StatusOK {
		t.Fatalf("prepare: %d %s", response.Code, response.Body.String())
	}
	get := performAuthorized(server, http.MethodGet, "/api/v1/config", nil)
	if get.Code != http.StatusOK {
		t.Fatalf("config: %d %s", get.Code, get.Body.String())
	}
	var current ControlConfig
	if err := json.Unmarshal(get.Body.Bytes(), &current); err != nil {
		t.Fatal(err)
	}
	current.Gateway.LANIP, current.DNS.Listen = "192.168.1.21", "192.168.1.21"
	payload, _ := json.Marshal(current)
	request := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:61767/api/v1/config", bytes.NewReader(payload))
	request.Host = "127.0.0.1:61767"
	request.Header.Set("Authorization", "Bearer "+server.token)
	request.Header.Set("If-Match", `"`+current.Revision+`"`)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("config update: %d %s", response.Code, response.Body.String())
	}
	state, _ := server.store.Recovery()
	if state.Stage != RecoveryIdle || state.Required {
		t.Fatalf("recovery state=%#v", state)
	}
	if _, err := os.Stat(filepath.Join(server.store.Dir(), "WIFI-DHCP-RECOVERY-CARD.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("prepared recovery card was not cleared after config save: %v", err)
	}
}

func TestTailscaleEndpointNeverReturnsStoredAuthKey(t *testing.T) {
	server := newTestServer(t)
	authKeyPath, stateDir := tailscaleManagedPaths(server.configPath)
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "tailscaled.state"), []byte("state"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(authKeyPath, []byte("tskey-auth-must-not-leak\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	body = append(body, []byte(`tailscale:
  enabled: true
  display_name: "Home Tailnet"
  hostname: "opensurge-home"
  control_url: "https://controlplane.tailscale.com"
  auth_key_file: "`+authKeyPath+`"
  state_dir: "`+stateDir+`"
  allow_mac: true
`)...)
	if err := os.WriteFile(server.configPath, body, 0o600); err != nil {
		t.Fatal(err)
	}

	response := performAuthorized(server, http.MethodGet, "/api/v1/tailscale", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if strings.Contains(response.Body.String(), "tskey-auth-must-not-leak") || strings.Contains(response.Body.String(), "auth_key\"") {
		t.Fatalf("Tailscale response leaked the write-only key: %s", response.Body.String())
	}
	var payload TailscaleResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if !payload.AuthKeyPresent || !payload.IdentityPresent || payload.Settings.DisplayName != "Home Tailnet" {
		t.Fatalf("Tailscale response = %#v", payload)
	}
}

func TestTailscaleUpdateRejectsNativeSubnetRouteConflictBeforeReload(t *testing.T) {
	server := newTestServer(t)
	cfg, err := config.Load(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	paths := runtime.NewPaths(cfg)
	if err := os.MkdirAll(filepath.Dir(paths.StateFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := runtime.SaveState(paths.StateFile, runtime.State{PIDMihomo: os.Getpid(), StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	server.fetchTUNRuntime = func(context.Context, config.Config) (mihomo.TUNRuntimeState, error) {
		return mihomo.TUNRuntimeState{Enabled: true, Device: "utun123"}, nil
	}
	server.lookupRoute = func(context.Context, string) (macosnetwork.RouteSelection, error) {
		return macosnetwork.RouteSelection{Interface: "utun5", Prefix: "192.168.64.0/24"}, nil
	}
	runner := &recordingTailscaleConfigurationRunner{}
	server.configRunner = runner
	payload, _ := json.Marshal(TailscaleUpdateRequest{TailscaleSettings: TailscaleSettings{
		Enabled: true, AcceptRoutes: true, SubnetRoutes: []string{"192.168.64.0/24"},
	}})
	request := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:61767/api/v1/tailscale", bytes.NewReader(payload))
	request.Host = "127.0.0.1:61767"
	request.Header.Set("Authorization", "Bearer "+server.token)
	request.Header.Set("If-Match", `"`+fileDigest(server.configPath)+`"`)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusConflict || !containsAll(response.Body.String(), `"code":"tailscale_route_conflict"`, "192.168.64.0/24", "utun5") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if runner.called {
		t.Fatal("Tailscale configuration runner was called after route conflict preflight")
	}
}

func TestSafeDialRejectsLoopback(t *testing.T) {
	ctx := t.Context()
	_, err := safeDialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", "443"))
	if err == nil {
		t.Fatal("safeDialContext() accepted loopback")
	}
}

func TestStoreTokenPermissions(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.Ensure(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Token(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(store.Dir(), "control-token"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("token mode=%o", info.Mode().Perm())
	}
}

func TestOperationHistoryIsNewestFirstAndLimited(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.Ensure(); err != nil {
		t.Fatal(err)
	}
	older := Operation{ID: "older", Kind: "start", State: "succeeded", UpdatedAt: time.Now().Add(-time.Minute)}
	newer := Operation{ID: "newer", Kind: "stop", State: "failed", UpdatedAt: time.Now()}
	if err := store.SaveOperation(older); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveOperation(newer); err != nil {
		t.Fatal(err)
	}
	operations, err := store.Operations(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(operations) != 1 || operations[0].ID != "newer" {
		t.Fatalf("operations=%#v", operations)
	}
}

func TestHelperRejectsUserOwnedConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("gateway: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 {
		t.Skip("test requires a non-root process")
	}
	if err := requireRootOwnedConfig(path); err == nil {
		t.Fatal("requireRootOwnedConfig() accepted a user-owned file")
	}
}

func TestHelperRejectsActionOutsideWhitelist(t *testing.T) {
	serverConn, clientConn := net.Pipe()
	defer clientConn.Close()
	go handleHelperConn(t.Context(), serverConn, t.TempDir())
	if err := json.NewEncoder(clientConn).Encode(HelperRequest{Action: "shell"}); err != nil {
		t.Fatal(err)
	}
	var response HelperResponse
	if err := json.NewDecoder(clientConn).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if response.OK || response.Error != "action is not allowed" {
		t.Fatalf("response = %#v", response)
	}
}

func TestHelperAllowlistIncludesNamedLifecycleActions(t *testing.T) {
	if !helperActionAllowed("reload") {
		t.Fatal("reload is not available to the privileged helper")
	}
	if !helperActionAllowed("restart-mihomo") {
		t.Fatal("restart-mihomo is not available to the privileged helper")
	}
	if !helperActionAllowed("sleep-prevention-hold") {
		t.Fatal("sleep-prevention-hold is not available to the privileged helper")
	}
	for _, action := range []string{"hot-reload", "restart", "shell"} {
		if helperActionAllowed(action) {
			t.Fatalf("unexpected helper action %q", action)
		}
	}
}

func TestHelperRestartMihomoDefersInvalidDesiredDevicePolicy(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(filepath.Join(dir, "device-policy.json"), []byte("{invalid-json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte("device_policy:\n  file: ./device-policy.json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"restart-mihomo", "policy-workspace", "policy-workspace-hold"} {
		if _, err := loadHelperConfig(action, configPath); err != nil {
			t.Fatalf("%s runtime config error=%v", action, err)
		}
	}
	if _, err := loadHelperConfig("start", configPath); err == nil {
		t.Fatal("start accepted an invalid desired device policy")
	}
}

func TestHelperGatewayLifecycleActionsExcludePolicyWorkspace(t *testing.T) {
	for _, action := range []string{"start", "stop", "reload", "restart-mihomo"} {
		if !helperGatewayLifecycleAction(action) {
			t.Fatalf("lifecycle action %q was not serialized", action)
		}
	}
	for _, action := range []string{"policy-workspace", "policy-workspace-hold", "config-apply-profile"} {
		if helperGatewayLifecycleAction(action) {
			t.Fatalf("non-lifecycle action %q was classified as a gateway transition", action)
		}
	}
}

func TestReconcilePreparedPolicyEngineAllowsMissingInstallationConfig(t *testing.T) {
	if err := reconcilePreparedPolicyEngine(t.TempDir()); err != nil {
		t.Fatalf("missing installation config should not block helper startup: %v", err)
	}
}

func TestTrustedPathRejectsEscapesAndUserOwnedFiles(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "mihomo")
	if err := os.WriteFile(outside, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := trustedPathWithinRoot(outside, root); err == nil {
		t.Fatal("outside path was accepted")
	}
	inside := filepath.Join(root, "mihomo")
	if err := os.WriteFile(inside, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 {
		if err := requireTrustedFile(inside, root, true); err == nil {
			t.Fatal("user-owned executable was accepted")
		}
	}
}

func TestPublicSourcesKeepsEmptyArray(t *testing.T) {
	if sources := publicSources([]Source{}, t.TempDir()); sources == nil {
		t.Fatal("publicSources returned nil for an empty collection")
	}
}

func TestPublicSourcesNormalizesCurrentAndHistoricalInventory(t *testing.T) {
	public := publicSources([]Source{{
		Inventory: Inventory{},
		Versions:  []SourceVersion{{Inventory: Inventory{}}},
	}}, t.TempDir())
	data, err := json.Marshal(public)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"proxies", "proxy_providers", "proxy_groups", "rule_providers", "warnings"} {
		if strings.Contains(string(data), `"`+field+`":null`) {
			t.Fatalf("public source contains null %s: %s", field, data)
		}
	}
}

func TestPublicSourcesRedactsFetchURLAndPath(t *testing.T) {
	public := publicSources([]Source{{Origin: "https://example.com/profile", FetchURL: "https://token@example.com/profile?secret=1", SnapshotPath: "/private/source.yaml", SnapshotDisplayPath: "/injected/path.yaml"}}, t.TempDir())
	if public[0].FetchURL != "" || public[0].SnapshotPath != "" {
		t.Fatalf("public source leaked private fields: %#v", public[0])
	}
	if public[0].SnapshotDisplayPath != "" {
		t.Fatalf("untrusted source path received a display location: %#v", public[0])
	}
}

func TestPublicSourcesAddsManagedDisplayPath(t *testing.T) {
	server := newTestServer(t)
	source, err := server.importReader("dg5.org-0715", "mihomo_profile", "file:dg5.yaml", strings.NewReader("rules:\n  - MATCH,DIRECT\n"))
	if err != nil {
		t.Fatal(err)
	}
	public := publicSources([]Source{source}, server.store.Dir())
	if public[0].SnapshotPath != "" {
		t.Fatalf("public source leaked the absolute snapshot path: %#v", public[0])
	}
	want := filepath.Join("OpenSurge", "sources", source.ID, source.Digest+".yaml")
	if public[0].SnapshotDisplayPath != want {
		t.Fatalf("snapshot display path=%q want=%q", public[0].SnapshotDisplayPath, want)
	}
}

func TestHTTPSSourceMetadataNeverPersistsFetchURL(t *testing.T) {
	server := newTestServer(t)
	source, err := server.importReader("subscription", "mihomo_profile", "https://example.com/profile", strings.NewReader("rules:\n  - MATCH,DIRECT\n"))
	if err != nil {
		t.Fatal(err)
	}
	if source.FetchURL != "" {
		t.Fatal("import result retained a fetch URL")
	}
	stored, err := server.store.Sources()
	if err != nil || len(stored) != 1 || stored[0].FetchURL != "" {
		t.Fatalf("stored sources = %#v err=%v", stored, err)
	}
}

func TestLegacySourceCredentialMigratesOutOfJSON(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.Ensure(); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSources([]Source{{ID: "source-1", FetchURL: "https://token@example.com/profile?secret=1"}}); err != nil {
		t.Fatal(err)
	}
	credentials := &memoryCredentialStore{}
	if err := migrateSourceCredentials(t.Context(), store, credentials); err != nil {
		t.Fatal(err)
	}
	if value, err := credentials.Get(t.Context(), "source-1"); err != nil || value != "https://token@example.com/profile?secret=1" {
		t.Fatalf("credential=%q err=%v", value, err)
	}
	sources, err := store.Sources()
	if err != nil || sources[0].FetchURL != "" {
		t.Fatalf("sources=%#v err=%v", sources, err)
	}
	raw, err := os.ReadFile(filepath.Join(store.Dir(), "sources.json"))
	if err != nil || strings.Contains(string(raw), "secret=1") {
		t.Fatalf("legacy secret remains: %s err=%v", raw, err)
	}
}

func TestSourceRefreshPreservesAppliedVersionAndBuildsInventoryDiff(t *testing.T) {
	server := newTestServer(t)
	first, err := server.importReader("home", "mihomo_profile", "file:home.yaml", strings.NewReader("proxies:\n  - {name: old, type: direct}\nproxy-groups:\n  - {name: Main, type: select, proxies: [DIRECT]}\nrules:\n  - MATCH,DIRECT\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadRuntime(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Mihomo.ProfileMode = config.MihomoProfileModeImported
	cfg.Mihomo.Profile = first.SnapshotPath
	if err := os.WriteFile(server.configPath, []byte(config.Render(cfg)), 0o600); err != nil {
		t.Fatal(err)
	}
	paths := runtime.NewPaths(cfg)
	if err := os.MkdirAll(paths.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := runtime.SaveState(paths.StateFile, runtime.State{ProfileDigest: first.Digest, StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	second, err := server.importReader("home", "mihomo_profile", "file:home.yaml", strings.NewReader("proxies:\n  - {name: new, type: direct}\nproxy-groups:\n  - {name: Main, type: select, proxies: [DIRECT]}\nrules:\n  - DOMAIN,example.com,DIRECT\n  - MATCH,DIRECT\n"))
	if err != nil {
		t.Fatal(err)
	}
	if second.Applied || len(second.Versions) != 1 || !second.Versions[0].Applied {
		t.Fatalf("versions = %#v", second)
	}
	if second.Diff.PreviousDigest != first.Digest || len(second.Diff.ProxiesAdded) != 1 || second.Diff.ProxiesAdded[0] != "new" || second.Diff.RuleCountDelta != 1 {
		t.Fatalf("diff = %#v", second.Diff)
	}
	public := publicSources([]Source{second}, server.store.Dir())[0]
	if public.Versions[0].SnapshotPath != "" {
		t.Fatal("public version leaked snapshot path")
	}
}

func TestSourceSnapshotFileActionsRevealAndExport(t *testing.T) {
	server := newTestServer(t)
	sourceBody := "proxies:\n  - {name: edge, type: http, server: 127.0.0.1, port: 18080}\nrules:\n  - MATCH,edge\n"
	source, err := server.importReader("dg5.org-0715", "mihomo_profile", "file:dg5.yaml", strings.NewReader(sourceBody))
	if err != nil {
		t.Fatal(err)
	}
	revealed := []string{}
	server.revealInFinder = func(_ context.Context, path string) error {
		revealed = append(revealed, path)
		return nil
	}

	locationResponse := performAuthorized(server, http.MethodGet, "/api/v1/sources/"+source.ID+"/snapshot-location", nil)
	if locationResponse.Code != http.StatusOK {
		t.Fatalf("location status=%d body=%s", locationResponse.Code, locationResponse.Body.String())
	}
	var location SourceSnapshotFile
	if err := json.Unmarshal(locationResponse.Body.Bytes(), &location); err != nil {
		t.Fatal(err)
	}
	if location.Kind != "managed_snapshot" || location.Path != source.SnapshotPath || location.DisplayPath == "" {
		t.Fatalf("location=%#v", location)
	}

	revealResponse := performAuthorized(server, http.MethodPost, "/api/v1/sources/"+source.ID+"/reveal", nil)
	if revealResponse.Code != http.StatusOK || len(revealed) != 1 || revealed[0] != source.SnapshotPath {
		t.Fatalf("reveal status=%d body=%s paths=%v", revealResponse.Code, revealResponse.Body.String(), revealed)
	}

	exportResponse := performAuthorized(server, http.MethodPost, "/api/v1/sources/"+source.ID+"/export", nil)
	if exportResponse.Code != http.StatusCreated {
		t.Fatalf("export status=%d body=%s", exportResponse.Code, exportResponse.Body.String())
	}
	var exported SourceSnapshotFile
	if err := json.Unmarshal(exportResponse.Body.Bytes(), &exported); err != nil {
		t.Fatal(err)
	}
	if exported.Kind != "editable_export" || !strings.HasPrefix(exported.Path, filepath.Join(server.store.Dir(), "exports")+string(os.PathSeparator)) {
		t.Fatalf("exported=%#v", exported)
	}
	if !strings.HasPrefix(filepath.Base(exported.Path), "dg5.org-0715-"+source.Digest[:8]+"-") || filepath.Ext(exported.Path) != ".yaml" {
		t.Fatalf("export filename=%q", filepath.Base(exported.Path))
	}
	data, err := os.ReadFile(exported.Path)
	if err != nil || string(data) != sourceBody {
		t.Fatalf("exported data=%q err=%v", data, err)
	}
	info, err := os.Stat(exported.Path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("exported mode=%v", info.Mode().Perm())
	}
	if len(revealed) != 2 || revealed[1] != exported.Path {
		t.Fatalf("Finder reveal paths=%v", revealed)
	}
}

func TestSourceSnapshotActionsRejectModifiedManagedFile(t *testing.T) {
	server := newTestServer(t)
	source, err := server.importReader("home", "mihomo_profile", "file:home.yaml", strings.NewReader("rules:\n  - MATCH,DIRECT\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source.SnapshotPath, []byte("rules:\n  - MATCH,REJECT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	called := false
	server.revealInFinder = func(context.Context, string) error {
		called = true
		return nil
	}
	response := performAuthorized(server, http.MethodPost, "/api/v1/sources/"+source.ID+"/reveal", nil)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "source_snapshot_unavailable") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if called {
		t.Fatal("Finder was opened for a modified managed snapshot")
	}
}

func TestSourcePreviewAndApplyRejectModifiedManagedFile(t *testing.T) {
	server := newTestServer(t)
	source, err := server.importReader("home", "mihomo_profile", "file:home.yaml", strings.NewReader("proxy-groups:\n  - {name: Main, type: select, proxies: [DIRECT]}\nrules:\n  - MATCH,Main\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source.SnapshotPath, []byte("rules:\n  - MATCH,REJECT\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	preview := performAuthorized(server, http.MethodGet, "/api/v1/sources/"+source.ID+"/preview", nil)
	if preview.Code != http.StatusConflict || !strings.Contains(preview.Body.String(), "source_snapshot_unavailable") {
		t.Fatalf("preview status=%d body=%s", preview.Code, preview.Body.String())
	}

	recorder := &recordingConfigurationRunner{}
	server.configRunner = recorder
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:61767/api/v1/sources/"+source.ID+"/apply", nil)
	request.Host = "127.0.0.1:61767"
	request.Header.Set("Authorization", "Bearer "+server.token)
	request.Header.Set("If-Match", `"`+fileDigest(server.configPath)+`"`)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "source_snapshot_unavailable") {
		t.Fatalf("apply status=%d body=%s", response.Code, response.Body.String())
	}
	if len(recorder.profilePayload) != 0 {
		t.Fatalf("modified snapshot reached configuration runner: %q", recorder.profilePayload)
	}
}

func TestProfileAppliedStateIgnoresPreviousBootRuntime(t *testing.T) {
	server := newTestServer(t)
	source, err := server.importReader("home", "mihomo_profile", "file:home.yaml", strings.NewReader("proxy-groups:\n  - {name: Main, type: select, proxies: [DIRECT]}\nrules:\n  - MATCH,Main\n"))
	if err != nil {
		t.Fatal(err)
	}
	document := mihomo.DefaultProfileOverlayDocument()
	document.Enabled = true
	overlay, err := mihomo.RenderProfileOverlay(document)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.store.SaveProfileOverlay(overlay); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Mihomo.ProfileMode = config.MihomoProfileModeImported
	cfg.Mihomo.Profile = source.SnapshotPath
	cfg.Mihomo.ProfileSourceDigest = source.Digest
	cfg.Mihomo.ProfileOverlayDigest = mihomo.ProfileOverlayDigest(overlay)
	if err := os.WriteFile(server.configPath, []byte(config.Render(cfg)), 0o600); err != nil {
		t.Fatal(err)
	}
	desired, err := config.MihomoProfileDigest(cfg)
	if err != nil {
		t.Fatal(err)
	}
	paths := runtime.NewPaths(cfg)
	if err := runtime.Ensure(paths); err != nil {
		t.Fatal(err)
	}
	if err := runtime.SaveState(paths.StateFile, runtime.State{BootSessionID: "previous-boot", ProfileDigest: desired}); err != nil {
		t.Fatal(err)
	}

	response, err := server.profileOverlayResponse()
	if err != nil {
		t.Fatal(err)
	}
	if !response.Desired || response.Applied {
		t.Fatalf("overlay state desired=%v applied=%v, want desired only", response.Desired, response.Applied)
	}
	listed := server.decorateSourceStates([]Source{source})
	if len(listed) != 1 || !listed[0].Desired || listed[0].Applied {
		t.Fatalf("source state=%#v, want desired but not applied", listed)
	}
}

func TestSourceExportKeepsCopyWhenFinderRevealFails(t *testing.T) {
	server := newTestServer(t)
	source, err := server.importReader("home", "mihomo_profile", "file:home.yaml", strings.NewReader("rules:\n  - MATCH,DIRECT\n"))
	if err != nil {
		t.Fatal(err)
	}
	server.revealInFinder = func(context.Context, string) error {
		return errors.New("Finder unavailable")
	}
	response := performAuthorized(server, http.MethodPost, "/api/v1/sources/"+source.ID+"/export", nil)
	if response.Code != http.StatusInternalServerError || !strings.Contains(response.Body.String(), "editable copy was exported") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	exports, err := filepath.Glob(filepath.Join(server.store.Dir(), "exports", "*.yaml"))
	if err != nil || len(exports) != 1 {
		t.Fatalf("exports=%v err=%v", exports, err)
	}
	if data, err := os.ReadFile(exports[0]); err != nil || string(data) != "rules:\n  - MATCH,DIRECT\n" {
		t.Fatalf("exported data=%q err=%v", data, err)
	}
}

func TestSourceApplyDelegatesAuthoritativeEngineValidationToRunner(t *testing.T) {
	server := newTestServer(t)
	source, err := server.importReader("home", "mihomo_profile", "file:home.yaml", strings.NewReader("rules:\n  - MATCH,DIRECT\n"))
	if err != nil {
		t.Fatal(err)
	}
	revision := fileDigest(server.configPath)
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:61767/api/v1/sources/"+source.ID+"/apply", nil)
	request.Host = "127.0.0.1:61767"
	request.SetPathValue("id", source.ID)
	request.Header.Set("Authorization", "Bearer "+server.token)
	request.Header.Set("If-Match", `"`+revision+`"`)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("apply status=%d body=%s", response.Code, response.Body.String())
	}

	server.configRunner = fakeConfigurationRunner{profileErr: errors.New("mihomo config validation failed: geodata unavailable")}
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), "mihomo_validation_failed") {
		t.Fatalf("engine failure status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestGlobalProfileOverlaySaveDecoratesSourcesAndPreviewsFinalConfig(t *testing.T) {
	server := newTestServer(t)
	source, err := server.importReader("home", "mihomo_profile", "file:home.yaml", strings.NewReader(`proxies:
  - {name: edge, type: http, server: 127.0.0.1, port: 18080}
proxy-groups:
  - {name: Main, type: select, proxies: [edge, DIRECT]}
rules:
  - DOMAIN,source.example,Main
  - MATCH,DIRECT
`))
	if err != nil {
		t.Fatal(err)
	}

	get := performAuthorized(server, http.MethodGet, "/api/v1/profile-overlay", nil)
	if get.Code != http.StatusOK {
		t.Fatalf("get overlay status=%d body=%s", get.Code, get.Body.String())
	}
	var initial ProfileOverlayResponse
	if err := json.Unmarshal(get.Body.Bytes(), &initial); err != nil {
		t.Fatal(err)
	}
	if initial.Document.Enabled || initial.Revision == "" {
		t.Fatalf("initial overlay = %#v", initial)
	}

	overlayYAML := `schema-version: 1
enabled: true
rules:
  prepend:
    - DOMAIN,first.example,DIRECT
  append-before-match:
    - DOMAIN,last.example,Main
proxies:
  add:
    - name: LAN-Proxy
      type: socks5
      server: 192.168.1.10
      port: 1080
proxy-groups:
  patch:
    - name: Main
      append-proxies:
        - LAN-Proxy
`
	body, _ := json.Marshal(ProfileOverlaySaveRequest{YAML: &overlayYAML})
	request := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:61767/api/v1/profile-overlay", bytes.NewReader(body))
	request.Host = "127.0.0.1:61767"
	request.Header.Set("Authorization", "Bearer "+server.token)
	request.Header.Set("If-Match", `"`+initial.Revision+`"`)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("save overlay status=%d body=%s", response.Code, response.Body.String())
	}
	var savedOverlay ProfileOverlayResponse
	if err := json.Unmarshal(response.Body.Bytes(), &savedOverlay); err != nil {
		t.Fatal(err)
	}

	sourcesResponse := performAuthorized(server, http.MethodGet, "/api/v1/sources", nil)
	var listed struct {
		Sources []Source `json:"sources"`
	}
	if err := json.Unmarshal(sourcesResponse.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Sources) != 1 || !listed.Sources[0].OverlayCompatible || listed.Sources[0].EffectiveDigest == source.Digest {
		t.Fatalf("decorated sources = %#v", listed.Sources)
	}
	if got := listed.Sources[0].EffectiveInventory; len(got.Proxies) != 2 || got.RuleCount != 4 {
		t.Fatalf("effective inventory = %#v", got)
	}

	const tailscaleAuthKey = "tskey-auth-preview-must-not-leak"
	cfg, err := config.Load(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Tailscale.Enabled = true
	cfg.Tailscale.AuthKeyFile = filepath.Join(t.TempDir(), "tailscale-auth-key")
	cfg.Tailscale.StateDir = filepath.Join(t.TempDir(), "tailscale-state")
	if err := os.WriteFile(cfg.Tailscale.AuthKeyFile, []byte(tailscaleAuthKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(server.configPath, []byte(config.Render(cfg)), 0o600); err != nil {
		t.Fatal(err)
	}

	previewResponse := performAuthorized(server, http.MethodGet, "/api/v1/sources/"+source.ID+"/preview", nil)
	if previewResponse.Code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", previewResponse.Code, previewResponse.Body.String())
	}
	var preview ProfileOverlayPreview
	if err := json.Unmarshal(previewResponse.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	first := strings.Index(preview.FinalMihomoYAML, "DOMAIN,first.example,DIRECT")
	sourceRule := strings.Index(preview.FinalMihomoYAML, "DOMAIN,source.example,Main")
	last := strings.Index(preview.FinalMihomoYAML, "DOMAIN,last.example,Main")
	match := strings.Index(preview.FinalMihomoYAML, "MATCH,DIRECT")
	if first < 0 || !(first < sourceRule && sourceRule < last && last < match) || !strings.Contains(preview.FinalMihomoYAML, "LAN-Proxy") {
		t.Fatalf("unexpected final preview:\n%s", preview.FinalMihomoYAML)
	}
	if strings.Contains(preview.FinalMihomoYAML, tailscaleAuthKey) || !strings.Contains(preview.FinalMihomoYAML, `auth-key: "<redacted>"`) {
		t.Fatalf("Tailscale auth key was not safely redacted from preview:\n%s", preview.FinalMihomoYAML)
	}

	recorder := &recordingConfigurationRunner{}
	server.configRunner = recorder
	applyRequest := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:61767/api/v1/sources/"+source.ID+"/apply", nil)
	applyRequest.Host = "127.0.0.1:61767"
	applyRequest.SetPathValue("id", source.ID)
	applyRequest.Header.Set("Authorization", "Bearer "+server.token)
	applyRequest.Header.Set("If-Match", `"`+fileDigest(server.configPath)+`"`)
	applyResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(applyResponse, applyRequest)
	if applyResponse.Code != http.StatusOK {
		t.Fatalf("apply overlay status=%d body=%s", applyResponse.Code, applyResponse.Body.String())
	}
	if recorder.sourceDigest != source.Digest || recorder.overlayDigest != savedOverlay.Revision {
		t.Fatalf("composition digests source=%q overlay=%q", recorder.sourceDigest, recorder.overlayDigest)
	}
	first = strings.Index(string(recorder.profilePayload), "DOMAIN,first.example,DIRECT")
	sourceRule = strings.Index(string(recorder.profilePayload), "DOMAIN,source.example,Main")
	last = strings.Index(string(recorder.profilePayload), "DOMAIN,last.example,Main")
	match = strings.Index(string(recorder.profilePayload), "MATCH,DIRECT")
	if first < 0 || !(first < sourceRule && sourceRule < last && last < match) || !strings.Contains(string(recorder.profilePayload), "LAN-Proxy") {
		t.Fatalf("runner received unexpected profile:\n%s", recorder.profilePayload)
	}
}

func TestGlobalProfileOverlayRejectsGatewayFieldsAndSourceConflicts(t *testing.T) {
	server := newTestServer(t)
	source, err := server.importReader("home", "mihomo_profile", "file:home.yaml", strings.NewReader("proxy-groups:\n  - {name: Main, type: select, proxies: [DIRECT]}\nrules:\n  - MATCH,DIRECT\n"))
	if err != nil {
		t.Fatal(err)
	}
	get := performAuthorized(server, http.MethodGet, "/api/v1/profile-overlay", nil)
	var initial ProfileOverlayResponse
	if err := json.Unmarshal(get.Body.Bytes(), &initial); err != nil {
		t.Fatal(err)
	}
	invalid := "schema-version: 1\nenabled: true\ndns:\n  merge:\n    listen: 127.0.0.1:53\n"
	body, _ := json.Marshal(ProfileOverlaySaveRequest{YAML: &invalid})
	request := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:61767/api/v1/profile-overlay", bytes.NewReader(body))
	request.Host = "127.0.0.1:61767"
	request.Header.Set("Authorization", "Bearer "+server.token)
	request.Header.Set("If-Match", `"`+initial.Revision+`"`)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), "managed by OpenSurge") {
		t.Fatalf("protected field status=%d body=%s", response.Code, response.Body.String())
	}

	conflict := "schema-version: 1\nenabled: true\nproxy-groups:\n  add:\n    - {name: Main, type: select, proxies: [DIRECT]}\n"
	body, _ = json.Marshal(ProfileOverlaySaveRequest{YAML: &conflict})
	request = httptest.NewRequest(http.MethodPut, "http://127.0.0.1:61767/api/v1/profile-overlay", bytes.NewReader(body))
	request.Host = "127.0.0.1:61767"
	request.Header.Set("Authorization", "Bearer "+server.token)
	request.Header.Set("If-Match", `"`+initial.Revision+`"`)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("conflicting overlay draft status=%d body=%s", response.Code, response.Body.String())
	}

	preview := performAuthorized(server, http.MethodGet, "/api/v1/sources/"+source.ID+"/preview", nil)
	if preview.Code != http.StatusUnprocessableEntity || !strings.Contains(preview.Body.String(), "conflicts with imported proxy-groups") {
		t.Fatalf("conflicting preview status=%d body=%s", preview.Code, preview.Body.String())
	}
	applyRequest := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:61767/api/v1/sources/"+source.ID+"/apply", nil)
	applyRequest.Host = "127.0.0.1:61767"
	applyRequest.SetPathValue("id", source.ID)
	applyRequest.Header.Set("Authorization", "Bearer "+server.token)
	applyRequest.Header.Set("If-Match", `"`+fileDigest(server.configPath)+`"`)
	apply := httptest.NewRecorder()
	server.Handler().ServeHTTP(apply, applyRequest)
	if apply.Code != http.StatusUnprocessableEntity || !strings.Contains(apply.Body.String(), "profile_overlay_incompatible") {
		t.Fatalf("conflicting apply status=%d body=%s", apply.Code, apply.Body.String())
	}
}

func TestDevicePolicyUsesOptimisticRevisionAndConfigurationRunner(t *testing.T) {
	server := newTestServer(t)
	get := performAuthorized(server, http.MethodGet, "/api/v1/device-policy", nil)
	if get.Code != http.StatusOK {
		t.Fatalf("GET status=%d body=%s", get.Code, get.Body.String())
	}
	var document DevicePolicyResponse
	if err := json.Unmarshal(get.Body.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	conflict := performAuthorized(server, http.MethodPut, "/api/v1/device-policy", []byte(`{"devices":[],"profiles":[],"templates":[],"rule_sets":[]}`))
	if conflict.Code != http.StatusConflict {
		t.Fatalf("conflict status=%d body=%s", conflict.Code, conflict.Body.String())
	}
	request := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:61767/api/v1/device-policy", strings.NewReader(`{"devices":[],"profiles":[],"templates":[],"rule_sets":[]}`))
	request.Host = "127.0.0.1:61767"
	request.Header.Set("Authorization", "Bearer "+server.token)
	request.Header.Set("If-Match", `"`+document.Revision+`"`)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestChangedDeviceIDsTracksResolvedPrivateProfileChanges(t *testing.T) {
	applied := device.PolicySet{
		Devices: []device.ManagedDevice{
			{ID: "alice", MAC: "aa:bb:cc:dd:ee:01", IPv4: "192.168.1.121", Profile: "alice-policy"},
			{ID: "bob", MAC: "aa:bb:cc:dd:ee:02", IPv4: "192.168.1.122", Profile: "bob-policy"},
		},
		Profiles: []device.Profile{
			{ID: "alice-policy", DefaultPolicies: []string{"DIRECT"}},
			{ID: "bob-policy", DefaultPolicies: []string{"DIRECT"}},
		},
	}
	desired := applied
	desired.Profiles = append([]device.Profile(nil), applied.Profiles...)
	desired.Profiles[0].Rules = []device.Rule{{ID: "youtube", Match: device.RuleMatch{Domains: []string{"youtube.example"}}, Action: "REJECT"}}
	changed := changedDeviceIDs(desired, applied)
	if !reflect.DeepEqual(changed, []string{"alice"}) {
		t.Fatalf("changed devices=%v", changed)
	}

	desired = applied
	desired.Devices = append([]device.ManagedDevice(nil), applied.Devices...)
	desired.Devices[0].EgressMode = device.EgressModeDedicated
	changed = changedDeviceIDs(desired, applied)
	if !reflect.DeepEqual(changed, []string{"alice"}) {
		t.Fatalf("egress-mode changed devices=%v", changed)
	}
}

func TestControlConfigUsesRevisionAndAppliesTopology(t *testing.T) {
	server := newTestServer(t)
	get := performAuthorized(server, http.MethodGet, "/api/v1/config", nil)
	if get.Code != http.StatusOK {
		t.Fatalf("GET status=%d body=%s", get.Code, get.Body.String())
	}
	var current ControlConfig
	if err := json.Unmarshal(get.Body.Bytes(), &current); err != nil {
		t.Fatal(err)
	}
	current.Gateway.Mode = config.GatewayModeSameLAN
	current.DHCP.Enabled = false
	requestBody, _ := json.Marshal(current)
	conflict := performAuthorized(server, http.MethodPut, "/api/v1/config", requestBody)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("conflict status=%d body=%s", conflict.Code, conflict.Body.String())
	}
	request := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:61767/api/v1/config", bytes.NewReader(requestBody))
	request.Host = "127.0.0.1:61767"
	request.Header.Set("Authorization", "Bearer "+server.token)
	request.Header.Set("If-Match", `"`+current.Revision+`"`)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", response.Code, response.Body.String())
	}
	updated, err := config.Load(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Gateway.Mode != config.GatewayModeSameLAN || updated.DHCP.Enabled {
		t.Fatalf("updated config=%#v", updated)
	}
}

func TestGatewayReloadPreservesActiveTakeoverStage(t *testing.T) {
	server := newTestServer(t)
	cfg, err := config.LoadRuntime(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	paths := runtime.NewPaths(cfg)
	if err := runtime.Ensure(paths); err != nil {
		t.Fatal(err)
	}
	if err := runtime.SaveState(paths.StateFile, runtime.State{PIDDNSMasq: os.Getpid(), PIDMihomo: os.Getpid(), StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryClientValidated, Required: true}); err != nil {
		t.Fatal(err)
	}
	runner := &recordingActionRunner{}
	server.runner = runner
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:61767/api/v1/gateway/reload", nil)
	request.Host = "127.0.0.1:61767"
	request.Header.Set("Authorization", "Bearer "+server.token)
	request.Header.Set("Idempotency-Key", "reload-success")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("reload status=%d body=%s", response.Code, response.Body.String())
	}
	waitForStoredOperation(t, server, "reload-success", "succeeded")
	if runner.action != "reload" {
		t.Fatalf("runner action=%q", runner.action)
	}
	if err := runtime.RemoveState(paths.StateFile); err != nil {
		t.Fatal(err)
	}
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusAccepted || runner.count != 1 {
		t.Fatalf("idempotent reload status=%d runner count=%d body=%s", response.Code, runner.count, response.Body.String())
	}
	recovery, _ := server.store.Recovery()
	if recovery.Stage != RecoveryClientValidated {
		t.Fatalf("recovery stage=%q", recovery.Stage)
	}
}

func TestGatewayStartUsesAuthoritativeWorkspaceWithoutPolicyVisit(t *testing.T) {
	server := newTestServer(t)
	if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryRouterDHCPDisabledConfirmed, Required: true, NetworkSnapshot: &macosnetwork.Snapshot{NetworkService: "Wi-Fi", Interface: "en0"}}); err != nil {
		t.Fatal(err)
	}
	if err := server.store.SaveProfileOverlay([]byte(policyWorkspaceOverlayFixture)); err != nil {
		t.Fatal(err)
	}
	runner := &recordingActionRunner{}
	server.runner = runner
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:61767/api/v1/gateway/start", nil)
	request.Host = "127.0.0.1:61767"
	request.Header.Set("Authorization", "Bearer "+server.token)
	request.Header.Set("Idempotency-Key", "overlay-only-direct-start")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("start status=%d body=%s", response.Code, response.Body.String())
	}
	waitForStoredOperation(t, server, "overlay-only-direct-start", "succeeded")
	if runner.action != "start" || runner.count != 1 || runner.workspace == nil {
		t.Fatalf("runner action=%q count=%d workspace=%#v", runner.action, runner.count, runner.workspace)
	}
	if runner.workspace.Request.Action != "read" || runner.workspace.ExpectedGatewayState != policyWorkspaceGatewayStopped || len(runner.workspace.Source) != 0 || string(runner.workspace.Overlay) != policyWorkspaceOverlayFixture {
		t.Fatalf("start did not receive server-authoritative overlay-only workspace: %#v", runner.workspace)
	}
	if runner.workspace.Revision != fileDigest(server.configPath) {
		t.Fatalf("workspace revision=%q, want current %q", runner.workspace.Revision, fileDigest(server.configPath))
	}
}

func TestGatewayStartRejectsSnapshotCapturedWhileAlreadyRunning(t *testing.T) {
	server := newTestServer(t)
	if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryRouterDHCPDisabledConfirmed, Required: true, NetworkSnapshot: &macosnetwork.Snapshot{NetworkService: "Wi-Fi", Interface: "en0"}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadRuntime(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeAtomic(runtime.NewPaths(cfg).StateFile, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &recordingActionRunner{}
	server.runner = runner
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:61767/api/v1/gateway/start", nil)
	request.Host = "127.0.0.1:61767"
	request.Header.Set("Authorization", "Bearer "+server.token)
	request.Header.Set("Idempotency-Key", "reject-running-start")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "gateway_already_running") {
		t.Fatalf("running start status=%d body=%s", response.Code, response.Body.String())
	}
	if runner.count != 0 || runner.workspace != nil {
		t.Fatalf("running gateway dispatched another start: %#v", runner)
	}
	if _, err := server.store.Operation("reject-running-start"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected running start created an operation: %v", err)
	}
}

func TestGatewayRestartMihomoPreservesActiveTakeoverStage(t *testing.T) {
	server := newTestServer(t)
	cfg, err := config.LoadRuntime(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	paths := runtime.NewPaths(cfg)
	if err := runtime.Ensure(paths); err != nil {
		t.Fatal(err)
	}
	// A zero mihomo PID represents a failed or interrupted earlier recovery. The
	// narrow action must remain available without requiring a full gateway reload.
	if err := runtime.SaveState(paths.StateFile, runtime.State{PIDDNSMasq: os.Getpid(), PIDMihomo: 0, StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryClientValidated, Required: true}); err != nil {
		t.Fatal(err)
	}
	runner := &recordingActionRunner{}
	server.runner = runner
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:61767/api/v1/gateway/restart-mihomo", nil)
	request.Host = "127.0.0.1:61767"
	request.Header.Set("Authorization", "Bearer "+server.token)
	request.Header.Set("Idempotency-Key", "restart-mihomo-success")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("restart-mihomo status=%d body=%s", response.Code, response.Body.String())
	}
	waitForStoredOperation(t, server, "restart-mihomo-success", "succeeded")
	if runner.action != "restart-mihomo" {
		t.Fatalf("runner action=%q", runner.action)
	}
	recovery, _ := server.store.Recovery()
	if recovery.Stage != RecoveryClientValidated {
		t.Fatalf("recovery stage=%q", recovery.Stage)
	}
}

func TestGatewayRestartMihomoRejectsMissingRuntimeState(t *testing.T) {
	server := newTestServer(t)
	response := performAuthorized(server, http.MethodPost, "/api/v1/gateway/restart-mihomo", nil)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "gateway_not_running") {
		t.Fatalf("restart-mihomo status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestGatewayLifecycleActionRejectsConcurrentOperation(t *testing.T) {
	server := newTestServer(t)
	server.lifecycleMu.Lock()
	response := performAuthorized(server, http.MethodPost, "/api/v1/gateway/stop", nil)
	server.lifecycleMu.Unlock()
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "operation_in_progress") {
		t.Fatalf("concurrent lifecycle status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestGatewayRestartMihomoRejectsPreviousBootRuntime(t *testing.T) {
	server := newTestServer(t)
	cfg, err := config.LoadRuntime(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	paths := runtime.NewPaths(cfg)
	if err := runtime.Ensure(paths); err != nil {
		t.Fatal(err)
	}
	if err := runtime.SaveState(paths.StateFile, runtime.State{PIDMihomo: os.Getpid(), BootSessionID: "previous-boot", StartedAt: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	response := performAuthorized(server, http.MethodPost, "/api/v1/gateway/restart-mihomo", nil)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "runtime_interrupted") {
		t.Fatalf("restart-mihomo status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestGatewayStopAcceptsSkippedClientValidation(t *testing.T) {
	server := newTestServer(t)
	if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryClientValidationSkipped, ClientValidationSkipped: true, Required: true, NetworkSnapshot: &macosnetwork.Snapshot{NetworkService: "Wi-Fi", Interface: "en0"}}); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:61767/api/v1/gateway/stop", nil)
	request.Host = "127.0.0.1:61767"
	request.Header.Set("Authorization", "Bearer "+server.token)
	request.Header.Set("Idempotency-Key", "stop-after-client-skip")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("stop status=%d body=%s", response.Code, response.Body.String())
	}
	waitForStoredOperation(t, server, "stop-after-client-skip", "succeeded")
	recovery, _ := server.store.Recovery()
	if recovery.Stage != RecoveryGatewayStopped || !recovery.ClientValidationSkipped || !recovery.Required {
		t.Fatalf("recovery=%#v", recovery)
	}
}

func TestGatewayReloadStopFailurePreservesActiveTakeoverStage(t *testing.T) {
	server := newTestServer(t)
	cfg, err := config.LoadRuntime(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	paths := runtime.NewPaths(cfg)
	if err := runtime.Ensure(paths); err != nil {
		t.Fatal(err)
	}
	if err := runtime.SaveState(paths.StateFile, runtime.State{PIDDNSMasq: os.Getpid(), PIDMihomo: os.Getpid(), StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryClientValidated, Required: true}); err != nil {
		t.Fatal(err)
	}
	server.runner = actionRunnerFunc(func(_ context.Context, _, _ string) error {
		_ = runtime.RemoveState(paths.StateFile)
		return &gateway.ReloadError{Phase: gateway.ReloadStop, Err: errors.New("pf unload failed")}
	})
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:61767/api/v1/gateway/reload", nil)
	request.Host = "127.0.0.1:61767"
	request.Header.Set("Authorization", "Bearer "+server.token)
	request.Header.Set("Idempotency-Key", "reload-stop-failed")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("reload status=%d body=%s", response.Code, response.Body.String())
	}
	waitForStoredOperation(t, server, "reload-stop-failed", "failed")
	recovery, _ := server.store.Recovery()
	if recovery.Stage != RecoveryClientValidated {
		t.Fatalf("recovery stage=%q", recovery.Stage)
	}
}

func TestGatewayReloadFailureAfterStopReturnsToRestartableTakeoverStage(t *testing.T) {
	server := newTestServer(t)
	cfg, err := config.LoadRuntime(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	paths := runtime.NewPaths(cfg)
	if err := runtime.Ensure(paths); err != nil {
		t.Fatal(err)
	}
	if err := runtime.SaveState(paths.StateFile, runtime.State{PIDDNSMasq: os.Getpid(), PIDMihomo: os.Getpid(), StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryGatewayActive, Required: true}); err != nil {
		t.Fatal(err)
	}
	server.runner = actionRunnerFunc(func(_ context.Context, action, _ string) error {
		if action != "reload" {
			t.Fatalf("action=%q", action)
		}
		if err := runtime.RemoveState(paths.StateFile); err != nil {
			t.Fatal(err)
		}
		return errors.New("restart failed")
	})
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:61767/api/v1/gateway/reload", nil)
	request.Host = "127.0.0.1:61767"
	request.Header.Set("Authorization", "Bearer "+server.token)
	request.Header.Set("Idempotency-Key", "reload-failed")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("reload status=%d body=%s", response.Code, response.Body.String())
	}
	waitForStoredOperation(t, server, "reload-failed", "failed")
	recovery, _ := server.store.Recovery()
	if recovery.Stage != RecoveryRouterDHCPDisabledConfirmed || !strings.Contains(recovery.RecoveryNotes, "reload failed") {
		t.Fatalf("recovery=%#v", recovery)
	}
}

func TestGatewayReloadRejectsStoppedGateway(t *testing.T) {
	server := newTestServer(t)
	unauthorized := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:61767/api/v1/gateway/reload", nil)
	unauthorized.Host = "127.0.0.1:61767"
	unauthorizedResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(unauthorizedResponse, unauthorized)
	if unauthorizedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized reload status=%d", unauthorizedResponse.Code)
	}
	response := performAuthorized(server, http.MethodPost, "/api/v1/gateway/reload", nil)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "gateway_not_running") {
		t.Fatalf("reload status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestControlConfigShowsMihomoDNSForLegacyEmptyUpstream(t *testing.T) {
	cfg := config.Default()
	cfg.DNS.Upstream = ""
	if got := controlConfigFrom(cfg, "revision").DNS.Upstream; got != config.MihomoDNSUpstream {
		t.Fatalf("DNS upstream = %q, want %q", got, config.MihomoDNSUpstream)
	}
}

func TestControlConfigRoundTripsFakeIPPersistence(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Runtime.Dir = filepath.Join(dir, "runtime")
	cfg.Mihomo.Config = filepath.Join(cfg.Runtime.Dir, "mihomo.yaml")
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(config.Render(cfg)), 0o600); err != nil {
		t.Fatal(err)
	}
	input := controlConfigFrom(cfg, fileDigest(path))
	if input.Mihomo.StoreFakeIP == nil || !*input.Mihomo.StoreFakeIP {
		t.Fatalf("control config store_fake_ip = %v", input.Mihomo.StoreFakeIP)
	}
	disabled := false
	input.Mihomo.StoreFakeIP = &disabled
	payload, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyControlConfig(path, input.Revision, payload); err != nil {
		t.Fatal(err)
	}
	updated, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Mihomo.StoreFakeIP {
		t.Fatal("fake-IP persistence remained enabled after control config update")
	}
}

func TestControlConfigSnifferPreference(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Runtime.Dir = filepath.Join(dir, "runtime")
	cfg.Mihomo.Config = filepath.Join(cfg.Runtime.Dir, "mihomo.yaml")
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(config.Render(cfg)), 0o600); err != nil {
		t.Fatal(err)
	}
	initial := controlConfigFrom(cfg, fileDigest(path))
	if initial.Mihomo.SnifferEnabled == nil || *initial.Mihomo.SnifferEnabled {
		t.Fatal("API must explicitly expose sniffer disabled by default")
	}
	for _, step := range []struct {
		name    string
		enabled bool
		omit    bool
	}{
		{"enable", true, false},
		{"legacy client preserves enabled", true, true},
		{"disable", false, false},
		{"legacy client preserves disabled", false, true},
	} {
		t.Run(step.name, func(t *testing.T) {
			input := controlConfigFrom(cfg, fileDigest(path))
			input.Mihomo.SnifferEnabled = &step.enabled
			if step.omit {
				input.Mihomo.SnifferEnabled = nil
			}
			payload, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := applyControlConfig(path, input.Revision, payload); err != nil {
				t.Fatal(err)
			}
			cfg, err = config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Mihomo.SnifferEnabled != step.enabled {
				t.Fatalf("sniffer enabled = %t, want %t", cfg.Mihomo.SnifferEnabled, step.enabled)
			}
			output := controlConfigFrom(cfg, fileDigest(path))
			if output.Mihomo.SnifferEnabled == nil || *output.Mihomo.SnifferEnabled != step.enabled {
				t.Fatalf("API did not read back saved sniffer preference: %+v", output.Mihomo)
			}
		})
	}
}

func TestControlConfigLegacyPayloadPreservesFakeIPPersistence(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Runtime.Dir = filepath.Join(dir, "runtime")
	cfg.Mihomo.Config = filepath.Join(cfg.Runtime.Dir, "mihomo.yaml")
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(config.Render(cfg)), 0o600); err != nil {
		t.Fatal(err)
	}
	input := controlConfigFrom(cfg, fileDigest(path))
	input.Mihomo.StoreFakeIP = nil
	payload, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyControlConfig(path, input.Revision, payload); err != nil {
		t.Fatal(err)
	}
	updated, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !updated.Mihomo.StoreFakeIP {
		t.Fatal("legacy control config payload disabled fake-IP persistence")
	}
}

func TestControlConfigRoundTripsLocalSystemProxyCompatibilityMode(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Transparent.Mode = config.TransparentModeTUN
	cfg.LocalSystemProxy.Enabled = true
	cfg.Runtime.Dir = filepath.Join(dir, "runtime")
	cfg.Mihomo.Config = filepath.Join(cfg.Runtime.Dir, "mihomo.yaml")
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(config.Render(cfg)), 0o600); err != nil {
		t.Fatal(err)
	}
	input := controlConfigFrom(cfg, fileDigest(path))
	if !input.LocalSystemProxy.Enabled {
		t.Fatal("control config did not expose enabled local system proxy coordination")
	}
	input.LocalSystemProxy.Enabled = false
	if input.LocalSystemDNS == nil || !input.LocalSystemDNS.Enabled {
		t.Fatal("Mac DNS default missing from API")
	}
	input.LocalSystemDNS.Enabled = false
	payload, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyControlConfig(path, input.Revision, payload); err != nil {
		t.Fatal(err)
	}
	updated, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if updated.LocalSystemProxy.Enabled {
		t.Fatal("local system proxy coordination remained enabled after control config update")
	}
	if updated.LocalSystemDNS.Enabled {
		t.Fatal("Mac DNS opt-out was not persisted")
	}
	legacy := controlConfigFrom(updated, fileDigest(path))
	legacy.LocalSystemDNS = nil
	legacyPayload, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyControlConfig(path, legacy.Revision, legacyPayload); err != nil {
		t.Fatal(err)
	}
	updated, err = config.Load(path)
	if err != nil || updated.LocalSystemDNS.Enabled {
		t.Fatal("legacy client changed DNS ownership preference", err)
	}
}

func TestControlConfigRoundTripsIPv6Controls(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Transparent.Mode = config.TransparentModeTUN
	cfg.Runtime.Dir = filepath.Join(dir, "runtime")
	cfg.Mihomo.Config = filepath.Join(cfg.Runtime.Dir, "mihomo.yaml")
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(config.Render(cfg)), 0o600); err != nil {
		t.Fatal(err)
	}
	input := controlConfigFrom(cfg, fileDigest(path))
	input.DNS.IPv6 = true
	input.Transparent.TUNIPv6 = config.TUNIPv6Always
	input.Transparent.IPv6SharedL2Ready = true
	payload, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyControlConfig(path, input.Revision, payload); err != nil {
		t.Fatal(err)
	}
	updated, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !updated.DNS.IPv6 || updated.Transparent.TUNIPv6 != config.TUNIPv6Always || !updated.Transparent.IPv6SharedL2Ready {
		t.Fatalf("IPv6 controls were not persisted: DNS=%v takeover=%q sharedL2=%v", updated.DNS.IPv6, updated.Transparent.TUNIPv6, updated.Transparent.IPv6SharedL2Ready)
	}
}

func TestControlConfigIPv6SaveWithTailscaleDeviceAccess(t *testing.T) {
	for _, tt := range []struct {
		name          string
		allowAll      bool
		disablePolicy bool
	}{
		{name: "all registered devices", allowAll: true},
		{name: "selected device"},
		{name: "legacy disable flag cannot turn policy off", allowAll: true, disablePolicy: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			cfg := config.Default()
			cfg.Gateway.Mode = config.GatewayModeSameWiFiDHCP
			cfg.Transparent.Mode = config.TransparentModeTUN
			cfg.Runtime.Dir = filepath.Join(dir, "runtime")
			cfg.Mihomo.Config = filepath.Join(cfg.Runtime.Dir, "mihomo.yaml")
			cfg.DevicePolicy.File = filepath.Join(dir, "device-policy.json")
			cfg.DevicePolicy.ProtectedIPv4 = []string{"192.168.50.2"}
			policy, err := json.Marshal(device.PolicySet{
				Profiles: []device.Profile{{ID: "home", DefaultPolicies: []string{"DIRECT"}}},
				Devices:  []device.ManagedDevice{{ID: "phone", MAC: "aa:bb:cc:dd:ee:01", IPv4: "192.168.50.101", Profile: "home"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(cfg.DevicePolicy.File, policy, 0o600); err != nil {
				t.Fatal(err)
			}
			cfg.Tailscale.Enabled = true
			cfg.Tailscale.AuthKeyFile = filepath.Join(dir, "tailscale-auth-key")
			cfg.Tailscale.StateDir = filepath.Join(dir, "tailscale-state")
			cfg.Tailscale.AcceptRoutes = true
			cfg.Tailscale.SubnetRoutes = []string{"fd7a:115c:a1e0:b1a:0:2a:cb00:7107/128"}
			cfg.Tailscale.ExitNode = "100.82.10.7"
			cfg.Tailscale.AllowAllDevices = tt.allowAll
			if !tt.allowAll {
				cfg.Tailscale.AllowedDevices = []string{"phone"}
			}
			path := filepath.Join(dir, "config.yaml")
			originalConfig := []byte(config.Render(cfg))
			if err := os.WriteFile(path, originalConfig, 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err = config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			input := controlConfigFrom(cfg, fileDigest(path))
			input.DNS.IPv6 = true
			input.DevicePolicy.Enabled = !tt.disablePolicy
			payload, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := applyControlConfig(path, input.Revision, payload); err != nil {
				t.Fatal(err)
			}
			updated, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if !updated.DNS.IPv6 || updated.Transparent != cfg.Transparent {
				t.Fatalf("AAAA save changed unexpected IPv6 controls: DNS=%v transparent=%#v", updated.DNS.IPv6, updated.Transparent)
			}
			if !reflect.DeepEqual(updated.Tailscale, cfg.Tailscale) || updated.DevicePolicy.File != cfg.DevicePolicy.File || !reflect.DeepEqual(updated.DevicePolicy.ProtectedIPv4, cfg.DevicePolicy.ProtectedIPv4) {
				t.Fatal("network save changed Tailscale or device-policy settings")
			}
			updatedPolicy, err := os.ReadFile(cfg.DevicePolicy.File)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(updatedPolicy, policy) {
				t.Fatal("network configuration save changed the device-policy document")
			}
		})
	}
}

func TestControlConfigAcceptsLegacyPayloadWithoutIPv6TakeoverMode(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Transparent.Mode = config.TransparentModeTUN
	cfg.Runtime.Dir = filepath.Join(dir, "runtime")
	cfg.Mihomo.Config = filepath.Join(cfg.Runtime.Dir, "mihomo.yaml")
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(config.Render(cfg)), 0o600); err != nil {
		t.Fatal(err)
	}
	input := controlConfigFrom(cfg, fileDigest(path))
	input.Transparent.TUNIPv6 = ""
	payload, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyControlConfig(path, input.Revision, payload); err != nil {
		t.Fatal(err)
	}
	updated, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Transparent.TUNIPv6 != config.TUNIPv6Off {
		t.Fatalf("legacy payload takeover mode = %q", updated.Transparent.TUNIPv6)
	}
}

func TestStateEventCarriesConfigGatewayAndRecoveryState(t *testing.T) {
	server := newTestServer(t)
	runner := &fakeSleepPreventionRunner{}
	server.sleepPrevention = newSleepPreventionController(runner, server.configPath)
	if _, err := server.sleepPrevention.SetEnabled(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.sleepPrevention.Close() })
	state, err := server.stateEvent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if state.Revision == "" || state.Gateway == "" || state.Recovery.Stage != RecoveryIdle || !state.SleepPrevention.Active {
		t.Fatalf("state event = %#v", state)
	}
}

func TestClientAcceptanceRequiresLeaseDNSAndTUNEvidence(t *testing.T) {
	server := newTestServer(t)
	cfg, err := config.LoadRuntime(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	paths := runtime.NewPaths(cfg)
	if err := os.MkdirAll(paths.LogDir, 0o700); err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(time.Hour).Unix()
	if err := os.WriteFile(paths.LeaseFile, []byte(fmt.Sprintf("%d aa:bb:cc:dd:ee:ff 192.168.1.121 phone *\n", expires)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.DNSMasqLog, []byte("DHCPACK(en0) 192.168.1.121 aa:bb:cc:dd:ee:ff phone\nquery[A] example.com from 192.168.1.121\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.MihomoLog, []byte("[TCP] 192.168.1.121:50000 --> example.com:443 using DIRECT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryGatewayActive, Required: true, NetworkSnapshot: &macosnetwork.Snapshot{IPv6Default: true, IPv6DefaultSelfOnly: true}}); err != nil {
		t.Fatal(err)
	}
	response := performAuthorized(server, http.MethodPost, "/api/v1/recovery/client-validated", []byte(`{"client_ipv4":"192.168.1.121","gateway_dns_confirmed":true,"no_explicit_proxy_confirmed":true,"ipv6_bypass_warning_confirmed":false}`))
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	state, _ := server.store.Recovery()
	if state.Stage != RecoveryClientValidated {
		t.Fatalf("state=%#v", state)
	}

	if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryGatewayActive, Required: true, NetworkSnapshot: &macosnetwork.Snapshot{IPv6Default: true}}); err != nil {
		t.Fatal(err)
	}
	response = performAuthorized(server, http.MethodPost, "/api/v1/recovery/client-validated", []byte(`{"client_ipv4":"192.168.1.121","gateway_dns_confirmed":true,"no_explicit_proxy_confirmed":true,"ipv6_bypass_warning_confirmed":false}`))
	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), "ipv6_warning_unacknowledged") {
		t.Fatalf("unacknowledged competing IPv6 status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestClientAcceptanceMatchesLeaseAndSourcePerRecord(t *testing.T) {
	server := newTestServer(t)
	cfg, err := config.LoadRuntime(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	paths := runtime.NewPaths(cfg)
	if err := os.MkdirAll(paths.LogDir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, data string) {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(paths.LeaseFile, fmt.Sprintf("%d aa:bb:cc:dd:ee:ff 192.168.1.12 phone *\n", time.Now().Add(time.Hour).Unix()))
	ack := "Dec  7 14:01:05 dnsmasq-dhcp[500]: DHCPACK(en0) 192.168.1.12 AA:BB:CC:DD:EE:FF phone\n"
	query := "Dec  7 14:01:06 dnsmasq[500]: query[AAAA] example.org from 192.168.1.12\n"
	flow := `time="2026-12-07T14:01:07+08:00" level=info msg="[UDP] 192.168.1.12:53123 --> example.org:443 match Match using Main[Node]"`
	for _, tt := range []struct {
		name, dns, traffic string
		want               int
	}{
		{"other address", strings.ReplaceAll(ack+query, ".12", ".121"), flow, 422},
		{"other MAC", strings.Replace(ack, ":FF", ":00", 1) + query, flow, 422},
		{"other query", ack + strings.Replace(query, ".12", ".121", 1), flow, 422},
		{"other source", ack + query, strings.Replace(flow, ".12:", ".121:", 1), 422},
		{"destination", ack + query, "[TCP] 192.168.1.155:5555 --> 192.168.1.12:80 using DIRECT", 422},
		{"diagnostic", ack + query, "[TCP] dial failed from 192.168.1.12:443", 422},
		{"matching", ack + query, flow, 200},
	} {
		t.Run(tt.name, func(t *testing.T) {
			write(paths.DNSMasqLog, tt.dns)
			write(paths.MihomoLog, tt.traffic)
			if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryGatewayActive, Required: true}); err != nil {
				t.Fatal(err)
			}
			r := performAuthorized(server, http.MethodPost, "/api/v1/recovery/client-validated", []byte(`{"client_ipv4":"192.168.1.12","gateway_dns_confirmed":true,"no_explicit_proxy_confirmed":true}`))
			state, _ := server.store.Recovery()
			if r.Code != tt.want || (tt.want == 422 && state.Stage != RecoveryGatewayActive) {
				t.Fatalf("got %d %s, stage %s", r.Code, r.Body, state.Stage)
			}
		})
	}
}

func TestClientAcceptanceCanBeExplicitlySkipped(t *testing.T) {
	server := newTestServer(t)
	if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryGatewayActive, Required: true}); err != nil {
		t.Fatal(err)
	}
	response := performAuthorized(server, http.MethodPost, "/api/v1/recovery/client-validation-skip", []byte(`{"skip_confirmed":false}`))
	if response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unconfirmed skip status=%d body=%s", response.Code, response.Body.String())
	}
	response = performAuthorized(server, http.MethodPost, "/api/v1/recovery/client-validation-skip", []byte(`{"skip_confirmed":true}`))
	if response.Code != http.StatusOK {
		t.Fatalf("skip status=%d body=%s", response.Code, response.Body.String())
	}
	state, _ := server.store.Recovery()
	if state.Stage != RecoveryClientValidationSkipped || !state.ClientValidationSkipped || !state.Required {
		t.Fatalf("skip state=%#v", state)
	}
	if !strings.Contains(state.RecoveryNotes, "no client-path validation evidence") {
		t.Fatalf("skip notes=%q", state.RecoveryNotes)
	}
}

func TestControlConfigAlwaysInitializesDevicePolicyFile(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Runtime.Dir = filepath.Join(dir, "runtime")
	cfg.Mihomo.Config = filepath.Join(dir, "runtime", "mihomo.yaml")
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(config.Render(cfg)), 0o600); err != nil {
		t.Fatal(err)
	}
	input := controlConfigFrom(cfg, fileDigest(path))
	input.DevicePolicy.Enabled = false // Legacy clients cannot disable the default.
	payload, _ := json.Marshal(input)
	if _, err := applyControlConfig(path, input.Revision, payload); err != nil {
		t.Fatal(err)
	}
	updated, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if updated.DevicePolicy.File == "" {
		t.Fatal("device policy file was not initialized")
	}
	if _, err := os.Stat(updated.DevicePolicy.File); err != nil {
		t.Fatal(err)
	}
	if !controlConfigFrom(updated, fileDigest(path)).DevicePolicy.Enabled {
		t.Fatal("saved control config still reports device policy disabled")
	}
}

func TestControlConfigPreservesExistingDefaultPolicy(t *testing.T) {
	for _, rejectSave := range []bool{false, true} {
		t.Run(fmt.Sprintf("reject=%v", rejectSave), func(t *testing.T) {
			dir := t.TempDir()
			cfg := config.Default()
			cfg.Runtime.Dir = filepath.Join(dir, "runtime")
			path := filepath.Join(dir, "config.yaml")
			original := []byte(config.Render(cfg))
			if err := os.WriteFile(path, original, 0o600); err != nil {
				t.Fatal(err)
			}
			policyPath := filepath.Join(dir, "data", "device-policy.json")
			if _, err := device.CreateEmptyPolicyFile(policyPath); err != nil {
				t.Fatal(err)
			}
			saved := []byte(`{"devices":[],"profiles":[{"id":"saved","default_policies":["DIRECT"]}],"templates":[],"rule_sets":[]}`)
			if err := os.WriteFile(policyPath, saved, 0o600); err != nil {
				t.Fatal(err)
			}
			input := controlConfigFrom(cfg, fileDigest(path))
			if rejectSave {
				input.Gateway.LANPrefixLen = 31
			}
			payload, _ := json.Marshal(input)
			_, err := applyControlConfig(path, input.Revision, payload)
			if (err != nil) != rejectSave {
				t.Fatalf("save error=%v, reject=%v", err, rejectSave)
			}
			actual, err := os.ReadFile(policyPath)
			if err != nil || !bytes.Equal(actual, saved) {
				t.Fatalf("existing policy changed: %s, %v", actual, err)
			}
			if rejectSave {
				actual, _ := os.ReadFile(path)
				if !bytes.Equal(actual, original) {
					t.Fatal("rejected save changed the config")
				}
			}
		})
	}
}

func TestDiagnosticLogTailRedactsKnownCredentials(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mihomo.log")
	if err := os.WriteFile(path, []byte("secret-token proxy-user proxy-password\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Mihomo.Secret = "secret-token"
	cfg.UpstreamProxy.Username = "proxy-user"
	cfg.UpstreamProxy.Password = "proxy-password"
	lines := tailLines(path, 10, cfg)
	if len(lines) != 1 || strings.Contains(lines[0], "secret") || strings.Contains(lines[0], "proxy-user") || strings.Contains(lines[0], "proxy-password") {
		t.Fatalf("redacted lines = %#v", lines)
	}
}

func TestDeviceTrafficKeepsLeaseInventoryWhenMihomoIsUnavailable(t *testing.T) {
	server := newTestServer(t)
	cfg, err := config.LoadRuntime(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	policy := `{"devices":[{"id":"iphone-15","name":"Living Room iPhone","mac":"aa:bb:cc:dd:ee:ff","ipv4":"192.168.1.151","profile":"home","egress_mode":"inherit_global"}],"profiles":[{"id":"home","default_policies":["DIRECT"]}],"templates":[],"rule_sets":[]}`
	if err := os.WriteFile(cfg.DevicePolicy.File, []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	server.fetchConnections = func(context.Context, config.Config) (mihomo.ConnectionsSnapshot, error) {
		return mihomo.ConnectionsSnapshot{}, errors.New("mihomo unavailable")
	}
	paths := runtime.NewPaths(cfg)
	if err := os.MkdirAll(filepath.Dir(paths.LeaseFile), 0o700); err != nil {
		t.Fatal(err)
	}
	lease := fmt.Sprintf("%d aa:bb:cc:dd:ee:ff 192.168.1.151 iPhone-15 *\n", time.Now().Add(time.Hour).Unix())
	if err := os.WriteFile(paths.LeaseFile, []byte(lease), 0o600); err != nil {
		t.Fatal(err)
	}

	response := performAuthorized(server, http.MethodGet, "/api/v1/device-traffic", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("device traffic status=%d body=%s", response.Code, response.Body.String())
	}
	var payload DeviceTrafficResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Scope != deviceTrafficScope || len(payload.Devices) != 1 || payload.Devices[0].Hostname != "iPhone-15" || payload.Devices[0].Name != "Living Room iPhone" {
		t.Fatalf("device traffic = %#v", payload)
	}
	if payload.ConnectionError == "" || payload.Totals.Devices != 1 || payload.Totals.ActiveConnections != 0 {
		t.Fatalf("unavailable mihomo response = %#v", payload)
	}
	if payload.GatewayLocal.IP != "192.168.1.20" || payload.GatewayLocal.IdentitySource != identitySourceGatewayLocal || payload.GatewayLocal.Transport != localTransportTUN {
		t.Fatalf("gateway local fallback = %#v", payload.GatewayLocal)
	}
}

func TestDeviceTrafficEndpointAttributesLiveMihomoConnections(t *testing.T) {
	server := newTestServer(t)
	cfg, err := config.LoadRuntime(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	server.fetchConnections = func(context.Context, config.Config) (mihomo.ConnectionsSnapshot, error) {
		return mihomo.ConnectionsSnapshot{UploadTotal: 100, DownloadTotal: 900, Connections: []mihomo.Connection{
			{ID: "one", Upload: 100, Download: 900, Chains: []string{"流媒体组", "美国-02"}, Metadata: map[string]any{"sourceIP": "192.168.1.188"}},
			{ID: "local", Upload: 20, Download: 80, Chains: []string{"Proxy", "edge"}, Metadata: map[string]any{"sourceIP": "198.18.0.1", "type": "Tun", "inboundName": mihomo.SystemTUNListenerName}},
			{ID: "observed", Upload: 10, Download: 40, Chains: []string{"DIRECT"}, Metadata: map[string]any{"sourceIP": "192.168.1.189"}},
		}}, nil
	}
	paths := runtime.NewPaths(cfg)
	if err := os.MkdirAll(filepath.Dir(paths.LeaseFile), 0o700); err != nil {
		t.Fatal(err)
	}
	lease := fmt.Sprintf("%d aa:bb:cc:dd:ee:88 192.168.1.188 Apple-TV *\n", time.Now().Add(time.Hour).Unix())
	if err := os.WriteFile(paths.LeaseFile, []byte(lease), 0o600); err != nil {
		t.Fatal(err)
	}

	response := performAuthorized(server, http.MethodGet, "/api/v1/device-traffic", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("device traffic status=%d body=%s", response.Code, response.Body.String())
	}
	var payload DeviceTrafficResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.ConnectionError != "" || len(payload.Devices) != 2 {
		t.Fatalf("device traffic = %#v", payload)
	}
	var device DeviceTraffic
	for _, candidate := range payload.Devices {
		if candidate.IP == "192.168.1.188" {
			device = candidate
			break
		}
	}
	if device.ActiveConnections != 1 || device.Upload != 100 || device.Download != 900 || device.PrimaryEgress != "流媒体组 → 美国-02" {
		t.Fatalf("attributed device = %#v", device)
	}
	if payload.GatewayLocal.IP != "192.168.1.20" || payload.GatewayLocal.ActiveConnections != 1 || payload.GatewayLocal.Transport != localTransportTUN {
		t.Fatalf("gateway local = %#v", payload.GatewayLocal)
	}
	if payload.UnidentifiedDeviceConnections != 1 || payload.UnclassifiedConnections != 0 || payload.UnmatchedConnections != 1 {
		t.Fatalf("connection categories = %#v", payload)
	}
}

func TestSameLANDevicesEndpointListsSourcesCurrentlyPassingThroughMac(t *testing.T) {
	server := newTestServer(t)
	cfg, err := config.LoadRuntime(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Gateway.Mode = config.GatewayModeSameLAN
	cfg.DHCP.Enabled = false
	policy := `{"devices":[{"id":"living-room","name":"Living Room","mac":"aa:bb:cc:dd:ee:37","ipv4":"192.168.1.137","profile":"home","egress_mode":"inherit_global"}],"profiles":[{"id":"home","default_policies":["DIRECT"]}],"templates":[],"rule_sets":[]}`
	if err := os.WriteFile(cfg.DevicePolicy.File, []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(server.configPath, []byte(config.Render(cfg)), 0o600); err != nil {
		t.Fatal(err)
	}
	bundle, err := device.LoadPolicyBundle(cfg.DevicePolicy.File)
	if err != nil {
		t.Fatal(err)
	}
	paths := runtime.NewPaths(cfg)
	if err := device.WritePolicyBundleSnapshot(paths.DevicePolicyApplied, bundle); err != nil {
		t.Fatal(err)
	}
	if err := runtime.SaveState(paths.StateFile, runtime.State{DevicePolicyDigest: bundle.Digest}); err != nil {
		t.Fatal(err)
	}
	server.fetchConnections = func(context.Context, config.Config) (mihomo.ConnectionsSnapshot, error) {
		return mihomo.ConnectionsSnapshot{Connections: []mihomo.Connection{
			{Upload: 100, Download: 900, Chains: []string{"Proxy", "edge"}, Metadata: map[string]any{"sourceIP": "192.168.1.137"}},
			{Metadata: map[string]any{"sourceIP": "192.168.1.137"}},
			{Metadata: map[string]any{"sourceIP": "192.168.2.20"}},
		}}, nil
	}
	server.discoverNeighbors = func(context.Context, string) ([]macosnetwork.Neighbor, error) {
		return []macosnetwork.Neighbor{{IP: "192.168.1.137", MAC: "AA:BB:CC:DD:EE:37", Interface: "en0"}}, nil
	}

	response := performAuthorized(server, http.MethodGet, "/api/v1/devices", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("devices status=%d body=%s", response.Code, response.Body.String())
	}
	var payload DevicesResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.ObservationError != "" || len(payload.ObservedDevices) != 1 {
		t.Fatalf("observed devices response = %#v", payload)
	}
	observed := payload.ObservedDevices[0]
	if observed.IP != "192.168.1.137" || observed.MAC != "aa:bb:cc:dd:ee:37" || !observed.NeighborObserved || observed.ActiveConnections != 2 {
		t.Fatalf("observed device = %#v", observed)
	}

	trafficResponse := performAuthorized(server, http.MethodGet, "/api/v1/device-traffic", nil)
	if trafficResponse.Code != http.StatusOK {
		t.Fatalf("device traffic status=%d body=%s", trafficResponse.Code, trafficResponse.Body.String())
	}
	var traffic DeviceTrafficResponse
	if err := json.Unmarshal(trafficResponse.Body.Bytes(), &traffic); err != nil {
		t.Fatal(err)
	}
	if len(traffic.Devices) != 1 || traffic.Devices[0].Name != "Living Room" || traffic.Devices[0].MAC != "aa:bb:cc:dd:ee:37" || traffic.Devices[0].IdentitySource != identitySourceRegisteredStatic || traffic.Devices[0].ActiveConnections != 2 || traffic.Devices[0].Upload != 100 || traffic.Devices[0].PrimaryEgress != "Proxy → edge" {
		t.Fatalf("same-LAN device traffic = %#v", traffic)
	}
}

func TestDevicesEndpointKeepsOutOfLANRegistrationDormant(t *testing.T) {
	server := newTestServer(t)
	cfg, err := config.LoadRuntime(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	policy := device.PolicySet{
		Profiles: []device.Profile{{ID: "home", DefaultPolicies: []string{"DIRECT"}}},
		Devices: []device.ManagedDevice{
			{ID: "active", MAC: "aa:bb:cc:dd:ee:01", IPv4: "192.168.1.101", Profile: "home", EgressMode: device.EgressModeDedicated},
			{ID: "dormant", MAC: "aa:bb:cc:dd:ee:02", IPv4: "192.168.60.101", Profile: "home", EgressMode: device.EgressModeDedicated},
		},
	}
	data, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.DevicePolicy.File, data, 0o600); err != nil {
		t.Fatal(err)
	}
	scope, err := cfg.LANScope()
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := device.CompilePolicyBundleForLAN(policy, scope, false)
	if err != nil {
		t.Fatal(err)
	}
	paths := runtime.NewPaths(cfg)
	if err := device.WritePolicyBundleSnapshot(paths.DevicePolicyApplied, bundle); err != nil {
		t.Fatal(err)
	}
	if err := runtime.SaveState(paths.StateFile, runtime.State{DevicePolicyDigest: bundle.Digest}); err != nil {
		t.Fatal(err)
	}

	response := performAuthorized(server, http.MethodGet, "/api/v1/devices", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("devices status=%d body=%s", response.Code, response.Body.String())
	}
	var payload DevicesResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.LANPrefix != "192.168.1.0/24" || len(payload.OutOfLANDevices) != 1 || payload.OutOfLANDevices[0] != "dormant" {
		t.Fatalf("LAN state = %#v", payload)
	}
	if len(payload.DesiredDevices) != 1 || payload.DesiredDevices[0].ID != "active" || len(payload.AppliedDevices) != 1 || payload.AppliedDevices[0].ID != "active" || len(payload.Devices) != 1 || payload.Devices[0].ID != "active" {
		t.Fatalf("runtime devices = %#v", payload)
	}
}

func TestAnnotateCompiledDeviceIPv6BlockState(t *testing.T) {
	devices := []device.CompiledDevice{
		{ID: "console", GatewayTarget: device.GatewayTargetUpstreamRouter},
		{ID: "phone", GatewayTarget: device.GatewayTargetOpenSurge},
	}
	annotateCompiledDeviceIPv6BlockState(devices, true)
	if !devices[0].IPv6Blocked || devices[1].IPv6Blocked {
		t.Fatalf("compiled device IPv6 state = %#v", devices)
	}
	annotateCompiledDeviceIPv6BlockState(devices, false)
	if devices[0].IPv6Blocked {
		t.Fatalf("disabled downstream IPv6 still reported blocked = %#v", devices)
	}
}

func newTestServer(t *testing.T) *Server {
	server, _ := newTestServerWithNetwork(t)
	return server
}

func newTestServerWithNetwork(t *testing.T) (*Server, *fakeNetworkRunner) {
	t.Helper()
	dir := t.TempDir()
	mihomoAPI := newReadyMihomoTestServer(t)
	configPath := filepath.Join(dir, "config.yaml")
	policyPath := filepath.Join(dir, "device-policy.json")
	if err := os.WriteFile(policyPath, []byte(`{"devices":[],"profiles":[],"templates":[],"rule_sets":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte(`gateway:
  mode: "same_wifi_dhcp"
  interface: "en0"
  lan_ip: "192.168.1.20"
  upstream_interface: "en0"
dhcp:
  enabled: true
  range_start: "192.168.1.120"
  range_end: "192.168.1.199"
device_policy:
  file: "`+policyPath+`"
transparent:
  mode: "tun"
mihomo:
  api_addr: "`+mihomoAPI.URL+`"
runtime:
  dir: "`+filepath.Join(dir, "runtime")+`"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	network := &fakeNetworkRunner{}
	discover := func(context.Context, string, string) (macosnetwork.Snapshot, error) {
		mode := macosnetwork.IPv4ModeDHCP
		if network.manual.IPv4 != "" {
			mode = macosnetwork.IPv4ModeManual
		}
		return macosnetwork.Snapshot{NetworkService: "Wi-Fi", Interface: "en0", IPv4Mode: mode, IPv4: "192.168.1.20", SubnetMask: "255.255.255.0", Router: "192.168.1.1", DNS: []string{"192.168.1.1"}}, nil
	}
	server, err := New(Options{ConfigPath: configPath, Addr: "127.0.0.1:61767", StoreDir: filepath.Join(dir, "store"), Runner: fakeRunner{}, NetworkRunner: network, ConfigRunner: fakeConfigurationRunner{}, DiscoverNetwork: discover, ListInterfaces: func(context.Context) ([]macosnetwork.InterfaceOption, error) {
		return []macosnetwork.InterfaceOption{{Interface: "en0", NetworkService: "Wi-Fi", IPv6LinkLocal: "fe80::100"}, {Interface: "en7", NetworkService: "USB LAN", IPv6LinkLocal: "fe80::700"}}, nil
	}, DiscoverNeighbors: func(context.Context, string) ([]macosnetwork.Neighbor, error) { return []macosnetwork.Neighbor{}, nil }, DiscoverTailscale: func(context.Context) (TailscaleDiscoveryResponse, error) {
		return TailscaleDiscoveryResponse{}, errors.New("Tailscale unavailable in test")
	}, PingRouter: func(context.Context, string) error { return nil }, Static: http.NotFoundHandler(), Credentials: &memoryCredentialStore{}})
	if err != nil {
		t.Fatal(err)
	}
	server.dnsPreviewConfig = testDNSPreviewConfig
	server.checkListeners = func(context.Context, config.Config) error { return nil }
	server.sessions["expired"] = time.Now().Add(-time.Minute)
	return server, network
}

func newReadyMihomoTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/version":
			_, _ = w.Write([]byte(`{"version":"test","meta":true}`))
		case "/configs":
			_, _ = w.Write([]byte(`{"tun":{"enable":true,"device":"utun-test","inet4-address":["198.18.0.1/30"]}}`))
		case "/proxies", "/providers/proxies", "/providers/rules":
			_, _ = w.Write([]byte(`{"proxies":{},"providers":{}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func testDNSPreviewConfig(_ context.Context, cfg config.Config) config.Config {
	cfg.LocalSystemDNS.PreviewSnapshot = func() ([]string, []string, error) { return []string{"192.168.1.1"}, nil, nil }
	return cfg
}

type fakeRunner struct{}

func (fakeRunner) PreviewCustomDNS(ctx context.Context, path string, input PolicyWorkspaceInput) (CustomDNSPreview, error) {
	return previewCustomDNSWith(ctx, path, input, testDNSPreviewConfig)
}

func (fakeRunner) Run(_ context.Context, _, _ string) error { return nil }
func (fakeRunner) StartPolicyWorkspace(_ context.Context, _ string, _ PolicyWorkspaceInput) error {
	return nil
}

type recordingActionRunner struct {
	action    string
	count     int
	workspace *PolicyWorkspaceInput
}

func (r *recordingActionRunner) Run(_ context.Context, action, _ string) error {
	r.action = action
	r.count++
	return nil
}

func (r *recordingActionRunner) StartPolicyWorkspace(_ context.Context, _ string, input PolicyWorkspaceInput) error {
	r.action = "start"
	r.count++
	r.workspace = &input
	return nil
}

type actionRunnerFunc func(context.Context, string, string) error

func (f actionRunnerFunc) Run(ctx context.Context, action, configPath string) error {
	return f(ctx, action, configPath)
}

func (f actionRunnerFunc) StartPolicyWorkspace(ctx context.Context, configPath string, _ PolicyWorkspaceInput) error {
	return f(ctx, "start", configPath)
}

func waitForStoredOperation(t *testing.T, server *Server, id, state string) Operation {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		op, err := server.store.Operation(id)
		if err == nil && op.State == state {
			return op
		}
		time.Sleep(10 * time.Millisecond)
	}
	op, err := server.store.Operation(id)
	t.Fatalf("operation %q did not reach %q: op=%#v err=%v", id, state, op, err)
	return Operation{}
}

type fakeConfigurationRunner struct {
	profileErr      error
	profileReloaded bool
}

type recordingConfigurationRunner struct {
	fakeConfigurationRunner
	profilePayload []byte
	sourceDigest   string
	overlayDigest  string
}

type recordingTailscaleConfigurationRunner struct {
	fakeConfigurationRunner
	called bool
}

func (f *recordingTailscaleConfigurationRunner) ApplyTailscale(_ context.Context, _, revision string, _ []byte) (ProfileApplyResult, error) {
	f.called = true
	return ProfileApplyResult{Revision: revision + "-tailscale", Reloaded: true}, nil
}

func (f *recordingConfigurationRunner) ApplyProfile(_ context.Context, _, revision string, payload []byte, sourceDigest, overlayDigest string) (ProfileApplyResult, error) {
	f.profilePayload = append([]byte(nil), payload...)
	f.sourceDigest = sourceDigest
	f.overlayDigest = overlayDigest
	return ProfileApplyResult{Revision: revision + "-applied"}, nil
}

func (f fakeConfigurationRunner) ApplyProfile(_ context.Context, _, revision string, _ []byte, _, _ string) (ProfileApplyResult, error) {
	if f.profileErr != nil {
		return ProfileApplyResult{}, f.profileErr
	}
	return ProfileApplyResult{Revision: revision + "-applied", Reloaded: f.profileReloaded}, nil
}

func (fakeConfigurationRunner) ApplyDevicePolicy(_ context.Context, _, _ string, payload []byte) (string, error) {
	var policy device.PolicySet
	if err := json.Unmarshal(payload, &policy); err != nil {
		return "", err
	}
	bundle, err := device.CompilePolicyBundle(policy)
	return bundle.Digest, err
}

func (fakeConfigurationRunner) ApplyControlConfig(_ context.Context, path, revision string, payload []byte) (string, error) {
	return applyControlConfig(path, revision, payload)
}

func (fakeConfigurationRunner) ApplyTailscale(_ context.Context, _, revision string, _ []byte) (ProfileApplyResult, error) {
	return ProfileApplyResult{Revision: revision + "-tailscale"}, nil
}

func (fakeConfigurationRunner) ForgetTailscaleIdentity(_ context.Context, _, revision string) (string, error) {
	return revision, nil
}

type fakeNetworkRunner struct {
	manual       macosnetwork.ManualConfig
	dhcpRestored bool
	servers      []string
	probeCount   int
}

func (f *fakeNetworkRunner) SetManual(_ context.Context, _ string, cfg macosnetwork.ManualConfig) error {
	f.manual = cfg
	return nil
}
func (f *fakeNetworkRunner) SetDHCP(_ context.Context, _, _ string) error {
	f.dhcpRestored = true
	return nil
}
func (f *fakeNetworkRunner) ProbeDHCP(_ context.Context, _, _ string, _ time.Duration) ([]string, error) {
	f.probeCount++
	return append([]string{}, f.servers...), nil
}

func performAuthorized(server *Server, method, path string, body []byte) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "http://127.0.0.1:61767"+path, bytes.NewReader(body))
	request.Host = "127.0.0.1:61767"
	request.Header.Set("Authorization", "Bearer "+server.token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	return response
}

func TestControlConfigTUNStack(t *testing.T) {
	server := newTestServer(t)
	read := func(want string) ControlConfig {
		t.Helper()
		response := performAuthorized(server, http.MethodGet, "/api/v1/config", nil)
		var current ControlConfig
		if err := json.Unmarshal(response.Body.Bytes(), &current); err != nil {
			t.Fatal(err)
		}
		if stack := current.Transparent.TUNStack; stack == nil || *stack != want {
			t.Fatalf("GET should report %q, got %s", want, response.Body)
		}
		return current
	}
	put := func(current ControlConfig, want int) {
		t.Helper()
		body, err := json.Marshal(current)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:61767/api/v1/config", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+server.token)
		req.Header.Set("If-Match", current.Revision)
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, req)
		if response.Code != want {
			t.Fatalf("PUT got %d, want %d: %s", response.Code, want, response.Body)
		}
	}
	current := read("mixed")
	for _, stack := range []string{"gvisor", "mixed", "system"} {
		current.Transparent.TUNStack = &stack
		put(current, http.StatusOK)
		current = read(stack)
		current.Transparent.TUNStack = nil // older clients save unrelated fields
		current.Mihomo.SnifferEnabled = nil
		put(current, http.StatusOK)
		current = read(stack)
	}
	for _, bad := range []string{"", "unknown"} {
		current.Transparent.TUNStack = &bad
		put(current, http.StatusUnprocessableEntity)
		current = read("system")
	}
	stack := "gvisor"
	current.Transparent.TUNStack = &stack
	if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryGatewayStopped, Required: true}); err != nil {
		t.Fatal(err)
	}
	put(current, http.StatusConflict)
	if err := server.store.SaveRecovery(RecoveryState{Stage: RecoveryIdle}); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadRuntime(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	paths := runtime.NewPaths(cfg)
	if err := runtime.Ensure(paths); err != nil {
		t.Fatal(err)
	}
	if err := runtime.SaveState(paths.StateFile, runtime.State{StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	put(current, http.StatusConflict) // dead core with residual gateway state
	read("system")
}

func TestControlConfigMacTUNIPv6PreservesLegacySaves(t *testing.T) {
	cfg := config.Default()
	cfg.Transparent.Mode = config.TransparentModeTUN
	cfg.Runtime.Dir = t.TempDir()
	cfg.Mihomo.Config = filepath.Join(cfg.Runtime.Dir, "mihomo.yaml")
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(config.Render(cfg)), 0600); err != nil {
		t.Fatal(err)
	}
	off, on := false, true
	for _, value := range []*bool{&off, nil, &on} {
		current, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		input := controlConfigFrom(current, fileDigest(path))
		if input.Transparent.MacTUNIPv6 == nil {
			t.Fatal("GET must include the preference")
		}
		input.Transparent.MacTUNIPv6 = value
		payload, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := applyControlConfig(path, input.Revision, payload); err != nil {
			t.Fatal(err)
		}
		updated, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		want := current.Transparent.MacTUNIPv6
		if value != nil {
			want = *value
		}
		if updated.Transparent.MacTUNIPv6 != want {
			t.Fatal("preference lost", updated.Transparent)
		}
		if updated.DNS.IPv6 != current.DNS.IPv6 || updated.Transparent.TUNIPv6 != current.Transparent.TUNIPv6 {
			t.Fatal("changed other IPv6 controls")
		}
	}
}

func TestTakeoverRejectsOccupiedListenersBeforeNetworkChanges(t *testing.T) {
	s, n := newTestServerWithNetwork(t)
	s.checkListeners = func(context.Context, config.Config) error { return fmt.Errorf("mixed tcp :7890 already in use") }
	res := performAuthorized(s, http.MethodPost, "/api/v1/recovery/prepare", nil)
	state, _ := s.store.Recovery()
	if res.Code != 422 || !strings.Contains(res.Body.String(), ":7890") || state.Required || n.manual.IPv4 != "" {
		t.Fatalf("status=%d body=%s recovery=%+v", res.Code, res.Body, state)
	}
}
