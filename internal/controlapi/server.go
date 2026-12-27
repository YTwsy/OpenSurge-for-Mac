package controlapi

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"open-mihomo-gateway/internal/config"
	"open-mihomo-gateway/internal/device"
	"open-mihomo-gateway/internal/doctor"
	"open-mihomo-gateway/internal/gateway"
	"open-mihomo-gateway/internal/lan"
	"open-mihomo-gateway/internal/macosnetwork"
	"open-mihomo-gateway/internal/mihomo"
	"open-mihomo-gateway/internal/runtime"
)

type Options struct {
	ConfigPath        string
	Addr              string
	StoreDir          string
	Runner            ActionRunner
	NetworkRunner     NetworkRunner
	ConfigRunner      ConfigurationRunner
	SleepRunner       SleepPreventionRunner
	LANShortcutRunner LANShortcutRunner
	PolicyRunner      PolicyWorkspaceRunner
	DNSPreviewRunner  CustomDNSPreviewRunner
	DiscoverNetwork   func(context.Context, string, string) (macosnetwork.Snapshot, error)
	DiscoverDefault   func(context.Context) (macosnetwork.Snapshot, error)
	ListInterfaces    func(context.Context) ([]macosnetwork.InterfaceOption, error)
	DiscoverNeighbors func(context.Context, string) ([]macosnetwork.Neighbor, error)
	DiscoverTailscale func(context.Context) (TailscaleDiscoveryResponse, error)
	LookupRoute       func(context.Context, string) (macosnetwork.RouteSelection, error)
	FetchTUNRuntime   func(context.Context, config.Config) (mihomo.TUNRuntimeState, error)
	PingRouter        func(context.Context, string) error
	Static            http.Handler
	Credentials       SourceCredentialStore
	RevealInFinder    func(context.Context, string) error
}

type Server struct {
	checkListeners        func(context.Context, config.Config) error
	configPath            string
	addr                  string
	store                 *Store
	runner                ActionRunner
	networkRunner         NetworkRunner
	configRunner          ConfigurationRunner
	discoverNetwork       func(context.Context, string, string) (macosnetwork.Snapshot, error)
	discoverDefault       func(context.Context) (macosnetwork.Snapshot, error)
	listInterfaces        func(context.Context) ([]macosnetwork.InterfaceOption, error)
	discoverNeighbors     func(context.Context, string) ([]macosnetwork.Neighbor, error)
	discoverTailscale     func(context.Context) (TailscaleDiscoveryResponse, error)
	lookupRoute           func(context.Context, string) (macosnetwork.RouteSelection, error)
	fetchTUNRuntime       func(context.Context, config.Config) (mihomo.TUNRuntimeState, error)
	pingRouter            func(context.Context, string) error
	static                http.Handler
	credentials           SourceCredentialStore
	revealInFinder        func(context.Context, string) error
	fetchConnections      func(context.Context, config.Config) (mihomo.ConnectionsSnapshot, error)
	closeConnections      func(context.Context, config.Config, []string) (int, error)
	fetchProxyGroups      func(context.Context, config.Config) ([]mihomo.ProxyGroup, error)
	fetchProxyHealth      func(context.Context, config.Config) (mihomo.ProxyHealthSnapshot, error)
	fetchLocalRouting     func(context.Context, config.Config) (mihomo.LocalRoutingSnapshot, error)
	setLocalRouting       func(context.Context, config.Config, string, string) (mihomo.LocalRoutingSnapshot, error)
	measureProxyDelay     func(context.Context, config.Config, mihomo.ProxyHealth, string, time.Duration) mihomo.ProxyDelayResult
	probeConnectivity     func(context.Context, config.Config, ConnectivityTarget) ConnectivityResult
	trafficSampler        *trafficRateSampler
	connectionObservation connectionObservationCache
	neighborHistory       deviceNeighborHistory
	gatewayStatus         func(context.Context, config.Config) (gateway.Status, error)
	gatewayActivity       gatewayActivity
	doctor                *doctorController
	mihomoRecovery        *mihomoRecoveryController
	sleepPrevention       *sleepPreventionController
	policyWorkspaceRunner PolicyWorkspaceRunner
	dnsPreviewRunner      CustomDNSPreviewRunner
	dnsPreviewConfig      dnsPreviewConfig
	policyWorkspaceLease  policyWorkspaceLease
	lan                   *lanAccessController
	token                 string
	baseURL               string

	mu          sync.Mutex
	lifecycleMu sync.Mutex
	sourcesMu   sync.Mutex
	sessions    map[string]time.Time
	bootstraps  map[string]bootstrapGrant
}

type bootstrapGrant struct {
	expires time.Time
	path    string
}

const webSessionIdleTimeout = 12 * time.Hour

func New(options Options) (*Server, error) {
	if options.ConfigPath == "" {
		return nil, fmt.Errorf("config path is required")
	}
	configPath, err := filepath.Abs(options.ConfigPath)
	if err != nil {
		return nil, err
	}
	if options.Addr == "" {
		options.Addr = "127.0.0.1:61767"
	}
	host, _, err := net.SplitHostPort(options.Addr)
	if err != nil || (host != "127.0.0.1" && host != "localhost") {
		return nil, fmt.Errorf("control API must listen on loopback IPv4")
	}
	if options.StoreDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		options.StoreDir = filepath.Join(home, "Library", "Application Support", "OpenSurge")
	}
	store := NewStore(options.StoreDir)
	if err := store.Ensure(); err != nil {
		return nil, err
	}
	token, err := store.Token()
	if err != nil {
		return nil, err
	}
	if options.Runner == nil {
		options.Runner = HelperClient{SocketPath: "/var/run/opensurge/helper.sock"}
	}
	if options.NetworkRunner == nil {
		if runner, ok := options.Runner.(NetworkRunner); ok {
			options.NetworkRunner = runner
		} else {
			options.NetworkRunner = HelperClient{SocketPath: "/var/run/opensurge/helper.sock"}
		}
	}
	if options.ConfigRunner == nil {
		if runner, ok := options.Runner.(ConfigurationRunner); ok {
			options.ConfigRunner = runner
		} else {
			options.ConfigRunner = HelperClient{SocketPath: "/var/run/opensurge/helper.sock"}
		}
	}
	if options.SleepRunner == nil {
		if runner, ok := options.Runner.(SleepPreventionRunner); ok {
			options.SleepRunner = runner
		} else {
			options.SleepRunner = HelperClient{SocketPath: "/var/run/opensurge/helper.sock"}
		}
	}
	if options.PolicyRunner == nil {
		if runner, ok := options.Runner.(PolicyWorkspaceRunner); ok {
			options.PolicyRunner = runner
		} else {
			options.PolicyRunner = HelperClient{SocketPath: "/var/run/opensurge/helper.sock"}
		}
	}
	if options.DNSPreviewRunner == nil {
		if runner, ok := options.Runner.(CustomDNSPreviewRunner); ok {
			options.DNSPreviewRunner = runner
		} else {
			options.DNSPreviewRunner = HelperClient{SocketPath: "/var/run/opensurge/helper.sock"}
		}
	}
	if options.DiscoverNetwork == nil {
		options.DiscoverNetwork = macosnetwork.Discover
	}
	if options.DiscoverDefault == nil {
		options.DiscoverDefault = macosnetwork.DiscoverDefault
	}
	if options.ListInterfaces == nil {
		options.ListInterfaces = macosnetwork.ListInterfaces
	}
	if options.DiscoverNeighbors == nil {
		options.DiscoverNeighbors = macosnetwork.DiscoverNeighbors
	}
	if options.DiscoverTailscale == nil {
		options.DiscoverTailscale = discoverLocalTailscale
	}
	if options.LookupRoute == nil {
		options.LookupRoute = macosnetwork.LookupRoute
	}
	if options.FetchTUNRuntime == nil {
		options.FetchTUNRuntime = mihomo.FetchTUNRuntimeState
	}
	if options.PingRouter == nil {
		options.PingRouter = macosnetwork.PingRouter
	}
	if options.Credentials == nil {
		fileCredentials := NewFileCredentialStore(store.Dir())
		if err := migrateSourceCredentials(context.Background(), store, fileCredentials); err != nil {
			return nil, err
		}
		if err := migrateLegacyKeychainCredentials(context.Background(), store, fileCredentials, LegacyKeychainCredentialReader{}); err != nil {
			return nil, err
		}
		options.Credentials = fileCredentials
	} else if err := migrateSourceCredentials(context.Background(), store, options.Credentials); err != nil {
		return nil, err
	}
	if options.RevealInFinder == nil {
		options.RevealInFinder = revealPathInFinder
	}
	server := &Server{
		checkListeners:        mihomo.CheckGatewayListeners,
		configPath:            configPath,
		addr:                  options.Addr,
		store:                 store,
		runner:                options.Runner,
		networkRunner:         options.NetworkRunner,
		configRunner:          options.ConfigRunner,
		policyWorkspaceRunner: options.PolicyRunner,
		dnsPreviewRunner:      options.DNSPreviewRunner,
		dnsPreviewConfig:      gateway.WithDNSPreview,
		discoverNetwork:       options.DiscoverNetwork,
		discoverDefault:       options.DiscoverDefault,
		listInterfaces:        options.ListInterfaces,
		discoverNeighbors:     options.DiscoverNeighbors,
		discoverTailscale:     options.DiscoverTailscale,
		lookupRoute:           options.LookupRoute,
		fetchTUNRuntime:       options.FetchTUNRuntime,
		pingRouter:            options.PingRouter,
		static:                options.Static,
		credentials:           options.Credentials,
		revealInFinder:        options.RevealInFinder,
		fetchConnections:      mihomo.FetchConnections,
		closeConnections:      mihomo.CloseConnections,
		fetchProxyGroups:      mihomo.FetchProxyGroups,
		fetchProxyHealth:      mihomo.FetchProxyHealth,
		fetchLocalRouting:     mihomo.FetchLocalRouting,
		setLocalRouting:       mihomo.SetLocalRouting,
		measureProxyDelay:     mihomo.MeasureProxyHealthDelay,
		probeConnectivity:     probeConnectivityTarget,
		trafficSampler:        newTrafficRateSampler(),
		gatewayStatus: func(ctx context.Context, cfg config.Config) (gateway.Status, error) {
			return gateway.New(cfg).Status(ctx)
		},
		doctor:          newDoctorController(doctor.Run),
		mihomoRecovery:  newMihomoRecoveryController(store),
		sleepPrevention: newSleepPreventionController(options.SleepRunner, configPath),
		token:           token,
		baseURL:         "http://" + options.Addr,
		sessions:        map[string]time.Time{},
		bootstraps:      map[string]bootstrapGrant{},
	}
	server.lan = newLANAccessController(server)
	if options.LANShortcutRunner != nil {
		server.lan.shortcutRunner = options.LANShortcutRunner
	} else if runner, ok := options.Runner.(LANShortcutRunner); ok {
		server.lan.shortcutRunner = runner
	} else {
		server.lan.shortcutRunner = HelperClient{SocketPath: "/var/run/opensurge/helper.sock"}
	}
	if err := server.resumeStoppedTakeover(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "OpenSurge: cannot update interrupted DHCP recovery: %v\n", err)
	}
	return server, nil
}

func (s *Server) BootstrapURL() string {
	return s.bootstrapURLFor("dashboard")
}

func (s *Server) bootstrapURLFor(path string) string {
	path = allowedWebPath(path)
	code := randomToken(24)
	s.mu.Lock()
	s.bootstraps[code] = bootstrapGrant{expires: time.Now().Add(30 * time.Second), path: path}
	s.mu.Unlock()
	return s.baseURL + "/bootstrap?code=" + code
}

func (s *Server) Handler() http.Handler {
	return s.securityHeaders(s.routes(s.auth, true))
}

