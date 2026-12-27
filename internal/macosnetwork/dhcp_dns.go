package macosnetwork

import (
	"context"
	"fmt"
	"net/netip"
	"slices"

	"open-mihomo-gateway/internal/config"
	"open-mihomo-gateway/internal/runtime"
)

// CaptureDHCPDNS runs in the Helper before networksetup can discard the
// automatic DNS lease. Never trust a resolver list supplied by a client.
func CaptureDHCPDNS(ctx context.Context, cfg config.Config, manual ManualConfig) error {
	paths := runtime.NewPaths(cfg)
	if !cfg.ManageSystemDNS() || cfg.Gateway.Mode != config.GatewayModeSameWiFiDHCP {
		return paths.SaveDHCPDNS(nil)
	}
	live, err := Discover(ctx, manual.NetworkService, manual.Interface)
	if err != nil {
		return err
	}
	if live.Router != manual.Router || live.SubnetMask != manual.SubnetMask || manual.Interface != cfg.Gateway.UpstreamInterface {
		return fmt.Errorf("network changed before setting manual IPv4")
	}
	dns, err := (SystemDNS{}).Prepare(ctx, manual.Interface)
	if err != nil {
		return err
	}
	if dns.NetworkService != manual.NetworkService || !slices.Equal(manual.DNS, dns.Servers) {
		return fmt.Errorf("network service or DNS settings changed since recovery preparation")
	}
	// The network can renew its DHCP lease between preflight and this
	// privileged operation. Do not remove DHCP if the sole upstream vanished.
	if live.IPv4Mode == IPv4ModeDHCP && manual.RequireOriginalDNS && !slices.ContainsFunc(dns.Resolvers, func(value string) bool {
		addr, err := netip.ParseAddr(value)
		return err == nil && cfg.UsableSystemDNSAddress(addr)
	}) {
		return fmt.Errorf("no usable original DNS remains for dns.nameserver, check Custom DNS before changing IPv4")
	}
	if len(dns.Servers) > 0 {
		return paths.SaveDHCPDNS(nil)
	}
	if live.IPv4Mode == IPv4ModeManual && live.IPv4 == manual.IPv4 {
		// Idempotent retry after networksetup changed IPv4 but the Helper
		// did not finish. The original automatic settings may already be gone.
		return nil
	}
	if live.IPv4Mode != IPv4ModeDHCP || len(dns.Resolvers) == 0 {
		return paths.SaveDHCPDNS(nil)
	}
	boot, err := runtime.CurrentBootSession()
	if err != nil {
		return err
	}
	if boot.ID == "" {
		return fmt.Errorf("cannot scope DHCP DNS snapshot to this boot")
	}
	return paths.SaveDHCPDNS(&runtime.DHCPDNS{
		BootID: boot.ID, ServiceID: dns.ServiceID, Interface: dns.Interface,
		IPv4: manual.IPv4, Router: manual.Router, SubnetMask: manual.SubnetMask,
		Resolvers: dns.Resolvers, Domains: dns.Domains,
	})
}

// RestoreDHCPResolvers supplies only the engine's upstreams. The empty
// Servers slice still means "automatic" for macOS recovery.
func RestoreDHCPResolvers(ctx context.Context, cfg config.Config, dns *runtime.SystemDNSSnapshot) error {
	if cfg.Gateway.Mode != config.GatewayModeSameWiFiDHCP || len(dns.Servers) > 0 {
		return nil
	}
	saved, err := runtime.NewPaths(cfg).LoadDHCPDNS()
	if err != nil || saved == nil {
		return err
	}
	if saved.ServiceID != dns.ServiceID || saved.Interface != dns.Interface || saved.IPv4 != cfg.Gateway.LANIP {
		return nil
	}
	boot, err := runtime.CurrentBootSession()
	if err != nil {
		return err
	}
	if saved.BootID == "" || saved.BootID != boot.ID {
		return nil
	}
	live, err := Discover(ctx, dns.NetworkService, dns.Interface)
	if err != nil {
		return err
	}
	if live.IPv4Mode == IPv4ModeManual && live.IPv4 == saved.IPv4 && live.SubnetMask == saved.SubnetMask && live.Router == saved.Router {
		dns.Resolvers = slices.Clone(saved.Resolvers)
		dns.Domains = slices.Clone(saved.Domains)
	}
	return nil
}
