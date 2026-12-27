package controlapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"open-mihomo-gateway/internal/config"
	"open-mihomo-gateway/internal/device"
	"open-mihomo-gateway/internal/gateway"
	"open-mihomo-gateway/internal/lan"
	"open-mihomo-gateway/internal/mihomo"
	"open-mihomo-gateway/internal/runtime"
)

type profileApplyDeps struct {
	geteuid     func() int
	validate    func(config.Config) error
	stateExists func(config.Config) (bool, error)
	reload      func(context.Context, config.Config) error
	start       func(context.Context, config.Config) error
	status      func(context.Context, config.Config) (gateway.Status, error)
}

func defaultLockedProfileApplyDeps() profileApplyDeps {
	return profileApplyDeps{
		geteuid: os.Geteuid,
		validate: func(cfg config.Config) error {
			if err := config.PrepareDevicePolicy(&cfg); err != nil {
				return err
			}
			temp, err := os.MkdirTemp(cfg.Runtime.Dir, ".profile-validation-*")
			if err != nil {
				return err
			}
			defer os.RemoveAll(temp)
			validation := gateway.WithDNSPreview(context.Background(), cfg)
			validation.Runtime.Dir = temp
			validation.Mihomo.Config = filepath.Join(temp, "mihomo.yaml")
			return mihomo.New(validation, runtime.NewPaths(validation)).ValidateConfig()
		},
		stateExists: func(cfg config.Config) (bool, error) {
			_, exists, err := runtime.LoadState(runtime.NewPaths(cfg).StateFile)
			return exists, err
		},
		reload: func(ctx context.Context, cfg config.Config) error { return gateway.New(cfg).ReloadLocked(ctx) },
		start:  func(ctx context.Context, cfg config.Config) error { return gateway.New(cfg).StartLocked(ctx) },
		status: func(ctx context.Context, cfg config.Config) (gateway.Status, error) {
			return gateway.New(cfg).Status(ctx)
		},
	}
}

func (DirectRunner) ApplyProfile(ctx context.Context, configPath, revision string, payload []byte, sourceDigest, overlayDigest string) (ProfileApplyResult, error) {
	if os.Geteuid() != 0 {
		return ProfileApplyResult{}, fmt.Errorf("privileged helper is required")
	}
	var result ProfileApplyResult
	err := withConfigurationLifecycleLock(configPath, func() error {
		var err error
		result, err = applyProfile(ctx, configPath, revision, payload, sourceDigest, overlayDigest, defaultLockedProfileApplyDeps())
		return err
	})
	return result, err
}

