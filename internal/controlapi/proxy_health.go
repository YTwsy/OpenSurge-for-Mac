package controlapi

import (
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"open-mihomo-gateway/internal/config"
	"open-mihomo-gateway/internal/mihomo"
)

const proxyHealthConcurrency = 6

type ProxyHealthResponse struct {
	SchemaVersion int                  `json:"schema_version"`
	TestURL       string               `json:"test_url"`
	Proxies       []mihomo.ProxyHealth `json:"proxies"`
}

type ProxyHealthTestRequest struct {
	Names []string `json:"names"`
}

type ProxyHealthTestResponse struct {
	SchemaVersion int                       `json:"schema_version"`
	TestURL       string                    `json:"test_url"`
	Results       []mihomo.ProxyDelayResult `json:"results"`
}

func (s *Server) handleProxyHealth(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.LoadRuntime(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	snapshot, err := s.fetchProxyHealth(r.Context(), cfg)
	if err != nil {
		writeError(w, http.StatusBadGateway, "mihomo_unavailable", err.Error())
		return
	}
	snapshot.Proxies = mihomo.VisibleProxyHealth(snapshot.Proxies)
	writeJSON(w, http.StatusOK, ProxyHealthResponse{SchemaVersion: SchemaVersion, TestURL: snapshot.TestURL, Proxies: snapshot.Proxies})
}

func (s *Server) handleProxyHealthTests(w http.ResponseWriter, r *http.Request) {
	var request ProxyHealthTestRequest
	if err := decodeJSON(r, &request, 128<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	names := uniqueProxyNames(request.Names)
	if len(names) == 0 || len(names) > 128 {
		writeError(w, http.StatusUnprocessableEntity, "invalid_proxy_names", "choose between 1 and 128 current proxies")
		return
	}
	cfg, err := config.LoadRuntime(s.configPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "config_invalid", err.Error())
		return
	}
	snapshot, err := s.fetchProxyHealth(r.Context(), cfg)
	if err != nil {
		writeError(w, http.StatusBadGateway, "mihomo_unavailable", err.Error())
		return
	}
	snapshot.Proxies = mihomo.VisibleProxyHealth(snapshot.Proxies)
	names, available := resolveProxyTests(snapshot.Proxies, names)
	if available == nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid_proxy_names", "one or more proxies are unavailable or cannot be tested")
		return
	}

	results := make([]mihomo.ProxyDelayResult, len(names))
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range min(proxyHealthConcurrency, len(names)) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := range jobs {
				proxy := available[names[index]]
				testURL, timeout := proxyHealthProbe(proxy, snapshot.TestURL)
				results[index] = s.measureProxyDelay(r.Context(), cfg, proxy, testURL, timeout)
			}
		}()
	}
	for index := range names {
		jobs <- index
	}
	close(jobs)
	workers.Wait()
	writeJSON(w, http.StatusOK, ProxyHealthTestResponse{SchemaVersion: SchemaVersion, TestURL: snapshot.TestURL, Results: results})
}

func proxyHealthProbe(proxy mihomo.ProxyHealth, defaultURL string) (string, time.Duration) {
	if proxy.Role == "exit_node" {
		return mihomo.DefaultTailscaleExitNodeTestURL, mihomo.DefaultTailscaleExitNodeTestTimeout
	}
	return defaultURL, 5 * time.Second
}

// Resolve only against the live, visible snapshot. Older clients may send
// the exact name for a unique provider leaf. Never pick a provider by order.
func resolveProxyTests(proxies []mihomo.ProxyHealth, requested []string) ([]string, map[string]mihomo.ProxyHealth) {
	available := make(map[string]mihomo.ProxyHealth, len(proxies))
	aliases := make(map[string]string)
	for _, proxy := range proxies {
		key := proxy.ProbeKey()
		if _, exists := available[key]; exists {
			// A literal user name colliding with a probe ID is ambiguous.
			available[key] = mihomo.ProxyHealth{}
		} else {
			available[key] = proxy
		}
		if proxy.ProbeID != "" {
			if _, seen := aliases[proxy.Name]; seen {
				aliases[proxy.Name] = ""
			} else {
				aliases[proxy.Name] = key
			}
		}
	}
	keys := make([]string, 0, len(requested))
	for _, key := range requested {
		if _, exists := available[key]; !exists {
			key = aliases[key]
		}
		if key == "" || !available[key].Probeable {
			return nil, nil
		}
		keys = append(keys, key)
	}
	return uniqueProxyNames(keys), available
}

func uniqueProxyNames(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	names := make([]string, 0, len(values))
	for _, name := range values {
		if strings.TrimSpace(name) == "" {
			continue
		}
		if _, exists := seen[name]; exists {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
