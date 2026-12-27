package controlapi

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"open-mihomo-gateway/internal/config"
	"open-mihomo-gateway/internal/gateway"
	"open-mihomo-gateway/internal/macosnetwork"
	"open-mihomo-gateway/internal/mihomo"
	"open-mihomo-gateway/internal/runtime"
)

type ActionRunner interface {
	Run(context.Context, string, string) error
	StartPolicyWorkspace(context.Context, string, PolicyWorkspaceInput) error
}

type NetworkRunner interface {
	SetManual(context.Context, string, macosnetwork.ManualConfig) error
	SetDHCP(context.Context, string, string) error
	ProbeDHCP(context.Context, string, string, time.Duration) ([]string, error)
}

type ConfigurationRunner interface {
	ApplyProfile(context.Context, string, string, []byte, string, string) (ProfileApplyResult, error)
	ApplyDevicePolicy(context.Context, string, string, []byte) (string, error)
	ApplyControlConfig(context.Context, string, string, []byte) (string, error)
	ApplyTailscale(context.Context, string, string, []byte) (ProfileApplyResult, error)
	ForgetTailscaleIdentity(context.Context, string, string) (string, error)
}

type ProfileApplyResult struct {
	Revision string
	Reloaded bool
	Rollback *ConfigurationRollback
}

// Candidate starts fit inside the existing Helper and Web deadlines. The
// manager's single real validation also observes the candidate action context.
const (
	policyWorkspaceStartTimeout = 110 * time.Second
	helperConnectionTimeout     = 2 * time.Minute
	gatewayOperationTimeout     = 3 * time.Minute
)

type DirectRunner struct{}

func (DirectRunner) Run(ctx context.Context, action, configPath string) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("privileged helper is not installed or reachable")
	}
	if action == "start" {
		return gateway.StartConfig(ctx, configPath)
	}
	if action == "reload" {
		return gateway.ReloadConfig(ctx, configPath)
	}
	if action == "restart-mihomo" {
		return gateway.RestartMihomoConfig(ctx, configPath)
	}
	if action == "stop" {
		return gateway.StopConfig(ctx, configPath)
	}
	return fmt.Errorf("unsupported privileged action %q", action)
}

func (DirectRunner) StartPolicyWorkspace(ctx context.Context, configPath string, input PolicyWorkspaceInput) error {
	return startPolicyWorkspace(ctx, configPath, input, policyWorkspaceStartDeps{
		geteuid: os.Geteuid,
		startLocked: func(ctx context.Context, cfg config.Config, commit func() error) error {
			manager := gateway.New(cfg)
			return manager.StartCandidateLocked(ctx, commit)
		},
	})
}

func (DirectRunner) SetManual(ctx context.Context, configPath string, manual macosnetwork.ManualConfig) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("privileged helper is required")
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	return runtime.WithLifecycleLock(cfg, func() error {
		if err := macosnetwork.CaptureDHCPDNS(ctx, cfg, manual); err != nil {
			return fmt.Errorf("capture DNS before changing IPv4: %w", err)
		}
		return macosnetwork.SetManual(ctx, manual)
	})
}

func (DirectRunner) SetDHCP(ctx context.Context, configPath string, service string) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("privileged helper is required")
	}
	if err := macosnetwork.SetDHCP(ctx, service); err != nil {
		return err
	}
	// A cleanup failure cannot prevent recovery of the Mac. A DHCP-mode
	// service will never consume the old static-transition snapshot.
	if cfg, err := config.LoadRecovery(configPath); err == nil {
		if err := runtime.NewPaths(cfg).SaveDHCPDNS(nil); err != nil {
			log.Printf("clear DHCP DNS snapshot: %v", err)
		}
	}
	return nil
}

func (DirectRunner) ProbeDHCP(ctx context.Context, _ string, interfaceName string, timeout time.Duration) ([]string, error) {
	if os.Geteuid() != 0 {
		return nil, fmt.Errorf("privileged helper is required")
	}
	return macosnetwork.ProbeDHCPServers(ctx, interfaceName, timeout)
}

type HelperClient struct {
	SocketPath string
}

