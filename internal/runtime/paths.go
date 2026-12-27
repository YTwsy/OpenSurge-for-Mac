package runtime

import (
	"os"
	"path/filepath"

	"open-mihomo-gateway/internal/config"
)

type Paths struct {
	Dir                 string
	LogDir              string
	StateFile           string
	SystemDNSBackupFile string
	DHCPDNSFile         string
	DNSMasqConf         string
	DNSMasqPIDFile      string
	DNSMasqLog          string
	MihomoConfig        string
	MihomoLog           string
	PFAnchor            string
	LeaseFile           string
	DevicePolicyApplied string
	IPv6PacketSocket    string
	IPv6PacketReady     string
	IPv6PacketLog       string
}

func NewPaths(cfg config.Config) Paths {
	dir := cfg.Runtime.Dir
	return Paths{
		Dir:                 dir,
		LogDir:              filepath.Join(dir, "logs"),
		StateFile:           filepath.Join(dir, "state.json"),
		DHCPDNSFile:         filepath.Join(dir, "dhcp-dns.json"),
		SystemDNSBackupFile: filepath.Join(dir, "system-dns-backups.json"),
		DNSMasqConf:         filepath.Join(dir, "dnsmasq.conf"),
		DNSMasqPIDFile:      filepath.Join(dir, "dnsmasq.pid"),
		DNSMasqLog:          filepath.Join(dir, "logs", "dnsmasq.log"),
		MihomoConfig:        cfg.Mihomo.Config,
		MihomoLog:           filepath.Join(dir, "logs", "mihomo.log"),
		PFAnchor:            filepath.Join(dir, "pf.anchor"),
		LeaseFile:           filepath.Join(dir, "dnsmasq.leases"),
		DevicePolicyApplied: filepath.Join(dir, "device-policy.applied.json"),
		IPv6PacketSocket:    filepath.Join(dir, "ipv6-packet.sock"),
		IPv6PacketReady:     filepath.Join(dir, "ipv6-packet.ready"),
		IPv6PacketLog:       filepath.Join(dir, "logs", "ipv6-packet.log"),
	}
}

func Ensure(paths Paths) error {
	if err := os.MkdirAll(paths.Dir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(paths.LogDir, 0o755); err != nil {
		return err
	}
	return os.MkdirAll(filepath.Dir(paths.MihomoConfig), 0o755)
}
