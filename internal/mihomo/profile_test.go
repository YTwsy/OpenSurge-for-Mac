package mihomo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestLoadImportedProfileSectionsKeepsOnlyImportableSections(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profile.yaml")
	body := `mixed-port: 7890
allow-lan: false
dns:
  enable: false
proxies:
  - name: Imported
    type: http
    server: 203.0.113.10
    port: 8080
proxy-groups:
  - name: Proxy
    type: select
    proxies:
      - Imported
rules:
  - DOMAIN-SUFFIX,example.com,Proxy
  - MATCH,DIRECT
tun:
  enable: false
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	sections, err := LoadImportedProfileSections(path)
	if err != nil {
		t.Fatalf("LoadImportedProfileSections() error = %v", err)
	}
	for _, want := range []string{
		"proxies:",
		"proxy-groups:",
		"rules:",
		"- DOMAIN-SUFFIX,example.com,Proxy",
	} {
		if !strings.Contains(sections, want) {
			t.Fatalf("imported sections missing %q:\n%s", want, sections)
		}
	}
	for _, notWant := range []string{
		"mixed-port:",
		"allow-lan:",
		"dns:",
		"tun:",
	} {
		if strings.Contains(sections, notWant) {
			t.Fatalf("imported sections kept gateway-owned %q:\n%s", notWant, sections)
		}
	}
}

func TestLoadImportedProfileSectionsRewritesProviderPaths(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "providers"), 0o755); err != nil {
		t.Fatal(err)
	}
	profilePath := filepath.Join(dir, "profile.yaml")
	body := `proxy-providers:
  local:
    type: file
    path: ./providers/proxies.yaml # keep comment
  quoted:
    type: file
    path: "./providers/quoted.yaml"
  absolute:
    type: file
    path: /var/tmp/proxies.yaml
  cached:
    type: http
    url: https://example.com/proxies.yaml
    path: ./providers/cached.yaml
  pathless:
    type: http
    url: https://example.com/pathless.yaml
  absolute-cache:
    type: http
    url: https://example.com/absolute.yaml
    path: /var/tmp/shared-provider.yaml
rule-providers:
  cn:
    type: file
    path: './providers/cn.yaml'
  remote:
    type: http
    path: https://example.com/rules.yaml
rules:
  - RULE-SET,cn,DIRECT
  - MATCH,DIRECT
`
	if err := os.WriteFile(profilePath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	sections, err := LoadImportedProfileSections(profilePath)
	if err != nil {
		t.Fatalf("LoadImportedProfileSections() error = %v", err)
	}

	for _, want := range []string{
		"path: " + filepath.Join(dir, "providers", "proxies.yaml") + " # keep comment",
		`path: "` + filepath.Join(dir, "providers", "quoted.yaml") + `"`,
		`path: '` + filepath.Join(dir, "providers", "cn.yaml") + `'`,
		"path: /var/tmp/proxies.yaml",
		"- RULE-SET,cn,DIRECT",
	} {
		if !strings.Contains(sections, want) {
			t.Fatalf("imported sections missing %q:\n%s", want, sections)
		}
	}
	var decoded struct {
		ProxyProviders map[string]struct {
			Path string `yaml:"path"`
		} `yaml:"proxy-providers"`
		RuleProviders map[string]struct {
			Path string `yaml:"path"`
		} `yaml:"rule-providers"`
	}
	if err := yaml.Unmarshal([]byte(sections), &decoded); err != nil {
		t.Fatal(err)
	}
	for name, parent := range map[string]string{
		"cached": filepath.Join(dir, "providers"), "absolute-cache": "/var/tmp",
	} {
		got := decoded.ProxyProviders[name].Path
		if filepath.Dir(got) != parent || filepath.Ext(got) != ".yaml" || !strings.Contains(got, ".opensurge-") {
			t.Fatalf("HTTP cache %s not scoped within %s: %q", name, parent, got)
		}
	}
	if got := decoded.ProxyProviders["pathless"].Path; got != "" {
		t.Fatalf("unexpected path for native URL cache: %q", got)
	}
	if got := decoded.RuleProviders["remote"].Path; got != "https://example.com/rules.yaml" {
		t.Fatalf("URL-shaped provider path changed: %q", got)
	}
}

func TestImportedHTTPCachesFollowRemoteIdentity(t *testing.T) {
	dir := t.TempDir()
	makeProfile := func(name, url string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		body := `proxy-providers:
  remote: {type: http, url: "` + url + `", path: ./provider.yaml}
  local: {type: file, path: ./provider.yaml}
rule-providers:
  remote-rules: {type: http, behavior: domain, format: mrs, url: "` + url + `/rules", path: ./rules.mrs}
rules: ['MATCH,DIRECT']
`
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	decode := func(path string) (string, string, string) {
		t.Helper()
		rendered, err := LoadImportedProfileSections(path)
		if err != nil {
			t.Fatal(err)
		}
		var document struct {
			ProxyProviders map[string]struct {
				Path string `yaml:"path"`
			} `yaml:"proxy-providers"`
			RuleProviders map[string]struct {
				Path string `yaml:"path"`
			} `yaml:"rule-providers"`
		}
		if err := yaml.Unmarshal([]byte(rendered), &document); err != nil {
			t.Fatal(err)
		}
		return document.ProxyProviders["remote"].Path, document.ProxyProviders["local"].Path, document.RuleProviders["remote-rules"].Path
	}
	remoteA, localA, rulesA := decode(makeProfile("a.yaml", "https://a.example"))
	remoteB, localB, rulesB := decode(makeProfile("b.yaml", "https://b.example"))
	remoteA2, _, rulesA2 := decode(makeProfile("a2.yaml", "https://a.example"))
	if remoteA != remoteA2 || rulesA != rulesA2 {
		t.Fatal("identical HTTP origins should reuse caches across profile versions")
	}
	if remoteA == remoteB || rulesA == rulesB {
		t.Fatalf("distinct HTTP origins shared caches: proxy=%q/%q rule=%q/%q", remoteA, remoteB, rulesA, rulesB)
	}
	wantLocal := filepath.Join(dir, "provider.yaml")
	if localA != wantLocal || localB != wantLocal {
		t.Fatalf("type:file provider moved from existing profile-relative path: %q %q", localA, localB)
	}
	if filepath.Ext(rulesA) != ".mrs" || filepath.Ext(rulesB) != ".mrs" {
		t.Fatalf("rule-provider cache lost declared MRS format: %q %q", rulesA, rulesB)
	}
}

func TestLoadImportedProfileSectionsRequiresRules(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profile.yaml")
	if err := os.WriteFile(path, []byte("proxies: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := LoadImportedProfileSections(path)
	if err == nil {
		t.Fatalf("LoadImportedProfileSections() succeeded")
	}
	if !strings.Contains(err.Error(), "top-level rules section") {
		t.Fatalf("LoadImportedProfileSections() error = %q", err)
	}
}

func TestLoadImportedProfileSectionsSupportsFlowStyleRulesAndQuotedKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profile.yaml")
	body := "'proxy-groups': [{name: Proxy, type: select, proxies: [DIRECT]}]\r\n" +
		"'rules': [\r\n" +
		"  'DOMAIN-SUFFIX,deeplx.org,DIRECT',\r\n" +
		"  \"DOMAIN-SUFFIX,derp.tailscale.com,DIRECT\",\r\n" +
		"  'MATCH,Proxy'\r\n" +
		"]\r\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	rendered, err := LoadImportedProfileSections(path)
	if err != nil {
		t.Fatalf("LoadImportedProfileSections() error = %v", err)
	}
	var decoded struct {
		ProxyGroups []struct {
			Name string `yaml:"name"`
		} `yaml:"proxy-groups"`
		Rules []string `yaml:"rules"`
	}
	if err := yaml.Unmarshal([]byte(rendered), &decoded); err != nil {
		t.Fatalf("rendered profile is invalid YAML: %v\n%s", err, rendered)
	}
	if len(decoded.ProxyGroups) != 1 || decoded.ProxyGroups[0].Name != "Proxy" {
		t.Fatalf("proxy groups = %#v", decoded.ProxyGroups)
	}
	wantRules := []string{
		"DOMAIN-SUFFIX,deeplx.org,DIRECT",
		"DOMAIN-SUFFIX,derp.tailscale.com,DIRECT",
		"MATCH,Proxy",
	}
	if strings.Join(decoded.Rules, "\n") != strings.Join(wantRules, "\n") {
		t.Fatalf("rules = %#v, want %#v", decoded.Rules, wantRules)
	}
}

func TestLoadImportedProfileSectionsSupportsEmptyFlowRules(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profile.yaml")
	if err := os.WriteFile(path, []byte("rules: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rendered, err := LoadImportedProfileSections(path)
	if err != nil {
		t.Fatalf("LoadImportedProfileSections() error = %v", err)
	}
	var decoded struct {
		Rules []string `yaml:"rules"`
	}
	if err := yaml.Unmarshal([]byte(rendered), &decoded); err != nil {
		t.Fatalf("rendered profile is invalid YAML: %v\n%s", err, rendered)
	}
	if decoded.Rules == nil || len(decoded.Rules) != 0 {
		t.Fatalf("rules = %#v, want an empty sequence", decoded.Rules)
	}
}

func TestLoadImportedProfileSectionsRewritesFlowProviderPaths(t *testing.T) {
	dir := t.TempDir()
	profilePath := filepath.Join(dir, "profile.yaml")
	body := `proxy-providers: {local: {type: file, path: './providers/a#b.yaml'}, absolute: {type: file, path: /var/tmp/proxies.yaml}}
rule-providers: {remote: {type: http, path: "https://example.com/rules.yaml"}}
rules: ['MATCH,DIRECT']
`
	if err := os.WriteFile(profilePath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	rendered, err := LoadImportedProfileSections(profilePath)
	if err != nil {
		t.Fatalf("LoadImportedProfileSections() error = %v", err)
	}
	var decoded struct {
		ProxyProviders map[string]struct {
			Path string `yaml:"path"`
		} `yaml:"proxy-providers"`
		RuleProviders map[string]struct {
			Path string `yaml:"path"`
		} `yaml:"rule-providers"`
	}
	if err := yaml.Unmarshal([]byte(rendered), &decoded); err != nil {
		t.Fatalf("rendered profile is invalid YAML: %v\n%s", err, rendered)
	}
	if got, want := decoded.ProxyProviders["local"].Path, filepath.Join(dir, "providers", "a#b.yaml"); got != want {
		t.Fatalf("local provider path = %q, want %q", got, want)
	}
	if got := decoded.ProxyProviders["absolute"].Path; got != "/var/tmp/proxies.yaml" {
		t.Fatalf("absolute provider path = %q", got)
	}
	if got := decoded.RuleProviders["remote"].Path; got != "https://example.com/rules.yaml" {
		t.Fatalf("remote provider path = %q", got)
	}
}

func TestInspectImportedProfileRejectsMultipleDocumentsAndDanglingAliases(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{
			name: "multiple documents",
			body: "rules: ['MATCH,DIRECT']\n---\nrules: ['MATCH,DIRECT']\n",
			want: "multiple YAML documents",
		},
		{
			name: "alias from excluded section",
			body: "shared: &shared [MATCH,DIRECT]\nrules: *shared\n",
			want: `references YAML anchor "shared" outside importable sections`,
		},
		{
			name: "non-string rule",
			body: "rules: [true]\n",
			want: "rules entries must be strings",
		},
		{
			name: "duplicate top-level section",
			body: "rules: ['MATCH,DIRECT']\nrules: ['MATCH,Proxy']\n",
			want: `duplicate top-level section "rules"`,
		},
		{
			name: "duplicate nested mapping key",
			body: "proxy-groups: [{name: Main, name: Backup, type: select, proxies: [DIRECT]}]\nrules: ['MATCH,DIRECT']\n",
			want: `duplicate mapping key "name"`,
		},
		{
			name: "wrong proxy section type",
			body: "proxies: {}\nrules: ['MATCH,DIRECT']\n",
			want: "proxies must be a sequence",
		},
		{
			name: "wrong provider section type",
			body: "rule-providers: []\nrules: ['MATCH,DIRECT']\n",
			want: "rule-providers must be a mapping",
		},
		{
			name: "provider entry is not a mapping",
			body: "rule-providers: {broken: true}\nrules: ['MATCH,DIRECT']\n",
			want: `rule-providers entry "broken" must be a mapping`,
		},
		{
			name: "provider path is not a string",
			body: "rule-providers: {broken: {type: file, path: 42}}\nrules: ['MATCH,DIRECT']\n",
			want: "provider path must be a string",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := InspectImportedProfile([]byte(tt.body)); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("InspectImportedProfile() error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestLoadImportedProfileSectionsPreservesAnchorDefinitionOrder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profile.yaml")
	body := `rule-providers:
  shared: &shared
    type: inline
    behavior: domain
    payload: [example.com]
proxy-providers:
  mirrored: *shared
rules: ['MATCH,DIRECT']
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	rendered, err := LoadImportedProfileSections(path)
	if err != nil {
		t.Fatalf("LoadImportedProfileSections() error = %v", err)
	}
	if strings.Index(rendered, "rule-providers:") > strings.Index(rendered, "proxy-providers:") {
		t.Fatalf("rendered sections moved alias before its anchor:\n%s", rendered)
	}
	var decoded yaml.Node
	if err := yaml.Unmarshal([]byte(rendered), &decoded); err != nil {
		t.Fatalf("rendered retained-section alias is invalid: %v\n%s", err, rendered)
	}
}