type HelperRequest struct {
	LANShortcut        *lanSettings               `json:"lan_shortcut,omitempty"`
	Action             string                     `json:"action"`
	ConfigPath         string                     `json:"config_path"`
	Manual             *macosnetwork.ManualConfig `json:"manual,omitempty"`
	NetworkService     string                     `json:"network_service,omitempty"`
	Interface          string                     `json:"interface,omitempty"`
	TimeoutMillis      int                        `json:"timeout_millis,omitempty"`
	Revision           string                     `json:"revision,omitempty"`
	Payload            []byte                     `json:"payload,omitempty"`
	SourceDigest       string                     `json:"source_digest,omitempty"`
	OverlayDigest      string                     `json:"overlay_digest,omitempty"`
	WatchProgress      bool                       `json:"watch_progress,omitempty"`
	WatchPolicyResults bool                       `json:"watch_policy_results,omitempty"`
	Workspace          *PolicyWorkspaceInput      `json:"workspace,omitempty"`

	// Set for automatic restarts initiated from a particular health sample.
	ExpectedRuntimeStart *time.Time `json:"expected_runtime_start,omitempty"`
}

type HelperResponse struct {
	OK           bool                     `json:"ok"`
	Error        string                   `json:"error,omitempty"`
	DHCPServers  []string                 `json:"dhcp_servers,omitempty"`
	Revision     string                   `json:"revision,omitempty"`
	Reloaded     bool                     `json:"reloaded,omitempty"`
	ReloadPhase  gateway.ReloadPhase      `json:"reload_phase,omitempty"`
	Rollback     *ConfigurationRollback   `json:"rollback,omitempty"`
	Progress     *gateway.Progress        `json:"progress,omitempty"`
	Workspace    *PolicyWorkspaceResponse `json:"workspace,omitempty"`
	DNSPreview   *CustomDNSPreview        `json:"custom_dns_preview,omitempty"`
	PolicyResult *mihomo.ProxyDelayResult `json:"policy_result,omitempty"`
}

func (c HelperClient) Run(ctx context.Context, action, configPath string) error {
	request := HelperRequest{Action: action, ConfigPath: configPath}
	if start, ok := gateway.ExpectedRuntimeStart(ctx); action == "restart-mihomo" && ok {
		request.ExpectedRuntimeStart = &start
	}
	_, err := c.call(ctx, request)
	return err
}

func (c HelperClient) StartPolicyWorkspace(ctx context.Context, configPath string, input PolicyWorkspaceInput) error {
	_, err := c.call(ctx, HelperRequest{Action: "start", ConfigPath: configPath, Workspace: &input})
	return err
}

func (c HelperClient) SetManual(ctx context.Context, configPath string, cfg macosnetwork.ManualConfig) error {
	_, err := c.call(ctx, HelperRequest{Action: "network-set-manual", ConfigPath: configPath, Manual: &cfg})
	return err
}

func (c HelperClient) SetDHCP(ctx context.Context, configPath, service string) error {
	_, err := c.call(ctx, HelperRequest{Action: "network-set-dhcp", ConfigPath: configPath, NetworkService: service})
	return err
}

func (c HelperClient) ProbeDHCP(ctx context.Context, configPath, interfaceName string, timeout time.Duration) ([]string, error) {
	response, err := c.call(ctx, HelperRequest{Action: "dhcp-probe", ConfigPath: configPath, Interface: interfaceName, TimeoutMillis: int(timeout / time.Millisecond)})
	return response.DHCPServers, err
}

func (c HelperClient) ApplyProfile(ctx context.Context, configPath, revision string, payload []byte, sourceDigest, overlayDigest string) (ProfileApplyResult, error) {
	response, err := c.call(ctx, HelperRequest{Action: "config-apply-profile", ConfigPath: configPath, Revision: revision, Payload: payload, SourceDigest: sourceDigest, OverlayDigest: overlayDigest})
	return ProfileApplyResult{Revision: response.Revision, Reloaded: response.Reloaded, Rollback: response.Rollback}, err
}

func (c HelperClient) ApplyDevicePolicy(ctx context.Context, configPath, revision string, payload []byte) (string, error) {
	response, err := c.call(ctx, HelperRequest{Action: "config-apply-device-policy", ConfigPath: configPath, Revision: revision, Payload: payload})
	return response.Revision, err
}

