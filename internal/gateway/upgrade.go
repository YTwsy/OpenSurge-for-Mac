package gateway

import (
	"context"
	"fmt"
	"strings"

	"open-mihomo-gateway/internal/config"
	"open-mihomo-gateway/internal/mihomo"
	"open-mihomo-gateway/internal/runtime"
)

// CheckUpgradeConfig runs while the installed GUI is still available. Repeat
// the same checks under the stop lock: a gateway may have started meanwhile.
func CheckUpgradeConfig(ctx context.Context, path string) error {
	return runUpgrade(ctx, path, false)
}

func StopForUpgradeConfig(ctx context.Context, path string) error {
	return runUpgrade(ctx, path, true)
}

func runUpgrade(ctx context.Context, path string, stop bool) error {
	return runConfigLifecycle(ctx, path, configLifecycleDeps{
		loadRuntime: config.LoadRecovery, loadLocked: config.LoadRecovery,
		runLocked: func(ctx context.Context, cfg config.Config) error {
			m := New(cfg)
			// Reject an unreadable prepared-engine journal before booting
			// out Control Service. Never infer ownership from a PID alone.
			if prepared, exists, err := mihomo.LoadPrepared(cfg); err != nil {
				return fmt.Errorf("cannot inspect prepared engine: %w", err)
			} else if exists {
				boot, err := runtime.CurrentBootSession()
				if err != nil {
					return err
				}
				owner := runtime.State{BootSessionID: prepared.BootSessionID, StartedAt: prepared.StartedAt}
				if owner.BelongsToBoot(boot) && (prepared.PID <= 0 || strings.TrimSpace(prepared.ProcessFingerprint) == "") {
					return fmt.Errorf("prepared engine lacks process identity; review the runtime before upgrading")
				}
			}
			if err := m.checkUpgrade(); err != nil {
				return err
			}
			if !stop {
				return nil
			}
			return m.stop(ctx, true)
		},
	})
}

func (m Manager) checkUpgrade() error {
	deps := m.gatewayDeps()
	state, exists, err := deps.loadState(m.paths.StateFile)
	if err != nil {
		return fmt.Errorf("cannot inspect installed runtime: %w", err)
	}
	if !exists {
		return nil
	}
	boot, err := currentBoot(deps)
	if err != nil {
		return fmt.Errorf("cannot identify current boot: %w", err)
	}
	if (strings.TrimSpace(state.BootSessionID) == "" || strings.TrimSpace(boot.ID) == "") && (state.StartedAt.IsZero() || boot.StartedAt.IsZero()) {
		return fmt.Errorf("gateway boot ownership is unknown; inspect installed runtime before upgrading")
	}
	if !state.BelongsToBoot(boot) {
		return nil
	}
	for _, p := range []struct {
		name        string
		pid         int
		fingerprint string
	}{
		{"dnsmasq", state.PIDDNSMasq, state.DNSMasqProcessFingerprint},
		{"mihomo", state.PIDMihomo, state.MihomoProcessFingerprint},
		{"IPv6 broker", state.PIDIPv6Packet, state.IPv6PacketFingerprint},
	} {
		if p.pid <= 0 {
			continue
		}
		// Legacy state cannot authorize unattended signals to an unidentified PID.
		if strings.TrimSpace(p.fingerprint) == "" {
			return fmt.Errorf("missing %s process identity; stop the gateway before upgrading", p.name)
		}
		if p.name != "dnsmasq" || (!m.cfg.DHCP.Enabled && m.cfg.Gateway.Mode != config.GatewayModeSameWiFiDHCP) {
			continue
		}
		alive, err := processMatches(deps, p.pid, p.fingerprint)
		if err != nil {
			return fmt.Errorf("cannot verify DHCP service: %w", err)
		}
		if alive {
			return fmt.Errorf("OpenSurge is still serving DHCP; stop the gateway in Network Settings before upgrading")
		}
	}
	return nil
}
