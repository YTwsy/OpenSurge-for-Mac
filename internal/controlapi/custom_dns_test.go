package controlapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"open-mihomo-gateway/internal/config"
	"open-mihomo-gateway/internal/dhcp"
	"open-mihomo-gateway/internal/mihomo"
	"open-mihomo-gateway/internal/runtime"
)

func customDNSTestDocument() mihomo.CustomDNSDocument {
	return mihomo.CustomDNSDocument{SchemaVersion: 1, Enabled: true, YAML: "hosts: {nas.home.arpa: 192.0.2.8}\ndns: {fake-ip-filter: ['+.corp.example']}\n"}
}

func TestCustomDNSDefaultUpstreamWarning(t *testing.T) {
	server := newTestServer(t)
	for _, tc := range []struct {
		mode, yaml string
		want       bool
	}{
		{"merge", "dns: {}", false},
		{"replace", "hosts: {example.org: 192.0.2.1}", true},
		{"replace", "dns: {default-nameserver: [9.9.9.9]}", true},
		{"replace", "dns: {nameserver: [9.9.9.9]}", false},
	} {
		_, revision, err := server.loadCustomDNS()
		if err != nil {
			t.Fatal(err)
		}
		doc := mihomo.CustomDNSDocument{SchemaVersion: 1, Enabled: true, Mode: tc.mode, YAML: tc.yaml}
		if err := server.store.saveCustomDNS(doc, revision); err != nil {
			t.Fatal(err)
		}
		got, err := server.customDNSResponse()
		if err != nil || got.UsesDefaultUpstreams != tc.want {
			t.Fatalf("doc=%+v response=%+v err=%v", doc, got, err)
		}
	}
}

func TestCustomDNSStoreCASAndAPI(t *testing.T) {
	server := newTestServer(t)
	response := performAuthorized(server, http.MethodGet, "/api/v1/custom-dns", nil)
	if response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	var original CustomDNSResponse
	if err := json.Unmarshal(response.Body.Bytes(), &original); err != nil {
		t.Fatal(err)
	}
	if original.Document.Enabled || original.Revision == "" {
		t.Fatalf("unexpected default: %+v", original)
	}
	save := func(doc mihomo.CustomDNSDocument, revision string) *httptest.ResponseRecorder {
		payload, _ := json.Marshal(doc)
		request := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:61767/api/v1/custom-dns", bytes.NewReader(payload))
		request.Host = "127.0.0.1:61767"
		request.Header.Set("Authorization", "Bearer "+server.token)
		request.Header.Set("If-Match", `"`+revision+`"`)
		recorder := httptest.NewRecorder()
		server.Handler().ServeHTTP(recorder, request)
		return recorder
	}
	before := fileDigest(server.configPath)
	response = save(customDNSTestDocument(), original.Revision)
	if response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	if before != fileDigest(server.configPath) {
		t.Fatal("saving draft modified desired gateway config")
	}
	var saved CustomDNSResponse
	_ = json.Unmarshal(response.Body.Bytes(), &saved)
	if saved.Applied || saved.Desired || saved.Hosts != 1 {
		t.Fatalf("draft marked applied: %+v", saved)
	}
	if response = save(original.Document, original.Revision); response.Code != http.StatusConflict {
		t.Fatalf("stale save accepted: %s", response.Body.String())
	}
	invalid := customDNSTestDocument()
	invalid.YAML = "dns: {listen: ':53'}"
	if response = save(invalid, saved.Revision); response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid save accepted: %s", response.Body.String())
	}
	_, revision, err := server.loadCustomDNS()
	if err != nil || revision != saved.Revision {
		t.Fatalf("failed save changed draft: %v", err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			doc := customDNSTestDocument()
			doc.YAML = "hosts: {other.example: 192.0.2.9}"
			if n == 1 {
				doc.Enabled = false
			}
			results <- server.store.saveCustomDNS(doc, revision)
		}(i)
	}
	wg.Wait()
	close(results)
	success, conflicts := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, errCustomDNSRevision) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatalf("CAS success=%d conflicts=%d", success, conflicts)
	}
}

