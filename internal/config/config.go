package config

import (
	"fmt"
	"net"
	"net/netip"
	"path/filepath"

	"open-mihomo-gateway/internal/device"
	"open-mihomo-gateway/internal/lan"
)

type Config struct {
	Gateway          GatewayConfig
	DHCP             DHCPConfig
	DevicePolicy     DevicePolicyConfig
	DNS              DNSConfig
	Mihomo           MihomoConfig
	Tailscale        TailscaleConfig
	PF               PFConfig
	Transparent      TransparentConfig
	LocalSystemProxy LocalSystemProxyConfig
	LocalSystemDNS   LocalSystemDNSConfig
	UpstreamProxy    UpstreamProxyConfig
	Runtime          RuntimeConfig
}

// DevicePolicyConfig points at the optional JSON control-plane file that
// defines DHCP reservations and per-device mihomo policy overlays.
type DevicePolicyConfig struct {
	File          string
	ProtectedIPv4 []string
	Bundle        *device.PolicyBundle
	// SelectionCachePath stays bound to the original core work directory when
	// a candidate is rendered in a temporary validation directory. Not persisted.
	SelectionCachePath string
}

type GatewayConfig struct {
	Mode      string
	Interface string
	LANIP     string
	// LANPrefixLen is the real subnet prefix of the downstream LAN. Zero means
	// the historical /24 assumption, so configs written before this field
	// existed keep behaving the same way.
	LANPrefixLen      int
	UpstreamInterface string
}

type DHCPConfig struct {
	Binary        string
	Enabled       bool
	RangeStart    string
	RangeEnd      string
	LeaseTime     string
	Domain        string
	BypassGateway string
	BypassDNS     []string
}

type DNSConfig struct {
	Listen   string
	Port     int
	Upstream string
	IPv6     bool
}

type MihomoConfig struct {
	Binary                 string
	Config                 string
	ProfileMode            string
	Profile                string
	ProfileSourceDigest    string
	ProfileOverlayDigest   string
	ProfileCustomDNSDigest string
	StoreFakeIP            bool
	SnifferEnabled         bool
	MixedPort              int
	RedirPort              int
	APIAddr                string
	Secret                 string
}

// TailscaleConfig describes the single OpenSurge-managed Tailscale outbound.
// The auth key is deliberately stored in a separate root-owned file so API
// responses and the ordinary gateway configuration never disclose it.
type TailscaleConfig struct {
	Enabled                bool
	DisplayName            string
	Hostname               string
	ControlURL             string
	AuthKeyFile            string
	StateDir               string
	AcceptRoutes           bool
	MagicDNSSuffixes       []string
	PeerCIDRs              []string
	SubnetRoutes           []string
	AllowMac               bool
	AllowAllDevices        bool
	AllowedDevices         []string
	ExitNode               string
	ExitNodeAllowLANAccess bool
}

const (
	TailscaleProxyName     = "open-surge/tailscale"
	TailscaleExitGroupName = "open-surge/tailscale-exit"
)

type PFConfig struct {
	AnchorName    string
	RedirectTCPTo int
}

const (
	GatewayModeIsolatedLAN  = "isolated_lan"
	GatewayModeSameLAN      = "same_lan"
	GatewayModeSameWiFiDHCP = "same_wifi_dhcp"
)

const (
	TransparentModeOff = "off"
	TransparentModeTUN = "tun"
)

const (
	TUNIPv6Off    = "off"
	TUNIPv6Auto   = "auto"
	TUNIPv6Always = "always"
)

// The three IPv6 ranges are deliberately disjoint. Downstream clients use the
// LAN /64, fake-IP answers use another /64 so clients do not attempt on-link
// neighbour discovery for synthetic destinations, and the host TUN keeps its
// own tiny point-to-point range.
const (
	MihomoFakeIPv6Range        = "fdfe:dcba:9876::/64"
	MihomoTUNIPv6              = "fdfe:dcba:9877::1/126"
	DownstreamIPv6Prefix       = "fdfe:dcba:9878::/64"
	DownstreamIPv6Gateway      = "fdfe:dcba:9878::1"
	IPv6PacketListenerName     = "opensurge-ipv6"
	IPv6PacketBrokerSubcommand = "ipv6-packet"
)

