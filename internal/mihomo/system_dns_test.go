package mihomo

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"open-mihomo-gateway/internal/config"
)

func TestSystemDNSPreservesPrivateResolversWithoutPublicFallback(t *testing.T) {
	cfg := config.Default()
	cfg.Transparent.Mode = config.TransparentModeTUN
	cfg.LocalSystemDNS.Resolvers = []string{"192.168.1.1", "fe80::1%en0"}
	cfg.LocalSystemDNS.Domains = []string{"corp.example"}
	fields := "nameserver: [https://dns.example/dns-query]\nproxy-server-nameserver: [1.1.1.1]\nnameserver-policy:\n  '+.existing.lan': 10.0.0.1\nfake-ip-filter: ['+.existing.lan']\n"
	got, adaptations, err := coordinateDNSResolvers(cfg, fields, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(adaptations) != 0 {
		t.Fatalf("unexpected adaptations: %+v", adaptations)
	}
	for _, part := range []string{"https://dns.example/dns-query", "proxy-server-nameserver", "+.existing.lan", "+.corp.example", "+.home.arpa", "udp://[fe80::1%25en0]:53"} {
		if !strings.Contains(got, part) {
			t.Fatalf("missing %s: %s", part, got)
		}
	}
	if strings.Contains(got, "fallback:") || strings.Contains(got, config.LocalSystemDNSServer) {
		t.Fatal("system capture endpoint/router became public fallback")
	}
	got, adaptations, err = coordinateDNSResolvers(cfg, "nameserver: [system, dhcp://system]\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	root, err := decodeSingleYAMLMapping([]byte(got))
	if err != nil {
		t.Fatal(err)
	}
	upstreams := dnsValue(root, "nameserver").Content
	if len(upstreams) != 2 || upstreams[0].Value != "192.168.1.1" || upstreams[1].Value != "udp://[fe80::1%25en0]:53" || len(adaptations) != 2 || adaptations[0].Action != "bound_captured" || adaptations[1].Effective != "192.168.1.1, udp://[fe80::1%25en0]:53" {
		t.Fatalf("sole system resolver binding: %+v, %s", adaptations, got)
	}
	if _, _, err := coordinateDNSResolvers(cfg, "nameserver: [1.1.1.1]\nfake-ip-filter: [system]\nnameserver-policy: {system: 192.168.1.1}\n", nil); err != nil {
		t.Fatal("domain named system is not a resolver cycle", err)
	}
	cfg.LocalSystemDNS.Enabled = false
	if _, _, err := coordinateDNSResolvers(cfg, "nameserver: [system]\n", nil); err != nil {
		t.Fatal("opt-out must preserve imported resolver semantics", err)
	}
}

func TestSystemDNSAdaptsCommonSubscriptionResolversAndReportsExactErrors(t *testing.T) {
	input := `default-nameserver:
  - system
  - 223.5.5.5
nameserver:
  - system
  - https://doh.pub/dns-query
fallback:
  - dhcp://system
direct-nameserver:
  - system
proxy-server-nameserver:
  - dhcp://system
nameserver-policy:
  'geosite:private': system
  'geosite:cn': [system, 223.5.5.5]
  '+.lan': [system]
`
	t.Run("startup with captured resolvers binds auxiliary and policy entries without polluting primary nameserver", func(t *testing.T) {
		cfg := config.Default()
		cfg.Transparent.Mode = config.TransparentModeTUN
		cfg.LocalSystemDNS.Resolvers = []string{"192.168.1.1"}
		got, adaptations, err := coordinateDNSResolvers(cfg, input, nil)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got, "system") {
			t.Fatalf("adapted output still contains system resolver:\n%s", got)
		}
		if strings.Contains(got, "fallback:") {
			t.Fatalf("sole-system fallback should be omitted instead of using router:\n%s", got)
		}
		root, err := decodeSingleYAMLMapping([]byte(got))
		if err != nil {
			t.Fatal(err)
		}
		ns := dnsValue(root, "nameserver")
		if len(ns.Content) != 1 || ns.Content[0].Value != "https://doh.pub/dns-query" {
			t.Fatalf("nameserver polluted with router: %s", got)
		}
		direct := dnsValue(root, "direct-nameserver")
		if len(direct.Content) != 1 || direct.Content[0].Value != "192.168.1.1" {
			t.Fatalf("direct-nameserver not bound to captured DNS: %s", got)
		}
		proxyNS := dnsValue(root, "proxy-server-nameserver")
		if len(proxyNS.Content) != 1 || proxyNS.Content[0].Value != "192.168.1.1" {
			t.Fatalf("proxy-server-nameserver not bound to captured DNS: %s", got)
		}
		policy := dnsValue(root, "nameserver-policy")
		privatePol := dnsValue(policy, "geosite:private")
		if privatePol == nil || len(privatePol.Content) != 1 || privatePol.Content[0].Value != "192.168.1.1" {
			t.Fatalf("geosite:private not bound: %s", got)
		}
		cnPol := dnsValue(policy, "geosite:cn")
		if cnPol == nil || len(cnPol.Content) != 2 || cnPol.Content[0].Value != "192.168.1.1" || cnPol.Content[1].Value != "223.5.5.5" {
			t.Fatalf("geosite:cn not bound cleanly: %s", got)
		}
		if len(adaptations) < 7 {
			t.Fatalf("expected full adaptation diagnostics, got %+v", adaptations)
		}
	})

	t.Run("stopped validation defers auxiliary and policy entries cleanly", func(t *testing.T) {
		cfg := config.Default()
		cfg.Transparent.Mode = config.TransparentModeTUN
		got, adaptations, err := coordinateDNSResolvers(cfg, input, nil)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got, "system") {
			t.Fatalf("deferred output still contains system resolver:\n%s", got)
		}
		root, err := decodeSingleYAMLMapping([]byte(got))
		if err != nil {
			t.Fatal(err)
		}
		if dnsValue(root, "direct-nameserver") != nil || dnsValue(root, "proxy-server-nameserver") != nil || dnsValue(root, "fallback") != nil {
			t.Fatalf("empty auxiliary fields should be omitted while stopped:\n%s", got)
		}
		policy := dnsValue(root, "nameserver-policy")
		if dnsValue(policy, "geosite:private") != nil || dnsValue(policy, "+.lan") != nil {
			t.Fatalf("sole-system policy entries should be deferred while stopped:\n%s", got)
		}
		if cnPol := dnsValue(policy, "geosite:cn"); cnPol == nil || len(cnPol.Content) != 1 || cnPol.Content[0].Value != "223.5.5.5" {
			t.Fatalf("mixed policy entry lost explicit upstream:\n%s", got)
		}
		foundDeferred := false
		for _, item := range adaptations {
			if item.Field == "dns.direct-nameserver[0]" && item.Action == "deferred_to_start" {
				foundDeferred = true
			}
		}
		if !foundDeferred {
			t.Fatalf("missing deferred adaptation entry: %+v", adaptations)
		}
	})

	t.Run("rejects parameterized system resolvers and sole primary nameserver with exact field paths", func(t *testing.T) {
		cfg := config.Default()
		cfg.Transparent.Mode = config.TransparentModeTUN
		bad := `nameserver: [system]
direct-nameserver: [system#PROXY]
nameserver-policy:
  '+.corp.example': dhcp://system#en0
`
		_, _, err := coordinateDNSResolvers(cfg, bad, nil)
		if err == nil {
			t.Fatal("expected error for sole primary and parameterized system resolvers")
		}
		for _, want := range []string{
			`dns.nameserver[0]="system"`,
			`dns.direct-nameserver[0]="system#PROXY"`,
			`dns.nameserver-policy["+.corp.example"]="dhcp://system#en0"`,
			"Custom DNS",
		} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error %q missing %q", err.Error(), want)
			}
		}
	})

	t.Run("RenderConfig records adaptation diagnostics and preserves prepared allowlist", func(t *testing.T) {
		dir := t.TempDir()
		profilePath := filepath.Join(dir, "airport.yaml")
		profile := "dns:\n  nameserver: [https://doh.pub/dns-query]\n  direct-nameserver: [system]\n  nameserver-policy:\n    'geosite:private': [system]\nrules: ['MATCH,DIRECT']\n"
		if err := os.WriteFile(profilePath, []byte(profile), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg := config.Default()
		cfg.Transparent.Mode = config.TransparentModeTUN
		cfg.Mihomo.ProfileMode = config.MihomoProfileModeImported
		cfg.Mihomo.Profile = profilePath
		cfg.LocalSystemDNS.Resolvers = []string{"192.168.1.1"}
		rendered, err := RenderConfig(cfg)
		if err != nil {
			t.Fatal(err)
		}
		adaptations, err := SystemDNSAdaptations(rendered)
		if err != nil || len(adaptations) != 2 {
			t.Fatalf("adaptations = %+v, err = %v", adaptations, err)
		}
		prepared, err := RenderPreparedConfig(rendered, "127.0.0.1:19090", "secret")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(prepared, systemDNSAdaptationsKey) {
			t.Fatalf("prepared config must not carry extension metadata:\n%s", prepared)
		}
	})
}

