package mihomo

import (
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
	"open-mihomo-gateway/internal/config"
)

const systemDNSAdaptationsKey = "x-opensurge-system-dns-adaptations"

// SystemDNSAdaptation records how a mihomo system resolver entry was adapted
// while Mac system DNS coordination is enabled.
type SystemDNSAdaptation struct {
	Field     string `json:"field" yaml:"field"`
	Original  string `json:"original" yaml:"original"`
	Action    string `json:"action" yaml:"action"`
	Effective string `json:"effective,omitempty" yaml:"effective,omitempty"`
}

type systemResolverKind int

const (
	systemResolverNone systemResolverKind = iota
	systemResolverPlain
	systemResolverUnsupported
)

func classifySystemResolver(raw string) systemResolverKind {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "system" || value == "dhcp://system" {
		return systemResolverPlain
	}
	if strings.HasPrefix(value, "system://") || strings.HasPrefix(value, "system#") || strings.HasPrefix(value, "system?") ||
		strings.HasPrefix(value, "dhcp://system#") || strings.HasPrefix(value, "dhcp://system?") || strings.HasPrefix(value, "dhcp://system/") {
		return systemResolverUnsupported
	}
	return systemResolverNone
}

func SystemDNSAdaptations(rendered string) ([]SystemDNSAdaptation, error) {
	root, err := decodeSingleYAMLMapping([]byte(rendered))
	if err != nil {
		return nil, err
	}
	var adaptations []SystemDNSAdaptation
	if node := dnsValue(root, systemDNSAdaptationsKey); node != nil {
		if err := decodeDNSMetadata(node, &adaptations); err != nil {
			return nil, err
		}
	}
	return adaptations, nil
}

// CheckComposedProfileDNS runs the DNS coordination, self-reference binding,
// custom-DNS candidate guard, and forwarding-loop checks in memory without
// writing files or requiring device-policy inputs.
func CheckComposedProfileDNS(cfg config.Config, payload []byte) ([]SystemDNSAdaptation, error) {
	customDNS, err := CustomDNSFromProfile(payload)
	if err != nil {
		return nil, err
	}
	cfg.Mihomo.ProfileCustomDNSDigest = CustomDNSDigest(customDNS)
	if cfg.Mihomo.ProfileCustomDNSDigest != "" {
		if err := ValidateCustomDNSCandidate(cfg, payload); err != nil {
			return nil, err
		}
	}
	loaded, err := parseImportedProfile(payload)
	if err != nil {
		return nil, err
	}
	_, _, adaptations, err := resolveProfileDNS(cfg, loaded.dnsResolverFields, loaded.dnsSource)
	return adaptations, err
}

// Keep the source card and both renderers on the same resolution path.
func resolveProfileDNS(cfg config.Config, fields string, meta *dnsSourceMetadata) (string, []DNSReference, []SystemDNSAdaptation, error) {
	fields, adaptations, err := coordinateDNSResolvers(cfg, fields, meta)
	if err != nil {
		return "", nil, nil, err
	}
	var refs []DNSReference
	if meta != nil {
		fields, refs, err = bindDNSReferences(fields, meta)
		if err != nil {
			return "", nil, nil, err
		}
	}
	if err := validateCustomDNSForwardingLoops(cfg, fields); err != nil {
		return "", nil, nil, err
	}
	return fields, refs, adaptations, nil
}

// Only copy a direct, literal endpoint. A hostname, proxy fragment or self
// reference could require the very node whose address we are bootstrapping.
func nodeBootstrapResolver(cfg config.Config, root *yaml.Node) string {
	for _, field := range []string{"nameserver", "default-nameserver"} {
		list := dnsValue(root, field)
		if list == nil || list.Kind != yaml.SequenceNode {
			continue
		}
		for _, item := range list.Content {
			raw := item.Value
			addr, err := netip.ParseAddr(raw)
			if err != nil {
				endpoint := parseDNSAddress(raw)
				if !endpoint.bootstrap {
					continue
				}
				addr = endpoint.ip
			}
			if addr.Zone() == "" && cfg.UsableSystemDNSAddress(addr) {
				return raw
			}
		}
	}
	return ""
}