func TestCustomDNSImportAndPreviewDoNotSave(t *testing.T) {
	server := newTestServer(t)
	_, revision, _ := server.loadCustomDNS()
	before := fileDigest(server.configPath)
	payload, _ := json.Marshal(map[string]any{"document": customDNSTestDocument(), "format": "hosts", "content": "192.0.2.10 other.home.arpa\n"})
	response := performAuthorized(server, http.MethodPost, "/api/v1/custom-dns/import", payload)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "other.home.arpa") {
		t.Fatal(response.Body.String())
	}
	var imported struct {
		Document mihomo.CustomDNSDocument `json:"document"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &imported); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(imported.Document.YAML, "nas.home.arpa") || !strings.Contains(imported.Document.YAML, "corp.example") {
		t.Fatal(imported.Document.YAML)
	}
	payload, _ = json.Marshal(customDNSTestDocument())
	response = performAuthorized(server, http.MethodPost, "/api/v1/custom-dns/preview", payload)
	if response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	var preview CustomDNSPreview
	if err := json.Unmarshal(response.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview.FinalYAML, "nas.home.arpa") || len(preview.Changes) == 0 {
		t.Fatalf("preview missing composed DNS: %s", response.Body.String())
	}
	_, after, _ := server.loadCustomDNS()
	if after != revision || before != fileDigest(server.configPath) {
		t.Fatal("import/preview modified draft or gateway config")
	}
	entries, _ := filepath.Glob(filepath.Join(server.store.Dir(), ".custom-dns-preview-*"))
	if len(entries) != 0 {
		t.Fatal("preview leaked temporary files")
	}
	bad := customDNSTestDocument()
	bad.YAML = "hosts: {lease.lan: 192.0.2.9}"
	payload, _ = json.Marshal(bad)
	response = performAuthorized(server, http.MethodPost, "/api/v1/custom-dns/preview", payload)
	if response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	_ = json.Unmarshal(response.Body.Bytes(), &preview)
	if len(preview.Blockers) == 0 {
		t.Fatal("preview did not report DHCP boundary")
	}
}

func TestCustomDNSWorkspaceEnableDisableAndSnapshot(t *testing.T) {
	for _, hasSource := range []bool{false, true} {
		for _, hasOverlay := range []bool{false, true} {
			name := "managed"
			if hasSource {
				name = "imported"
			}
			if hasOverlay {
				name += "-overlay"
			}
			t.Run(name, func(t *testing.T) {
				path, cfg := workspaceCandidateTestConfig(t)
				cfg.Transparent.Mode = "tun"
				cfg.Transparent.TUNAutoRoute = true
				cfg.LocalSystemDNS.Enabled = true
				raw := []byte("dns: {nameserver: [1.1.1.1]}\nrules: ['MATCH,DIRECT']\n")
				if hasSource {
					cfg.Mihomo.ProfileMode = config.MihomoProfileModeImported
					cfg.Mihomo.Profile = filepath.Join(filepath.Dir(path), "source.yaml")
					if err := writeAtomic(cfg.Mihomo.Profile, raw, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				doc := customDNSTestDocument()
				input := PolicyWorkspaceInput{CustomDNS: &doc}
				if hasOverlay {
					input.Overlay = []byte(policyWorkspaceOverlayFixture)
				}
				candidate, base, err := workspaceCandidate(path, cfg, input)
				if err != nil {
					t.Fatal(err)
				}
				if candidate.Mihomo.ProfileCustomDNSDigest == "" || base == nil {
					t.Fatalf("custom-only not materialized: %+v", candidate.Mihomo)
				}
				rendered, err := mihomo.RenderConfig(candidate)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(rendered, "nas.home.arpa") {
					t.Fatal(rendered)
				}
				lan, err := dhcp.RenderConfig(candidate, runtime.NewPaths(candidate))
				if err != nil || !strings.Contains(lan, "no-hosts") {
					t.Fatalf("LAN hosts ownership: %v %s", err, lan)
				}
				data, _ := json.Marshal(base)
				if err := writeAtomic(policyWorkspaceBasePath(candidate), data, 0o600); err != nil {
					t.Fatal(err)
				}
				twice, _, err := workspaceCandidate(path, candidate, input)
				if err != nil || twice.Mihomo.Profile != candidate.Mihomo.Profile {
					t.Fatalf("repeated composition changed: %v", err)
				}
				changed := candidate
				changed.DHCP.Domain = "home.arpa"
				if _, _, err = workspaceCandidate(path, changed, input); err == nil {
					t.Fatal("DHCP namespace change bypassed guard")
				}
				doc.Enabled = false
				disabled, _, err := workspaceCandidate(path, candidate, input)
				if err != nil {
					t.Fatal(err)
				}
				final, err := mihomo.RenderConfig(disabled)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(final, "nas.home.arpa") || disabled.Mihomo.ProfileCustomDNSDigest != "" {
					t.Fatal("disabling did not restore inherited DNS")
				}
				lan, err = dhcp.RenderConfig(disabled, runtime.NewPaths(disabled))
				if err != nil || strings.Contains(lan, "no-hosts") {
					t.Fatal("disabled DNS retained no-hosts")
				}
				if hasSource {
					after, _ := os.ReadFile(cfg.Mihomo.Profile)
					if !bytes.Equal(after, raw) {
						t.Fatal("raw source changed")
					}
				}
			})
		}
	}
}

// v0.3.5 allowed empty nameserver lists even on a disabled draft. These
// revisions were produced by its actual Store, before the mode field existed.
func TestCustomDNSLegacyEmptyNameserverRecovery(t *testing.T) {
	for _, tc := range []struct {
		enabled  bool
		revision string
	}{
		{false, "f065b9e455f7a472bed317c5aac92b7768a0a6b3a8a3dc9513608648606f2d2c"},
		{true, "1312a598b5a7cd2388d1fef45a20183cace1d038be2f227b83be4b6dc47286e2"},
	} {
		server := newTestServer(t)
		legacy := mihomo.CustomDNSDocument{SchemaVersion: 1, Enabled: tc.enabled, YAML: "dns: {nameserver: []}\n"}
		raw, _ := json.Marshal(legacy)
		path := filepath.Join(server.store.Dir(), "custom-dns.json")
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		response := performAuthorized(server, http.MethodGet, "/api/v1/custom-dns", nil)
		var result CustomDNSResponse
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Revision != tc.revision || !result.EmptyNameserver || result.Document != legacy {
			t.Fatalf("bad legacy response: %s", response.Body.String())
		}
		after, _ := os.ReadFile(path)
		if !bytes.Equal(after, raw) {
			t.Fatal("GET rewrote the stored draft")
		}
		source, err := server.importReader("Ordinary", "mihomo_profile", "file:test.yaml", strings.NewReader("rules: ['MATCH,DIRECT']\n"))
		if err != nil {
			t.Fatal(err)
		}
		listed := server.decorateSourceStates([]Source{source})
		if listed[0].OverlayCompatible == tc.enabled {
			t.Fatalf("disabled drafts must not block other sources; enabled empty candidates must: %+v", listed)
		}
		if tc.enabled {
			if err := server.store.saveCustomDNS(legacy, tc.revision); err == nil {
				t.Fatal("accepted an empty enabled candidate")
			}
			response = performAuthorized(server, http.MethodPost, "/api/v1/custom-dns/preview", raw)
			if response.Code != 422 {
				t.Fatalf("bad legacy preview %d", response.Code)
			}
		}
		fixed, _, err := mihomo.ImportCustomDNS(legacy, "yaml", []byte("dns: {nameserver: [1.1.1.1]}\n"))
		if err != nil {
			t.Fatal(err)
		}
		fixed.Enabled = true
		if err := server.store.saveCustomDNS(fixed, "stale"); !errors.Is(err, errCustomDNSRevision) {
			t.Fatal("revision guard lost", err)
		}
		if err := server.store.saveCustomDNS(fixed, tc.revision); err != nil {
			t.Fatal(err)
		}
		saved, err := server.customDNSResponse()
		if err != nil || saved.EmptyNameserver || saved.Revision != "7f40a49045aa76a09e1e4c327817c1c1ab78f28c2c72a3d7f408fc928597bd16" || !server.decorateSourceStates([]Source{source})[0].OverlayCompatible {
			t.Fatalf("repair did not preserve v0.3.5 digest or compatibility: %+v %v", saved, err)
		}
	}
}

func TestCustomDNSConflictPreviewTargetsOnlySelectedSnapshot(t *testing.T) {
	server := newTestServer(t)
	cfg := writeDNSPreviewAppliedBase(t, server.configPath, true)
	const raw = "hosts: {other.example: 192.0.2.88}\ndns: {nameserver: ['system#PROXY']}\nproxies: [{name: private, type: http, server: 192.0.2.1, port: 8080, password: target-private-secret}]\nrules: ['MATCH,DIRECT']\n"
	source, err := server.importReader("Other", "mihomo_profile", "file:other.yaml", strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	before := map[string]string{}
	for _, path := range []string{server.configPath, policyWorkspaceBasePath(cfg), cfg.Mihomo.Profile, source.SnapshotPath} {
		before[path] = fileDigest(path)
	}
	_, rev, _ := server.loadCustomDNS()
	url := "/api/v1/custom-dns/preview?source_id=" + source.ID + "&source_digest=" + source.Digest
	doc := mihomo.DefaultCustomDNSDocument()
	for _, replace := range []bool{false, true} {
		if replace {
			doc.Enabled = true
			doc.Mode = "replace"
			doc.YAML = "dns: {nameserver: [9.9.9.9]}\n"
		}
		payload, _ := json.Marshal(doc)
		res := performAuthorized(server, http.MethodPost, url, payload)
		var p CustomDNSPreview
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &p) != nil || !strings.Contains(p.BaseYAML, "other.example") || strings.Contains(res.Body.String(), "private-secret") {
			t.Fatalf("wrong preview: %s", res.Body.String())
		}
		if replace {
			if len(p.Blockers) != 0 || !strings.Contains(p.FinalYAML, "9.9.9.9") || !strings.Contains(p.FinalYAML, "other.example") {
				t.Fatal(res.Body.String())
			}
		} else if len(p.Blockers) != 1 || !strings.Contains(p.Blockers[0], "dns.nameserver[0]") {
			t.Fatal(res.Body.String())
		}
	}
	for path, digest := range before {
		if fileDigest(path) != digest {
			t.Fatalf("preview changed %s", path)
		}
	}
	if _, after, _ := server.loadCustomDNS(); after != rev {
		t.Fatal("preview saved draft")
	}
	assertNoDNSPreviewFiles(t, cfg.Runtime.Dir)
	input, err := server.customDNSPreviewInput(source.ID, source.Digest)
	if err != nil {
		t.Fatal(err)
	}
	input.CustomDNS = &doc
	if _, _, err := workspaceCandidate(server.configPath, cfg, input); err == nil {
		t.Fatal("preview-only snapshot accepted for deployment")
	}
	payload, _ := json.Marshal(doc)
	for _, invalid := range []string{url + "stale", "/api/v1/custom-dns/preview?source_id=unknown"} {
		if res := performAuthorized(server, http.MethodPost, invalid, payload); res.Code != 422 {
			t.Fatalf("accepted stale target: %s", res.Body.String())
		}
	}
	if err := os.WriteFile(source.SnapshotPath, []byte("rules: ['MATCH,DIRECT']\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if res := performAuthorized(server, http.MethodPost, url, payload); res.Code != 422 {
		t.Fatalf("accepted changed snapshot: %s", res.Body.String())
	}
}