func TestSystemDNSEncryptedBootstrap(t *testing.T) {
	cfg := config.Default()
	cfg.Transparent.Mode = config.TransparentModeTUN
	for _, upstream := range []string{"tls://223.5.5.5", "tls://[2001:db8::1]:8853", "https://223.5.5.5/dns-query", "https://[2001:db8::2]:8443/custom/path"} {
		for _, field := range []string{"nameserver", "default-nameserver"} {
			fields := fmt.Sprintf("respect-rules: true\nproxy-server-nameserver: [system]\n%s: [%q]\n", field, upstream)
			got, changes, err := coordinateDNSResolvers(cfg, fields, nil)
			if err != nil || len(changes) != 1 || changes[0].Effective != upstream || strings.Count(got, upstream) != 2 {
				t.Errorf("%s: %s, %+v, %v", field, got, changes, err)
			}
			if parseDNSAddress(upstream).simple {
				t.Errorf("encrypted upstream eligible for self DNS rewrite: %s", upstream)
			}
		}
	}
	for _, raw := range []string{
		"tls://dns.example", "https://1.1.1.1/dns-query#Proxy", "https://1.1.1.1/?a=b", "tls://1.1.1.1#",
		"https://user@1.1.1.1/", "tls://1.1.1.1/path", "https://1.1.1.1:0/", "tls://1.1.1.1:65536",
		"tls://1.1.1.1:", "tls://[fe80::1%25en0]", "tls://[::ffff:127.0.0.1]", "https://198.18.0.2/dns-query",
		"https://" + cfg.Gateway.LANIP + "/dns-query", "tls://114.114.114.114", "http://1.1.1.1/dns-query", "quic://1.1.1.1",
	} {
		root, err := decodeSingleYAMLMapping([]byte(fmt.Sprintf("nameserver: [%q]\n", raw)))
		if err != nil {
			t.Fatal(err)
		}
		if got := nodeBootstrapResolver(cfg, root); got != "" {
			t.Errorf("unsafe bootstrap accepted: %q", got)
		}
	}
}