// MihomoDNSUpstream is the dnsmasq upstream that preserves mihomo fake-IP and
// TUN DNS semantics. An explicit public resolver remains supported for
// diagnostics, but TUN dns-hijack means it is not a guaranteed bypass path.
const MihomoDNSUpstream = "127.0.0.1#1053"

const (
	MihomoProfileModeManaged  = "managed"
	MihomoProfileModeImported = "imported"
)

type TransparentConfig struct {
	Mode                   string
	TUNDevice              string
	TUNStack               string
	TUNAutoRoute           bool
	TUNAutoDetectInterface bool
	TUNStrictRoute         bool
	MacTUNIPv6             bool // Host TUN only; independent of DNS and downstream IPv6.
	TUNIPv6                string
	IPv6SharedL2Ready      bool
	IPv6PacketBrokerBinary string
	IPv6PacketMTU          int
}

// LocalSystemProxyConfig enables an opt-in compatibility layer for local Mac
// applications that honor the macOS HTTP/HTTPS proxy settings. The endpoint
// is derived from Mihomo.MixedPort and is not independently configurable.
type LocalSystemProxyConfig struct {
	Enabled bool
}

// LocalSystemDNS coordinates the upstream macOS service only while automatic
// TUN routing is active. SnapshotCaptured distinguishes a completed capture
// with no usable resolvers from a preview. Only Enabled is persisted in desired config.
type LocalSystemDNSConfig struct {
	Enabled          bool
	SnapshotCaptured bool
	Resolvers        []string
	Domains          []string
	// Only previews may request a live snapshot, and only when rendering
	// requires one. Real startup always supplies its own captured values.
	PreviewSnapshot func() (resolvers, domains []string, err error) `json:"-" yaml:"-"`
}

const LocalSystemDNSServer = "114.114.114.114"

// UsableSystemDNSAddress excludes the gateway's own listeners, capture
// addresses and fake ranges both at lease capture and at final rendering.
func (cfg Config) UsableSystemDNSAddress(addr netip.Addr) bool {
	addr = addr.Unmap().WithZone("")
	return (addr.IsGlobalUnicast() || addr.IsLinkLocalUnicast()) && !addr.IsLoopback() &&
		addr.String() != LocalSystemDNSServer && addr.String() != cfg.DNS.Listen &&
		addr.String() != cfg.Gateway.LANIP && addr.String() != DownstreamIPv6Gateway &&
		!netip.MustParsePrefix("198.18.0.0/16").Contains(addr) &&
		!netip.MustParsePrefix(MihomoFakeIPv6Range).Contains(addr)
}

func (c Config) ManageSystemDNS() bool {
	return c.LocalSystemDNS.Enabled && c.Transparent.TUNEnabled() && c.Transparent.TUNAutoRoute
}

func (c TransparentConfig) TUNEnabled() bool {
	return c.Mode == TransparentModeTUN
}

func (c TransparentConfig) MacTUNIPv6Enabled() bool {
	return c.TUNEnabled() && c.MacTUNIPv6
}

func (c TransparentConfig) IPv6Requested() bool {
	return c.TUNIPv6 != TUNIPv6Off
}

func (c GatewayConfig) SameLAN() bool {
	return c.Mode == GatewayModeSameLAN || c.Mode == GatewayModeSameWiFiDHCP
}

type UpstreamProxyConfig struct {
	Enabled     bool
	Name        string
	Type        string
	Server      string
	Port        int
	Username    string
	Password    string
	MatchDomain string
}

type RuntimeConfig struct {
	Dir string
}