func applyProfile(ctx context.Context, configPath, revision string, payload []byte, sourceDigest, overlayDigest string, deps profileApplyDeps) (ProfileApplyResult, error) {
	gateway.ReportProgress(ctx, "preparing_config")
	if deps.geteuid() != 0 {
		return ProfileApplyResult{}, fmt.Errorf("privileged helper is required")
	}
	if len(payload) == 0 || len(payload) > maxSourceSize {
		return ProfileApplyResult{}, fmt.Errorf("profile payload must be between 1 byte and 10 MiB")
	}
	if revision == "" || revision != fileDigest(configPath) {
		return ProfileApplyResult{}, fmt.Errorf("config revision conflict")
	}
	if !validProfileCompositionDigest(sourceDigest) {
		return ProfileApplyResult{}, fmt.Errorf("source digest must be a lowercase SHA-256 digest")
	}
	if overlayDigest != "" && !validProfileCompositionDigest(overlayDigest) {
		return ProfileApplyResult{}, fmt.Errorf("overlay digest must be a lowercase SHA-256 digest")
	}
	if _, err := inspectSource(payload, "mihomo_profile"); err != nil {
		return ProfileApplyResult{}, err
	}
	original, err := os.ReadFile(configPath)
	if err != nil {
		return ProfileApplyResult{}, err
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return ProfileApplyResult{}, err
	}
	previousCfg := cfg
	wasRunning, err := deps.stateExists(cfg)
	if err != nil {
		return ProfileApplyResult{}, err
	}
	digest := sha256.Sum256(payload)
	profilePath := filepath.Join(filepath.Dir(configPath), "data", "imported-profile-"+hex.EncodeToString(digest[:8])+".yaml")
	_, statErr := os.Stat(profilePath)
	profileExisted := statErr == nil
	if statErr != nil && !os.IsNotExist(statErr) {
		return ProfileApplyResult{}, statErr
	}
	if err := writeAtomic(profilePath, payload, 0o640); err != nil {
		return ProfileApplyResult{}, err
	}
	cleanupProfile := func() {
		if !profileExisted {
			_ = os.Remove(profilePath)
		}
	}
	cfg.Mihomo.ProfileMode = config.MihomoProfileModeImported
	cfg.Mihomo.Profile = profilePath
	cfg.Mihomo.ProfileSourceDigest = sourceDigest
	cfg.Mihomo.ProfileOverlayDigest = overlayDigest
	customDNS, err := mihomo.CustomDNSFromProfile(payload)
	if err != nil {
		cleanupProfile()
		return ProfileApplyResult{}, err
	}
	cfg.Mihomo.ProfileCustomDNSDigest = mihomo.CustomDNSDigest(customDNS)
	if err := mihomo.ValidateCustomDNSCandidate(cfg, payload); err != nil {
		cleanupProfile()
		return ProfileApplyResult{}, err
	}
	gateway.ReportProgress(ctx, "validating_config")
	if err := deps.validate(cfg); err != nil {
		cleanupProfile()
		return ProfileApplyResult{}, err
	}
	gateway.ReportProgress(ctx, "saving_config")
	if err := writeAtomic(configPath, []byte(config.Render(cfg)), 0o640); err != nil {
		cleanupProfile()
		return ProfileApplyResult{}, err
	}
	result := ProfileApplyResult{Revision: fileDigest(configPath)}
	if !wasRunning {
		return result, nil
	}
	if err := deps.reload(ctx, cfg); err != nil {
		gateway.ReportProgress(ctx, "restoring_config")
		rollbackErr := writeAtomic(configPath, original, 0o640)
		rollback, restartErr := restorePreviousGateway(ctx, previousCfg, rollbackErr == nil, err, deps)
		if rollback.PreviousGatewayReady || (rollback.ConfigRestored && rollback.GatewayState == "stopped") {
			cleanupProfile()
		}
		return ProfileApplyResult{Rollback: rollback}, profileApplyRollbackError(err, rollbackErr, restartErr, rollback)
	}
	result.Reloaded = true
	return result, nil
}

func (DirectRunner) ApplyTailscale(ctx context.Context, configPath, revision string, payload []byte) (ProfileApplyResult, error) {
	if os.Geteuid() != 0 {
		return ProfileApplyResult{}, fmt.Errorf("privileged helper is required")
	}
	var result ProfileApplyResult
	err := withConfigurationLifecycleLock(configPath, func() error {
		var err error
		result, err = applyTailscale(ctx, configPath, revision, payload, defaultLockedProfileApplyDeps())
		return err
	})
	return result, err
}

