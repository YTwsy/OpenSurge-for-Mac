package mihomo

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"open-mihomo-gateway/internal/config"
)

type Version struct {
	Version string `json:"version"`
	Meta    bool   `json:"meta"`
}

type TUNRuntimeState struct {
	Enabled       bool     `json:"enabled"`
	Stack         string   `json:"stack,omitempty"`
	Device        string   `json:"device,omitempty"`
	IPv4Addresses []string `json:"ipv4_addresses,omitempty"`
	IPv6Addresses []string `json:"ipv6_addresses,omitempty"`
}

type runtimeConfigResponse struct {
	TUN *struct {
		Enable        bool     `json:"enable"`
		Stack         string   `json:"stack"`
		Device        string   `json:"device"`
		IPv4Addresses []string `json:"inet4-address"`
		IPv6Addresses []string `json:"inet6-address"`
	} `json:"tun"`
}

type ProxyGroup struct {
	Name            string   `json:"name"`
	Type            string   `json:"type"`
	Selected        string   `json:"selected"`
	Options         []string `json:"options"`
	SelectedProbeID string   `json:"selected_probe_id,omitempty"`
	// Parallel to Options. Empty entries use the original top-level name.
	OptionProbeIDs []string `json:"option_probe_ids,omitempty"`
}

const (
	DefaultProxyDelayTestURL             = "https://www.gstatic.com/generate_204"
	DefaultTailscaleWarmupURL            = "http://100.100.100.100/"
	DefaultTailscaleExitNodeTestURL      = "http://1.1.1.1/cdn-cgi/trace"
	DefaultTailscaleExitNodeTestTimeout  = 15 * time.Second
	defaultTailscaleTailnetWarmupTimeout = 4 * time.Second
)

type ProxyHealthSnapshot struct {
	TestURL string        `json:"test_url"`
	Proxies []ProxyHealth `json:"proxies"`
}

type ProxyHealth struct {
	ProbeID         string `json:"probe_id,omitempty"`
	SelectedProbeID string `json:"selected_probe_id,omitempty"`
	Name            string `json:"name"`
	DisplayName     string `json:"display_name,omitempty"`
	Type            string `json:"type"`
	Role            string `json:"role,omitempty"`
	Selected        string `json:"selected,omitempty"`
	Provider        string `json:"provider,omitempty"`
	UDP             bool   `json:"udp"`
	Status          string `json:"status"`
	DelayMS         int    `json:"delay_ms,omitempty"`
	TestedAt        string `json:"tested_at,omitempty"`
	Probeable       bool   `json:"probeable"`

	// Only the controller snapshot determines the probe route. A top-level
	// proxy may also carry provider metadata.
	providerOnly bool
}

func (p ProxyHealth) ProbeKey() string {
	if p.ProbeID != "" {
		return p.ProbeID
	}
	return p.Name
}

type ProxyDelayResult struct {
	ProbeID  string `json:"probe_id,omitempty"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	DelayMS  int    `json:"delay_ms,omitempty"`
	TestedAt string `json:"tested_at"`
	TestURL  string `json:"test_url"`
	Error    string `json:"error,omitempty"`
}

type ConnectionsSnapshot struct {
	UploadTotal   int64        `json:"upload_total"`
	DownloadTotal int64        `json:"download_total"`
	Connections   []Connection `json:"connections"`
}

type Connection struct {
	ID          string         `json:"id"`
	Upload      int64          `json:"upload"`
	Download    int64          `json:"download"`
	Start       string         `json:"start,omitempty"`
	Chains      []string       `json:"chains,omitempty"`
	Rule        string         `json:"rule,omitempty"`
	RulePayload string         `json:"rule_payload,omitempty"`
	Metadata    map[string]any `json:"metadata,omitempty"`
}

type ProvidersSnapshot struct {
	ProxyProviders []ProxyProvider `json:"proxy_providers"`
	RuleProviders  []RuleProvider  `json:"rule_providers"`
}

type ProxyProvider struct {
	Name           string          `json:"name"`
	Type           string          `json:"type"`
	VehicleType    string          `json:"vehicle_type"`
	UpdatedAt      string          `json:"updated_at,omitempty"`
	TestURL        string          `json:"test_url,omitempty"`
	ExpectedStatus string          `json:"expected_status,omitempty"`
	ProxyCount     int             `json:"proxy_count"`
	Proxies        []ProviderProxy `json:"proxies"`
}

type ProviderProxy struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Alive bool   `json:"alive"`
}

type RuleProvider struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	VehicleType string `json:"vehicle_type"`
	Behavior    string `json:"behavior,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
	RuleCount   int    `json:"rule_count"`
}