func (c HelperClient) ApplyControlConfig(ctx context.Context, configPath, revision string, payload []byte) (string, error) {
	response, err := c.call(ctx, HelperRequest{Action: "config-apply-control", ConfigPath: configPath, Revision: revision, Payload: payload})
	return response.Revision, err
}

func (c HelperClient) ApplyTailscale(ctx context.Context, configPath, revision string, payload []byte) (ProfileApplyResult, error) {
	response, err := c.call(ctx, HelperRequest{Action: "config-apply-tailscale", ConfigPath: configPath, Revision: revision, Payload: payload})
	return ProfileApplyResult{Revision: response.Revision, Reloaded: response.Reloaded, Rollback: response.Rollback}, err
}

func (c HelperClient) ForgetTailscaleIdentity(ctx context.Context, configPath, revision string) (string, error) {
	response, err := c.call(ctx, HelperRequest{Action: "config-forget-tailscale-identity", ConfigPath: configPath, Revision: revision})
	return response.Revision, err
}

func (c HelperClient) call(ctx context.Context, request HelperRequest) (HelperResponse, error) {
	dialer := net.Dialer{Timeout: 2 * time.Second}
	conn, err := dialer.DialContext(ctx, "unix", c.SocketPath)
	if err != nil {
		return HelperResponse{}, err
	}
	defer conn.Close()
	stopClose := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopClose()
	_ = conn.SetDeadline(time.Now().Add(helperConnectionTimeout))
	report := gateway.ProgressReporter(ctx)
	request.WatchProgress = report != nil
	reportPolicy := policyWorkspaceResultReporter(ctx)
	request.WatchPolicyResults = reportPolicy != nil
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return HelperResponse{}, err
	}
	decoder := json.NewDecoder(bufio.NewReader(conn))
	for {
		var response HelperResponse
		if err := decoder.Decode(&response); err != nil {
			if ctx.Err() != nil {
				return HelperResponse{}, ctx.Err()
			}
			return HelperResponse{}, err
		}
		if response.Progress != nil {
			if report != nil {
				report(*response.Progress)
			}
			continue
		}
		if response.PolicyResult != nil {
			if reportPolicy != nil {
				reportPolicy(*response.PolicyResult)
			}
			continue
		}
		if !response.OK {
			err := errors.New(response.Error)
			if response.ReloadPhase != "" {
				err = &helperReloadError{message: response.Error, phase: response.ReloadPhase}
			}
			return response, err
		}
		return response, nil
	}
}

func ServeHelper(ctx context.Context, socketPath, allowedRoot, socketGroup string) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("opensurge-helper must run as root")
	}
	if err := os.MkdirAll(filepath.Dir(socketPath), 0o755); err != nil {
		return err
	}
	// The marker must survive a reboot because pmset's SleepDisabled setting
	// does. Keeping it under the installed root lets the restarted helper undo
	// an interrupted lease before accepting new requests.
	sleepManager := newSystemSleepLeaseManager(filepath.Join(allowedRoot, "runtime", "sleep-prevention-owned"))
	policyManager := newHelperPolicyLeases()
	reconcileCtx, reconcileCancel := context.WithTimeout(ctx, 5*time.Second)
	defer reconcileCancel()
	if err := sleepManager.Reconcile(reconcileCtx); err != nil {
		retrySystemSleepRelease(ctx, sleepManager, err)
	}
	return serveHelper(ctx, socketPath, allowedRoot, socketGroup, sleepManager, policyManager, reconcilePreparedPolicyEngine)
}