func (s *Server) routes(auth func(http.Handler) http.Handler, local bool) http.Handler {
	mux := http.NewServeMux()
	if local {
		mux.HandleFunc("GET /bootstrap", s.exchangeBootstrap)
		mux.HandleFunc("POST /api/v1/session/bootstrap", s.handleSessionBootstrap)
		mux.HandleFunc("GET /api/v1/auth/session", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusOK, map[string]string{"mode": "local"})
		})
		mux.Handle("POST /api/v1/recovery/archive", auth(s.recoveryMutation(s.handleArchiveRecovery)))
		mux.Handle("GET /api/v1/lan-access", auth(http.HandlerFunc(s.lan.handleConfig)))
		mux.Handle("PUT /api/v1/lan-access", auth(http.HandlerFunc(s.lan.handleConfig)))
		mux.Handle("POST /api/v1/lan-access/password", auth(http.HandlerFunc(s.lan.handleResetPassword)))
	} else {
		mux.HandleFunc("GET /api/v1/auth/session", s.lan.handleSession)
		mux.HandleFunc("POST /api/v1/auth/login", s.lan.handleLogin)
		mux.HandleFunc("POST /api/v1/auth/logout", s.lan.handleLogout)
		mux.Handle("POST /api/v1/auth/password", auth(http.HandlerFunc(s.lan.handleChangePassword)))
	}
	mux.Handle("GET /api/v1/overview", auth(http.HandlerFunc(s.handleOverview)))
	mux.Handle("GET /api/v1/config", auth(http.HandlerFunc(s.handleControlConfig)))
	mux.Handle("PUT /api/v1/config", auth(s.recoveryMutation(s.handleControlConfig)))
	mux.Handle("GET /api/v1/menubar", auth(http.HandlerFunc(s.handleMenuBar)))
	mux.Handle("GET /api/v1/ui-preferences", auth(http.HandlerFunc(s.handleUIPreferences)))
	mux.Handle("PUT /api/v1/ui-preferences", auth(http.HandlerFunc(s.handleUIPreferences)))
	mux.Handle("GET /api/v1/sleep-prevention", auth(http.HandlerFunc(s.handleSleepPrevention)))
	mux.Handle("PUT /api/v1/sleep-prevention", auth(http.HandlerFunc(s.handleSleepPrevention)))
	mux.Handle("GET /api/v1/gateway/plan", auth(http.HandlerFunc(s.handleGatewayPlan)))
	mux.Handle("POST /api/v1/gateway/plan", auth(http.HandlerFunc(s.handleGatewayPlan)))
	mux.Handle("POST /api/v1/gateway/start", auth(http.HandlerFunc(s.handleGatewayAction)))
	mux.Handle("POST /api/v1/gateway/stop", auth(http.HandlerFunc(s.handleGatewayAction)))
	mux.Handle("POST /api/v1/gateway/reload", auth(http.HandlerFunc(s.handleGatewayAction)))
	mux.Handle("POST /api/v1/gateway/restart-mihomo", auth(http.HandlerFunc(s.handleGatewayAction)))
	mux.Handle("GET /api/v1/recovery", auth(http.HandlerFunc(s.handleRecovery)))
	mux.Handle("POST /api/v1/recovery", auth(s.recoveryMutation(s.handleRecovery)))
	mux.Handle("GET /api/v1/recovery/card", auth(http.HandlerFunc(s.handleRecoveryCard)))
	mux.Handle("POST /api/v1/recovery/discard", auth(s.stoppedRecoveryMutation(s.handleRecoveryDiscard)))
	mux.Handle("POST /api/v1/recovery/prepare", auth(s.stoppedRecoveryMutation(s.handleRecoveryPrepare)))
	mux.Handle("POST /api/v1/recovery/abandon-takeover", auth(s.stoppedRecoveryMutation(s.handleAbandonTakeover)))
	mux.Handle("POST /api/v1/recovery/router-restored", auth(s.stoppedRecoveryMutation(s.handleRouterRestored)))
	mux.Handle("POST /api/v1/recovery/manual-finish", auth(s.stoppedRecoveryMutation(s.handleManualRecoveryFinish)))
	mux.Handle("POST /api/v1/recovery/client-validated", auth(s.recoveryMutation(s.handleClientValidated)))
	mux.Handle("POST /api/v1/recovery/client-validation-skip", auth(s.recoveryMutation(s.handleClientValidationSkip)))
	mux.Handle("POST /api/v1/recovery/keep-static", auth(s.stoppedRecoveryMutation(s.handleKeepStaticFinish)))
	mux.Handle("GET /api/v1/network/discovery", auth(http.HandlerFunc(s.handleNetworkDiscovery)))
	mux.Handle("GET /api/v1/network/defaults", auth(http.HandlerFunc(s.handleNetworkDefaults)))
	mux.Handle("GET /api/v1/network/interfaces", auth(http.HandlerFunc(s.handleNetworkInterfaces)))
	mux.Handle("POST /api/v1/network/apply-static", auth(s.stoppedRecoveryMutation(s.handleApplyStatic)))
	mux.Handle("POST /api/v1/network/dhcp-probe", auth(s.stoppedRecoveryMutation(s.handleDHCPProbe)))
	mux.Handle("POST /api/v1/network/restore-dhcp", auth(s.stoppedRecoveryMutation(s.handleRestoreDHCP)))
	mux.Handle("GET /api/v1/sources", auth(http.HandlerFunc(s.handleSources)))
	mux.Handle("POST /api/v1/sources", auth(s.sourceMutation(s.handleSources)))
	mux.Handle("POST /api/v1/sources/{id}/refresh", auth(s.sourceMutation(s.handleSourceRefresh)))
	mux.Handle("POST /api/v1/sources/{id}/apply", auth(s.sourceMutation(s.handleSourceApply)))
	mux.Handle("DELETE /api/v1/sources/{id}", auth(s.sourceMutation(s.handleSourceDelete)))
	mux.Handle("GET /api/v1/sources/{id}/preview", auth(http.HandlerFunc(s.handleSourcePreview)))
	if local {
		mux.Handle("GET /api/v1/sources/{id}/snapshot-location", auth(http.HandlerFunc(s.handleSourceSnapshotLocation)))
		mux.Handle("POST /api/v1/sources/{id}/reveal", auth(http.HandlerFunc(s.handleSourceReveal)))
		mux.Handle("POST /api/v1/sources/{id}/export", auth(http.HandlerFunc(s.handleSourceExport)))
	}
	mux.Handle("GET /api/v1/tailscale", auth(http.HandlerFunc(s.handleTailscale)))
	mux.Handle("GET /api/v1/tailscale/discovery", auth(http.HandlerFunc(s.handleTailscaleDiscovery)))
	mux.Handle("PUT /api/v1/tailscale", auth(http.HandlerFunc(s.handleTailscale)))
	mux.Handle("POST /api/v1/tailscale/forget-identity", auth(http.HandlerFunc(s.handleTailscaleForgetIdentity)))
	mux.Handle("GET /api/v1/custom-dns", auth(http.HandlerFunc(s.handleCustomDNS)))
	mux.Handle("PUT /api/v1/custom-dns", auth(http.HandlerFunc(s.handleCustomDNS)))
	mux.Handle("POST /api/v1/custom-dns/import", auth(http.HandlerFunc(s.handleCustomDNSImport)))
	mux.Handle("POST /api/v1/custom-dns/preview", auth(http.HandlerFunc(s.handleCustomDNSPreview)))
	mux.Handle("GET /api/v1/profile-overlay", auth(http.HandlerFunc(s.handleProfileOverlay)))
	mux.Handle("PUT /api/v1/profile-overlay", auth(http.HandlerFunc(s.handleProfileOverlay)))
	mux.Handle("GET /api/v1/device-policy", auth(http.HandlerFunc(s.handleDevicePolicy)))
	mux.Handle("PUT /api/v1/device-policy", auth(http.HandlerFunc(s.handleDevicePolicy)))
	mux.Handle("POST /api/v1/device-policy/rebind", auth(http.HandlerFunc(s.handleDeviceRebind)))
	mux.Handle("GET /api/v1/devices", auth(http.HandlerFunc(s.handleDevices)))
	mux.Handle("GET /api/v1/device-traffic", auth(http.HandlerFunc(s.handleDeviceTraffic)))
	mux.Handle("GET /api/v1/connections", auth(http.HandlerFunc(s.handleConnections)))
	mux.Handle("POST /api/v1/devices/{device}/connections/refresh", auth(http.HandlerFunc(s.handleDeviceConnectionRefresh)))
	mux.Handle("POST /api/v1/devices/{device}/selectors/{slot}", auth(http.HandlerFunc(s.handleDeviceSelection)))
	mux.Handle("GET /api/v1/policies", auth(http.HandlerFunc(s.handlePolicies)))
	mux.Handle("POST /api/v1/policy-workspace", auth(http.HandlerFunc(s.handlePolicyWorkspace)))
	mux.Handle("POST /api/v1/policies/{group}/selection", auth(http.HandlerFunc(s.handlePolicySelection)))
	mux.Handle("POST /api/v1/policies/{group}/connections/refresh", auth(http.HandlerFunc(s.handlePolicyConnectionRefresh)))
	mux.Handle("GET /api/v1/local-routing", auth(http.HandlerFunc(s.handleLocalRouting)))
	mux.Handle("POST /api/v1/local-routing", auth(http.HandlerFunc(s.handleLocalRouting)))
	mux.Handle("POST /api/v1/local-routing/connections/refresh", auth(http.HandlerFunc(s.handleLocalConnectionRefresh)))
	mux.Handle("GET /api/v1/proxy-health", auth(http.HandlerFunc(s.handleProxyHealth)))
	mux.Handle("POST /api/v1/proxy-health/tests", auth(http.HandlerFunc(s.handleProxyHealthTests)))
	mux.Handle("GET /api/v1/connectivity", auth(http.HandlerFunc(s.handleConnectivity)))
	mux.Handle("POST /api/v1/connectivity/tests", auth(http.HandlerFunc(s.handleConnectivityTests)))
	mux.Handle("GET /api/v1/providers", auth(http.HandlerFunc(s.handleProviders)))
	mux.Handle("GET /api/v1/doctor", auth(http.HandlerFunc(s.handleDoctor)))
	mux.Handle("POST /api/v1/doctor", auth(http.HandlerFunc(s.handleDoctor)))
	mux.Handle("GET /api/v1/diagnostics", auth(http.HandlerFunc(s.handleDiagnostics)))
	mux.Handle("POST /api/v1/providers/{name}/refresh", auth(http.HandlerFunc(s.handleProviderRefresh)))
	mux.Handle("GET /api/v1/operations/{id}", auth(http.HandlerFunc(s.handleOperation)))
	mux.Handle("GET /api/v1/operations", auth(http.HandlerFunc(s.handleOperations)))
	mux.Handle("GET /api/v1/events", auth(http.HandlerFunc(s.handleEvents)))
	mux.Handle("/api/", http.NotFoundHandler())
	if s.static != nil {
		mux.Handle("/", s.static)
	} else {
		mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "Web UI is not built", http.StatusServiceUnavailable)
		})
	}
	return mux
}

func (s *Server) handleControlConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.LoadEditable(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	revision := fileDigest(s.configPath)
	if r.Method == http.MethodGet {
		w.Header().Set("ETag", `"`+revision+`"`)
		writeJSON(w, http.StatusOK, controlConfigFrom(cfg, revision))
		return
	}
	recovery := s.recoveryView(cfg)
	if recovery.Required && recovery.Stage != RecoveryPrepared {
		writeError(w, http.StatusConflict, "recovery_required", "finish network recovery before editing topology")
		return
	}
	match := strings.Trim(r.Header.Get("If-Match"), `"`)
	if match == "" || match != revision {
		writeError(w, http.StatusConflict, "revision_conflict", "If-Match must contain the current config revision")
		return
	}
	var input ControlConfig
	if err := decodeJSON(r, &input, 256<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	payload, _ := json.Marshal(input)
	newRevision, err := s.configRunner.ApplyControlConfig(r.Context(), s.configPath, match, payload)
	if err != nil {
		status, code := http.StatusUnprocessableEntity, "config_validation_failed"
		if strings.Contains(err.Error(), "revision conflict") {
			status, code = http.StatusConflict, "revision_conflict"
		}
		if strings.Contains(err.Error(), "must be stopped") {
			status, code = http.StatusConflict, "gateway_running"
		}
		writeError(w, status, code, err.Error())
		return
	}
	cfg, err = config.Load(s.configPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "config_reload_failed", err.Error())
		return
	}
	if recovery.Stage == RecoveryPrepared {
		if err := s.store.DiscardPreparedRecovery(cfg.Gateway.Mode); err != nil {
			writeError(w, http.StatusInternalServerError, "recovery_discard_failed", "configuration was saved but the prepared recovery card could not be discarded: "+err.Error())
			return
		}
	} else if err := s.store.SaveRecovery(RecoveryState{SchemaVersion: SchemaVersion, Stage: RecoveryIdle, Topology: cfg.Gateway.Mode}); err != nil {
		writeError(w, http.StatusInternalServerError, "recovery_write_failed", err.Error())
		return
	}
	w.Header().Set("ETag", `"`+newRevision+`"`)
	writeJSON(w, http.StatusOK, controlConfigFrom(cfg, newRevision))
}

