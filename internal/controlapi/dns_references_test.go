package controlapi

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"open-mihomo-gateway/internal/config"
	"open-mihomo-gateway/internal/mihomo"
)

const dnsReferenceSource = `dns:
  enable: true
  listen: 0.0.0.0:7874
  nameserver: [192.0.2.53]
  proxy-server-nameserver: [udp://127.0.0.1:7874]
rules: ['MATCH,DIRECT']
`

func TestDNSReferencePreviewWithoutOverlay(t *testing.T) {
	server := newTestServer(t)
	source, err := server.importReader("dns", "mihomo_profile", "file:dns.yaml", strings.NewReader(dnsReferenceSource))
	if err != nil {
		t.Fatal(err)
	}
	response := performAuthorized(server, http.MethodGet, "/api/v1/sources/"+source.ID+"/preview", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("preview: %d %s", response.Code, response.Body)
	}
	var preview ProfileOverlayPreview
	if err := json.Unmarshal(response.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.SourceYAML != dnsReferenceSource || preview.EffectiveProfileYAML != dnsReferenceSource {
		t.Fatal("preview changed the disabled-overlay source")
	}
	if len(preview.DNSReferences) != 2 {
		t.Fatalf("missing resolver diagnostics: %+v", preview.DNSReferences)
	}
	ref := preview.DNSReferences[1]
	if ref.Target != "udp://127.0.0.1:7874" || ref.Effective != "udp://127.0.0.1:1053" || ref.Service != "self" || ref.Source != "subscription" || ref.SourceDigest != source.Digest {
		t.Fatalf("wrong DNS reference: %+v", ref)
	}
	overlay := []byte("schema-version: 1\nenabled: true\ndns:\n  merge:\n    nameserver: [127.0.0.1:7874]\n")
	if err := server.store.SaveProfileOverlay(overlay); err != nil {
		t.Fatal(err)
	}
	response = performAuthorized(server, http.MethodGet, "/api/v1/sources/"+source.ID+"/preview", nil)
	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), "dns.nameserver[0]") || !strings.Contains(response.Body.String(), "global-overlay") {
		t.Fatalf("missing precise conflict diagnostic: %d %s", response.Code, response.Body)
	}
}