func serveHelper(ctx context.Context, socketPath, allowedRoot, socketGroup string, sleepManager *systemSleepLeaseManager, policyManager *helperPolicyLeases, reconcilePrepared func(string) error) error {
	if err := reconcilePrepared(allowedRoot); err != nil {
		// Keep the recovery channel available. Engine transitions still check
		// the prepared journal under the shared lifecycle lock before taking
		// ownership of its cache and tsnet identity.
		log.Printf("OpenSurge prepared policy engine cleanup pending; helper remains available: %v", err)
	}
	_ = os.Remove(socketPath)
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		return err
	}
	defer listener.Close()
	defer os.Remove(socketPath)
	if socketGroup != "" {
		group, err := user.LookupGroup(socketGroup)
		if err != nil {
			return fmt.Errorf("lookup helper socket group: %w", err)
		}
		gid, err := strconv.Atoi(group.Gid)
		if err != nil {
			return fmt.Errorf("parse helper socket group: %w", err)
		}
		if err := os.Chown(socketPath, 0, gid); err != nil {
			return fmt.Errorf("set helper socket group: %w", err)
		}
	}
	if err := os.Chmod(socketPath, 0o660); err != nil {
		return err
	}
	go func() {
		<-ctx.Done()
		listener.Close()
	}()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go handleHelperConnWithManagers(ctx, conn, allowedRoot, sleepManager, policyManager)
	}
}

func handleHelperConn(ctx context.Context, conn net.Conn, allowedRoot string) {
	handleHelperConnWithSleep(ctx, conn, allowedRoot, nil)
}

func handleHelperConnWithSleep(ctx context.Context, conn net.Conn, allowedRoot string, sleepManager *systemSleepLeaseManager) {
	handleHelperConnWithManagers(ctx, conn, allowedRoot, sleepManager, nil)
}