func controlConfigFrom(cfg config.Config, revision string) ControlConfig {
	dnsUpstream := strings.TrimSpace(cfg.DNS.Upstream)
	if dnsUpstream == "" {
		dnsUpstream = config.MihomoDNSUpstream
	}
	storeFakeIP := cfg.Mihomo.StoreFakeIP
	snifferEnabled := cfg.Mihomo.SnifferEnabled
	macTUNIPv6 := cfg.Transparent.MacTUNIPv6
	return ControlConfig{
		SchemaVersion: SchemaVersion, Revision: revision,
		Gateway:          GatewayConfigInput{Mode: cfg.Gateway.Mode, Interface: cfg.Gateway.Interface, LANIP: cfg.Gateway.LANIP, LANPrefixLen: lan.PrefixLenOrDefault(cfg.Gateway.LANPrefixLen), UpstreamInterface: cfg.Gateway.UpstreamInterface},
		DHCP:             DHCPConfigInput{Enabled: cfg.DHCP.Enabled, RangeStart: cfg.DHCP.RangeStart, RangeEnd: cfg.DHCP.RangeEnd, LeaseTime: cfg.DHCP.LeaseTime, Domain: cfg.DHCP.Domain, BypassGateway: cfg.DHCP.BypassGateway, BypassDNS: append([]string{}, cfg.DHCP.BypassDNS...)},
		DNS:              DNSConfigInput{Listen: cfg.DNS.Listen, Upstream: dnsUpstream, IPv6: cfg.DNS.IPv6},
		Mihomo:           MihomoConfigInput{StoreFakeIP: &storeFakeIP, SnifferEnabled: &snifferEnabled},
		Transparent:      TransparentConfigInput{TUNStack: &cfg.Transparent.TUNStack, MacTUNIPv6: &macTUNIPv6, Mode: cfg.Transparent.Mode, StrictRoute: cfg.Transparent.TUNStrictRoute, TUNIPv6: cfg.Transparent.TUNIPv6, IPv6SharedL2Ready: cfg.Transparent.IPv6SharedL2Ready},
		LocalSystemProxy: LocalSystemProxyConfigInput{Enabled: cfg.LocalSystemProxy.Enabled},
		LocalSystemDNS:   &LocalSystemDNSConfigInput{Enabled: cfg.LocalSystemDNS.Enabled},
		DevicePolicy:     DevicePolicyConfigInput{Enabled: cfg.DevicePolicy.File != "", ProtectedIPv4: append([]string{}, cfg.DevicePolicy.ProtectedIPv4...)},
	}
}

func (s *Server) Serve(ctx context.Context) error {
	listener, err := net.Listen("tcp4", s.addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	descriptor := map[string]any{"schema_version": SchemaVersion, "url": s.baseURL, "pid": os.Getpid()}
	data, _ := json.MarshalIndent(descriptor, "", "  ")
	if err := writeAtomic(filepath.Join(s.store.Dir(), "control-endpoint.json"), append(data, '\n'), 0o600); err != nil {
		return err
	}
	defer s.sleepPrevention.Close()
	defer s.policyWorkspaceLease.Close()
	httpServer := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	s.lan.start(ctx)
	defer s.lan.close()
	go s.monitorMihomoRecovery(ctx)
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
	}()
	err = httpServer.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if parsed, _, err := net.SplitHostPort(r.Host); err == nil {
			host = parsed
		}
		if host != "127.0.0.1" && host != "localhost" {
			writeError(w, http.StatusForbidden, "invalid_host", "request host is not allowed")
			return
		}
		setControlSecurityHeaders(w)
		next.ServeHTTP(w, r)
	})
}

func setControlSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'")
}