func TestSystemDNSNodeDependencies(t *testing.T) {
	for _, dep := range []string{"respect-rules: true", "proxy-server-nameserver-policy: {'+.example': [9.9.9.9]}"} {
		t.Run(dep, func(t *testing.T) {
			cfg := config.Default()
			cfg.Transparent.Mode = config.TransparentModeTUN
			fields := dep + "\nproxy-server-nameserver: [system, dhcp://system]\nnameserver: ['https://dns.example/dns-query', '1.1.1.1#Proxy', '127.0.0.1:7874', 198.18.0.1, 114.114.114.114]\n"
			if _, _, err := coordinateDNSResolvers(cfg, fields, nil); err == nil || !strings.Contains(err.Error(), "dns.proxy-server-nameserver[0]") || !strings.Contains(err.Error(), strings.Split(dep, ":")[0]) {
				t.Fatalf("expected actionable error for unsafe bootstrap: %v", err)
			}
			fields += "default-nameserver: [tcp://9.9.9.9:53]\n"
			for _, tc := range []struct {
				snapshot          bool
				servers           []string
				action, effective string
			}{
				{false, nil, "temporary_bootstrap", "tcp://9.9.9.9:53"},
				{true, nil, "fallback_bootstrap", "tcp://9.9.9.9:53"},
				{true, []string{"127.0.0.1", cfg.DNS.Listen, "198.18.0.3"}, "fallback_bootstrap", "tcp://9.9.9.9:53"},
				{true, []string{"192.0.2.53", "192.0.2.53"}, "bound_captured", "192.0.2.53"},
			} {
				cfg.LocalSystemDNS.SnapshotCaptured = tc.snapshot
				cfg.LocalSystemDNS.Resolvers = tc.servers
				got, adaptations, err := coordinateDNSResolvers(cfg, fields, nil)
				if err != nil {
					t.Fatal(err)
				}
				root, err := decodeSingleYAMLMapping([]byte(got))
				if err != nil {
					t.Fatal(err)
				}
				proxy := dnsValue(root, "proxy-server-nameserver")
				if dnsValue(root, strings.Split(dep, ":")[0]) == nil || proxy == nil || len(proxy.Content) != 1 || proxy.Content[0].Value != tc.effective || len(adaptations) != 2 {
					t.Fatalf("dependency changed or bad bootstrap: %s %+v", got, adaptations)
				}
				for _, a := range adaptations {
					if a.Action != tc.action || a.Effective != tc.effective {
						t.Fatalf("unexpected diagnostic %+v", a)
					}
				}
			}
		})
	}
}