func handleHelperConnWithManagers(ctx context.Context, conn net.Conn, allowedRoot string, sleepManager *systemSleepLeaseManager, policyManager *helperPolicyLeases) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(helperConnectionTimeout))
	var request HelperRequest
	if err := json.NewDecoder(ioLimitReader(conn, 32<<20)).Decode(&request); err != nil {
		_ = json.NewEncoder(conn).Encode(HelperResponse{Error: err.Error()})
		return
	}
	if !helperActionAllowed(request.Action) {
		_ = json.NewEncoder(conn).Encode(HelperResponse{Error: "action is not allowed"})
		return
	}
	configPath, err := filepath.Abs(request.ConfigPath)
	if err == nil && configPath != "" {
		root, rootErr := filepath.Abs(allowedRoot)
		if rootErr != nil || (configPath != root && !strings.HasPrefix(configPath, root+string(os.PathSeparator))) {
			err = fmt.Errorf("config path is outside allowed root")
		}
	}
	if err == nil && configPath != "" {
		err = requireRootOwnedConfig(configPath)
	}
	var cfg config.Config
	policyWorkspacePrepared := false
	if err == nil {
		cfg, err = loadHelperConfig(request.Action, configPath)
	}
	if err == nil {
		err = requireTrustedRuntime(cfg, allowedRoot)
	}
	if err == nil && (request.Action == "start" || request.Action == "reload" || request.Action == "config-apply-profile" || request.Action == "config-apply-tailscale") {
		err = requireTrustedStartInputs(cfg, allowedRoot)
	}
	if err == nil && request.Action == "restart-mihomo" {
		err = requireTrustedRestartInputs(cfg, allowedRoot)
	}
	if err == nil && request.Action == "custom-dns-preview" {
		// Preview renders profiles but never executes mihomo or dnsmasq. Keep
		// the same trust checks for files it can read without requiring binaries.
		err = requireTrustedProfileInputs(cfg, allowedRoot)
	}
	if err == nil && request.Action == "policy-workspace" {
		if _, exists, stateErr := runtime.LoadState(runtime.NewPaths(cfg).StateFile); stateErr != nil {
			err = stateErr
		} else if !exists {
			policyWorkspacePrepared = true
			err = requireTrustedPreparedInputs(cfg, allowedRoot)
		}
	}
	if err == nil && (request.Action == "config-apply-profile" || request.Action == "config-apply-control" || request.Action == "config-apply-tailscale" || request.Action == "config-forget-tailscale-identity" || policyWorkspacePrepared || (request.Action == "start" && request.Workspace != nil)) {
		err = requireTrustedDirectory(filepath.Join(filepath.Dir(configPath), "data"), allowedRoot)
	}
	if err == nil && request.Action == "config-apply-device-policy" {
		if cfg.DevicePolicy.File == "" {
			err = fmt.Errorf("device_policy.file is not configured")
		} else {
			err = requireTrustedFile(cfg.DevicePolicy.File, allowedRoot, false)
		}
	}
	if err == nil && request.Action == "config-apply-device-policy" {
		err = requireTrustedStartInputs(cfg, allowedRoot)
	}
	if request.Action == "policy-workspace-hold" {
		servePolicyWorkspaceLease(ctx, conn, cfg, policyManager, err)
		return
	}
	if request.Action == "lan-shortcut-hold" {
		serveLANShortcutLease(ctx, conn, request.LANShortcut, err)
		return
	}
	if request.Action == "sleep-prevention-hold" {
		if err == nil && sleepManager == nil {
			err = fmt.Errorf("sleep prevention lease manager is unavailable")
		}
		if err == nil {
			acquireCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err = sleepManager.Acquire(acquireCtx)
			cancel()
		}
		response := HelperResponse{OK: err == nil}
		if err != nil {
			response.Error = err.Error()
		}
		if encodeErr := json.NewEncoder(conn).Encode(response); err != nil || encodeErr != nil {
			if err == nil {
				if releaseErr := sleepManager.Release(); releaseErr != nil {
					retrySystemSleepRelease(ctx, sleepManager, releaseErr)
				}
			}
			return
		}
		_ = conn.SetDeadline(time.Time{})
		disconnected := make(chan struct{})
		go func() {
			_, _ = io.Copy(io.Discard, conn)
			close(disconnected)
		}()
		select {
		case <-ctx.Done():
		case <-disconnected:
		}
		if err := sleepManager.Release(); err != nil {
			retrySystemSleepRelease(ctx, sleepManager, err)
		}
		return
	}
	if request.Action == "start" && request.Workspace != nil {
		actionCtx, cancelAction := context.WithTimeout(ctx, policyWorkspaceStartTimeout)
		defer cancelAction()
		ctx = actionCtx
		go func() {
			_, _ = io.Copy(io.Discard, conn)
			cancelAction()
		}()
	}
	response := HelperResponse{}
	if err == nil && policyManager != nil && (strings.HasPrefix(request.Action, "config-") || request.Action == "custom-dns-preview") {
		// Serialize configuration edits and DNS previews with policy requests.
		// Each runner also holds the cross-process lifecycle lock; preview only
		// renders private temporary artifacts and never cleans up an engine.
		policyManager.mu.Lock()
		defer policyManager.mu.Unlock()
	}
	if err == nil && policyManager != nil && helperGatewayLifecycleAction(request.Action) {
		// Browser polling, Helper lifecycle requests and CLI-started transitions
		// must not race for the shared mihomo cache or tsnet identity. The
		// cross-process lifecycle lock remains the final authority; this mutex
		// makes same-Helper transitions wait instead of returning a spurious
		// conflict while the policy page is reading the controller.
		policyManager.mu.Lock()
		defer policyManager.mu.Unlock()
	}
	if err == nil {
		if request.WatchProgress {
			ctx = withHelperProgress(ctx, conn)
		}
		runner := DirectRunner{}
		switch request.Action {
		case "custom-dns-preview":
			if request.Workspace == nil {
				err = fmt.Errorf("custom DNS preview snapshot is required")
			} else {
				var preview CustomDNSPreview
				preview, err = runner.PreviewCustomDNS(ctx, configPath, *request.Workspace)
				response.DNSPreview = &preview
			}
		case "policy-workspace":
			if request.Workspace == nil || policyManager == nil {
				err = fmt.Errorf("policy workspace lease is required")
			} else {
				var result PolicyWorkspaceResponse
				workspaceCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
				defer cancel()
				if request.WatchPolicyResults && request.Workspace.Request.Action == "test" {
					workspaceCtx = withHelperPolicyResults(workspaceCtx, conn, cancel)
				}
				result, err = policyManager.run(cfg, func() (PolicyWorkspaceResponse, error) {
					return runner.PolicyWorkspace(workspaceCtx, configPath, *request.Workspace)
				})
				response.Workspace = &result
			}
		case "start":
			if request.Workspace != nil {
				err = runner.StartPolicyWorkspace(ctx, configPath, *request.Workspace)
			} else {
				err = runner.Run(ctx, request.Action, configPath)
			}
		case "stop", "reload", "restart-mihomo":
			if request.Action == "restart-mihomo" && request.ExpectedRuntimeStart != nil {
				ctx = gateway.WithExpectedRuntimeStart(ctx, *request.ExpectedRuntimeStart)
			}
			err = runner.Run(ctx, request.Action, configPath)
		case "network-set-manual":
			if request.Manual == nil {
				err = fmt.Errorf("manual network configuration is required")
			} else if err = validateHelperManualNetwork(ctx, cfg, *request.Manual); err == nil {
				err = runner.SetManual(ctx, configPath, *request.Manual)
			}
		case "network-set-dhcp":
			if err = validateHelperNetworkTarget(ctx, cfg, request.NetworkService, cfg.Gateway.Interface); err == nil {
				err = runner.SetDHCP(ctx, configPath, request.NetworkService)
			}
		case "dhcp-probe":
			if err = validateHelperDHCPProbe(cfg, request.Interface); err == nil {
				timeout := time.Duration(request.TimeoutMillis) * time.Millisecond
				if timeout < time.Second || timeout > 10*time.Second {
					timeout = 3 * time.Second
				}
				response.DHCPServers, err = runner.ProbeDHCP(ctx, configPath, request.Interface, timeout)
			}
		case "config-apply-profile":
			result, applyErr := runner.ApplyProfile(ctx, configPath, request.Revision, request.Payload, request.SourceDigest, request.OverlayDigest)
			response.Revision, response.Reloaded, err = result.Revision, result.Reloaded, applyErr
			response.Rollback = result.Rollback
		case "config-apply-device-policy":
			response.Revision, err = runner.ApplyDevicePolicy(ctx, configPath, request.Revision, request.Payload)
		case "config-apply-control":
			response.Revision, err = runner.ApplyControlConfig(ctx, configPath, request.Revision, request.Payload)
		case "config-apply-tailscale":
			result, applyErr := runner.ApplyTailscale(ctx, configPath, request.Revision, request.Payload)
			response.Revision, response.Reloaded, err = result.Revision, result.Reloaded, applyErr
			response.Rollback = result.Rollback
		case "config-forget-tailscale-identity":
			response.Revision, err = runner.ForgetTailscaleIdentity(ctx, configPath, request.Revision)
		}
	}
	response.OK = err == nil
	if err != nil {
		response.Error = err.Error()
		var reloadErr *gateway.ReloadError
		if errors.As(err, &reloadErr) {
			response.ReloadPhase = reloadErr.Phase
		}
	}
	_ = json.NewEncoder(conn).Encode(response)
}