func applyTailscale(ctx context.Context, configPath, revision string, payload []byte, deps profileApplyDeps) (ProfileApplyResult, error) {
	gateway.ReportProgress(ctx, "preparing_config")
	if deps.geteuid() != 0 {
		return ProfileApplyResult{}, fmt.Errorf("privileged helper is required")
	}
	if len(payload) == 0 || len(payload) > 256<<10 {
		return ProfileApplyResult{}, fmt.Errorf("tailscale payload must be between 1 byte and 256 KiB")
	}
	if revision == "" || revision != fileDigest(configPath) {
		return ProfileApplyResult{}, fmt.Errorf("config revision conflict")
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	var input TailscaleUpdateRequest
	if err := decoder.Decode(&input); err != nil {
		return ProfileApplyResult{}, err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		if err == nil {
			return ProfileApplyResult{}, fmt.Errorf("expected one JSON document")
		}
		return ProfileApplyResult{}, err
	}
	if err := normalizeTailscaleUpdate(&input); err != nil {
		return ProfileApplyResult{}, err
	}
	original, err := os.ReadFile(configPath)
	if err != nil {
		return ProfileApplyResult{}, err
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return ProfileApplyResult{}, err
	}
	previousCfg := cfg
	wasRunning, err := deps.stateExists(cfg)
	if err != nil {
		return ProfileApplyResult{}, err
	}
	authKeyPath, stateDir := tailscaleManagedPaths(configPath)
	authSnapshot, err := snapshotFile(authKeyPath)
	if err != nil {
		return ProfileApplyResult{}, err
	}
	if input.AuthKey != "" {
		if err := writeAtomic(authKeyPath, []byte(input.AuthKey+"\n"), 0o600); err != nil {
			return ProfileApplyResult{}, err
		}
	}
	cfg.Tailscale = config.TailscaleConfig{
		Enabled:                input.Enabled,
		DisplayName:            input.DisplayName,
		Hostname:               input.Hostname,
		ControlURL:             input.ControlURL,
		AuthKeyFile:            authKeyPath,
		StateDir:               stateDir,
		AcceptRoutes:           input.AcceptRoutes,
		MagicDNSSuffixes:       append([]string(nil), input.MagicDNSSuffixes...),
		PeerCIDRs:              append([]string(nil), input.PeerCIDRs...),
		SubnetRoutes:           append([]string(nil), input.SubnetRoutes...),
		AllowMac:               input.AllowMac,
		AllowAllDevices:        input.AllowAllDevices,
		AllowedDevices:         append([]string(nil), input.AllowedDevices...),
		ExitNode:               input.ExitNode,
		ExitNodeAllowLANAccess: input.ExitNodeAllowLANAccess,
	}
	rollbackKey := func() { _ = restoreFile(authKeyPath, authSnapshot) }
	if input.Enabled && input.AuthKey == "" {
		if _, err := os.Stat(authKeyPath); os.IsNotExist(err) && !tailscaleLocalIdentityPresent(stateDir) {
			return ProfileApplyResult{}, fmt.Errorf("an auth key is required before the first Tailscale connection")
		}
	}
	if err := config.Validate(cfg); err != nil {
		rollbackKey()
		return ProfileApplyResult{}, err
	}
	gateway.ReportProgress(ctx, "validating_config")
	if err := deps.validate(cfg); err != nil {
		rollbackKey()
		return ProfileApplyResult{}, err
	}
	gateway.ReportProgress(ctx, "saving_config")
	if err := writeAtomic(configPath, []byte(config.Render(cfg)), 0o640); err != nil {
		rollbackKey()
		return ProfileApplyResult{}, err
	}
	result := ProfileApplyResult{Revision: fileDigest(configPath)}
	if !wasRunning {
		return result, nil
	}
	if err := deps.reload(ctx, cfg); err != nil {
		gateway.ReportProgress(ctx, "restoring_config")
		rollbackErr := writeAtomic(configPath, original, 0o640)
		rollbackErr = errors.Join(rollbackErr, restoreFile(authKeyPath, authSnapshot))
		rollback, restartErr := restorePreviousGateway(ctx, previousCfg, rollbackErr == nil, err, deps)
		return ProfileApplyResult{Rollback: rollback}, configurationApplyRollbackError("Tailscale", "config and auth key", err, rollbackErr, restartErr, rollback)
	}
	result.Reloaded = true
	return result, nil
}

func normalizeTailscaleUpdate(input *TailscaleUpdateRequest) error {
	input.DisplayName = strings.TrimSpace(input.DisplayName)
	if input.DisplayName == "" {
		input.DisplayName = "Tailnet"
	}
	input.Hostname = strings.ToLower(strings.TrimSpace(input.Hostname))
	if input.Hostname == "" {
		input.Hostname = "opensurge-mac"
	}
	input.ControlURL = strings.TrimRight(strings.TrimSpace(input.ControlURL), "/")
	if input.ControlURL == "" {
		input.ControlURL = "https://controlplane.tailscale.com"
	}
	input.AuthKey = strings.TrimSpace(input.AuthKey)
	if strings.ContainsAny(input.AuthKey, " \t\r\n") {
		return fmt.Errorf("tailscale auth key must not contain whitespace")
	}
	input.MagicDNSSuffixes = normalizeStringList(input.MagicDNSSuffixes, func(value string) string {
		return strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(value)), "*."), ".")
	})
	var err error
	if input.PeerCIDRs, err = normalizeCIDRs(input.PeerCIDRs); err != nil {
		return fmt.Errorf("tailscale peer targets: %w", err)
	}
	if input.SubnetRoutes, err = normalizeCIDRs(input.SubnetRoutes); err != nil {
		return fmt.Errorf("tailscale subnet routes: %w", err)
	}
	input.AllowedDevices = normalizeStringList(input.AllowedDevices, strings.TrimSpace)
	if input.AllowAllDevices {
		input.AllowedDevices = nil
	}
	if len(input.SubnetRoutes) > 0 {
		input.AcceptRoutes = true
	}
	input.ExitNode = strings.TrimSpace(input.ExitNode)
	if input.ExitNode == "" {
		input.ExitNodeAllowLANAccess = false
	}
	return nil
}