func TestInspectImportedProfileUsesSemanticTerminalMatchValidation(t *testing.T) {
	inspection, err := InspectImportedProfile([]byte("rules: ['DOMAIN,example.com,DIRECT', MATCH]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !inspection.TerminalMatch || inspection.RuleCount != 2 || len(inspection.Warnings) != 0 {
		t.Fatalf("inspection = %#v", inspection)
	}

	for _, body := range []string{
		"rules: ['MATCH,DIRECT', 'MATCH,Proxy']\n",
		"rules: ['MATCH,DIRECT', 'DOMAIN,example.com,DIRECT']\n",
	} {
		if _, err := InspectImportedProfile([]byte(body)); err == nil {
			t.Fatalf("InspectImportedProfile(%q) succeeded", body)
		}
	}
}

func TestInspectImportedProfileRejectsLocalRoutingNamespaceDefinitionsAndReferences(t *testing.T) {
	tests := map[string]string{
		"proxy definition": `proxies:
  - name: open-surge/mac-global
    type: direct
rules: ["MATCH,DIRECT"]
`,
		"provider definition": `proxy-providers:
  open-surge/mac-provider:
    type: inline
    payload: []
rules: ["MATCH,DIRECT"]
`,
		"group candidate": `proxy-groups:
  - name: Main
    type: select
    proxies: [DIRECT, open-surge/mac-global]
rules: ["MATCH,DIRECT"]
`,
		"rule target": `rules:
  - DOMAIN,example.com,open-surge/mac-mode-tcp
  - MATCH,DIRECT
`,
	}
	for name, profile := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := InspectImportedProfile([]byte(profile)); err == nil || !strings.Contains(err.Error(), "reserved") {
				t.Fatalf("InspectImportedProfile() error = %v", err)
			}
		})
	}
}