// Progress frames are opt-in so old clients still receive exactly one final
// response. A disconnected/slow observer must not stall host-network cleanup.
func withHelperProgress(ctx context.Context, conn net.Conn) context.Context {
	var mu sync.Mutex
	watching := true
	deadline := time.Now().Add(helperConnectionTimeout)
	return gateway.WithProgress(ctx, func(progress gateway.Progress) {
		mu.Lock()
		defer mu.Unlock()
		if !watching {
			return
		}
		_ = conn.SetWriteDeadline(time.Now().Add(250 * time.Millisecond))
		if err := json.NewEncoder(conn).Encode(HelperResponse{Progress: &progress}); err != nil {
			watching = false
		}
		_ = conn.SetWriteDeadline(deadline)
	})
}

func retrySystemSleepRelease(ctx context.Context, manager *systemSleepLeaseManager, releaseErr error) {
	log.Printf("OpenSurge sleep prevention release pending; retrying in background: %v", releaseErr)
	go manager.retryRelease(ctx, time.Second)
}

func loadHelperConfig(action, configPath string) (config.Config, error) {
	if action == "lan-shortcut-hold" || action == "stop" || action == "config-apply-control" || action == "network-set-dhcp" || action == "dhcp-probe" {
		return config.LoadRecovery(configPath)
	}
	if action == "restart-mihomo" || action == "policy-workspace" || action == "policy-workspace-hold" || action == "custom-dns-preview" {
		return config.LoadRuntime(configPath)
	}
	return config.Load(configPath)
}