func normalizeCIDRs(values []string) ([]string, error) {
	return normalizeStringListWithError(values, func(value string) (string, error) {
		value = strings.TrimSpace(value)
		if address, err := netip.ParseAddr(value); err == nil {
			return netip.PrefixFrom(address, address.BitLen()).String(), nil
		}
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			return "", fmt.Errorf("%q is not an IP address or CIDR", value)
		}
		return prefix.Masked().String(), nil
	})
}

func normalizeStringList(values []string, normalize func(string) string) []string {
	out, _ := normalizeStringListWithError(values, func(value string) (string, error) { return normalize(value), nil })
	return out
}

func normalizeStringListWithError(values []string, normalize func(string) (string, error)) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		normalized, err := normalize(value)
		if err != nil {
			return nil, err
		}
		if normalized == "" || seen[normalized] {
			continue
		}
		seen[normalized] = true
		out = append(out, normalized)
	}
	return out, nil
}

func tailscaleManagedPaths(configPath string) (string, string) {
	dataDir := filepath.Join(filepath.Dir(configPath), "data")
	return filepath.Join(dataDir, "tailscale-auth-key"), filepath.Join(dataDir, "tailscale")
}

func tailscaleLocalIdentityPresent(stateDir string) bool {
	entries, err := os.ReadDir(stateDir)
	return err == nil && len(entries) > 0
}

type fileSnapshot struct {
	exists bool
	data   []byte
	mode   os.FileMode
}

func snapshotFile(path string) (fileSnapshot, error) {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return fileSnapshot{}, nil
	}
	if err != nil {
		return fileSnapshot{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fileSnapshot{}, err
	}
	return fileSnapshot{exists: true, data: data, mode: info.Mode().Perm()}, nil
}