func TestImportRetainsSubRulesAndDefaultsForDisabledEmptyDNS(t *testing.T) {
	const input = "dns: {enable: false, nameserver: []}\nsub-rules: {app: ['MATCH,REJECT']}\nrules: ['SUB-RULE,(DOMAIN,example.org),app', 'MATCH,DIRECT']\n"
	profile, err := parseImportedProfile([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	got, err := renderImportedProfileSections(&profile)
	if err != nil || !strings.Contains(got, "sub-rules:") || !strings.Contains(got, "MATCH,REJECT") || !strings.Contains(profile.dnsResolverFields, "1.1.1.1") {
		t.Fatalf("lost sub-rules or DNS defaults: %v\n%s\n%s", err, got, profile.dnsResolverFields)
	}
	for _, bad := range []string{
		strings.Replace(input, ",app'", ",absent'", 1),
		strings.Replace(input, "MATCH,REJECT", "MATCH,"+LocalRoutingGroupPrefix+"hidden", 1),
	} {
		if _, err := InspectImportedProfile([]byte(bad)); err == nil {
			t.Fatalf("accepted broken sub-rule in %s", bad)
		}
	}
}

func TestImportedHTTPCacheHeadersAndAliases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profile.yaml")
	raw := `proxy-providers:
  a: &first {type: http, path: &shared ./nodes.yaml, url: https://example.com/nodes, header: {Authorization: [a-private-token]}}
  b: {<<: *first, header: {Authorization: [b-private-token]}}
  c: {type: http, url: https://example.com/other, path: *shared}
  file: {type: file, path: *shared}
  pathless: {type: http, url: https://example.com/nodes, header: {Authorization: [b-private-token]}}
rules: ['MATCH,DIRECT']
`
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	rendered, err := LoadImportedProfileSections(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Providers map[string]struct{ Path string } `yaml:"proxy-providers"`
	}
	if err := yaml.Unmarshal([]byte(rendered), &doc); err != nil {
		t.Fatal(err)
	}
	paths := map[string]bool{}
	for _, name := range []string{"a", "b", "c", "pathless"} {
		got := doc.Providers[name].Path
		if paths[got] || !strings.Contains(got, ".opensurge-") || strings.Contains(got, "private-token") {
			t.Fatalf("invalid HTTP path %s: %s", name, got)
		}
		paths[got] = true
	}
	if got := doc.Providers["file"].Path; got != filepath.Join(filepath.Dir(path), "nodes.yaml") {
		t.Fatalf("file alias rewritten to %q", got)
	}
}