// A source declaration identifies a particular original field AND value.
// Track surviving nodes by identity, including duplicate literals. Synthetic
// replacements must never inherit declarations from a removed list position.
func remapDNSMetadata(meta *dnsSourceMetadata, original []dnsTarget, root *yaml.Node) error {
	final, err := dnsTargets(root)
	if err != nil {
		return err
	}
	paths := make(map[*yaml.Node]string, len(final))
	for _, t := range final {
		paths[t.node] = t.field
	}
	moved := make(map[string]string, len(original))
	origins := make(map[string]dnsReferenceOrigin, len(original))
	for _, t := range original {
		if path, ok := paths[t.node]; ok {
			moved[t.field] = path
			if origin, ok := meta.Origins[t.field]; ok && origin.Target == t.node.Value {
				origins[path] = origin
			}
		}
	}
	var services []DNSServiceDeclaration
	for _, service := range meta.Services {
		if path, ok := moved[service.Field]; ok {
			service.Field = path
			services = append(services, service)
		}
	}
	meta.Origins, meta.Services = origins, services
	return nil
}

func onlySystemPrimary(root *yaml.Node) bool {
	list := dnsValue(root, "nameserver")
	if list == nil || list.Kind != yaml.SequenceNode || len(list.Content) == 0 {
		return false
	}
	for _, child := range list.Content {
		if classifySystemResolver(child.Value) != systemResolverPlain {
			return false
		}
	}
	return true
}