func TestSystemDNSDeferredPolicyRequiresNodeResolver(t *testing.T) {
	cfg := config.Default()
	cfg.Transparent.Mode = config.TransparentModeTUN
	fields := "nameserver: [1.1.1.1]\nproxy-server-nameserver-policy: {'+.example': system}\n"
	if _, _, err := coordinateDNSResolvers(cfg, fields, nil); err == nil || !strings.Contains(err.Error(), "dns.proxy-server-nameserver-policy") {
		t.Fatalf("missed startup dependency in deferred policy: %v", err)
	}
	if _, _, err := coordinateDNSResolvers(cfg, fields+"proxy-server-nameserver: [system]\n", nil); err != nil {
		t.Fatal(err)
	}
}

func TestSystemDNSCompletedEmptySnapshotDiagnostics(t *testing.T) {
	cfg := config.Default()
	cfg.Transparent.Mode = config.TransparentModeTUN
	cfg.LocalSystemDNS.SnapshotCaptured = true
	got, entries, err := coordinateDNSResolvers(cfg, `nameserver: [system, 1.1.1.1]
fallback: [system]
direct-nameserver: [system, 9.9.9.9]
default-nameserver: [system]
nameserver-policy: {'+.corp.example': system}
`, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"dns.nameserver[0]": "omitted", "dns.fallback[0]": "removed_fallback", "dns.direct-nameserver[0]": "kept_explicit", "dns.default-nameserver[0]": "engine_default", `dns.nameserver-policy["+.corp.example"]`: "unavailable"}
	for _, a := range entries {
		if want[a.Field] != a.Action {
			t.Fatalf("unexpected %+v", a)
		}
		delete(want, a.Field)
	}
	if len(want) > 0 || strings.Contains(got, "system") || strings.Contains(got, "fallback:") || !strings.Contains(got, "9.9.9.9") {
		t.Fatalf("missing %+v, rendered %s", want, got)
	}
}