func reconcilePreparedPolicyEngine(allowedRoot string) error {
	path := filepath.Join(allowedRoot, "config.yaml")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := requireRootOwnedConfig(path); err != nil {
		return err
	}
	cfg, err := config.LoadRecovery(path)
	if err != nil {
		return err
	}
	if err := requireTrustedRuntime(cfg, allowedRoot); err != nil {
		return err
	}
	return mihomo.StopPrepared(cfg)
}

func helperActionAllowed(action string) bool {
	switch action {
	case "lan-shortcut-hold":
		return true
	case "start", "stop", "reload", "restart-mihomo", "network-set-manual", "network-set-dhcp", "dhcp-probe", "config-apply-profile", "config-apply-device-policy", "config-apply-control", "config-apply-tailscale", "config-forget-tailscale-identity", "sleep-prevention-hold", "policy-workspace", "policy-workspace-hold", "custom-dns-preview":
		return true
	default:
		return false
	}
}

func helperGatewayLifecycleAction(action string) bool {
	switch action {
	case "start", "stop", "reload", "restart-mihomo":
		return true
	default:
		return false
	}
}

func validateHelperNetworkTarget(ctx context.Context, cfg config.Config, service, interfaceName string) error {
	if strings.TrimSpace(interfaceName) == "" || interfaceName != cfg.Gateway.Interface {
		return fmt.Errorf("network interface does not match configured gateway interface")
	}
	actual, err := macosnetwork.ServiceInterface(ctx, service)
	if err != nil {
		return err
	}
	if actual != interfaceName {
		return fmt.Errorf("network service %q uses %s, not configured interface %s", service, actual, interfaceName)
	}
	return nil
}

func validateHelperDHCPProbe(cfg config.Config, interfaceName string) error {
	if strings.TrimSpace(interfaceName) == "" || interfaceName != cfg.Gateway.Interface {
		return fmt.Errorf("DHCP probe interface does not match configured gateway interface")
	}
	return nil
}

func validateHelperManualNetwork(ctx context.Context, cfg config.Config, manual macosnetwork.ManualConfig) error {
	if err := validateHelperNetworkTarget(ctx, cfg, manual.NetworkService, manual.Interface); err != nil {
		return err
	}
	if manual.IPv4 != cfg.Gateway.LANIP {
		return fmt.Errorf("manual IPv4 does not match configured gateway LAN IP")
	}
	return macosnetwork.ValidateManual(manual)
}

func requireRootOwnedConfig(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("config path is not a regular file")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 {
		return fmt.Errorf("helper config must be owned by root")
	}
	if info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("helper config must not be writable by group or other")
	}
	return nil
}

func requireTrustedRuntime(cfg config.Config, allowedRoot string) error {
	if err := requireTrustedDirectory(cfg.Runtime.Dir, allowedRoot); err != nil {
		return fmt.Errorf("runtime.dir: %w", err)
	}
	if err := requireTrustedOutputPath(cfg.Mihomo.Config, allowedRoot); err != nil {
		return fmt.Errorf("mihomo.config: %w", err)
	}
	return nil
}