func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		bearerOK := secureEqual(bearer, s.token)
		sessionOK := false
		if cookie, err := r.Cookie("opensurge_session"); err == nil {
			now := time.Now()
			s.mu.Lock()
			expires, exists := s.sessions[cookie.Value]
			if exists && now.Before(expires) {
				sessionOK = true
				s.sessions[cookie.Value] = now.Add(webSessionIdleTimeout)
			} else if exists {
				delete(s.sessions, cookie.Value)
			}
			s.mu.Unlock()
			if sessionOK {
				setWebSessionCookie(w, cookie.Value, now)
			}
		}
		if !bearerOK && !sessionOK {
			writeError(w, http.StatusUnauthorized, "authentication_required", "open the Web GUI using an authenticated launcher link")
			return
		}
		if !bearerOK && r.Method != http.MethodGet && r.Method != http.MethodHead {
			origin := r.Header.Get("Origin")
			if origin != s.baseURL {
				writeError(w, http.StatusForbidden, "origin_rejected", "mutation origin is not allowed")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) exchangeBootstrap(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")
	s.mu.Lock()
	grant, ok := s.bootstraps[code]
	if ok {
		delete(s.bootstraps, code)
	}
	s.mu.Unlock()
	if !ok || time.Now().After(grant.expires) {
		http.Error(w, "Bootstrap link is invalid or expired", http.StatusUnauthorized)
		return
	}
	session := randomToken(32)
	now := time.Now()
	s.mu.Lock()
	s.sessions[session] = now.Add(webSessionIdleTimeout)
	s.mu.Unlock()
	setWebSessionCookie(w, session, now)
	http.Redirect(w, r, "/"+grant.path, http.StatusFound)
}

func setWebSessionCookie(w http.ResponseWriter, session string, now time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     "opensurge_session",
		Value:    session,
		Path:     "/",
		Expires:  now.Add(webSessionIdleTimeout),
		MaxAge:   int(webSessionIdleTimeout / time.Second),
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) handleSessionBootstrap(w http.ResponseWriter, r *http.Request) {
	bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !secureEqual(bearer, s.token) {
		writeError(w, http.StatusUnauthorized, "authentication_required", "native launcher token is invalid")
		return
	}
	var request struct {
		Path string `json:"path"`
	}
	if r.ContentLength > 0 {
		if err := decodeJSON(r, &request, 16<<10); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
	}
	url := s.bootstrapURLFor(request.Path)
	writeJSON(w, http.StatusCreated, BootstrapResponse{SchemaVersion: SchemaVersion, URL: url, ExpiresAt: time.Now().Add(30 * time.Second).UTC()})
}

func allowedWebPath(value string) string {
	switch value {
	case "network", "recovery":
		return "network"
	case "sources", "devices", "policies", "connectivity", "diagnostics":
		return value
	default:
		return "dashboard"
	}
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	overview, err := s.overview(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "overview_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, overview)
}

func (s *Server) overview(ctx context.Context) (Overview, error) {
	return s.readOverview(ctx, true)
}

func (s *Server) readOverview(ctx context.Context, inventory bool) (Overview, error) {
	cfg, desiredErr := config.Load(s.configPath)
	if desiredErr != nil {
		var recoveryErr error
		cfg, recoveryErr = config.LoadRecovery(s.configPath)
		if recoveryErr != nil {
			// Never probe relative/default runtime paths after an unreadable
			// config: absence there is not evidence that the gateway stopped.
			return Overview{}, fmt.Errorf("read configuration for runtime status: %w", recoveryErr)
		}
	}
	revision := fileDigest(s.configPath)
	paths := runtime.NewPaths(cfg)
	leases, leasesErr := device.LoadLeases(paths.LeaseFile)
	if leases == nil {
		leases = []device.Client{}
	}
	if cfg.DevicePolicy.Bundle != nil {
		annotateRegisteredLeaseNames(leases, cfg.DevicePolicy.Bundle.Policy)
	}
	desiredDigest := ""
	if cfg.DevicePolicy.Bundle != nil {
		desiredDigest = cfg.DevicePolicy.Bundle.Digest
	}
	desiredProfileDigest, profileDigestErr := config.MihomoProfileDigest(cfg)
	doctorStatus := s.doctor.snapshot(doctorInputRevision(revision, desiredDigest, desiredProfileDigest, errorString(profileDigestErr)))
	controlDoctorChecks, controlDoctorHealthy := doctorOverviewResult(doctorStatus)
	appliedDigest := ""
	appliedProfileDigest := ""
	if state, exists, _ := runtime.LoadState(paths.StateFile); exists {
		appliedDigest = state.DevicePolicyDigest
		appliedProfileDigest = state.ProfileDigest
	}
	warnings := []string{}
	if desiredErr != nil {
		warnings = append(warnings, "desired configuration: "+desiredErr.Error())
	}
	if profileDigestErr != nil {
		warnings = append(warnings, "desired imported profile: "+profileDigestErr.Error())
	}
	var groups []mihomo.ProxyGroup
	var groupErr, providerErr error
	var providers mihomo.ProvidersSnapshot
	if inventory {
		groups, groupErr = mihomo.FetchProxyGroups(ctx, cfg)
		providers, providerErr = mihomo.FetchProviders(ctx, cfg)
	}
	if groups == nil {
		groups = []mihomo.ProxyGroup{}
	}
	groups = mihomo.VisibleProxyGroups(groups)
	providers = mihomo.VisibleProviders(providers)
	if providers.ProxyProviders == nil {
		providers.ProxyProviders = []mihomo.ProxyProvider{}
	}
	if providers.RuleProviders == nil {
		providers.RuleProviders = []mihomo.RuleProvider{}
	}
	status, statusErr, recovery, presentation := s.observeGateway(ctx, cfg)
	if status.DevicesError == "" && leasesErr != nil {
		status.DevicesError = "read DHCP leases: " + leasesErr.Error()
	}
	if status.DevicesError != "" {
		warnings = append(warnings, "device observations incomplete: "+status.DevicesError)
	}
	presentation.ConfigPending = desiredDigest != appliedDigest || desiredProfileDigest != appliedProfileDigest
	presentation.DiagnosisWarning = !controlDoctorHealthy
	if groupErr != nil && status.Gateway == "running" {
		warnings = append(warnings, "mihomo policies unavailable: "+groupErr.Error())
	}
	if providerErr != nil && status.Gateway == "running" {
		warnings = append(warnings, "mihomo providers unavailable: "+providerErr.Error())
	}
	if status.TUNError != "" {
		warnings = append(warnings, "mihomo TUN: "+status.TUNError)
	}
	if status.RuntimeState == "interrupted" {
		warnings = append(warnings, "gateway runtime was interrupted by a system reboot; stop to clean stale state before starting again")
	}
	return Overview{
		Presentation:         presentation,
		SchemaVersion:        SchemaVersion,
		Revision:             revision,
		Topology:             cfg.Gateway.Mode,
		DesiredDigest:        desiredDigest,
		AppliedDigest:        appliedDigest,
		DesiredProfileDigest: desiredProfileDigest,
		AppliedProfileDigest: appliedProfileDigest,
		Drift:                desiredDigest != appliedDigest || desiredProfileDigest != appliedProfileDigest,
		Warnings:             warnings,
		Status:               status,
		StatusError:          errorString(statusErr),
		Doctor:               controlDoctorChecks,
		DoctorHealthy:        controlDoctorHealthy,
		DoctorStatus:         doctorStatus,
		Leases:               leases,
		Policies:             groups,
		Providers:            providers,
		Recovery:             recovery,
		MihomoRecovery:       s.mihomoRecovery.snapshot(),
		SleepPrevention:      s.sleepPrevention.Status(),
		UIPreferences:        uiPreferencesOrDefault(s.store),
	}, nil
}

func (s *Server) handleMenuBar(w http.ResponseWriter, r *http.Request) {
	// Status polling does not need the full policy/provider inventory.
	overview, err := s.readOverview(r.Context(), false)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "menubar_unavailable", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, MenuBarStatus{
		Presentation:  overview.Presentation,
		SchemaVersion: SchemaVersion, Revision: overview.Revision, Gateway: overview.Status.Gateway,
		Topology: overview.Topology, LANIP: overview.Status.LANIP, DHCP: overview.Status.DHCP,
		Mihomo: overview.Status.Mihomo, MihomoError: overview.Status.MihomoError, PFAnchor: overview.Status.PFAnchor, Forwarding: overview.Status.Forwarding,
		IPv4Takeover: overview.Status.IPv4Takeover, IPv6Takeover: overview.Status.IPv6Takeover,
		TUN: overview.Status.TUN, TUNInterface: overview.Status.TUNInterface, TUNError: overview.Status.TUNError,
		ClientCount: overview.Status.ClientCount, DevicesError: overview.Status.DevicesError, Drift: overview.Drift, DoctorHealthy: overview.DoctorHealthy,
		Recovery: overview.Recovery.Required, RecoveryStage: overview.Recovery.Stage, Warnings: overview.Warnings,
		MihomoRecovery:  overview.MihomoRecovery,
		SleepPrevention: overview.SleepPrevention,
		UIPreferences:   overview.UIPreferences,
	})
}

func uiPreferencesOrDefault(store *Store) UIPreferences {
	preferences, err := store.UIPreferences()
	if err != nil {
		return defaultUIPreferences()
	}
	return preferences
}

func (s *Server) handleUIPreferences(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		preferences, err := s.store.UIPreferences()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "ui_preferences_read_failed", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, preferences)
		return
	}
	var preferences UIPreferences
	if err := decodeJSON(r, &preferences, 4<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if !validUILanguage(preferences.Language) {
		writeError(w, http.StatusUnprocessableEntity, "ui_language_unsupported", "language must be system, zh-Hans, or en")
		return
	}
	if err := s.store.SaveUIPreferences(preferences); err != nil {
		writeError(w, http.StatusInternalServerError, "ui_preferences_write_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, UIPreferences{SchemaVersion: SchemaVersion, Language: preferences.Language})
}

func (s *Server) handleSleepPrevention(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, s.sleepPrevention.Status())
		return
	}
	var request struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSON(r, &request, 16<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	status, err := s.sleepPrevention.SetEnabled(r.Context(), request.Enabled)
	if err != nil {
		statusCode, code := http.StatusInternalServerError, "sleep_prevention_failed"
		if errors.Is(err, errSleepPreventionExternallyOwned) {
			statusCode, code = http.StatusConflict, "sleep_prevention_conflict"
		}
		writeError(w, statusCode, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleGatewayPlan(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.Load(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	request := GatewayPlanRequest{}
	if r.Method == http.MethodPost && r.ContentLength != 0 {
		if err := decodeJSON(r, &request, 64<<10); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
	}
	snapshot, err := s.discoverNetwork(r.Context(), request.NetworkService, cfg.Gateway.Interface)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "network_discovery_failed", err.Error())
		return
	}
	plan := GatewayPlan{SchemaVersion: SchemaVersion, Revision: fileDigest(s.configPath), Topology: cfg.Gateway.Mode, Snapshot: snapshot, DHCPServers: []string{}, Warnings: []string{}, Blockers: []string{}}
	plan.ProtectedIPv4 = uniqueStrings(append([]string{cfg.Gateway.LANIP, snapshot.Router}, cfg.DevicePolicy.ProtectedIPv4...))
	// pf NAT and TUN route exclusion come from the configured prefix, so a stale
	// value silently mis-scopes downstream traffic even though every address
	// still looks valid on its own.
	if livePrefixLen, prefixErr := snapshotPrefixLen(snapshot); prefixErr == nil && livePrefixLen != lan.PrefixLenOrDefault(cfg.Gateway.LANPrefixLen) {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("当前网络掩码为 %s（/%d），配置的 gateway.lan_prefix_len 是 /%d；请在网络设置中用“根据当前网络重新填入”对齐", snapshot.SubnetMask, livePrefixLen, lan.PrefixLenOrDefault(cfg.Gateway.LANPrefixLen)))
	}
	if cfg.Gateway.Mode == config.GatewayModeSameWiFiDHCP {
		if cfg.Gateway.Interface != cfg.Gateway.UpstreamInterface {
			plan.Blockers = append(plan.Blockers, "same-LAN DHCP takeover requires one shared interface")
		}
		if snapshot.IPv4 != cfg.Gateway.LANIP {
			plan.Blockers = append(plan.Blockers, fmt.Sprintf("Mac IPv4 %s differs from configured gateway.lan_ip %s", snapshot.IPv4, cfg.Gateway.LANIP))
		}
		if snapshot.CompetingIPv6Default() {
			plan.Warnings = append(plan.Warnings, "IPv6 default route is active; per-device IPv4 policy can be bypassed")
		}
		if err := s.pingRouter(r.Context(), snapshot.Router); err != nil {
			plan.Blockers = append(plan.Blockers, "upstream router is not reachable: "+err.Error())
		}
		if request.RouterDHCPDisabled {
			servers, err := s.networkRunner.ProbeDHCP(r.Context(), s.configPath, cfg.Gateway.Interface, 3*time.Second)
			if err != nil {
				plan.Blockers = append(plan.Blockers, "DHCP probe failed: "+err.Error())
			} else {
				plan.DHCPServers = servers
			}
			if len(plan.DHCPServers) > 0 {
				plan.Blockers = append(plan.Blockers, "another DHCP server is still answering: "+strings.Join(plan.DHCPServers, ", "))
			}
		}
	}
	if cfg.Gateway.Mode == config.GatewayModeSameWiFiDHCP || cfg.Gateway.Mode == config.GatewayModeSameLAN {
		preview, dnsErr := s.takeoverDNS(r.Context(), cfg)
		if dnsErr != nil {
			plan.Blockers = append(plan.Blockers, dnsErr.Error())
		} else {
			plan.SystemDNSAdaptations = preview.SystemDNSAdaptations
			plan.DNSConflict = len(preview.Blockers) > 0
			plan.Blockers = append(plan.Blockers, preview.Blockers...)
		}
	}
	writeJSON(w, http.StatusOK, plan)
}

func (s *Server) handleGatewayAction(w http.ResponseWriter, r *http.Request) {
	action := strings.TrimPrefix(r.URL.Path, "/api/v1/gateway/")
	if action != "start" && action != "stop" && action != "reload" && action != "restart-mihomo" {
		writeError(w, http.StatusNotFound, "not_found", "unknown gateway action")
		return
	}
	id := r.Header.Get("Idempotency-Key")
	if id != "" {
		if !validOperationID(id) {
			writeError(w, http.StatusBadRequest, "invalid_operation_id", "invalid operation id")
			return
		}
		if existing, err := s.store.Operation(id); err == nil {
			if existing.Kind != action {
				writeError(w, http.StatusConflict, "operation_id_conflict", "operation id belongs to a different action")
				return
			}
			writeJSON(w, http.StatusAccepted, existing)
			return
		}
	}
	if !s.lifecycleMu.TryLock() {
		writeError(w, http.StatusConflict, "operation_in_progress", "another gateway lifecycle operation is already running")
		return
	}
	locked := true
	defer func() {
		if locked {
			s.lifecycleMu.Unlock()
		}
	}()
	loadConfig := config.LoadRuntime
	if action == "stop" {
		loadConfig = config.LoadRecovery
	}
	cfg, err := loadConfig(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	recovery, recoveryErr := s.store.Recovery()
	if action == "start" && cfg.Gateway.Mode == config.GatewayModeSameWiFiDHCP {
		if recoveryForConfig(cfg, recovery, recoveryErr).Stage != RecoveryRouterDHCPDisabledConfirmed {
			writeError(w, http.StatusConflict, "recovery_precondition", "same-LAN DHCP takeover requires persisted confirmation that router DHCP is disabled")
			return
		}
	}
	var startWorkspace *PolicyWorkspaceInput
	if action == "start" {
		input, err := s.policyWorkspaceInput(PolicyWorkspaceRequest{Action: "read"})
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "policy_workspace_invalid", err.Error())
			return
		}
		if input.ExpectedGatewayState != policyWorkspaceGatewayStopped {
			writeError(w, http.StatusConflict, "gateway_already_running", "start requires a stopped gateway; use reload for an active gateway")
			return
		}
		startWorkspace = &input
	}
	if action == "reload" {
		status, statusErr := s.gatewayStatus(r.Context(), cfg)
		if statusErr == nil && status.RuntimeState == "interrupted" {
			writeError(w, http.StatusConflict, "runtime_interrupted", "gateway runtime was interrupted by a system reboot; stop to clean stale state before starting again")
			return
		}
		if statusErr != nil || status.Gateway != "running" {
			writeError(w, http.StatusConflict, "gateway_not_running", "reload requires a running gateway; use start instead")
			return
		}
		if cfg.Gateway.Mode == config.GatewayModeSameWiFiDHCP && recovery.Stage != RecoveryGatewayActive && recovery.Stage != RecoveryClientValidated && recovery.Stage != RecoveryClientValidationSkipped {
			writeError(w, http.StatusConflict, "recovery_precondition", "same-LAN DHCP takeover can reload only while the gateway is active")
			return
		}
	}
	var manualRuntimeStart time.Time
	if action == "restart-mihomo" {
		state, exists, stateErr := runtime.LoadState(runtime.NewPaths(cfg).StateFile)
		if stateErr != nil {
			writeError(w, http.StatusInternalServerError, "runtime_state_invalid", stateErr.Error())
			return
		}
		if !exists {
			writeError(w, http.StatusConflict, "gateway_not_running", "restart-mihomo requires an active gateway runtime; use start instead")
			return
		}
		bootSession, bootErr := runtime.CurrentBootSession()
		if bootErr != nil {
			writeError(w, http.StatusInternalServerError, "runtime_state_invalid", bootErr.Error())
			return
		}
		if !state.BelongsToBoot(bootSession) {
			writeError(w, http.StatusConflict, "runtime_interrupted", "gateway runtime was interrupted by a system reboot; stop to clean stale state before starting again")
			return
		}
		manualRuntimeStart = state.StartedAt
		if state.StopRequested {
			writeError(w, http.StatusConflict, "gateway_stopping", "finish gateway stop cleanup before restarting mihomo")
			return
		}
		if !mihomoRecoveryStageAllowed(cfg.Gateway.Mode, recovery.Stage) {
			writeError(w, http.StatusConflict, "recovery_precondition", "same-LAN DHCP takeover can restart mihomo only while the gateway is active")
			return
		}
	}
	if id == "" {
		id = randomToken(12)
	}
	op := newOperation(id, action)
	if err := s.store.CreateOperation(op); err != nil {
		writeError(w, http.StatusInternalServerError, "operation_failed", err.Error())
		return
	}
	s.gatewayActivity.update(op)
	if action == "stop" {
		s.mihomoRecovery.cancelForStop()
	} else if action == "restart-mihomo" {
		s.mihomoRecovery.beginManual(manualRuntimeStart)
	}
	locked = false
	go s.runOperationLocked(context.Background(), op, cfg.Gateway.Mode, recovery, startWorkspace, nil)
	writeJSON(w, http.StatusAccepted, op)
}

func (s *Server) runOperationLocked(parent context.Context, op Operation, topology string, recoveryBefore RecoveryState, startWorkspace *PolicyWorkspaceInput, completed func(error)) {
	defer s.lifecycleMu.Unlock()
	ctx, cancel := context.WithTimeout(parent, gatewayOperationTimeout)
	defer cancel()
	ctx = s.observeOperation(ctx, &op)
	var err error
	if op.Kind == "start" {
		if startWorkspace == nil {
			err = fmt.Errorf("policy workspace snapshot is required for gateway start")
		} else {
			err = s.runner.StartPolicyWorkspace(ctx, s.configPath, *startWorkspace)
		}
	} else {
		err = s.runner.Run(ctx, op.Kind, s.configPath)
	}
	op.UpdatedAt = time.Now().UTC()
	if err == nil {
		if saveErr := s.recordGatewayTransition(op.Kind, topology); saveErr != nil {
			err = fmt.Errorf("gateway %s succeeded but DHCP recovery could not be saved: %w", op.Kind, saveErr)
		}
	} else if op.Kind == "start" {
		err = errors.Join(err, s.recordStartRecoveryFailure(topology, recoveryBefore, err))
	} else if op.Kind == "reload" {
		err = errors.Join(err, s.recordReloadRecoveryFailure(topology, recoveryBefore, err, nil))
	}
	op.State = "succeeded"
	if err != nil {
		op.State, op.Error = "failed", err.Error()
	}
	_ = s.store.SaveOperation(op)
	s.gatewayActivity.update(op)
	if completed != nil {
		completed(err)
	} else if op.Kind == "restart-mihomo" {
		s.mihomoRecovery.finish(err)
	}
}

func (s *Server) recordStartRecoveryFailure(topology string, recoveryBefore RecoveryState, startErr error) error {
	if topology != config.GatewayModeSameWiFiDHCP || recoveryBefore.Stage != RecoveryRouterDHCPDisabledConfirmed {
		return nil
	}
	cfg, err := config.LoadRuntime(s.configPath)
	if err != nil {
		return nil
	}
	if _, exists, stateErr := runtime.LoadState(runtime.NewPaths(cfg).StateFile); stateErr != nil || exists {
		return nil
	}
	recoveryBefore.Required = true
	appendRecoveryNote(&recoveryBefore, "gateway start failed and runtime changes were rolled back; router DHCP may remain disabled; resolve the error and retry, or abandon takeover and recover the LAN: "+startErr.Error())
	return s.store.SaveRecovery(recoveryBefore)
}

func (s *Server) handleOperation(w http.ResponseWriter, r *http.Request) {
	op, err := s.store.Operation(r.PathValue("id"))
	if errors.Is(err, os.ErrNotExist) {
		writeError(w, http.StatusNotFound, "operation_not_found", "operation not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "operation_invalid", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, op)
}

func (s *Server) handleOperations(w http.ResponseWriter, _ *http.Request) {
	operations, err := s.store.Operations(50)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "operations_read_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"schema_version": SchemaVersion, "operations": operations})
}

func (s *Server) handleRecovery(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		state, err := s.store.Recovery()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "recovery_read_failed", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, state)
		return
	}
	var update RecoveryUpdate
	if err := decodeJSON(r, &update, 64<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	cfg, cfgErr := config.LoadRecovery(s.configPath)
	current, err := s.store.Recovery()
	if cfgErr != nil || recoveryForConfig(cfg, current, err).Stage == RecoveryReview {
		writeError(w, http.StatusConflict, "recovery_read_failed", "cannot update incomplete recovery record")
		return
	}
	current.RecoveryNotes = update.RecoveryNotes
	if err := s.store.SaveRecovery(current); err != nil {
		writeError(w, http.StatusInternalServerError, "recovery_write_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, current)
}

func (s *Server) handleRecoveryCard(w http.ResponseWriter, r *http.Request) {
	state, err := s.store.Recovery()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "recovery_read_failed", err.Error())
		return
	}
	if state.NetworkSnapshot == nil || state.Stage == RecoveryIdle {
		writeError(w, http.StatusNotFound, "recovery_card_missing", "no recovery card is available")
		return
	}
	card, err := s.store.RecoveryCard()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "recovery_card_missing", "no recovery card is available")
			return
		}
		writeError(w, http.StatusInternalServerError, "recovery_card_read_failed", err.Error())
		return
	}
	disposition := "inline"
	if r.URL.Query().Get("download") == "1" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", disposition+`; filename="OpenSurge-WiFi-DHCP-Recovery-Card.txt"`)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(card)
}