func coordinateDNSResolvers(cfg config.Config, fields string, meta *dnsSourceMetadata) (string, []SystemDNSAdaptation, error) {
	if !cfg.ManageSystemDNS() {
		return fields, nil, nil
	}
	root, err := decodeSingleYAMLMapping([]byte(fields))
	if err != nil {
		return "", nil, err
	}
	root, err = copyDNSNode(root)
	if err != nil {
		return "", nil, err
	}
	original, err := dnsTargets(root)
	if err != nil {
		return "", nil, err
	}
	dns := &cfg.LocalSystemDNS
	if !dns.SnapshotCaptured && len(dns.Resolvers) == 0 && dns.PreviewSnapshot != nil && onlySystemPrimary(root) {
		dns.Resolvers, dns.Domains, err = dns.PreviewSnapshot()
		if err != nil {
			return "", nil, fmt.Errorf("local_system_dns could not read original Mac DNS for dns.nameserver: %w; configure explicit upstreams in Custom DNS", err)
		}
		dns.SnapshotCaptured = true
	}
	var resolvers []string
	for _, server := range cfg.LocalSystemDNS.Resolvers {
		addr, err := netip.ParseAddr(server)
		if err != nil {
			return "", nil, fmt.Errorf("invalid original DNS server %q", server)
		}
		addr = addr.Unmap()
		if !cfg.UsableSystemDNSAddress(addr) {
			continue
		}
		server = addr.String()
		if addr.Is6() {
			server = "udp://[" + strings.ReplaceAll(server, "%", "%25") + "]:53"
		}
		if !slices.Contains(resolvers, server) {
			resolvers = append(resolvers, server)
		}
	}

	var adaptations []SystemDNSAdaptation
	var solePrimaryHits, unsupportedHits []string
	captured := cfg.LocalSystemDNS.SnapshotCaptured || len(cfg.LocalSystemDNS.Resolvers) > 0
	// Handle scalar policy entries and lists with identical semantics. Keep
	// explicit entries as the same nodes for service and origin remapping.
	adaptNode := func(fieldPath string, node *yaml.Node) *yaml.Node {
		items := node.Content
		scalar := node.Kind == yaml.ScalarNode
		if scalar {
			items = []*yaml.Node{node}
		}
		present := map[string]bool{}
		for _, child := range items {
			if classifySystemResolver(child.Value) == systemResolverNone {
				present[strings.TrimSpace(child.Value)] = true
			}
		}
		solePrimary := fieldPath == "dns.nameserver" && len(present) == 0
		allowCaptured := solePrimary || (fieldPath != "dns.nameserver" && fieldPath != "dns.fallback")
		next := sequenceNode()
		changed := false
		for i, child := range items {
			path := fieldPath
			if !scalar {
				path = fmt.Sprintf("%s[%d]", fieldPath, i)
			}
			switch classifySystemResolver(child.Value) {
			case systemResolverNone:
				next.Content = append(next.Content, child)
				continue
			case systemResolverUnsupported:
				unsupportedHits = append(unsupportedHits, fmt.Sprintf("%s=%q", path, child.Value))
				continue
			}
			changed = true
			entry := SystemDNSAdaptation{Field: path, Original: child.Value}
			switch {
			case solePrimary && len(resolvers) == 0:
				solePrimaryHits = append(solePrimaryHits, fmt.Sprintf("%s=%q", path, child.Value))
				continue
			case fieldPath == "dns.fallback" && len(present) == 0:
				entry.Action = "removed_fallback"
			case !allowCaptured:
				entry.Action = "omitted"
			case len(resolvers) > 0:
				entry.Action, entry.Effective = "bound_captured", strings.Join(resolvers, ", ")
				for _, value := range resolvers {
					if !present[value] {
						next.Content = append(next.Content, dnsString(value))
						present[value] = true
					}
				}
			case !captured:
				entry.Action = "deferred_to_start"
			case len(present) > 0:
				entry.Action = "kept_explicit"
			case fieldPath == "dns.default-nameserver":
				entry.Action = "engine_default"
			default:
				entry.Action = "unavailable"
			}
			adaptations = append(adaptations, entry)
		}
		if !changed {
			return node
		}
		if len(next.Content) == 0 {
			return nil
		}
		return next
	}

	for _, field := range []string{"nameserver", "default-nameserver", "fallback", "proxy-server-nameserver", "direct-nameserver", "nameserver-policy", "proxy-server-nameserver-policy"} {
		index := mappingValueIndex(root, field)
		if index < 0 {
			continue
		}
		value := root.Content[index]
		if strings.HasSuffix(field, "-policy") {
			kept := make([]*yaml.Node, 0, len(value.Content))
			for i := 0; i < len(value.Content); i += 2 {
				key := value.Content[i]
				path := "dns." + field + "[" + strconv.Quote(key.Value) + "]"
				if updated := adaptNode(path, value.Content[i+1]); updated != nil {
					kept = append(kept, key, updated)
				}
			}
			if len(value.Content) > 0 && len(kept) == 0 {
				value = nil
			} else {
				value.Content = kept
			}
		} else {
			value = adaptNode("dns."+field, value)
		}
		if value == nil {
			root.Content = append(root.Content[:index-1], root.Content[index+1:]...)
		} else {
			root.Content[index] = value
		}
	}

	if len(solePrimaryHits) > 0 || len(unsupportedHits) > 0 {
		var parts []string
		if len(solePrimaryHits) > 0 {
			parts = append(parts, fmt.Sprintf("local_system_dns has no usable original Mac DNS for the primary nameserver (%s)", strings.Join(solePrimaryHits, ", ")))
		}
		if len(unsupportedHits) > 0 {
			parts = append(parts, fmt.Sprintf("local_system_dns cannot adapt parameterized mihomo system resolver (%s)", strings.Join(unsupportedHits, ", ")))
		}
		return "", nil, fmt.Errorf("%s; configure explicit DNS upstreams, switch Custom DNS to replace subscription DNS, or disable local_system_dns.enabled", strings.Join(parts, "; "))
	}

	if err := ensureNodeDNS(cfg, root, adaptations, captured); err != nil {
		return "", nil, err
	}
	if meta != nil && len(adaptations) > 0 {
		if err := remapDNSMetadata(meta, original, root); err != nil {
			return "", nil, err
		}
	}
	if len(resolvers) == 0 {
		if len(adaptations) == 0 {
			return fields, nil, nil
		}
		encoded, err := encodeYAMLNode(root)
		return encoded, adaptations, err
	}

	domains := []string{"lan", "home.arpa", "10.in-addr.arpa", "168.192.in-addr.arpa", "d.f.ip6.arpa", "c.f.ip6.arpa"}
	for n := 16; n <= 31; n++ {
		domains = append(domains, fmt.Sprintf("%d.172.in-addr.arpa", n))
	}
	for _, domain := range append(slices.Clone(cfg.LocalSystemDNS.Domains), cfg.DHCP.Domain) {
		domain = strings.Trim(strings.ToLower(domain), ". ")
		if domain == "" || domain == "local" || slices.Contains(domains, domain) {
			continue
		}
		if strings.ContainsAny(domain, "/,:* \n\r\t") {
			return "", nil, fmt.Errorf("invalid private DNS domain %q", domain)
		}
		domains = append(domains, domain)
	}
	policy := dnsMapping(root, "nameserver-policy")
	if policy.Kind != yaml.MappingNode {
		return "", nil, fmt.Errorf("nameserver-policy must be a mapping")
	}
	filter := dnsSequence(root, "fake-ip-filter")
	if filter.Kind != yaml.SequenceNode {
		return "", nil, fmt.Errorf("fake-ip-filter must be a sequence")
	}
	mode := "blacklist"
	if index := mappingValueIndex(root, "fake-ip-filter-mode"); index >= 0 {
		mode = root.Content[index].Value
	}
	// Whitelist semantics stay intact; the explicit private resolver policy
	// still resolves those names through the captured LAN DNS if they are fake.
	var privateFilters []*yaml.Node
	for _, domain := range domains {
		key := "+." + domain
		if mappingValueIndex(policy, key) < 0 {
			servers := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			for _, value := range resolvers {
				servers.Content = append(servers.Content, dnsString(value))
			}
			policy.Content = append(policy.Content, dnsString(key), servers)
		}
		switch mode {
		case "", "blacklist":
			privateFilters = append(privateFilters, dnsString(key))
		case "rule":
			privateFilters = append(privateFilters, dnsString("DOMAIN-SUFFIX,"+domain+",real-ip"))
		}
	}
	filter.Content = append(privateFilters, filter.Content...)
	encoded, err := encodeYAMLNode(root)
	return encoded, adaptations, err
}