func requireTrustedStartInputs(cfg config.Config, allowedRoot string) error {
	for name, path := range map[string]string{"mihomo.binary": cfg.Mihomo.Binary} {
		if err := requireTrustedFile(path, allowedRoot, true); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	if cfg.DHCP.Enabled {
		if err := requireTrustedFile(cfg.DHCP.Binary, allowedRoot, true); err != nil {
			return fmt.Errorf("dhcp.binary: %w", err)
		}
	}
	return requireTrustedProfileInputs(cfg, allowedRoot)
}

// Restart uses the rendered core config and its existing working directory.
// dnsmasq and the next device-policy draft are not inputs to this operation.
// Keep the profile and tsnet checks: the profile digest and working directory
// are still used by the gateway's applied-config restart contract.
func requireTrustedRestartInputs(cfg config.Config, allowedRoot string) error {
	if err := requireTrustedFile(cfg.Mihomo.Config, allowedRoot, false); err != nil {
		return fmt.Errorf("mihomo.config: %w", err)
	}
	restart := cfg
	restart.DHCP.Enabled = false
	restart.DevicePolicy.File = ""
	return requireTrustedStartInputs(restart, allowedRoot)
}

func requireTrustedProfileInputs(cfg config.Config, allowedRoot string) error {
	if cfg.Mihomo.Profile != "" {
		if err := requireTrustedFile(cfg.Mihomo.Profile, allowedRoot, false); err != nil {
			return fmt.Errorf("mihomo.profile: %w", err)
		}
	}
	if cfg.DevicePolicy.File != "" {
		if err := requireTrustedFile(cfg.DevicePolicy.File, allowedRoot, false); err != nil {
			return fmt.Errorf("device_policy.file: %w", err)
		}
	}
	if cfg.Tailscale.Enabled {
		if _, err := trustedPathWithinRoot(cfg.Tailscale.StateDir, allowedRoot); err != nil {
			return fmt.Errorf("tailscale.state_dir: %w", err)
		}
		if info, err := os.Stat(cfg.Tailscale.StateDir); err == nil {
			if !info.IsDir() {
				return fmt.Errorf("tailscale.state_dir: must be a directory")
			}
			if err := requireRootOwnedMode(info); err != nil {
				return fmt.Errorf("tailscale.state_dir: %w", err)
			}
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("tailscale.state_dir: %w", err)
		} else if err := requireTrustedDirectory(filepath.Dir(cfg.Tailscale.StateDir), allowedRoot); err != nil {
			return fmt.Errorf("tailscale.state_dir parent: %w", err)
		}
		if _, err := os.Stat(cfg.Tailscale.AuthKeyFile); err == nil {
			if err := requireTrustedFile(cfg.Tailscale.AuthKeyFile, allowedRoot, false); err != nil {
				return fmt.Errorf("tailscale.auth_key_file: %w", err)
			}
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("tailscale.auth_key_file: %w", err)
		}
	}
	return nil
}

// A prepared engine consumes the final proxy graph, but never starts DHCP or
// another gateway-facing service. Keep the trust boundary for the mihomo
// binary, profiles, policy documents and tsnet state without making an
// unrelated dnsmasq installation a prerequisite for the stopped policy page.
func requireTrustedPreparedInputs(cfg config.Config, allowedRoot string) error {
	prepared := cfg
	prepared.DHCP.Enabled = false
	return requireTrustedStartInputs(prepared, allowedRoot)
}

func requireTrustedDirectory(path, allowedRoot string) error {
	resolved, err := trustedResolvedPath(path, allowedRoot)
	if err != nil {
		return err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("must be a directory")
	}
	return requireRootOwnedMode(info)
}

func requireTrustedFile(path, allowedRoot string, executable bool) error {
	resolved, err := trustedResolvedPath(path, allowedRoot)
	if err != nil {
		return err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("must be a regular file")
	}
	if err := requireRootOwnedMode(info); err != nil {
		return err
	}
	if executable && info.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("must be executable")
	}
	return nil
}

func requireTrustedOutputPath(path, allowedRoot string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("must be absolute")
	}
	if _, err := trustedPathWithinRoot(path, allowedRoot); err != nil {
		return err
	}
	return requireTrustedDirectory(filepath.Dir(path), allowedRoot)
}

func trustedResolvedPath(path, allowedRoot string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("must be absolute")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	return trustedPathWithinRoot(resolved, allowedRoot)
}

func trustedPathWithinRoot(path, allowedRoot string) (string, error) {
	root, err := filepath.EvalSymlinks(allowedRoot)
	if err != nil {
		return "", err
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(root, absolute)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("path is outside allowed root")
	}
	return absolute, nil
}

func requireRootOwnedMode(info os.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 {
		return fmt.Errorf("must be owned by root")
	}
	if info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("must not be writable by group or other")
	}
	return nil
}

type limitedReader struct {
	r net.Conn
	n int64
}

func ioLimitReader(conn net.Conn, n int64) *limitedReader { return &limitedReader{r: conn, n: n} }

func (r *limitedReader) Read(p []byte) (int, error) {
	if r.n <= 0 {
		return 0, fmt.Errorf("helper request too large")
	}
	if int64(len(p)) > r.n {
		p = p[:r.n]
	}
	n, err := r.r.Read(p)
	r.n -= int64(n)
	return n, err
}