type proxyRecord struct {
	NowProvider  string               `json:"nowProvider"`
	AllProviders []string             `json:"allProviders"`
	Name         string               `json:"name"`
	Type         string               `json:"type"`
	Now          string               `json:"now"`
	All          []string             `json:"all"`
	Provider     string               `json:"provider"`
	UDP          bool                 `json:"udp"`
	Alive        *bool                `json:"alive"`
	History      []proxyHistoryRecord `json:"history"`
}

type proxyHistoryRecord struct {
	Time  string `json:"time"`
	Delay int    `json:"delay"`
}

type proxiesResponse struct {
	Proxies map[string]proxyRecord `json:"proxies"`
}

type connectionsResponse struct {
	UploadTotal   int64              `json:"uploadTotal"`
	DownloadTotal int64              `json:"downloadTotal"`
	Connections   []connectionRecord `json:"connections"`
}

type proxyProvidersResponse struct {
	Providers map[string]proxyProviderRecord `json:"providers"`
}

type proxyProviderRecord struct {
	Name           string        `json:"name"`
	Type           string        `json:"type"`
	VehicleType    string        `json:"vehicleType"`
	UpdatedAt      string        `json:"updatedAt"`
	TestURL        string        `json:"testUrl"`
	ExpectedStatus string        `json:"expectedStatus"`
	Proxies        []proxyRecord `json:"proxies"`
}

type ruleProvidersResponse struct {
	Providers map[string]ruleProviderRecord `json:"providers"`
}

type ruleProviderRecord struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	VehicleType string `json:"vehicleType"`
	Behavior    string `json:"behavior"`
	UpdatedAt   string `json:"updatedAt"`
	RuleCount   int    `json:"ruleCount"`
	Rules       []any  `json:"rules"`
}

type connectionRecord struct {
	ID          string         `json:"id"`
	Upload      int64          `json:"upload"`
	Download    int64          `json:"download"`
	Start       string         `json:"start"`
	Chains      []string       `json:"chains"`
	Rule        string         `json:"rule"`
	RulePayload string         `json:"rulePayload"`
	Metadata    map[string]any `json:"metadata"`
}

func FetchVersion(ctx context.Context, cfg config.Config) (Version, error) {
	client := &http.Client{Timeout: 2 * time.Second}
	return fetchVersionWithClient(ctx, cfg, client)
}

func FetchTUNRuntimeState(ctx context.Context, cfg config.Config) (TUNRuntimeState, error) {
	client := &http.Client{Timeout: 2 * time.Second}
	return fetchTUNRuntimeStateWithClient(ctx, cfg, client)
}

func FetchProxyGroups(ctx context.Context, cfg config.Config) ([]ProxyGroup, error) {
	client := &http.Client{Timeout: 2 * time.Second}
	return fetchProxyGroupsWithClient(ctx, cfg, client)
}

func FetchProxyHealth(ctx context.Context, cfg config.Config) (ProxyHealthSnapshot, error) {
	client := &http.Client{Timeout: 2 * time.Second}
	return fetchProxyHealthWithClient(ctx, cfg, client)
}