func TestSystemDNSRemapsExplicitDeclarationsAndOrigins(t *testing.T) {
	const source = `dns:
  enable: true
  listen: 0.0.0.0:7874
  nameserver: [system, 1.1.1.1]
  proxy-server-nameserver: [system, '127.0.0.1:7874']
  proxy-server-nameserver-policy:
    '+.node.example': [dhcp://system, '127.0.0.1:7874']
x-opensurge-dns-services:
  - {field: 'dns.proxy-server-nameserver[1]', target: '127.0.0.1:7874', service: independent}
  - {field: 'dns.proxy-server-nameserver-policy["+.node.example"][1]', target: '127.0.0.1:7874', service: independent}
rules: ['MATCH,DIRECT']
`
	cfg := config.Default()
	cfg.Transparent.Mode = config.TransparentModeTUN
	cfg.Mihomo.ProfileMode = config.MihomoProfileModeImported
	cfg.Mihomo.Profile = filepath.Join(t.TempDir(), "subscription.yaml")
	if err := os.WriteFile(cfg.Mihomo.Profile, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	for i, servers := range [][]string{nil, {"192.0.2.1"}, {"192.0.2.1", "192.0.2.2"}} {
		cfg.LocalSystemDNS.Resolvers = servers
		final, err := RenderConfig(cfg)
		if err != nil {
			t.Fatal(err)
		}
		refs, err := DNSReferenceBindings(final)
		if err != nil {
			t.Fatal(err)
		}
		seen := 0
		for _, ref := range refs {
			switch ref.Target {
			case "127.0.0.1:7874":
				if ref.Service != "independent" || ref.Effective != ref.Target || !strings.HasSuffix(ref.Field, fmt.Sprintf("[%d]", i)) {
					t.Fatalf("declaration moved to wrong target: %+v", ref)
				}
			case "1.1.1.1":
				if ref.Field != "dns.nameserver[0]" {
					t.Fatal(ref)
				}
			default:
				if ref.Source != "managed" {
					t.Fatalf("synthetic resolver inherited metadata %+v", ref)
				}
				continue
			}
			if ref.Source != "subscription" || ref.SourceDigest != ProfileOverlayDigest([]byte(source)) {
				t.Fatalf("lost provenance %+v", ref)
			}
			seen++
		}
		if seen != 3 {
			t.Fatal(refs)
		}
		if _, err := RenderPreparedConfig(final, "127.0.0.1:19090", "secret"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSystemDNSPrimaryRequiresSafeCapturedAddresses(t *testing.T) {
	cfg := config.Default()
	cfg.Transparent.Mode = config.TransparentModeTUN
	cfg.LocalSystemDNS.SnapshotCaptured = true
	cfg.Gateway.LANIP = "192.168.1.20"
	cfg.LocalSystemDNS.Resolvers = []string{"::1", "127.0.0.1", cfg.Gateway.LANIP, config.LocalSystemDNSServer, "198.18.0.42"}
	if _, _, err := coordinateDNSResolvers(cfg, "nameserver: [dhcp://system]\n", nil); err == nil || !strings.Contains(err.Error(), "dns.nameserver[0]") || !strings.Contains(err.Error(), "Custom DNS") {
		t.Fatalf("unsafe DNS: %v", err)
	}
	cfg.LocalSystemDNS.Resolvers = append(cfg.LocalSystemDNS.Resolvers, "192.168.1.1", "192.168.1.1")
	if _, a, err := coordinateDNSResolvers(cfg, "nameserver: [dhcp://system]\n", nil); err != nil || len(a) != 1 || a[0].Effective != "192.168.1.1" {
		t.Fatalf("filtered DNS: %+v, %v", a, err)
	}
}