func (s *Server) handleRecoveryDiscard(w http.ResponseWriter, _ *http.Request) {
	state, err := s.store.Recovery()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "recovery_read_failed", err.Error())
		return
	}
	if state.Stage != RecoveryPrepared {
		writeError(w, http.StatusConflict, "recovery_precondition", "only prepared recovery data can be discarded before network changes begin")
		return
	}
	if err := s.store.DiscardPreparedRecovery(state.Topology); err != nil {
		writeError(w, http.StatusInternalServerError, "recovery_discard_failed", err.Error())
		return
	}
	idle, _ := s.store.Recovery()
	writeJSON(w, http.StatusOK, NetworkActionResponse{SchemaVersion: SchemaVersion, Recovery: idle})
}

func (s *Server) handleAbandonTakeover(w http.ResponseWriter, r *http.Request) {
	state, err := s.store.Recovery()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "recovery_read_failed", err.Error())
		return
	}
	if state.Stage != RecoveryMacStatic && state.Stage != RecoveryRouterDHCPDisabledConfirmed {
		writeError(w, http.StatusConflict, "recovery_precondition", "takeover can be abandoned only after the Mac uses fixed IPv4 and before the gateway becomes active")
		return
	}
	if state.NetworkSnapshot == nil {
		writeError(w, http.StatusConflict, "recovery_snapshot_missing", "saved network recovery data is missing")
		return
	}
	cfg, err := config.LoadRecovery(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	if cfg.Gateway.Mode != config.GatewayModeSameWiFiDHCP {
		writeError(w, http.StatusConflict, "same_wifi_config_required", "takeover abandonment requires the same-LAN DHCP takeover topology")
		return
	}
	if _, exists, stateErr := runtime.LoadState(runtime.NewPaths(cfg).StateFile); stateErr != nil {
		writeError(w, http.StatusInternalServerError, "runtime_state_invalid", stateErr.Error())
		return
	} else if exists {
		writeError(w, http.StatusConflict, "gateway_still_active", "stop the gateway before abandoning DHCP takeover")
		return
	}

	servers, err := s.networkRunner.ProbeDHCP(r.Context(), s.configPath, state.NetworkSnapshot.Interface, 3*time.Second)
	if err != nil {
		writeError(w, http.StatusBadGateway, "dhcp_probe_failed", err.Error())
		return
	}
	if len(servers) > 0 {
		if err := s.networkRunner.SetDHCP(r.Context(), s.configPath, state.NetworkSnapshot.NetworkService); err != nil {
			writeError(w, http.StatusBadGateway, "restore_dhcp_failed", err.Error())
			return
		}
		appendRecoveryNote(&state, "DHCP takeover abandoned; a DHCP server answered and the Mac was restored to automatic DHCP")
		state.Stage, state.Required = RecoveryComplete, false
	} else {
		appendRecoveryNote(&state, "DHCP takeover abandoned while no DHCP server answered; the Mac remains on fixed IPv4 and router DHCP availability was not verified")
		state.Stage, state.Required = RecoveryCompleteStatic, false
	}
	if err := s.store.SaveRecovery(state); err != nil {
		writeError(w, http.StatusInternalServerError, "recovery_write_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, NetworkActionResponse{SchemaVersion: SchemaVersion, Recovery: state, DHCPServers: servers})
}

func (s *Server) handleClientValidated(w http.ResponseWriter, r *http.Request) {
	state, _ := s.store.Recovery()
	if state.Stage != RecoveryGatewayActive {
		writeError(w, http.StatusConflict, "recovery_precondition", "gateway must be active before client acceptance")
		return
	}
	var request ClientAcceptanceRequest
	if err := decodeJSON(r, &request, 64<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if !request.GatewayDNSConfirmed || !request.NoExplicitProxyConfirmed {
		writeError(w, http.StatusUnprocessableEntity, "client_confirmation_required", "confirm client gateway/DNS and no explicit proxy")
		return
	}
	if state.NetworkSnapshot != nil && state.NetworkSnapshot.CompetingIPv6Default() && !request.IPv6BypassWarningConfirmed {
		writeError(w, http.StatusUnprocessableEntity, "ipv6_warning_unacknowledged", "acknowledge that IPv6 may bypass cooperative IPv4 policy")
		return
	}
	cfg, err := config.LoadRuntime(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	if err := validateClientAcceptance(cfg, request.ClientIPv4); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "client_acceptance_failed", err.Error())
		return
	}
	state.Stage = RecoveryClientValidated
	state.ClientValidationSkipped = false
	state.RecoveryNotes = fmt.Sprintf("client %s: DHCP ACK, DNS and TUN source observed; gateway/DNS and no explicit proxy confirmed", request.ClientIPv4)
	state.Required = true
	if err := s.store.SaveRecovery(state); err != nil {
		writeError(w, http.StatusInternalServerError, "recovery_write_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, NetworkActionResponse{SchemaVersion: SchemaVersion, Recovery: state})
}

func (s *Server) handleClientValidationSkip(w http.ResponseWriter, r *http.Request) {
	request := ClientValidationSkipRequest{}
	if err := decodeJSON(r, &request, 64<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if !request.SkipConfirmed {
		writeError(w, http.StatusUnprocessableEntity, "skip_confirmation_required", "confirm that client DHCP, DNS and TUN evidence will not be validated")
		return
	}
	state, _ := s.store.Recovery()
	if state.Stage != RecoveryGatewayActive {
		writeError(w, http.StatusConflict, "recovery_precondition", "gateway must be active before skipping client acceptance")
		return
	}
	state.Stage = RecoveryClientValidationSkipped
	state.ClientValidationSkipped = true
	appendRecoveryNote(&state, "client DHCP, DNS and TUN acceptance explicitly skipped by operator; no client-path validation evidence was collected")
	state.Required = true
	if err := s.store.SaveRecovery(state); err != nil {
		writeError(w, http.StatusInternalServerError, "recovery_write_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, NetworkActionResponse{SchemaVersion: SchemaVersion, Recovery: state})
}

func validateClientAcceptance(cfg config.Config, clientIPv4 string) error {
	if net.ParseIP(clientIPv4).To4() == nil {
		return fmt.Errorf("client_ipv4 must be valid IPv4")
	}
	paths := runtime.NewPaths(cfg)
	leases, err := device.LoadLeases(paths.LeaseFile)
	if err != nil {
		return fmt.Errorf("load leases: %w", err)
	}
	var mac string
	for _, lease := range leases {
		if lease.IP == clientIPv4 && lease.Online {
			mac = lease.MAC
			break
		}
	}
	if mac == "" {
		return fmt.Errorf("no active DHCP lease for %s", clientIPv4)
	}
	// Both logs start afresh with the service. Match complete records, and
	// discard a previous lease holder's DNS evidence if an IP is reassigned.
	var ack, query bool
	scanClientLog(paths.DNSMasqLog, func(line string) bool {
		if _, msg, ok := strings.Cut(line, "]: "); ok {
			line = msg
		}
		fields := strings.Fields(line)
		switch {
		case len(fields) >= 3 && fields[0] == "DHCPACK("+cfg.Gateway.Interface+")" && fields[1] == clientIPv4:
			ack = strings.EqualFold(fields[2], mac)
			if !ack {
				query = false
			}
		case ack && len(fields) == 4 && strings.HasPrefix(fields[0], "query[") && fields[2] == "from" && fields[3] == clientIPv4:
			query = true
		}
		return false
	})
	if !ack {
		return fmt.Errorf("DHCPACK evidence for %s was not found", clientIPv4)
	}
	if !query {
		return fmt.Errorf("DNS query evidence from %s was not found", clientIPv4)
	}
	// The flow log identifies the source, but does not encode the inbound
	// type. Keep the separate confirmation that no explicit proxy is set.
	if !scanClientLog(paths.MihomoLog, func(line string) bool {
		if _, msg, ok := strings.Cut(line, ` level=info msg="`); ok {
			line = msg
		}
		fields := strings.Fields(line)
		if len(fields) < 4 || (fields[0] != "[TCP]" && fields[0] != "[UDP]") || fields[2] != "-->" {
			return false
		}
		source, err := netip.ParseAddrPort(fields[1])
		return err == nil && source.Addr().String() == clientIPv4
	}) {
		return fmt.Errorf("mihomo TUN source evidence for %s was not found", clientIPv4)
	}
	return nil
}

func scanClientLog(path string, match func(string) bool) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		if match(scanner.Text()) {
			return true
		}
	}
	return false
}

func (s *Server) handleNetworkDiscovery(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.LoadRuntime(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	snapshot, err := s.discoverNetwork(r.Context(), r.URL.Query().Get("service"), cfg.Gateway.Interface)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "network_discovery_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}

func (s *Server) handleNetworkInterfaces(w http.ResponseWriter, r *http.Request) {
	interfaces, err := s.listInterfaces(r.Context())
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "network_interfaces_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, NetworkInterfacesResponse{SchemaVersion: SchemaVersion, Interfaces: interfaces})
}

func (s *Server) handleNetworkDefaults(w http.ResponseWriter, r *http.Request) {
	mode := strings.TrimSpace(r.URL.Query().Get("mode"))
	if mode != config.GatewayModeSameLAN && mode != config.GatewayModeSameWiFiDHCP {
		writeError(w, http.StatusBadRequest, "network_defaults_mode_unsupported", "automatic network defaults are only available for bypass-router and same-LAN DHCP takeover modes")
		return
	}
	cfg, err := config.Load(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	snapshot, err := s.discoverDefault(r.Context())
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "network_defaults_discovery_failed", err.Error())
		return
	}
	result := NetworkDefaultsResponse{
		SchemaVersion: SchemaVersion,
		Mode:          mode,
		Snapshot:      snapshot,
		GatewayIPv4:   snapshot.IPv4,
		BypassDNS:     []string{},
		Warnings:      []string{},
		Blockers:      []string{},
	}
	if prefixLen, prefixErr := snapshotPrefixLen(snapshot); prefixErr != nil {
		result.Blockers = append(result.Blockers, prefixErr.Error())
	} else {
		result.LANPrefixLen = prefixLen
	}
	if mode == config.GatewayModeSameLAN && snapshot.IPv4Mode == macosnetwork.IPv4ModeDHCP {
		result.Warnings = append(result.Warnings, "当前 Mac IPv4 由主路由 DHCP 分配；旁路由长期使用时建议在主路由中保留该地址")
	}
	if mode == config.GatewayModeSameWiFiDHCP {
		result.BypassGateway = snapshot.Router
		// DHCP option 6 contains only IPv4 addresses. Preserve the full
		// service DNS list in the snapshot for recovery and DNS coordination.
		for _, server := range snapshot.DNS {
			if addr, err := netip.ParseAddr(server); err == nil && addr.Is4() {
				result.BypassDNS = append(result.BypassDNS, server)
			}
		}
		if router, err := netip.ParseAddr(snapshot.Router); len(result.BypassDNS) == 0 && err == nil && router.Is4() {
			result.BypassDNS = []string{snapshot.Router}
		}
		start, end, rangeErr := suggestDHCPRange(snapshot, cfg.DevicePolicy.ProtectedIPv4)
		if rangeErr != nil {
			result.Blockers = append(result.Blockers, rangeErr.Error())
		} else {
			result.DHCPRangeStart, result.DHCPRangeEnd = start, end
		}
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleRecoveryPrepare(w http.ResponseWriter, r *http.Request) {
	current, err := s.store.Recovery()
	if err != nil || !recoveryTerminal(current.Stage) || current.Required {
		writeError(w, http.StatusConflict, "recovery_precondition", "finish or review the previous recovery before preparing another snapshot")
		return
	}
	cfg, err := config.Load(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	if cfg.Gateway.Mode != config.GatewayModeSameWiFiDHCP {
		writeError(w, http.StatusConflict, "same_wifi_config_required", "save the same-LAN DHCP takeover topology before preparing recovery")
		return
	}
	var request struct {
		NetworkService string `json:"network_service"`
	}
	if r.ContentLength > 0 {
		if err := decodeJSON(r, &request, 64<<10); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
	}
	snapshot, err := s.discoverNetwork(r.Context(), request.NetworkService, cfg.Gateway.Interface)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "network_discovery_failed", err.Error())
		return
	}
	if err := macosnetwork.ValidateManual(manualConfigForSnapshot(cfg, snapshot)); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "static_config_invalid", fmt.Sprintf("configured Mac LAN IPv4 %s is incompatible with router %s and subnet mask %s: %v", cfg.Gateway.LANIP, snapshot.Router, snapshot.SubnetMask, err))
		return
	}
	if !s.requireTakeoverReady(w, r, cfg, nil) {
		return
	}
	state := RecoveryState{StaticIntentTracked: true, SchemaVersion: SchemaVersion, Stage: RecoveryPrepared, Topology: cfg.Gateway.Mode, NetworkService: snapshot.NetworkService, OriginalIPv4: snapshot.IPv4, OriginalRouter: snapshot.Router, Required: true, NetworkSnapshot: &snapshot}
	if err := s.store.SaveRecovery(state); err != nil {
		writeError(w, http.StatusInternalServerError, "recovery_write_failed", err.Error())
		return
	}
	if err := s.store.SaveRecoveryCard(state); err != nil {
		err = errors.Join(err, s.store.SaveRecovery(current))
		writeError(w, http.StatusInternalServerError, "recovery_card_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, NetworkActionResponse{SchemaVersion: SchemaVersion, Recovery: state})
}

func (s *Server) handleApplyStatic(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.Load(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	state, _ := s.store.Recovery()
	if (state.Stage != RecoveryPrepared && state.Stage != RecoveryApplyingStatic) || state.NetworkSnapshot == nil {
		writeError(w, http.StatusConflict, "recovery_precondition", "prepare a recovery snapshot before setting static IPv4")
		return
	}
	snapshot := state.NetworkSnapshot
	if cfg.Gateway.Mode != config.GatewayModeSameWiFiDHCP || cfg.Gateway.Interface != snapshot.Interface {
		writeError(w, http.StatusConflict, "recovery_precondition", "the saved network no longer matches this interface")
		return
	}
	manual := manualConfigForSnapshot(cfg, *snapshot)
	if !s.requireTakeoverReady(w, r, cfg, &manual) {
		return
	}
	if state.Stage == RecoveryApplyingStatic {
		// A laptop can move to another LAN on the same Wi-Fi interface.
		// Do not replay a previous static address there.
		current, discoverErr := s.discoverNetwork(r.Context(), manual.NetworkService, manual.Interface)
		if discoverErr != nil || current.Router != snapshot.Router || current.SubnetMask != snapshot.SubnetMask || current.NetworkService != snapshot.NetworkService || current.Interface != snapshot.Interface {
			writeError(w, http.StatusConflict, "network_changed", "cannot confirm the original LAN; review the network settings on this Mac")
			return
		}
	}
	state.Stage, state.Required = RecoveryApplyingStatic, true
	if err := s.store.SaveRecovery(state); err != nil {
		writeError(w, http.StatusInternalServerError, "recovery_write_failed", err.Error())
		return
	}
	if err := s.networkRunner.SetManual(r.Context(), s.configPath, manual); err != nil {
		writeError(w, http.StatusBadGateway, "set_static_failed", err.Error())
		return
	}
	current, err := s.discoverNetwork(r.Context(), manual.NetworkService, manual.Interface)
	if err == nil {
		err = macosnetwork.VerifyManual(current, manual)
	}
	if err != nil {
		message := fmt.Sprintf("Mac 仍未使用预期的固定 IPv4 %s。请打开“系统设置 → 网络 → %s → 详细信息 → TCP/IP”，确认“配置 IPv4”为“手动”且 IPv4 地址正确，然后重试。检查结果：%v", manual.IPv4, manual.NetworkService, err)
		writeError(w, http.StatusBadGateway, "static_ipv4_not_applied", message)
		return
	}
	if err := s.pingRouter(r.Context(), snapshot.Router); err != nil {
		writeError(w, http.StatusBadGateway, "upstream_unreachable", err.Error())
		return
	}
	state.Stage, state.Required = RecoveryMacStatic, true
	if err := s.store.SaveRecovery(state); err != nil {
		writeError(w, http.StatusInternalServerError, "recovery_write_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, NetworkActionResponse{SchemaVersion: SchemaVersion, Recovery: state})
}

func manualConfigForSnapshot(cfg config.Config, snapshot macosnetwork.Snapshot) macosnetwork.ManualConfig {
	return macosnetwork.ManualConfig{NetworkService: snapshot.NetworkService, Interface: snapshot.Interface, IPv4: cfg.Gateway.LANIP, SubnetMask: snapshot.SubnetMask, Router: snapshot.Router, DNS: snapshot.DNS}
}

func (s *Server) handleDHCPProbe(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.LoadRecovery(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	state, _ := s.store.Recovery()
	if state.Stage != RecoveryMacStatic {
		writeError(w, http.StatusConflict, "recovery_precondition", "Mac static IPv4 must be applied before probing for router DHCP")
		return
	}
	ctx, operation, ok := s.beginRequestOperation(w, r, "dhcp-probe")
	if !ok {
		return
	}
	gateway.ReportProgress(ctx, "probing_dhcp")
	servers, err := s.networkRunner.ProbeDHCP(ctx, s.configPath, cfg.Gateway.Interface, 3*time.Second)
	if err != nil {
		s.finishOperation(operation, err)
		writeError(w, http.StatusBadGateway, "dhcp_probe_failed", err.Error())
		return
	}
	if len(servers) > 0 {
		err := fmt.Errorf("DHCP server is still answering: %s", strings.Join(servers, ", "))
		s.finishOperation(operation, err)
		writeError(w, http.StatusConflict, "competing_dhcp", err.Error())
		return
	}
	state.Stage, state.Required = RecoveryRouterDHCPDisabledConfirmed, true
	if err := s.store.SaveRecovery(state); err != nil {
		s.finishOperation(operation, err)
		writeError(w, http.StatusInternalServerError, "recovery_write_failed", err.Error())
		return
	}
	s.finishOperation(operation, nil)
	writeJSON(w, http.StatusOK, NetworkActionResponse{SchemaVersion: SchemaVersion, Recovery: state, DHCPServers: []string{}})
}

func (s *Server) handleRouterRestored(w http.ResponseWriter, r *http.Request) {
	state, _ := s.store.Recovery()
	if state.Stage != RecoveryGatewayStopped || state.NetworkSnapshot == nil {
		writeError(w, http.StatusConflict, "recovery_precondition", "stop OpenSurge before verifying restored router DHCP")
		return
	}
	ctx, operation, ok := s.beginRequestOperation(w, r, "router-dhcp-restored")
	if !ok {
		return
	}
	gateway.ReportProgress(ctx, "probing_dhcp")
	servers, err := s.networkRunner.ProbeDHCP(ctx, s.configPath, state.NetworkSnapshot.Interface, 3*time.Second)
	if err != nil {
		s.finishOperation(operation, err)
		writeError(w, http.StatusBadGateway, "dhcp_probe_failed", err.Error())
		return
	}
	if len(servers) == 0 {
		err := errors.New("no DHCP server answered after the router was marked restored")
		s.finishOperation(operation, err)
		writeError(w, http.StatusConflict, "router_dhcp_missing", err.Error())
		return
	}
	state.Stage, state.Required = RecoveryRouterDHCPRestored, true
	if err := s.store.SaveRecovery(state); err != nil {
		s.finishOperation(operation, err)
		writeError(w, http.StatusInternalServerError, "recovery_write_failed", err.Error())
		return
	}
	s.finishOperation(operation, nil)
	writeJSON(w, http.StatusOK, NetworkActionResponse{SchemaVersion: SchemaVersion, Recovery: state, DHCPServers: servers})
}

func (s *Server) handleManualRecoveryFinish(w http.ResponseWriter, r *http.Request) {
	request := ManualRecoveryFinishRequest{}
	if err := decodeJSON(r, &request, 64<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if !request.RouterDHCPRestoredConfirmed {
		writeError(w, http.StatusUnprocessableEntity, "manual_confirmation_required", "confirm that router DHCP has been restored before using the manual recovery fallback")
		return
	}
	state, _ := s.store.Recovery()
	if state.Stage != RecoveryGatewayStopped || state.NetworkSnapshot == nil {
		writeError(w, http.StatusConflict, "recovery_precondition", "stop OpenSurge before manually finishing network recovery")
		return
	}
	if err := s.networkRunner.SetDHCP(r.Context(), s.configPath, state.NetworkSnapshot.NetworkService); err != nil {
		writeError(w, http.StatusBadGateway, "restore_dhcp_failed", err.Error())
		return
	}
	appendRecoveryNote(&state, "router DHCP manually confirmed; OFFER evidence skipped; Mac restored to automatic DHCP")
	state.Stage, state.Required = RecoveryComplete, false
	if err := s.store.SaveRecovery(state); err != nil {
		writeError(w, http.StatusInternalServerError, "recovery_write_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, NetworkActionResponse{SchemaVersion: SchemaVersion, Recovery: state})
}

func (s *Server) handleKeepStaticFinish(w http.ResponseWriter, r *http.Request) {
	request := KeepStaticFinishRequest{}
	if err := decodeJSON(r, &request, 64<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if !request.KeepStaticConfirmed {
		writeError(w, http.StatusUnprocessableEntity, "keep_static_confirmation_required", "confirm that the Mac will keep its static IPv4 configuration")
		return
	}
	state, _ := s.store.Recovery()
	if (state.Stage != RecoveryGatewayStopped && state.Stage != RecoveryRouterDHCPRestored) || state.NetworkSnapshot == nil {
		writeError(w, http.StatusConflict, "recovery_precondition", "stop OpenSurge before finishing the flow with a static Mac IPv4")
		return
	}
	appendRecoveryNote(&state, "post-stop router DHCP verification and Mac automatic DHCP restore explicitly skipped by operator; Mac kept static IPv4")
	state.Stage, state.Required = RecoveryCompleteStatic, false
	if err := s.store.SaveRecovery(state); err != nil {
		writeError(w, http.StatusInternalServerError, "recovery_write_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, NetworkActionResponse{SchemaVersion: SchemaVersion, Recovery: state})
}

func appendRecoveryNote(state *RecoveryState, note string) {
	if state.RecoveryNotes != "" {
		state.RecoveryNotes += "; "
	}
	state.RecoveryNotes += note
}

func (s *Server) handleRestoreDHCP(w http.ResponseWriter, r *http.Request) {
	state, _ := s.store.Recovery()
	if state.Stage != RecoveryRouterDHCPRestored || state.NetworkSnapshot == nil {
		writeError(w, http.StatusConflict, "recovery_precondition", "verify restored router DHCP before restoring the Mac")
		return
	}
	if err := s.networkRunner.SetDHCP(r.Context(), s.configPath, state.NetworkSnapshot.NetworkService); err != nil {
		writeError(w, http.StatusBadGateway, "restore_dhcp_failed", err.Error())
		return
	}
	state.Stage, state.Required = RecoveryComplete, false
	if err := s.store.SaveRecovery(state); err != nil {
		writeError(w, http.StatusInternalServerError, "recovery_write_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, NetworkActionResponse{SchemaVersion: SchemaVersion, Recovery: state})
}

func allowedRecoveryTransition(from, to string) bool {
	if to == RecoveryPrepared && (from == RecoveryIdle || from == RecoveryComplete || from == RecoveryCompleteStatic) {
		return true
	}
	if from == RecoveryGatewayActive && (to == RecoveryClientValidated || to == RecoveryClientValidationSkipped) {
		return true
	}
	if (from == RecoveryClientValidated || from == RecoveryClientValidationSkipped) && to == RecoveryGatewayStopped {
		return true
	}
	if (from == RecoveryGatewayStopped || from == RecoveryRouterDHCPRestored) && to == RecoveryCompleteStatic {
		return true
	}
	allowed := map[string]string{
		RecoveryPrepared:                    RecoveryApplyingStatic,
		RecoveryApplyingStatic:              RecoveryMacStatic,
		RecoveryMacStatic:                   RecoveryRouterDHCPDisabledConfirmed,
		RecoveryRouterDHCPDisabledConfirmed: RecoveryGatewayActive,
		RecoveryGatewayStopped:              RecoveryRouterDHCPRestored,
		RecoveryRouterDHCPRestored:          RecoveryComplete,
	}
	return allowed[from] == to
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	result := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	return result
}

func (s *Server) handleSources(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		sources, err := s.store.Sources()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "sources_failed", err.Error())
			return
		}
		sources = s.decorateSourceStates(sources)
		revision := fileDigest(s.configPath)
		w.Header().Set("ETag", `"`+revision+`"`)
		writeJSON(w, http.StatusOK, map[string]any{"schema_version": SchemaVersion, "revision": revision, "sources": publicSources(sources, s.store.Dir())})
		return
	}
	var source Source
	var err error
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		// ParseMultipartForm limits memory, not the size of a disk-backed part.
		// Allow bounded space for the envelope in addition to the file limit.
		r.Body = http.MaxBytesReader(w, r.Body, maxSourceSize+(64<<10))
		if err = r.ParseMultipartForm(maxSourceSize); err == nil {
			file, header, fileErr := r.FormFile("file")
			if fileErr != nil {
				err = fileErr
			} else {
				defer file.Close()
				name := r.FormValue("name")
				if name == "" {
					name = header.Filename
				}
				source, err = s.importReader(name, r.FormValue("kind"), "file:"+header.Filename, io.LimitReader(file, maxSourceSize+1))
			}
		}
	} else {
		var req SourceImportRequest
		if err = decodeJSON(r, &req, 64<<10); err == nil {
			source, err = s.importURL(r.Context(), req)
		}
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "source_import_failed", err.Error())
		return
	}
	source.SnapshotPath = ""
	source.FetchURL = ""
	writeJSON(w, http.StatusCreated, source)
}

func (s *Server) handleSourceRefresh(w http.ResponseWriter, r *http.Request) {
	source, err := s.sourceByID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "source_not_found", err.Error())
		return
	}
	fetchURL, credentialErr := s.credentials.Get(r.Context(), source.ID)
	if credentialErr != nil || !strings.HasPrefix(fetchURL, "https://") {
		writeError(w, http.StatusConflict, "source_not_refreshable", "only HTTPS sources can be refreshed")
		return
	}
	refreshed, err := s.importURL(r.Context(), SourceImportRequest{Name: source.Name, Kind: source.Kind, URL: fetchURL})
	if err != nil {
		writeError(w, http.StatusBadRequest, "source_refresh_failed", err.Error())
		return
	}
	refreshed.SnapshotPath = ""
	refreshed.FetchURL = ""
	writeJSON(w, http.StatusOK, refreshed)
}

func (s *Server) handleSourceApply(w http.ResponseWriter, r *http.Request) {
	source, err := s.sourceByID(r.PathValue("id"))
	if err != nil || !source.Valid || source.Kind != "mihomo_profile" {
		writeError(w, http.StatusConflict, "source_not_applicable", "source must be a structurally valid mihomo profile")
		return
	}
	cfg, err := config.Load(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	paths := runtime.NewPaths(cfg)
	_, gatewayActive, stateErr := runtime.LoadState(paths.StateFile)
	if stateErr != nil {
		writeError(w, http.StatusInternalServerError, "runtime_state_invalid", stateErr.Error())
		return
	}
	if gatewayActive {
		if !s.lifecycleMu.TryLock() {
			writeError(w, http.StatusConflict, "operation_in_progress", "another gateway lifecycle operation is already running")
			return
		}
		defer s.lifecycleMu.Unlock()
	}
	recovery, _ := s.store.Recovery()
	if gatewayActive && cfg.Gateway.Mode == config.GatewayModeSameWiFiDHCP && recovery.Stage != RecoveryGatewayActive && recovery.Stage != RecoveryClientValidated && recovery.Stage != RecoveryClientValidationSkipped {
		writeError(w, http.StatusConflict, "recovery_precondition", "same-LAN DHCP takeover can apply a profile only while the gateway is active")
		return
	}
	match := strings.Trim(r.Header.Get("If-Match"), `"`)
	if match == "" || match != fileDigest(s.configPath) {
		writeError(w, http.StatusConflict, "revision_conflict", "If-Match must contain the current config revision")
		return
	}
	sourcePayload, _, err := readValidatedSourceSnapshot(s.store.Dir(), source)
	if err != nil {
		writeError(w, http.StatusConflict, "source_snapshot_unavailable", err.Error())
		return
	}
	_, overlay, overlayRevision, err := s.loadProfileOverlay()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "profile_overlay_failed", err.Error())
		return
	}
	composition, err := s.composeDNSDraft(sourcePayload, overlay)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "profile_overlay_incompatible", err.Error())
		return
	}
	payload := []byte(composition.ProfileYAML)
	effectiveOverlayRevision := ""
	if overlay.Enabled {
		effectiveOverlayRevision = overlayRevision
	}
	// The privileged configuration runner performs the authoritative mihomo
	// engine validation after writing the candidate beside the persistent
	// geodata cache. Validating here as the UI user would download the same
	// assets into every source snapshot directory, then validate a second time
	// in the helper before applying.
	kind := "apply-profile"
	if gatewayActive {
		kind = "reload"
	}
	ctx, operation, ok := s.beginRequestOperation(w, r, kind)
	if !ok {
		return
	}
	result, err := s.configRunner.ApplyProfile(ctx, s.configPath, match, payload, source.Digest, effectiveOverlayRevision)
	if err == nil && gatewayActive && !result.Reloaded {
		err = fmt.Errorf("running gateway did not reload the selected profile")
	}
	if err != nil && gatewayActive {
		err = errors.Join(err, s.recordReloadRecoveryFailure(cfg.Gateway.Mode, recovery, err, result.Rollback))
	}
	s.finishOperation(operation, err)
	if err != nil {
		status := http.StatusInternalServerError
		code := "config_apply_failed"
		if strings.Contains(err.Error(), "revision conflict") {
			status, code = http.StatusConflict, "revision_conflict"
		} else if strings.Contains(err.Error(), "mihomo config validation failed") {
			status, code = http.StatusUnprocessableEntity, "mihomo_validation_failed"
		} else if strings.Contains(err.Error(), "apply profile reload failed") {
			status, code = http.StatusConflict, "profile_reload_failed"
		} else if strings.Contains(err.Error(), "did not reload the selected profile") {
			status, code = http.StatusInternalServerError, "profile_reload_incomplete"
		}
		writeError(w, status, code, err.Error())
		return
	}
	sources, _ := s.store.Sources()
	sources = s.decorateSourceStates(sources)
	_ = s.store.SaveSources(sources)
	for _, candidate := range sources {
		if candidate.ID == source.ID {
			source = candidate
			break
		}
	}
	source.SnapshotPath = ""
	source.FetchURL = ""
	w.Header().Set("ETag", `"`+result.Revision+`"`)
	writeJSON(w, http.StatusOK, source)
}

func (s *Server) handleDevicePolicy(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.LoadRuntime(s.configPath)
	if err != nil || cfg.DevicePolicy.File == "" {
		writeError(w, http.StatusConflict, "device_policy_unconfigured", "device_policy.file is not configured")
		return
	}
	if r.Method == http.MethodGet {
		bundle, err := device.LoadPolicyBundle(cfg.DevicePolicy.File)
		if err != nil {
			writeError(w, http.StatusBadRequest, "device_policy_invalid", err.Error())
			return
		}
		w.Header().Set("ETag", `"`+bundle.Digest+`"`)
		writeJSON(w, http.StatusOK, DevicePolicyResponse{SchemaVersion: SchemaVersion, Revision: bundle.Digest, Policy: bundle.Policy})
		return
	}
	current, err := device.LoadPolicyBundle(cfg.DevicePolicy.File)
	if err != nil {
		writeError(w, http.StatusBadRequest, "device_policy_invalid", err.Error())
		return
	}
	match := strings.Trim(r.Header.Get("If-Match"), `"`)
	if match == "" || match != current.Digest {
		writeError(w, http.StatusConflict, "revision_conflict", "If-Match must contain the current device policy revision")
		return
	}
	var policy device.PolicySet
	if err := decodeJSON(r, &policy, maxSourceSize); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if err := config.ValidateDevicePolicyCandidate(cfg, policy); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "device_policy_validation_failed", err.Error())
		return
	}
	data, _ := json.Marshal(policy)
	ctx, operation, ok := s.beginRequestOperation(w, r, "save-device-policy")
	if !ok {
		return
	}
	newRevision, err := s.configRunner.ApplyDevicePolicy(ctx, s.configPath, match, data)
	s.finishOperation(operation, err)
	if err != nil {
		status := http.StatusInternalServerError
		code := "device_policy_write_failed"
		if strings.Contains(err.Error(), "revision conflict") {
			status, code = http.StatusConflict, "revision_conflict"
		}
		writeError(w, status, code, err.Error())
		return
	}
	w.Header().Set("ETag", `"`+newRevision+`"`)
	writeJSON(w, http.StatusOK, DevicePolicyResponse{SchemaVersion: SchemaVersion, Revision: newRevision, Policy: policy})
}

func (s *Server) handleDevices(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.LoadRuntime(s.configPath)
	if err != nil || cfg.DevicePolicy.File == "" {
		writeJSON(w, http.StatusOK, DevicesResponse{SchemaVersion: SchemaVersion, Devices: []device.CompiledDevice{}, OutOfLANDevices: []string{}, Leases: []device.Client{}, ObservedDevices: []ObservedDevice{}})
		return
	}
	scope, scopeErr := cfg.LANScope()
	if scopeErr != nil {
		writeError(w, http.StatusBadRequest, "gateway_lan_invalid", scopeErr.Error())
		return
	}
	desired, err := device.LoadPolicyBundleForLAN(cfg.DevicePolicy.File, scope, cfg.Gateway.Mode == config.GatewayModeSameLAN)
	if err != nil {
		writeError(w, http.StatusBadRequest, "device_policy_invalid", err.Error())
		return
	}
	paths := runtime.NewPaths(cfg)
	leases, _ := device.LoadLeases(paths.LeaseFile)
	if leases == nil {
		leases = []device.Client{}
	}
	response := DevicesResponse{
		SchemaVersion: SchemaVersion,
		DesiredDigest: desired.Digest,
		Drift:         len(desired.Policy.Devices) > 0,
		Devices:       desired.Compiled.Devices,
		DesiredDevices: append([]device.CompiledDevice(nil),
			desired.Compiled.Devices...),
		AppliedDevices:  []device.CompiledDevice{},
		ChangedDevices:  []string{},
		OutOfLANDevices: []string{},
		Leases:          leases,
		ObservedDevices: []ObservedDevice{},
	}
	if response.Devices == nil {
		response.Devices = []device.CompiledDevice{}
	}
	response.LANPrefix = scope.String()
	if outOfLAN := device.OutOfLANDevices(desired.Policy, scope); len(outOfLAN) > 0 {
		response.OutOfLANDevices = outOfLAN
	}
	if state, exists, _ := runtime.LoadState(paths.StateFile); exists && state.DevicePolicyDigest != "" {
		response.Applied = true
		response.AppliedDigest = state.DevicePolicyDigest
		response.Drift = state.DevicePolicyDigest != desired.Digest
		if applied, err := device.LoadPolicyBundleSnapshot(paths.DevicePolicyApplied); err == nil {
			response.Devices = applied.Compiled.Devices
			response.AppliedDevices = append([]device.CompiledDevice(nil), applied.Compiled.Devices...)
			response.ChangedDevices = changedDeviceIDs(desired.Policy, applied.Policy)
			if response.Devices == nil {
				response.Devices = []device.CompiledDevice{}
			}
		}
	}
	if cfg.Gateway.Mode == config.GatewayModeSameLAN {
		observed, observationErr := s.observeSameLAN(r.Context(), cfg, desired.Policy.Devices)
		response.ObservedDevices = observed
		if observationErr != nil {
			response.ObservationError = observationErr.Error()
		}
	}
	ipv6BlockEnabled := cfg.Transparent.TUNIPv6 != config.TUNIPv6Off
	annotateCompiledDeviceIPv6BlockState(response.Devices, ipv6BlockEnabled)
	annotateCompiledDeviceIPv6BlockState(response.DesiredDevices, ipv6BlockEnabled)
	annotateCompiledDeviceIPv6BlockState(response.AppliedDevices, ipv6BlockEnabled)
	writeJSON(w, http.StatusOK, response)
}

func annotateCompiledDeviceIPv6BlockState(devices []device.CompiledDevice, enabled bool) {
	for index := range devices {
		devices[index].IPv6Blocked = enabled && devices[index].GatewayTarget == device.GatewayTargetUpstreamRouter
	}
}

func changedDeviceIDs(desired, applied device.PolicySet) []string {
	appliedIDs := make(map[string]struct{}, len(applied.Devices))
	for _, managed := range applied.Devices {
		appliedIDs[managed.ID] = struct{}{}
	}
	changed := []string{}
	for _, managed := range desired.Devices {
		if _, exists := appliedIDs[managed.ID]; !exists {
			continue
		}
		desiredProjection, desiredErr := compiledDeviceProjection(desired, managed.ID)
		appliedProjection, appliedErr := compiledDeviceProjection(applied, managed.ID)
		if desiredErr != nil || appliedErr != nil || desiredProjection != appliedProjection {
			changed = append(changed, managed.ID)
		}
	}
	return changed
}

func compiledDeviceProjection(policy device.PolicySet, id string) (string, error) {
	managed := make([]device.ManagedDevice, 0, 1)
	for _, candidate := range policy.Devices {
		if candidate.ID == id {
			managed = append(managed, candidate)
			break
		}
	}
	policy.Devices = managed
	compiled, err := device.CompilePolicySet(policy)
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(compiled)
	return string(payload), err
}

func (s *Server) handlePolicies(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.LoadRuntime(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	groups, err := mihomo.FetchProxyGroups(r.Context(), cfg)
	if err != nil {
		writeError(w, http.StatusBadGateway, "mihomo_unavailable", err.Error())
		return
	}
	groups = mihomo.VisibleProxyGroups(groups)
	writeJSON(w, http.StatusOK, map[string]any{"schema_version": SchemaVersion, "groups": groups})
}

func (s *Server) handlePolicySelection(w http.ResponseWriter, r *http.Request) {
	var req SelectionRequest
	if err := decodeJSON(r, &req, 64<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	cfg, err := config.LoadRuntime(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	group := r.PathValue("group")
	if mihomo.IsLocalRoutingGroup(group) {
		writeError(w, http.StatusUnprocessableEntity, "reserved_policy_group", "use the local Mac routing endpoint to change this internal policy group")
		return
	}
	groups, err := mihomo.FetchProxyGroups(r.Context(), cfg)
	groups = mihomo.VisibleProxyGroups(groups)
	if err != nil || !validSelection(groups, group, req.Policy) {
		writeError(w, http.StatusUnprocessableEntity, "invalid_selection", "group or policy is not available")
		return
	}
	if err := mihomo.SelectProxyGroup(r.Context(), cfg, group, req.Policy); err != nil {
		writeError(w, http.StatusBadGateway, "selection_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"schema_version": SchemaVersion, "group": group, "selected": req.Policy})
}

func (s *Server) handleLocalRouting(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.LoadRuntime(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	var snapshot mihomo.LocalRoutingSnapshot
	if r.Method == http.MethodGet {
		snapshot, err = s.fetchLocalRouting(r.Context(), cfg)
	} else {
		var request LocalRoutingRequest
		if decodeErr := decodeJSON(r, &request, 64<<10); decodeErr != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", decodeErr.Error())
			return
		}
		snapshot, err = s.setLocalRouting(r.Context(), cfg, request.Mode, request.GlobalPolicy)
	}
	if err != nil {
		status, code := http.StatusBadGateway, "mihomo_unavailable"
		if r.Method == http.MethodPost {
			status, code = http.StatusUnprocessableEntity, "local_routing_failed"
		}
		writeError(w, status, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, LocalRoutingResponse{SchemaVersion: SchemaVersion, LocalRoutingSnapshot: snapshot})
}

func (s *Server) handleDeviceSelection(w http.ResponseWriter, r *http.Request) {
	var req SelectionRequest
	if err := decodeJSON(r, &req, 64<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	cfg, err := config.LoadRuntime(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	paths := runtime.NewPaths(cfg)
	bundle, err := device.LoadPolicyBundleSnapshot(paths.DevicePolicyApplied)
	if err != nil {
		writeError(w, http.StatusConflict, "device_policy_not_applied", err.Error())
		return
	}
	group, err := device.DeviceGroupFromCompiled(bundle.Compiled, r.PathValue("device"), r.PathValue("slot"))
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid_device_slot", err.Error())
		return
	}
	groups, err := mihomo.FetchProxyGroups(r.Context(), cfg)
	if err != nil || !validSelection(groups, group, req.Policy) {
		writeError(w, http.StatusUnprocessableEntity, "invalid_selection", "device policy is not available")
		return
	}
	if err := mihomo.SelectProxyGroup(r.Context(), cfg, group, req.Policy); err != nil {
		writeError(w, http.StatusBadGateway, "selection_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"schema_version": SchemaVersion, "device": r.PathValue("device"), "slot": r.PathValue("slot"), "group": group, "selected": req.Policy})
}

func (s *Server) handleProviders(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.LoadRuntime(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	providers, err := mihomo.FetchProviders(r.Context(), cfg)
	if err != nil {
		writeError(w, http.StatusBadGateway, "mihomo_unavailable", err.Error())
		return
	}
	providers = mihomo.VisibleProviders(providers)
	writeJSON(w, http.StatusOK, map[string]any{"schema_version": SchemaVersion, "providers": providers})
}

func (s *Server) handleDoctor(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		status := s.doctor.snapshot("")
		if status.State == doctorRunIdle || status.State == doctorRunRunning {
			writeJSON(w, http.StatusOK, s.doctor.snapshot(status.Revision))
			return
		}
		writeJSON(w, http.StatusOK, s.doctor.snapshot(s.currentDoctorRevision()))
		return
	}
	status := s.doctor.snapshot("")
	if status.State == doctorRunRunning {
		writeJSON(w, http.StatusAccepted, s.doctor.snapshot(status.Revision))
		return
	}
	revision := fileDigest(s.configPath)
	if revision == "" {
		writeError(w, http.StatusBadRequest, "config_invalid", "configuration file is unavailable")
		return
	}
	cfg, err := config.Load(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	if revision != fileDigest(s.configPath) {
		writeError(w, http.StatusConflict, "revision_conflict", "configuration changed while Doctor was starting; retry the check")
		return
	}
	deviceDigest := ""
	if cfg.DevicePolicy.Bundle != nil {
		deviceDigest = cfg.DevicePolicy.Bundle.Digest
	}
	profileDigest, profileErr := config.MihomoProfileDigest(cfg)
	status, _ = s.doctor.start(cfg, doctorInputRevision(revision, deviceDigest, profileDigest, errorString(profileErr)))
	writeJSON(w, http.StatusAccepted, status)
}

func (s *Server) handleDiagnostics(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.LoadRuntime(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	paths := runtime.NewPaths(cfg)
	connections, connectionErr := s.fetchConnections(r.Context(), cfg)
	if connections.Connections == nil {
		connections.Connections = []mihomo.Connection{}
	}
	logs := map[string][]string{
		"mihomo":  tailLines(paths.MihomoLog, 80, cfg),
		"dnsmasq": tailLines(paths.DNSMasqLog, 80, cfg),
	}
	operations, _ := s.store.Operations(20)
	recovery, _ := s.store.Recovery()
	writeJSON(w, http.StatusOK, DiagnosticsResponse{SchemaVersion: SchemaVersion, Revision: fileDigest(s.configPath), Connections: connections, ConnectionError: errorString(connectionErr), Logs: logs, Operations: operations, Recovery: recovery})
}

func tailLines(path string, limit int, cfg config.Config) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return []string{}
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	for index := range lines {
		for _, secret := range []string{cfg.Mihomo.Secret, cfg.UpstreamProxy.Password, cfg.UpstreamProxy.Username} {
			if secret != "" {
				lines[index] = strings.ReplaceAll(lines[index], secret, "[REDACTED]")
			}
		}
	}
	return lines
}

func (s *Server) handleProviderRefresh(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.LoadRuntime(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	name := r.PathValue("name")
	if mihomo.IsLocalRoutingGroup(name) {
		writeError(w, http.StatusUnprocessableEntity, "reserved_provider", "OpenSurge local Mac routing groups are internal and cannot be refreshed")
		return
	}
	provider, err := mihomo.UpdateProxyProvider(r.Context(), cfg, name)
	if err != nil {
		writeError(w, http.StatusBadGateway, "provider_refresh_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"schema_version": SchemaVersion, "provider": provider})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusNotImplemented, "streaming_unavailable", "streaming is unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	stateTicker := time.NewTicker(2 * time.Second)
	heartbeat := time.NewTicker(15 * time.Second)
	defer stateTicker.Stop()
	defer heartbeat.Stop()
	last := ""
	sendState := func() {
		state, err := s.stateEvent(r.Context())
		if err != nil {
			return
		}
		signature, _ := json.Marshal(state)
		if string(signature) == last {
			return
		}
		last = string(signature)
		state.At = time.Now().UTC()
		data, _ := json.Marshal(state)
		fmt.Fprintf(w, "event: state\ndata: %s\n\n", data)
		flusher.Flush()
	}
	sendState()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-stateTicker.C:
			sendState()
		case now := <-heartbeat.C:
			fmt.Fprintf(w, "event: heartbeat\ndata: {\"at\":%q}\n\n", now.UTC().Format(time.RFC3339))
			flusher.Flush()
		}
	}
}

func (s *Server) stateEvent(ctx context.Context) (StateEvent, error) {
	cfg, err := config.LoadRuntime(s.configPath)
	if err != nil {
		return StateEvent{}, err
	}
	status, _, recovery, presentation := s.observeGateway(ctx, cfg)
	paths := runtime.NewPaths(cfg)
	desired := ""
	if cfg.DevicePolicy.File != "" {
		if bundle, err := device.LoadPolicyBundle(cfg.DevicePolicy.File); err == nil {
			desired = bundle.Digest
		}
	}
	applied := ""
	desiredProfile, _ := config.MihomoProfileDigest(cfg)
	appliedProfile := ""
	if state, exists, _ := runtime.LoadState(paths.StateFile); exists {
		applied = state.DevicePolicyDigest
		appliedProfile = state.ProfileDigest
	}
	presentation.ConfigPending = desired != applied || desiredProfile != appliedProfile
	return StateEvent{Presentation: presentation, SchemaVersion: SchemaVersion, Revision: fileDigest(s.configPath), Gateway: status.Gateway, DesiredDigest: desired, AppliedDigest: applied, DesiredProfileDigest: desiredProfile, AppliedProfileDigest: appliedProfile, Drift: presentation.ConfigPending, Recovery: recovery, SleepPrevention: s.sleepPrevention.Status(), UIPreferences: uiPreferencesOrDefault(s.store)}, nil
}

func (s *Server) sourceByID(id string) (Source, error) {
	sources, err := s.store.Sources()
	if err != nil {
		return Source{}, err
	}
	for _, source := range sources {
		if source.ID == id {
			return source, nil
		}
	}
	return Source{}, fmt.Errorf("source %q not found", id)
}

func publicSources(sources []Source, storeDir string) []Source {
	result := append([]Source{}, sources...)
	for i := range result {
		result[i].SnapshotDisplayPath = ""
		if path, err := managedSourceSnapshotPath(storeDir, result[i]); err == nil {
			result[i].SnapshotDisplayPath = displayLocalPath(path, storeDir)
		}
		result[i].Inventory = normalizeInventory(result[i].Inventory)
		result[i].EffectiveInventory = normalizeInventory(result[i].EffectiveInventory)
		if result[i].Versions == nil {
			result[i].Versions = []SourceVersion{}
		}
		if result[i].Diff.ProxiesAdded == nil {
			result[i].Diff = diffInventory(result[i].Diff.PreviousDigest, Inventory{}, Inventory{})
		}
		result[i].SnapshotPath = ""
		result[i].FetchURL = ""
		for version := range result[i].Versions {
			result[i].Versions[version].Inventory = normalizeInventory(result[i].Versions[version].Inventory)
			result[i].Versions[version].SnapshotPath = ""
		}
	}
	return result
}

func validSelection(groups []mihomo.ProxyGroup, group, policy string) bool {
	for _, candidate := range groups {
		if candidate.Name != group {
			continue
		}
		for _, option := range candidate.Options {
			if option == policy {
				return true
			}
		}
	}
	return false
}

func doctorHealthyForControl(checks []doctor.Check) bool {
	for _, check := range checks {
		if !check.OK {
			return false
		}
	}
	return true
}

func doctorChecksForControl(checks []doctor.Check) []doctor.Check {
	result := make([]doctor.Check, 0, len(checks))
	for _, check := range checks {
		if check.Name != "root privileges" {
			result = append(result, check)
		}
	}
	return result
}

func doctorOverviewResult(status DoctorRunStatus) ([]doctor.Check, bool) {
	if !status.Current {
		return []doctor.Check{}, true
	}
	switch status.State {
	case doctorRunSucceeded:
		return append([]doctor.Check{}, status.Checks...), status.Healthy
	case doctorRunFailed:
		return []doctor.Check{}, false
	default:
		return []doctor.Check{}, true
	}
}

func (s *Server) currentDoctorRevision() string {
	configRevision := fileDigest(s.configPath)
	cfg, err := config.Load(s.configPath)
	if err != nil {
		return doctorInputRevision(configRevision, "", "", err.Error())
	}
	deviceDigest := ""
	if cfg.DevicePolicy.Bundle != nil {
		deviceDigest = cfg.DevicePolicy.Bundle.Digest
	}
	profileDigest, profileErr := config.MihomoProfileDigest(cfg)
	return doctorInputRevision(configRevision, deviceDigest, profileDigest, errorString(profileErr))
}

func doctorInputRevision(configRevision, deviceDigest, profileDigest, profileError string) string {
	digest := sha256.New()
	for _, value := range []string{configRevision, deviceDigest, profileDigest, profileError} {
		_, _ = digest.Write([]byte(value))
		_, _ = digest.Write([]byte{0})
	}
	return hex.EncodeToString(digest.Sum(nil))
}

func fileDigest(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func decodeJSON(r *http.Request, value any, limit int64) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, limit))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("expected one JSON document")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, ErrorResponse{SchemaVersion: SchemaVersion, Error: APIError{Code: code, Message: message}})
}

func randomToken(size int) string {
	data := make([]byte, size)
	if _, err := rand.Read(data); err != nil {
		panic(err)
	}
	return hex.EncodeToString(data)
}

func secureEqual(a, b string) bool {
	if len(a) != len(b) || len(a) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