func MeasureProxyDelay(ctx context.Context, cfg config.Config, proxyName, testURL string, timeout time.Duration) ProxyDelayResult {
	return MeasureProxyHealthDelay(ctx, cfg, ProxyHealth{Name: proxyName}, testURL, timeout)
}

func MeasureProxyHealthDelay(ctx context.Context, cfg config.Config, proxy ProxyHealth, testURL string, timeout time.Duration) ProxyDelayResult {
	if strings.TrimSpace(testURL) == "" {
		testURL = DefaultProxyDelayTestURL
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	client := &http.Client{Timeout: timeout + time.Second}
	return measureProxyDelayWithClient(ctx, cfg, client, proxy, testURL, timeout)
}

// WarmTailscale deliberately sends one best-effort request through the managed
// outbound. mihomo initializes its embedded Tailscale node lazily on the first
// dial, so this moves that work into gateway startup instead of waiting for a
// user's first Tailnet request. A failed target probe still exercises the
// outbound initialization path and must not make the gateway lifecycle fail.
func WarmTailscale(ctx context.Context, cfg config.Config) ProxyDelayResult {
	testURL := tailscaleWarmupURL(cfg)
	timeout := tailscaleWarmupTimeout(cfg)
	return MeasureProxyDelay(ctx, cfg, config.TailscaleProxyName, testURL, timeout)
}

func tailscaleWarmupURL(cfg config.Config) string {
	if cfg.Tailscale.ExitNode != "" {
		return DefaultTailscaleExitNodeTestURL
	}
	return DefaultTailscaleWarmupURL
}

func tailscaleWarmupTimeout(cfg config.Config) time.Duration {
	if cfg.Tailscale.ExitNode != "" {
		return DefaultTailscaleExitNodeTestTimeout
	}
	return defaultTailscaleTailnetWarmupTimeout
}

func SelectProxyGroup(ctx context.Context, cfg config.Config, groupName, selected string) error {
	client := &http.Client{Timeout: 2 * time.Second}
	return selectProxyGroupWithClient(ctx, cfg, client, groupName, selected)
}

func FetchConnections(ctx context.Context, cfg config.Config) (ConnectionsSnapshot, error) {
	client := &http.Client{Timeout: 2 * time.Second}
	return fetchConnectionsWithClient(ctx, cfg, client)
}

func CloseConnections(ctx context.Context, cfg config.Config, connectionIDs []string) (int, error) {
	client := &http.Client{Timeout: 2 * time.Second}
	return closeConnectionsWithClient(ctx, cfg, client, connectionIDs)
}

func FetchProviders(ctx context.Context, cfg config.Config) (ProvidersSnapshot, error) {
	client := &http.Client{Timeout: 2 * time.Second}
	return fetchProvidersWithClient(ctx, cfg, client)
}

func UpdateProxyProvider(ctx context.Context, cfg config.Config, providerName string) (ProxyProvider, error) {
	client := &http.Client{Timeout: 5 * time.Second}
	return updateProxyProviderWithClient(ctx, cfg, client, providerName)
}

func fetchVersionWithClient(ctx context.Context, cfg config.Config, client *http.Client) (Version, error) {
	req, err := newAPIRequest(ctx, cfg, http.MethodGet, "/version", nil)
	if err != nil {
		return Version{}, err
	}

	resp, err := client.Do(req)
	if err != nil {
		return Version{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Version{}, fmt.Errorf("mihomo API returned %s", resp.Status)
	}

	var version Version
	if err := json.NewDecoder(resp.Body).Decode(&version); err != nil {
		if errors.Is(err, io.EOF) {
			return Version{}, fmt.Errorf("empty mihomo API response")
		}
		return Version{}, err
	}
	return version, nil
}

func fetchTUNRuntimeStateWithClient(ctx context.Context, cfg config.Config, client *http.Client) (TUNRuntimeState, error) {
	req, err := newAPIRequest(ctx, cfg, http.MethodGet, "/configs", nil)
	if err != nil {
		return TUNRuntimeState{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return TUNRuntimeState{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return TUNRuntimeState{}, fmt.Errorf("mihomo API returned %s", resp.Status)
	}
	var body runtimeConfigResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		if errors.Is(err, io.EOF) {
			return TUNRuntimeState{}, fmt.Errorf("empty mihomo API response")
		}
		return TUNRuntimeState{}, err
	}
	if body.TUN == nil {
		return TUNRuntimeState{}, fmt.Errorf("mihomo runtime config did not report TUN state")
	}
	// Mihomo returns Mixed, gVisor or System, even for the last failed
	// listener. Never infer an active stack from a disabled TUN or the draft.
	stack := strings.ToLower(body.TUN.Stack)
	if !body.TUN.Enable || !config.ValidTUNStack(stack) {
		stack = ""
	}
	return TUNRuntimeState{
		Enabled:       body.TUN.Enable,
		Stack:         stack,
		Device:        body.TUN.Device,
		IPv4Addresses: body.TUN.IPv4Addresses,
		IPv6Addresses: body.TUN.IPv6Addresses,
	}, nil
}

func fetchProxyGroupsWithClient(ctx context.Context, cfg config.Config, client *http.Client) ([]ProxyGroup, error) {
	body, err := fetchProxiesWithClient(ctx, cfg, client)
	if err != nil {
		return nil, err
	}

	groups := make([]ProxyGroup, 0, len(body.Proxies))
	for name, proxy := range body.Proxies {
		if len(proxy.All) == 0 {
			continue
		}
		if proxy.Name == "" {
			proxy.Name = name
		}
		groups = append(groups, ProxyGroup{
			Name:            proxy.Name,
			Type:            proxy.Type,
			Selected:        proxy.Now,
			Options:         proxy.All,
			OptionProbeIDs:  proxy.optionProbeIDs(),
			SelectedProbeID: providerMember{proxy.NowProvider, proxy.Now}.probeID(),
		})
	}
	sort.Slice(groups, func(i, j int) bool {
		return groups[i].Name < groups[j].Name
	})
	return groups, nil
}

// A provider refresh may reorder members. Identify a probe by the exact
// provider and name, never by the position or a client-supplied route.
type providerMember struct {
	provider, name string
}

func (m providerMember) probeID() string {
	if m.provider == "" {
		return ""
	}
	encoded, _ := json.Marshal([2]string{m.provider, m.name})
	return fmt.Sprintf("provider:%x", sha256.Sum256(encoded))
}

func (p proxyRecord) member(i int) providerMember {
	m := providerMember{name: p.All[i]}
	if len(p.AllProviders) == len(p.All) {
		m.provider = p.AllProviders[i]
	}
	return m
}

func (p proxyRecord) optionProbeIDs() []string {
	var ids []string
	for i := range p.All {
		if id := p.member(i).probeID(); id != "" {
			if ids == nil {
				ids = make([]string, len(p.All))
			}
			ids[i] = id
		}
	}
	return ids
}

func fetchProxyHealthWithClient(ctx context.Context, cfg config.Config, client *http.Client) (ProxyHealthSnapshot, error) {
	body, err := fetchProxiesWithClient(ctx, cfg, client)
	if err != nil {
		return ProxyHealthSnapshot{}, err
	}

	proxies := make([]ProxyHealth, 0, len(body.Proxies))
	wanted := make(map[providerMember]bool)
	for name, proxy := range body.Proxies {
		if proxy.Name == "" {
			proxy.Name = name
		}
		proxies = append(proxies, proxyHealthFromRecord(cfg, proxy, false))
		for i, option := range proxy.All {
			member := proxy.member(i)
			_, topLevel := body.Proxies[option]
			// Only legacy controllers omit allProviders entirely. An empty
			// origin or a malformed array cannot identify a subscription.
			if option != "" && !IsLocalRoutingGroup(option) && (member.provider != "" || (proxy.AllProviders == nil && !topLevel)) {
				wanted[member] = true
			}
		}
	}
	// /proxies lists group members, but omits provider-only leaves. A
	// provider outage should not hide ordinary nodes or block selection.
	if len(wanted) > 0 {
		providers, err := fetchProxyProviderRecords(ctx, cfg, client)
		if ctx.Err() != nil {
			return ProxyHealthSnapshot{}, ctx.Err()
		}
		if err == nil {
			for member, proxy := range resolveProviderMembers(wanted, providers) {
				health := proxyHealthFromRecord(cfg, proxy, true)
				health.ProbeID = member.probeID()
				proxies = append(proxies, health)
			}
		}
	}
	sort.Slice(proxies, func(i, j int) bool {
		if proxies[i].Name == proxies[j].Name {
			return proxies[i].ProbeID < proxies[j].ProbeID
		}
		return proxies[i].Name < proxies[j].Name
	})
	return ProxyHealthSnapshot{TestURL: DefaultProxyDelayTestURL, Proxies: proxies}, nil
}

func resolveProviderMembers(wanted map[providerMember]bool, providers map[string]proxyProviderRecord) map[providerMember]proxyRecord {
	resolved := make(map[providerMember]proxyRecord, len(wanted))
	// Mixed snapshots must not infer a second, unscoped route for a
	// known provider member, even if another provider lists the same name.
	for member := range wanted {
		if member.provider != "" {
			delete(wanted, providerMember{name: member.name})
		}
	}
	for name, provider := range providers {
		if name == "" || IsLocalRoutingGroup(name) || strings.EqualFold(provider.VehicleType, "Compatible") {
			continue
		}
		for _, proxy := range provider.Proxies {
			member := providerMember{provider: name, name: proxy.Name}
			if !wanted[member] {
				// Older cores only report names. Accept a unique match, but
				// never substitute another subscription for a scoped member.
				member.provider = ""
				if !wanted[member] {
					continue
				}
			}
			if _, duplicate := resolved[member]; duplicate {
				delete(resolved, member)
				delete(wanted, member)
				continue
			}
			proxy.Provider = name
			resolved[member] = proxy
		}
	}
	return resolved
}

func proxyHealthFromRecord(cfg config.Config, proxy proxyRecord, providerOnly bool) ProxyHealth {
	health := ProxyHealth{
		SelectedProbeID: providerMember{proxy.NowProvider, proxy.Now}.probeID(),
		Name:            proxy.Name,
		Type:            proxy.Type,
		Selected:        proxy.Now,
		Provider:        proxy.Provider,
		UDP:             proxy.UDP,
		Status:          "untested",
		Probeable:       proxyIsProbeable(proxy.Type),
		providerOnly:    providerOnly,
	}
	if !providerOnly && health.Name == config.TailscaleProxyName && cfg.Tailscale.Enabled {
		health.DisplayName = cfg.Tailscale.DisplayName
		health.Type = "Tailscale"
		health.Role = "tailnet"
		if cfg.Tailscale.ExitNode != "" {
			health.Role = "exit_node"
		} else {
			health.Probeable = false
			health.Status = "available_on_demand"
		}
	}
	if !providerOnly && health.Name == config.TailscaleExitGroupName && cfg.Tailscale.Enabled && cfg.Tailscale.ExitNode != "" {
		health.DisplayName = cfg.Tailscale.DisplayName + " · Exit Node"
		health.Role = "exit_node"
	}
	if !health.Probeable && health.Role != "tailnet" {
		health.Status = "not_applicable"
	}
	if health.Probeable && len(proxy.History) > 0 {
		latest := proxy.History[len(proxy.History)-1]
		health.DelayMS = latest.Delay
		health.TestedAt = latest.Time
		if latest.Delay > 0 {
			health.Status = "reachable"
		} else {
			health.Status = "unreachable"
		}
	} else if health.Probeable && proxy.Alive != nil {
		if !*proxy.Alive {
			health.Status = "unreachable"
		} else if !providerOnly {
			// Provider nodes start with alive=true before their first test.
			health.Status = "reachable"
		}
	}
	return health
}

func fetchProxiesWithClient(ctx context.Context, cfg config.Config, client *http.Client) (proxiesResponse, error) {
	req, err := newAPIRequest(ctx, cfg, http.MethodGet, "/proxies", nil)
	if err != nil {
		return proxiesResponse{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return proxiesResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return proxiesResponse{}, fmt.Errorf("mihomo API returned %s", resp.Status)
	}
	var body proxiesResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		if errors.Is(err, io.EOF) {
			return proxiesResponse{}, fmt.Errorf("empty mihomo API response")
		}
		return proxiesResponse{}, err
	}
	return body, nil
}

func measureProxyDelayWithClient(ctx context.Context, cfg config.Config, client *http.Client, proxy ProxyHealth, testURL string, timeout time.Duration) ProxyDelayResult {
	result := ProxyDelayResult{Name: proxy.Name, ProbeID: proxy.ProbeID, Status: "unreachable", TestedAt: time.Now().UTC().Format(time.RFC3339), TestURL: testURL}
	query := url.Values{}
	query.Set("url", testURL)
	query.Set("timeout", fmt.Sprintf("%d", timeout.Milliseconds()))
	path := "/proxies/" + url.PathEscape(proxy.Name) + "/delay"
	if proxy.providerOnly {
		path = "/providers/proxies/" + url.PathEscape(proxy.Provider) + "/" + url.PathEscape(proxy.Name) + "/healthcheck"
	}
	req, err := newAPIRequest(ctx, cfg, http.MethodGet, path+"?"+query.Encode(), nil)
	if err != nil {
		result.Status, result.Error = "error", err.Error()
		return result
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			result.Status = "timeout"
		} else if netErr, ok := err.(interface{ Timeout() bool }); ok && netErr.Timeout() {
			result.Status = "timeout"
		}
		result.Error = err.Error()
		return result
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		result.Error = strings.TrimSpace(string(message))
		if resp.StatusCode == http.StatusGatewayTimeout || strings.Contains(strings.ToLower(result.Error), "timeout") || strings.Contains(strings.ToLower(result.Error), "deadline exceeded") {
			result.Status = "timeout"
		}
		if result.Error == "" {
			result.Error = "mihomo API returned " + resp.Status
		}
		return result
	}
	var body struct {
		Delay int `json:"delay"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		result.Status, result.Error = "error", err.Error()
		return result
	}
	if body.Delay <= 0 {
		result.Error = "proxy delay probe returned no usable delay"
		return result
	}
	result.Status = "reachable"
	result.DelayMS = body.Delay
	return result
}

func proxyIsProbeable(proxyType string) bool {
	switch strings.ToLower(strings.TrimSpace(proxyType)) {
	case "", "reject", "rejectdrop", "reject-drop", "pass", "passrule", "pass-rule", "compatible":
		return false
	default:
		return true
	}
}

func fetchConnectionsWithClient(ctx context.Context, cfg config.Config, client *http.Client) (ConnectionsSnapshot, error) {
	req, err := newAPIRequest(ctx, cfg, http.MethodGet, "/connections", nil)
	if err != nil {
		return ConnectionsSnapshot{}, err
	}

	resp, err := client.Do(req)
	if err != nil {
		return ConnectionsSnapshot{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ConnectionsSnapshot{}, fmt.Errorf("mihomo API returned %s", resp.Status)
	}

	var body connectionsResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		if errors.Is(err, io.EOF) {
			return ConnectionsSnapshot{}, fmt.Errorf("empty mihomo API response")
		}
		return ConnectionsSnapshot{}, err
	}

	connections := make([]Connection, 0, len(body.Connections))
	for _, connection := range body.Connections {
		connections = append(connections, Connection{
			ID:          connection.ID,
			Upload:      connection.Upload,
			Download:    connection.Download,
			Start:       connection.Start,
			Chains:      connection.Chains,
			Rule:        connection.Rule,
			RulePayload: connection.RulePayload,
			Metadata:    connection.Metadata,
		})
	}

	return ConnectionsSnapshot{
		UploadTotal:   body.UploadTotal,
		DownloadTotal: body.DownloadTotal,
		Connections:   connections,
	}, nil
}

func closeConnectionsWithClient(ctx context.Context, cfg config.Config, client *http.Client, connectionIDs []string) (int, error) {
	closed := 0
	seen := make(map[string]struct{}, len(connectionIDs))
	var closeErrors []error
	for _, connectionID := range connectionIDs {
		connectionID = strings.TrimSpace(connectionID)
		if connectionID == "" {
			continue
		}
		if _, exists := seen[connectionID]; exists {
			continue
		}
		seen[connectionID] = struct{}{}

		req, err := newAPIRequest(ctx, cfg, http.MethodDelete, "/connections/"+url.PathEscape(connectionID), nil)
		if err != nil {
			closeErrors = append(closeErrors, fmt.Errorf("close connection %q: %w", connectionID, err))
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			closeErrors = append(closeErrors, fmt.Errorf("close connection %q: %w", connectionID, err))
			continue
		}
		_, readErr := io.Copy(io.Discard, resp.Body)
		closeErr := resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			closeErrors = append(closeErrors, fmt.Errorf("close connection %q: mihomo API returned %s", connectionID, resp.Status))
			continue
		}
		if readErr != nil {
			closeErrors = append(closeErrors, fmt.Errorf("close connection %q response: %w", connectionID, readErr))
			continue
		}
		if closeErr != nil {
			closeErrors = append(closeErrors, fmt.Errorf("close connection %q response: %w", connectionID, closeErr))
			continue
		}
		closed++
	}
	return closed, errors.Join(closeErrors...)
}

func fetchProvidersWithClient(ctx context.Context, cfg config.Config, client *http.Client) (ProvidersSnapshot, error) {
	proxyProviders, err := fetchProxyProvidersWithClient(ctx, cfg, client)
	if err != nil {
		return ProvidersSnapshot{}, err
	}
	ruleProviders, err := fetchRuleProvidersWithClient(ctx, cfg, client)
	if err != nil {
		return ProvidersSnapshot{}, err
	}
	return ProvidersSnapshot{
		ProxyProviders: proxyProviders,
		RuleProviders:  ruleProviders,
	}, nil
}

func fetchProxyProviderRecords(ctx context.Context, cfg config.Config, client *http.Client) (map[string]proxyProviderRecord, error) {
	req, err := newAPIRequest(ctx, cfg, http.MethodGet, "/providers/proxies", nil)
	if err != nil {
		return nil, err
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("mihomo API returned %s", resp.Status)
	}

	var body proxyProvidersResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("empty mihomo API response")
		}
		return nil, err
	}

	return body.Providers, nil
}

func fetchProxyProvidersWithClient(ctx context.Context, cfg config.Config, client *http.Client) ([]ProxyProvider, error) {
	records, err := fetchProxyProviderRecords(ctx, cfg, client)
	if err != nil {
		return nil, err
	}
	providers := make([]ProxyProvider, 0, len(records))
	for name, provider := range records {
		if provider.Name == "" {
			provider.Name = name
		}
		proxies := make([]ProviderProxy, 0, len(provider.Proxies))
		for _, proxy := range provider.Proxies {
			proxies = append(proxies, ProviderProxy{
				Name:  proxy.Name,
				Type:  proxy.Type,
				Alive: proxy.Alive != nil && *proxy.Alive,
			})
		}
		providers = append(providers, ProxyProvider{
			Name:           provider.Name,
			Type:           provider.Type,
			VehicleType:    provider.VehicleType,
			UpdatedAt:      provider.UpdatedAt,
			TestURL:        provider.TestURL,
			ExpectedStatus: provider.ExpectedStatus,
			ProxyCount:     len(proxies),
			Proxies:        proxies,
		})
	}
	sort.Slice(providers, func(i, j int) bool {
		return providers[i].Name < providers[j].Name
	})
	return providers, nil
}

func updateProxyProviderWithClient(ctx context.Context, cfg config.Config, client *http.Client, providerName string) (ProxyProvider, error) {
	providerName = strings.TrimSpace(providerName)
	if providerName == "" {
		return ProxyProvider{}, fmt.Errorf("proxy provider is required")
	}

	req, err := newAPIRequest(ctx, cfg, http.MethodPut, "/providers/proxies/"+url.PathEscape(providerName), nil)
	if err != nil {
		return ProxyProvider{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return ProxyProvider{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ProxyProvider{}, fmt.Errorf("mihomo API returned %s", resp.Status)
	}

	providers, err := fetchProxyProvidersWithClient(ctx, cfg, client)
	if err != nil {
		return ProxyProvider{}, err
	}
	provider, ok := findProxyProvider(providers, providerName)
	if !ok {
		return ProxyProvider{}, fmt.Errorf("proxy provider %q not found after update", providerName)
	}
	return provider, nil
}

func findProxyProvider(providers []ProxyProvider, providerName string) (ProxyProvider, bool) {
	for _, provider := range providers {
		if provider.Name == providerName {
			return provider, true
		}
	}
	return ProxyProvider{}, false
}

func fetchRuleProvidersWithClient(ctx context.Context, cfg config.Config, client *http.Client) ([]RuleProvider, error) {
	req, err := newAPIRequest(ctx, cfg, http.MethodGet, "/providers/rules", nil)
	if err != nil {
		return nil, err
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("mihomo API returned %s", resp.Status)
	}

	var body ruleProvidersResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("empty mihomo API response")
		}
		return nil, err
	}

	providers := make([]RuleProvider, 0, len(body.Providers))
	for name, provider := range body.Providers {
		if provider.Name == "" {
			provider.Name = name
		}
		ruleCount := provider.RuleCount
		if ruleCount == 0 && len(provider.Rules) > 0 {
			ruleCount = len(provider.Rules)
		}
		providers = append(providers, RuleProvider{
			Name:        provider.Name,
			Type:        provider.Type,
			VehicleType: provider.VehicleType,
			Behavior:    provider.Behavior,
			UpdatedAt:   provider.UpdatedAt,
			RuleCount:   ruleCount,
		})
	}
	sort.Slice(providers, func(i, j int) bool {
		return providers[i].Name < providers[j].Name
	})
	return providers, nil
}

func selectProxyGroupWithClient(ctx context.Context, cfg config.Config, client *http.Client, groupName, selected string) error {
	if strings.TrimSpace(groupName) == "" {
		return fmt.Errorf("policy group is required")
	}
	if strings.TrimSpace(selected) == "" {
		return fmt.Errorf("selected policy is required")
	}
	body, err := json.Marshal(map[string]string{"name": selected})
	if err != nil {
		return err
	}
	path := "/proxies/" + url.PathEscape(groupName)
	req, err := newAPIRequest(ctx, cfg, http.MethodPut, path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("mihomo API returned %s", resp.Status)
	}
	return nil
}

func newAPIRequest(ctx context.Context, cfg config.Config, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, apiURL(cfg, path), body)
	if err != nil {
		return nil, err
	}
	if cfg.Mihomo.Secret != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Mihomo.Secret)
	}
	return req, nil
}

func apiURL(cfg config.Config, path string) string {
	base := cfg.Mihomo.APIAddr
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		base = "http://" + base
	}
	return strings.TrimRight(base, "/") + path
}