func Default() Config {
	return Config{
		Gateway: GatewayConfig{
			Mode:              GatewayModeIsolatedLAN,
			Interface:         "en0",
			LANIP:             "192.168.50.1",
			LANPrefixLen:      lan.DefaultPrefixLen,
			UpstreamInterface: "en0",
		},
		DHCP: DHCPConfig{
			Binary:     "dnsmasq",
			Enabled:    true,
			RangeStart: "192.168.50.100",
			RangeEnd:   "192.168.50.200",
			LeaseTime:  "12h",
			Domain:     "lan",
			BypassDNS:  []string{},
		},
		DevicePolicy: DevicePolicyConfig{},
		DNS: DNSConfig{
			Listen:   "192.168.50.1",
			Port:     53,
			Upstream: MihomoDNSUpstream,
			IPv6:     false,
		},
		Mihomo: MihomoConfig{
			Binary:         "./bin/mihomo",
			Config:         "./runtime/mihomo.yaml",
			ProfileMode:    MihomoProfileModeManaged,
			Profile:        "",
			StoreFakeIP:    true,
			SnifferEnabled: false,
			MixedPort:      7890,
			RedirPort:      0,
			APIAddr:        "127.0.0.1:9090",
			Secret:         "",
		},
		Tailscale: TailscaleConfig{
			Enabled:          false,
			DisplayName:      "Tailnet",
			Hostname:         "opensurge-mac",
			ControlURL:       "https://controlplane.tailscale.com",
			AuthKeyFile:      "./data/tailscale-auth-key",
			StateDir:         "./data/tailscale",
			AcceptRoutes:     false,
			AllowMac:         true,
			AllowAllDevices:  false,
			MagicDNSSuffixes: []string{},
			PeerCIDRs:        []string{},
			SubnetRoutes:     []string{},
			AllowedDevices:   []string{},
		},
		PF: PFConfig{
			AnchorName:    "com.apple/open_mihomo_gateway",
			RedirectTCPTo: 0,
		},
		Transparent: TransparentConfig{
			Mode:                   TransparentModeOff,
			TUNDevice:              "utun123",
			TUNStack:               "mixed",
			TUNAutoRoute:           true,
			TUNAutoDetectInterface: false,
			TUNStrictRoute:         false,
			MacTUNIPv6:             true,
			TUNIPv6:                TUNIPv6Off,
			IPv6SharedL2Ready:      false,
			IPv6PacketBrokerBinary: "opensurge-network",
			IPv6PacketMTU:          1500,
		},
		LocalSystemProxy: LocalSystemProxyConfig{Enabled: false},
		LocalSystemDNS:   LocalSystemDNSConfig{Enabled: true},
		UpstreamProxy: UpstreamProxyConfig{
			Enabled:     false,
			Name:        "real-device-egress",
			Type:        "http",
			Server:      "127.0.0.1",
			Port:        0,
			MatchDomain: "example.com",
		},
		Runtime: RuntimeConfig{
			Dir: "./runtime",
		},
	}
}

func (c Config) LANIP() net.IP {
	return net.ParseIP(c.Gateway.LANIP)
}

func (c Config) RuntimePath(name string) string {
	return filepath.Join(c.Runtime.Dir, name)
}

// LANScope resolves the downstream LAN from gateway.lan_ip and
// gateway.lan_prefix_len. Every subnet decision goes through it so pf NAT,
// mihomo route exclusion, DHCP ranges, and device addresses cannot disagree.
func (c Config) LANScope() (lan.Scope, error) {
	scope, err := lan.NewScope(c.Gateway.LANIP, c.Gateway.LANPrefixLen)
	if err != nil {
		return lan.Scope{}, fmt.Errorf("gateway.lan_ip / gateway.lan_prefix_len: %w", err)
	}
	return scope, nil
}

func (c Config) LANPrefix() (string, error) {
	scope, err := c.LANScope()
	if err != nil {
		return "", err
	}
	return scope.String(), nil
}