func restoreFile(path string, snapshot fileSnapshot) error {
	if !snapshot.exists {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return writeAtomic(path, snapshot.data, snapshot.mode)
}

func configurationApplyRollbackError(kind, restored string, reloadErr, rollbackErr, restartErr error, rollback *ConfigurationRollback) error {
	message := ""
	if rollbackErr != nil {
		message += fmt.Sprintf("; restore previous config failed: %v", rollbackErr)
	} else {
		message += "; previous " + restored + " restored"
	}
	if restartErr != nil {
		message += fmt.Sprintf("; restart previous gateway failed: %v", restartErr)
	} else if rollback.PreviousGatewayReady {
		message += "; previous running gateway preserved or restored"
	} else {
		message += "; gateway recovery requires attention: " + rollback.GatewayState
	}
	return fmt.Errorf("apply %s reload failed: %w%s", kind, reloadErr, message)
}

func (DirectRunner) ForgetTailscaleIdentity(_ context.Context, configPath, revision string) (string, error) {
	if os.Geteuid() != 0 {
		return "", fmt.Errorf("privileged helper is required")
	}
	var result string
	err := withConfigurationLifecycleLock(configPath, func() error {
		var err error
		result, err = forgetTailscaleIdentity(configPath, revision, forgetTailscaleDeps{
			geteuid: os.Geteuid,
			stateExists: func(cfg config.Config) (bool, error) {
				_, exists, err := runtime.LoadState(runtime.NewPaths(cfg).StateFile)
				return exists, err
			},
			removeAll: os.RemoveAll,
		})
		return err
	})
	return result, err
}

type forgetTailscaleDeps struct {
	geteuid     func() int
	stateExists func(config.Config) (bool, error)
	removeAll   func(string) error
}

func forgetTailscaleIdentity(configPath, revision string, deps forgetTailscaleDeps) (string, error) {
	if deps.geteuid() != 0 {
		return "", fmt.Errorf("privileged helper is required")
	}
	if revision == "" || revision != fileDigest(configPath) {
		return "", fmt.Errorf("config revision conflict")
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return "", err
	}
	if cfg.Tailscale.Enabled {
		return "", fmt.Errorf("disable Tailscale before forgetting its local identity")
	}
	if running, err := deps.stateExists(cfg); err != nil {
		return "", err
	} else if running {
		return "", fmt.Errorf("gateway must be stopped before forgetting the Tailscale identity")
	}
	_, expectedStateDir := tailscaleManagedPaths(configPath)
	if filepath.Clean(cfg.Tailscale.StateDir) != filepath.Clean(expectedStateDir) {
		return "", fmt.Errorf("tailscale.state_dir is not managed by OpenSurge")
	}
	if err := deps.removeAll(expectedStateDir); err != nil {
		return "", err
	}
	return fileDigest(configPath), nil
}

func validProfileCompositionDigest(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil && strings.ToLower(value) == value
}

func profileApplyRollbackError(reloadErr, rollbackErr, restartErr error, rollback *ConfigurationRollback) error {
	return configurationApplyRollbackError("profile", "config", reloadErr, rollbackErr, restartErr, rollback)
}

func (DirectRunner) ApplyDevicePolicy(ctx context.Context, configPath, revision string, payload []byte) (string, error) {
	if os.Geteuid() != 0 {
		return "", fmt.Errorf("privileged helper is required")
	}
	var result string
	err := withConfigurationLifecycleLock(configPath, func() error {
		var err error
		result, err = applyDevicePolicy(ctx, configPath, revision, payload)
		return err
	})
	return result, err
}

func applyDevicePolicy(ctx context.Context, configPath, revision string, payload []byte) (string, error) {
	gateway.ReportProgress(ctx, "validating_device_policy")
	if os.Geteuid() != 0 {
		return "", fmt.Errorf("privileged helper is required")
	}
	if len(payload) == 0 || len(payload) > maxSourceSize {
		return "", fmt.Errorf("device policy payload must be between 1 byte and 10 MiB")
	}
	cfg, err := config.LoadRuntime(configPath)
	if err != nil {
		return "", err
	}
	if cfg.DevicePolicy.File == "" {
		return "", fmt.Errorf("device_policy.file is not configured")
	}
	current, err := device.LoadPolicyBundle(cfg.DevicePolicy.File)
	if err != nil {
		return "", err
	}
	if revision == "" || revision != current.Digest {
		return "", fmt.Errorf("device policy revision conflict")
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	var policy device.PolicySet
	if err := decoder.Decode(&policy); err != nil {
		return "", err
	}
	if err := config.ValidateDevicePolicyCandidate(cfg, policy); err != nil {
		return "", err
	}
	scope, err := cfg.LANScope()
	if err != nil {
		return "", err
	}
	bundle, err := device.CompilePolicyBundleForLAN(policy, scope, cfg.Gateway.Mode == config.GatewayModeSameLAN)
	if err != nil {
		return "", err
	}
	formatted, err := json.MarshalIndent(policy, "", "  ")
	if err != nil {
		return "", err
	}
	temp, err := os.MkdirTemp(cfg.Runtime.Dir, ".device-policy-validation-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(temp)
	validationPolicy := filepath.Join(temp, "device-policy.json")
	if err := os.WriteFile(validationPolicy, append(formatted, '\n'), 0o640); err != nil {
		return "", err
	}
	validation := gateway.WithDNSPreview(ctx, cfg)
	validation.DevicePolicy.File = validationPolicy
	validation.DevicePolicy.Bundle = &bundle
	if err := config.PrepareDevicePolicy(&validation); err != nil {
		return "", err
	}
	validation.Runtime.Dir = temp
	validation.Mihomo.Config = filepath.Join(temp, "mihomo.yaml")
	gateway.ReportProgress(ctx, "validating_config")
	if err := mihomo.New(validation, runtime.NewPaths(validation)).ValidateConfig(); err != nil {
		return "", err
	}
	gateway.ReportProgress(ctx, "saving_config")
	if err := writeAtomic(cfg.DevicePolicy.File, append(formatted, '\n'), 0o640); err != nil {
		return "", err
	}
	return bundle.Digest, nil
}

func (DirectRunner) ApplyControlConfig(_ context.Context, configPath, revision string, payload []byte) (string, error) {
	if os.Geteuid() != 0 {
		return "", fmt.Errorf("privileged helper is required")
	}
	var result string
	// This only saves topology settings. It neither starts a core nor moves
	// its runtime/profile/cache paths, so a damaged prepared journal must not
	// prevent repairing the desired configuration. The next start still has
	// to release the prepared engine before using its resources.
	err := withConfigurationLock(configPath, false, func() error {
		var err error
		result, err = applyControlConfig(configPath, revision, payload)
		return err
	})
	return result, err
}

func withConfigurationLifecycleLock(configPath string, run func() error) error {
	return withConfigurationLock(configPath, true, run)
}

func withConfigurationLock(configPath string, releasePrepared bool, run func() error) error {
	lockConfig, err := config.LoadRecovery(configPath)
	if err != nil {
		return err
	}
	return runtime.WithLifecycleLock(lockConfig, func() error {
		current, err := config.LoadRecovery(configPath)
		if err != nil {
			return err
		}
		if filepath.Clean(current.Runtime.Dir) != filepath.Clean(lockConfig.Runtime.Dir) {
			return fmt.Errorf("runtime.dir changed while configuration update was waiting; retry the update")
		}
		if releasePrepared {
			if err := mihomo.StopPreparedLocked(current); err != nil {
				return fmt.Errorf("release prepared engine before configuration update: %w", err)
			}
		}
		return run()
	})
}

func applyControlConfig(configPath, revision string, payload []byte) (string, error) {
	if revision == "" || revision != fileDigest(configPath) {
		return "", fmt.Errorf("config revision conflict")
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	var input ControlConfig
	if err := decoder.Decode(&input); err != nil {
		return "", err
	}
	cfg, err := config.LoadRecovery(configPath)
	if err != nil {
		return "", err
	}
	paths := runtime.NewPaths(cfg)
	if _, exists, err := runtime.LoadState(paths.StateFile); err != nil {
		return "", err
	} else if exists {
		return "", fmt.Errorf("gateway must be stopped before editing network configuration")
	}
	cfg.Gateway.Mode = input.Gateway.Mode
	cfg.Gateway.Interface = input.Gateway.Interface
	cfg.Gateway.LANIP = input.Gateway.LANIP
	// Clients predating gateway.lan_prefix_len omit the field; the zero value
	// keeps their historical /24 behavior instead of failing the save.
	cfg.Gateway.LANPrefixLen = lan.PrefixLenOrDefault(input.Gateway.LANPrefixLen)
	cfg.Gateway.UpstreamInterface = input.Gateway.UpstreamInterface
	cfg.DHCP.Enabled = input.DHCP.Enabled
	cfg.DHCP.RangeStart = input.DHCP.RangeStart
	cfg.DHCP.RangeEnd = input.DHCP.RangeEnd
	cfg.DHCP.LeaseTime = input.DHCP.LeaseTime
	cfg.DHCP.Domain = input.DHCP.Domain
	cfg.DHCP.BypassGateway = input.DHCP.BypassGateway
	cfg.DHCP.BypassDNS = append([]string(nil), input.DHCP.BypassDNS...)
	cfg.DNS.Listen = input.DNS.Listen
	cfg.DNS.Upstream = input.DNS.Upstream
	cfg.DNS.IPv6 = input.DNS.IPv6
	if input.Mihomo.StoreFakeIP != nil {
		cfg.Mihomo.StoreFakeIP = *input.Mihomo.StoreFakeIP
	}
	if input.Mihomo.SnifferEnabled != nil {
		cfg.Mihomo.SnifferEnabled = *input.Mihomo.SnifferEnabled
	}
	cfg.Transparent.Mode = input.Transparent.Mode
	if stack := input.Transparent.TUNStack; stack != nil {
		// Reject invalid writes even when transparent mode is currently off.
		if !config.ValidTUNStack(*stack) {
			return "", fmt.Errorf("transparent.tun_stack must be system, gvisor, or mixed")
		}
		cfg.Transparent.TUNStack = *stack
	}
	cfg.Transparent.TUNStrictRoute = input.Transparent.StrictRoute
	if input.Transparent.MacTUNIPv6 != nil {
		cfg.Transparent.MacTUNIPv6 = *input.Transparent.MacTUNIPv6
	}
	cfg.Transparent.TUNIPv6 = input.Transparent.TUNIPv6
	cfg.Transparent.IPv6SharedL2Ready = input.Transparent.IPv6SharedL2Ready
	if cfg.Transparent.TUNIPv6 == "" {
		// Schema v1 clients predating the IPv6 control omit this field. Treat
		// omission as the fail-safe default instead of making an otherwise valid
		// legacy save fail validation.
		cfg.Transparent.TUNIPv6 = config.TUNIPv6Off
	}
	cfg.LocalSystemProxy.Enabled = input.LocalSystemProxy.Enabled
	if input.LocalSystemDNS != nil {
		cfg.LocalSystemDNS.Enabled = input.LocalSystemDNS.Enabled
	}
	cfg.DevicePolicy.ProtectedIPv4 = append([]string(nil), input.DevicePolicy.ProtectedIPv4...)
	createdPolicy := ""
	// Device policy is always enabled by the control plane. Ignore the legacy
	// enabled flag, and preserve any policy left behind by an older client.
	if cfg.DevicePolicy.File == "" {
		policyPath := filepath.Join(filepath.Dir(configPath), "data", "device-policy.json")
		created, err := device.CreateEmptyPolicyFile(policyPath)
		if err != nil {
			return "", err
		}
		if created {
			createdPolicy = policyPath
		}
		cfg.DevicePolicy.File = policyPath
	}
	cfg.DevicePolicy.Bundle = nil
	if err := config.Validate(cfg); err != nil {
		if createdPolicy != "" {
			_ = os.Remove(createdPolicy)
		}
		return "", err
	}
	if err := writeAtomic(configPath, []byte(config.Render(cfg)), 0o640); err != nil {
		if createdPolicy != "" {
			_ = os.Remove(createdPolicy)
		}
		return "", err
	}
	return fileDigest(configPath), nil
}
