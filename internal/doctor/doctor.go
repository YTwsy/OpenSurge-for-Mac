package doctor

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"open-mihomo-gateway/internal/config"
	"open-mihomo-gateway/internal/gateway"
	"open-mihomo-gateway/internal/ipv6packet"
	"open-mihomo-gateway/internal/macosnetwork"
	"open-mihomo-gateway/internal/mihomo"
	"open-mihomo-gateway/internal/runtime"
)

type Check struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
}

type Report struct {
	Checks []Check `json:"checks"`
}

var validateMihomoConfig = validateMihomoConfigWithEngine

func Run(cfg config.Config) Report {
	checks := []Check{
		checkRoot(),
		checkPath("dnsmasq", cfg.DHCP.Binary),
		checkPath("mihomo", cfg.Mihomo.Binary),
		checkMihomoConfigRender(cfg),
		checkCommand("pfctl", "pfctl"),
		checkInterface(cfg.Gateway.Interface),
		checkInterface(cfg.Gateway.UpstreamInterface),
		checkGatewayInterfaceTopology(cfg.Gateway),
		checkIPv4("LAN IP", cfg.Gateway.LANIP),
		checkInterfaceIPv4(cfg.Gateway.Interface, cfg.Gateway.LANIP),
	}
	if cfg.Transparent.TUNIPv6 != config.TUNIPv6Off {
		checks = append(checks, checkIPv6PacketBroker(cfg))
	}
	if state, exists, err := runtime.LoadState(runtime.NewPaths(cfg).StateFile); err == nil && exists {
		boot, bootErr := runtime.CurrentBootSession()
		if bootErr == nil && state.BelongsToBoot(boot) && state.PIDMihomo > 0 {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if cfg.Transparent.TUNEnabled() && cfg.Transparent.TUNAutoRoute {
				err := macosnetwork.VerifyMacTUNRoutes(ctx, cfg.Transparent.TUNDevice, state.MacTUNIPv6)
				check := Check{Name: "Mac TUN routes", OK: err == nil}
				if err != nil {
					check.Message = err.Error()
				}
				checks = append(checks, check)
			}
			if state.LocalSystemDNS != nil && state.LocalSystemDNS.Owned {
				err := (macosnetwork.SystemDNS{}).Verify(ctx, *state.LocalSystemDNS)
				check := Check{Name: "Mac system DNS ownership", OK: err == nil}
				if err != nil {
					check.Message = err.Error()
				}
				checks = append(checks, check)
			}
			cancel()
		}
	}
	return Report{Checks: checks}
}

func checkIPv6PacketBroker(cfg config.Config) Check {
	path, err := ipv6packet.NewManager(cfg, runtime.NewPaths(cfg)).ResolveBinary()
	if err != nil {
		return Check{Name: "IPv6 packet broker", OK: false, Message: err.Error()}
	}
	return Check{Name: "IPv6 packet broker", OK: true, Message: path}
}

func checkMihomoConfigRender(cfg config.Config) Check {
	if err := validateMihomoConfig(cfg); err != nil {
		return Check{Name: "mihomo config validation", OK: false, Message: err.Error()}
	}
	return Check{Name: "mihomo config validation", OK: true}
}

func validateMihomoConfigWithEngine(cfg config.Config) error {
	dir, err := os.MkdirTemp("", "open-surge-doctor-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	copy := gateway.WithDNSPreview(context.Background(), cfg)
	copy.Runtime.Dir = dir
	copy.Mihomo.Config = filepath.Join(dir, "mihomo.yaml")
	paths := runtime.NewPaths(copy)
	return mihomo.New(copy, paths).ValidateConfig()
}

func (r Report) Healthy() bool {
	for _, check := range r.Checks {
		if !check.OK {
			return false
		}
	}
	return true
}

func (r Report) Format() string {
	var out strings.Builder
	for _, check := range r.Checks {
		status := "FAIL"
		if check.OK {
			status = "OK"
		}
		fmt.Fprintf(&out, "[%s] %s", status, check.Name)
		if check.Message != "" {
			fmt.Fprintf(&out, " - %s", check.Message)
		}
		out.WriteByte('\n')
	}
	if r.Healthy() {
		out.WriteString("Doctor: healthy\n")
	} else {
		out.WriteString("Doctor: issues found\n")
	}
	return out.String()
}

func checkRoot() Check {
	if os.Geteuid() == 0 {
		return Check{Name: "root privileges", OK: true}
	}
	return Check{Name: "root privileges", OK: false, Message: "start/stop require sudo"}
}

func checkCommand(name, command string) Check {
	path, err := exec.LookPath(command)
	if err != nil {
		return Check{Name: name, OK: false, Message: "not found in PATH"}
	}
	return Check{Name: name, OK: true, Message: path}
}

func checkPath(name, path string) Check {
	if strings.ContainsRune(path, os.PathSeparator) {
		info, err := os.Stat(path)
		if err != nil {
			return Check{Name: name, OK: false, Message: err.Error()}
		}
		if info.IsDir() {
			return Check{Name: name, OK: false, Message: "path is a directory"}
		}
		return Check{Name: name, OK: true, Message: path}
	}
	return checkCommand(name, path)
}

func checkInterface(name string) Check {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return Check{Name: "interface " + name, OK: false, Message: err.Error()}
	}
	return Check{Name: "interface " + name, OK: true, Message: iface.HardwareAddr.String()}
}

func checkGatewayInterfaceTopology(cfg config.GatewayConfig) Check {
	name := "gateway interface topology"
	sameInterface := strings.TrimSpace(cfg.Interface) == strings.TrimSpace(cfg.UpstreamInterface)
	if cfg.SameLAN() {
		if !sameInterface {
			return Check{Name: name, OK: false, Message: fmt.Sprintf("%s requires gateway and upstream interfaces to match", cfg.Mode)}
		}
		return Check{Name: name, OK: true, Message: cfg.Mode + " uses one LAN interface"}
	}
	if sameInterface {
		return Check{Name: name, OK: false, Message: "isolated_lan requires separate downstream and upstream interfaces"}
	}
	return Check{Name: name, OK: true}
}

func checkInterfaceIPv4(interfaceName, ipValue string) Check {
	name := "LAN IP bound to " + interfaceName
	target := net.ParseIP(ipValue).To4()
	if target == nil {
		return Check{Name: name, OK: false, Message: "invalid IPv4 address"}
	}
	iface, err := net.InterfaceByName(interfaceName)
	if err != nil {
		return Check{Name: name, OK: false, Message: err.Error()}
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return Check{Name: name, OK: false, Message: err.Error()}
	}
	for _, addr := range addrs {
		switch value := addr.(type) {
		case *net.IPNet:
			if value.IP.To4() != nil && value.IP.Equal(target) {
				return Check{Name: name, OK: true, Message: ipValue}
			}
		case *net.IPAddr:
			if value.IP.To4() != nil && value.IP.Equal(target) {
				return Check{Name: name, OK: true, Message: ipValue}
			}
		}
	}
	return Check{Name: name, OK: false, Message: "not configured on interface"}
}

func checkIPv4(name, value string) Check {
	if net.ParseIP(value).To4() == nil {
		return Check{Name: name, OK: false, Message: "invalid IPv4 address"}
	}
	return Check{Name: name, OK: true, Message: value}
}
