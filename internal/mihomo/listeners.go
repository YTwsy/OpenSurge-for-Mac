package mihomo

import (
	"context"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
	"open-mihomo-gateway/internal/config"
)

type engineListener struct {
	service, network, address string
}

func gatewayListeners(controller, mixed, dns string) []engineListener {
	var listeners []engineListener
	if controller != "" {
		listeners = append(listeners, engineListener{"controller", "tcp", controller})
	}
	for _, item := range []struct{ name, address string }{{"mixed", mixed}, {"DNS", dns}} {
		if item.address != "" {
			for _, network := range []string{"tcp", "udp"} {
				listeners = append(listeners, engineListener{item.name, network, item.address})
			}
		}
	}
	return listeners
}

// Probe before changing forwarding or starting DHCP. Hold all sockets until
// the end so conflicting settings within the same candidate also fail.
func CheckGatewayListeners(ctx context.Context, cfg config.Config) error {
	controller := controllerAddress(cfg.Mihomo.APIAddr)
	listeners := gatewayListeners(controller, net.JoinHostPort("0.0.0.0", strconv.Itoa(cfg.Mihomo.MixedPort)), "0.0.0.0:1053")
	return checkAvailableListeners(ctx, listeners)
}

func controllerAddress(addr string) string {
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(addr, "http://"), "https://"), "/")
}

func checkAvailableListeners(ctx context.Context, listeners []engineListener) error {
	var lc net.ListenConfig
	for _, l := range listeners {
		var socket io.Closer
		var err error
		if l.network == "tcp" {
			socket, err = lc.Listen(ctx, l.network, l.address)
		} else {
			socket, err = lc.ListenPacket(ctx, l.network, l.address)
		}
		if err != nil {
			return fmt.Errorf("mihomo %s %s %s is unavailable: %w", l.service, l.network, l.address, err)
		}
		defer socket.Close()
	}
	return nil
}

// The written configuration is authoritative for actual bind addresses,
// including isolated loopback deployments and restart of an applied graph.
func writtenListeners(data []byte, apiAddr string) ([]engineListener, string, error) {
	var doc struct {
		Controller string `yaml:"external-controller"`
		Mixed      int    `yaml:"mixed-port"`
		AllowLAN   bool   `yaml:"allow-lan"`
		Bind       string `yaml:"bind-address"`
		DNS        struct {
			Enabled bool   `yaml:"enable"`
			Listen  string `yaml:"listen"`
		} `yaml:"dns"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, "", err
	}
	// Do not send the configured secret to a different controller from
	// the one whose ownership is checked below.
	if doc.Controller == "" || doc.Controller != controllerAddress(apiAddr) {
		return nil, "", fmt.Errorf("external-controller %q does not match configured API address %q", doc.Controller, apiAddr)
	}
	mixed, dns := "", ""
	if doc.Mixed > 0 {
		addr := doc.Bind
		if !doc.AllowLAN {
			addr = "127.0.0.1"
		} else if addr == "*" || addr == "" {
			addr = "0.0.0.0"
		}
		mixed = net.JoinHostPort(addr, strconv.Itoa(doc.Mixed))
	}
	if doc.DNS.Enabled {
		dns = doc.DNS.Listen
	}
	return gatewayListeners(doc.Controller, mixed, dns), dns, nil
}

func dnsProbeAddress(address string) string {
	host, port, err := net.SplitHostPort(address)
	if err == nil && (host == "0.0.0.0" || host == "*" || host == "") {
		return net.JoinHostPort("127.0.0.1", port)
	}
	if host == "::" {
		return net.JoinHostPort("::1", port)
	}
	return address
}

// A successful HTTP or DNS response alone does not prove ownership. In
// particular mihomo uses SO_REUSEADDR for UDP. Only accept listening TCP
// sockets or unconnected UDP endpoints of this exact child process.
func verifyEngineListeners(ctx context.Context, pid int, listeners []engineListener) error {
	output, err := exec.CommandContext(ctx, "lsof", "-nP", "-a", "-p", strconv.Itoa(pid), "-i", "-FfPnT").Output()
	if err != nil {
		return fmt.Errorf("verify mihomo PID %d socket ownership: %w", pid, err)
	}
	return checkListenerRecords(pid, listeners, string(output))
}

func checkListenerRecords(pid int, listeners []engineListener, output string) error {
	found := map[string]bool{}
	protocol, name, listening := "", "", false
	finish := func() {
		if protocol == "tcp" && listening || protocol == "udp" && !strings.Contains(name, "->") {
			found[protocol+" "+name] = true
		}
	}
	for _, line := range strings.Split(output, "\n") {
		if line == "" {
			continue
		}
		switch line[0] {
		case 'f':
			finish()
			protocol, name, listening = "", "", false
		case 'P':
			protocol = strings.ToLower(line[1:])
		case 'n':
			name = line[1:]
		case 'T':
			if line == "TST=LISTEN" {
				listening = true
			}
		}
	}
	finish()
	for _, l := range listeners {
		address := l.address
		if host, port, err := net.SplitHostPort(address); err == nil {
			switch host {
			case "0.0.0.0", "::", "":
				address = "*:" + port
			case "localhost":
				address = "127.0.0.1:" + port
			}
		}
		if !found[l.network+" "+address] {
			return fmt.Errorf("mihomo PID %d does not own %s %s listener %s", pid, l.service, l.network, l.address)
		}
	}
	return nil
}