func TestLegacyDNSReferencesRecoverRawSourceEvenWhenOverlayUnchanged(t *testing.T) {
	server := newTestServer(t)
	source, err := server.importReader("dns", "mihomo_profile", "file:dns.yaml", strings.NewReader(dnsReferenceSource))
	if err != nil {
		t.Fatal(err)
	}
	overlay := []byte("schema-version: 1\nenabled: true\n")
	if err := server.store.SaveProfileOverlay(overlay); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(server.configPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Mihomo.ProfileMode = config.MihomoProfileModeImported
	cfg.Mihomo.Profile = filepath.Join(filepath.Dir(server.configPath), "legacy.yaml")
	cfg.Mihomo.ProfileSourceDigest = source.Digest
	cfg.Mihomo.ProfileOverlayDigest = mihomo.ProfileOverlayDigest(overlay)
	legacy := "dns:\n  nameserver: [192.0.2.53]\n  proxy-server-nameserver: [udp://127.0.0.1:7874]\nrules: ['MATCH,DIRECT']\n"
	if err := writeAtomic(cfg.Mihomo.Profile, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeAtomic(server.configPath, []byte(config.Render(cfg)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := mihomo.RenderConfig(cfg); err == nil || !strings.Contains(err.Error(), "original DNS listener metadata") {
		t.Fatalf("legacy render guessed a target: %v", err)
	}
	input, err := server.policyWorkspaceInput(PolicyWorkspaceRequest{Action: "read"})
	if err != nil || string(input.Source) != dnsReferenceSource {
		t.Fatalf("unchanged overlay bypassed DNS recovery: %v", err)
	}
	candidate, base, err := workspaceCandidate(server.configPath, cfg, input)
	if err != nil || base == nil || string(base.Source) != dnsReferenceSource {
		t.Fatalf("raw source not preserved across Helper candidate: %v", err)
	}
	final, err := mihomo.RenderConfig(candidate)
	if err != nil {
		t.Fatal(err)
	}
	refs, _ := mihomo.DNSReferenceBindings(final)
	if len(refs) != 2 || refs[1].Service != "self" {
		t.Fatalf("legacy DNS recovery failed: %+v", refs)
	}
	input.Source = nil
	if _, _, err := workspaceCandidate(server.configPath, cfg, input); err == nil || !strings.Contains(err.Error(), "raw source are unavailable") {
		t.Fatalf("missing source was guessed: %v", err)
	}
}

func TestSystemDNSEarlySourceDiagnosticsPreviewAndCustomDNSReplace(t *testing.T) {
	server := newTestServer(t)

	// 1. Common airport subscription with auxiliary/policy system resolvers is
	// automatically adapted and remains compatible with full diagnostics.
	adaptedYAML := `dns:
  nameserver: [https://doh.pub/dns-query]
  direct-nameserver: [system]
  nameserver-policy:
    'geosite:private': [system]
rules: ['MATCH,DIRECT']
`
	adaptedSource, err := server.importReader("Airport", "mihomo_profile", "file:airport.yaml", strings.NewReader(adaptedYAML))
	if err != nil {
		t.Fatal(err)
	}
	listedResp := performAuthorized(server, http.MethodGet, "/api/v1/sources", nil)
	if listedResp.Code != http.StatusOK {
		t.Fatalf("sources: %d %s", listedResp.Code, listedResp.Body)
	}
	var listed struct {
		Sources []Source `json:"sources"`
	}
	if err := json.Unmarshal(listedResp.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Sources) != 1 || !listed.Sources[0].OverlayCompatible || len(listed.Sources[0].SystemDNSAdaptations) != 2 {
		t.Fatalf("expected compatible adapted source with 2 adaptations, got %+v", listed.Sources)
	}
	previewResp := performAuthorized(server, http.MethodGet, "/api/v1/sources/"+adaptedSource.ID+"/preview", nil)
	if previewResp.Code != http.StatusOK {
		t.Fatalf("adapted preview: %d %s", previewResp.Code, previewResp.Body)
	}
	var okPreview ProfileOverlayPreview
	if err := json.Unmarshal(previewResp.Body.Bytes(), &okPreview); err != nil {
		t.Fatal(err)
	}
	if len(okPreview.SystemDNSAdaptations) != 2 || len(okPreview.Blockers) != 0 {
		t.Fatalf("unexpected adapted preview: %+v", okPreview)
	}

	// 2. Unadaptable sole primary system nameserver is flagged early on the
	// source card and still returns source/effective YAML in the 422 preview.
	blockedYAML := `dns:
  nameserver: [system]
  nameserver-policy:
    'geosite:private': [system]
rules: ['MATCH,DIRECT']
`
	blockedSource, err := server.importReader("Strict", "mihomo_profile", "file:strict.yaml", strings.NewReader(blockedYAML))
	if err != nil {
		t.Fatal(err)
	}
	listedResp = performAuthorized(server, http.MethodGet, "/api/v1/sources", nil)
	if err := json.Unmarshal(listedResp.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	var strict Source
	for _, item := range listed.Sources {
		if item.ID == blockedSource.ID {
			strict = item
		}
	}
	if strict.OverlayCompatible || !strict.DNSConflict || !strings.Contains(strict.OverlayValidation, `dns.nameserver[0]="system"`) {
		t.Fatalf("expected early exact blocker on source card, got %+v", strict)
	}
	blockedPreviewResp := performAuthorized(server, http.MethodGet, "/api/v1/sources/"+blockedSource.ID+"/preview", nil)
	if blockedPreviewResp.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for blocked preview, got %d %s", blockedPreviewResp.Code, blockedPreviewResp.Body)
	}
	var blockedEnvelope struct {
		Error   struct{ Code, Message string } `json:"error"`
		Preview *ProfileOverlayPreview         `json:"preview"`
	}
	if err := json.Unmarshal(blockedPreviewResp.Body.Bytes(), &blockedEnvelope); err != nil {
		t.Fatal(err)
	}
	if blockedEnvelope.Preview == nil || len(blockedEnvelope.Preview.Blockers) != 1 || blockedEnvelope.Preview.SourceYAML != blockedYAML || blockedEnvelope.Preview.EffectiveProfileYAML == "" {
		t.Fatalf("blocked preview missing diagnostic YAML/blockers: %+v", blockedEnvelope)
	}

	// 3. Enabling Custom DNS replace mode clears the subscription DNS conflict
	// and flips the source card back to compatible immediately.
	_, revision, err := server.loadCustomDNS()
	if err != nil {
		t.Fatal(err)
	}
	replaceDoc := mihomo.CustomDNSDocument{
		SchemaVersion: 1,
		Enabled:       true,
		Mode:          mihomo.CustomDNSModeReplace,
		YAML:          "hosts: {}\ndns:\n  nameserver: [223.5.5.5, 119.29.29.29]\n",
	}
	if err := server.store.saveCustomDNS(replaceDoc, revision); err != nil {
		t.Fatal(err)
	}
	listedResp = performAuthorized(server, http.MethodGet, "/api/v1/sources", nil)
	if err := json.Unmarshal(listedResp.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	for _, item := range listed.Sources {
		if item.ID == blockedSource.ID {
			strict = item
		}
	}
	if !strict.OverlayCompatible || strict.DNSConflict {
		t.Fatalf("replace mode did not unblock strict source: %+v", strict)
	}
	unblockedPreviewResp := performAuthorized(server, http.MethodGet, "/api/v1/sources/"+blockedSource.ID+"/preview", nil)
	if unblockedPreviewResp.Code != http.StatusOK {
		t.Fatalf("replace mode preview failed: %d %s", unblockedPreviewResp.Code, unblockedPreviewResp.Body)
	}
	var unblockedPreview ProfileOverlayPreview
	if err := json.Unmarshal(unblockedPreviewResp.Body.Bytes(), &unblockedPreview); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(unblockedPreview.FinalMihomoYAML, "223.5.5.5") || strings.Contains(unblockedPreview.FinalMihomoYAML, "geosite:private") {
		t.Fatalf("replace mode final YAML unexpected:\n%s", unblockedPreview.FinalMihomoYAML)
	}
}

func TestSystemDNSNodeBootstrapSourceDiagnostics(t *testing.T) {
	server := newTestServer(t)
	for _, tc := range []struct {
		name, ns   string
		compatible bool
	}{
		{"direct", "1.1.1.1", true}, {"needs-proxy", "https://resolver.example/dns-query#PROXY", false},
		{"dot", "tls://223.5.5.5", true}, {"doh", "https://223.5.5.5/dns-query", true},
	} {
		raw := "dns:\n  nameserver: [" + tc.ns + "]\n  respect-rules: true\n  proxy-server-nameserver: [system]\nrules: ['MATCH,DIRECT']\n"
		source, err := server.importReader(tc.name, "mihomo_profile", "file:"+tc.name+".yaml", strings.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		card := server.decorateSourceStates([]Source{source})[0]
		preview := performAuthorized(server, http.MethodGet, "/api/v1/sources/"+source.ID+"/preview", nil)
		if card.OverlayCompatible != tc.compatible {
			t.Fatal(card)
		}
		if tc.compatible {
			if preview.Code != 200 || len(card.SystemDNSAdaptations) != 1 || card.SystemDNSAdaptations[0].Action != "temporary_bootstrap" || card.SystemDNSAdaptations[0].Effective != tc.ns || !strings.Contains(preview.Body.String(), "temporary_bootstrap") {
				t.Fatal(preview.Body.String())
			}
		} else if preview.Code != 422 || !strings.Contains(card.OverlayValidation, "dns.proxy-server-nameserver[0]") || !strings.Contains(preview.Body.String(), "dns.respect-rules") || !strings.Contains(preview.Body.String(), "source_yaml") {
			t.Fatal(preview.Body.String())
		}
	}
}