// Mihomo requires a nonempty node resolver when policy or rule routing
// depends on it. Only substitute an actual system entry, never invent a
// resolver for an unrelated invalid subscription or turn off respect-rules.
func ensureNodeDNS(cfg config.Config, root *yaml.Node, adaptations []SystemDNSAdaptation, captured bool) error {
	if ns := dnsValue(root, "proxy-server-nameserver"); ns != nil && len(ns.Content) > 0 {
		return nil
	}
	var dependencies []string
	var respect bool
	if n := dnsValue(root, "respect-rules"); n != nil && n.Decode(&respect) == nil && respect {
		dependencies = append(dependencies, "dns.respect-rules")
	}
	if policy := dnsValue(root, "proxy-server-nameserver-policy"); policy != nil && len(policy.Content) > 0 {
		dependencies = append(dependencies, "dns.proxy-server-nameserver-policy")
	}
	// A policy that consists entirely of system values is deferred now,
	// but will become active at startup. It still needs a node resolver.
	hasDeferredPolicy := false
	var removed []int
	for i, item := range adaptations {
		if item.Field == "dns.proxy-server-nameserver" || strings.HasPrefix(item.Field, "dns.proxy-server-nameserver[") {
			removed = append(removed, i)
		}
		if item.Action == "deferred_to_start" && strings.HasPrefix(item.Field, "dns.proxy-server-nameserver-policy[") {
			hasDeferredPolicy = true
		}
	}
	if hasDeferredPolicy && len(removed) == 0 && !slices.Contains(dependencies, "dns.proxy-server-nameserver-policy") {
		dependencies = append(dependencies, "dns.proxy-server-nameserver-policy")
	}
	if len(dependencies) == 0 {
		return nil
	}
	required := "dns.proxy-server-nameserver must be non-empty for " + strings.Join(dependencies, " and ")
	if len(removed) == 0 {
		return fmt.Errorf("local_system_dns: %s", required)
	}
	server := nodeBootstrapResolver(cfg, root)
	if server == "" {
		var entries []string
		for _, i := range removed {
			item := adaptations[i]
			entries = append(entries, fmt.Sprintf("%s=%q", item.Field, item.Original))
		}
		return fmt.Errorf("local_system_dns: %s. Cannot safely replace %s without a usable Mac DNS snapshot. Configure a direct IP resolver in dns.proxy-server-nameserver or use Custom DNS", required, strings.Join(entries, ", "))
	}
	ns := dnsSequence(root, "proxy-server-nameserver")
	ns.Content = append(ns.Content, dnsString(server))
	for _, i := range removed {
		adaptations[i].Action = "temporary_bootstrap"
		if captured {
			adaptations[i].Action = "fallback_bootstrap"
		}
		adaptations[i].Effective = server
	}
	return nil
}

func dnsString(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}
func dnsMapping(root *yaml.Node, key string) *yaml.Node {
	return dnsField(root, key, yaml.MappingNode, "!!map")
}
func dnsSequence(root *yaml.Node, key string) *yaml.Node {
	return dnsField(root, key, yaml.SequenceNode, "!!seq")
}
func dnsField(root *yaml.Node, key string, kind yaml.Kind, tag string) *yaml.Node {
	if index := mappingValueIndex(root, key); index >= 0 {
		return root.Content[index]
	}
	value := &yaml.Node{Kind: kind, Tag: tag}
	root.Content = append(root.Content, dnsString(key), value)
	return value
}
