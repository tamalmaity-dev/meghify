package api

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// Instance (General) settings: the public URL this panel is reachable at,
// the instance display name, and its public network addresses. The URL
// starts life as PANEL_PUBLIC_URL in the environment; saving one here
// stores a database override that takes effect immediately (session
// cookie Secure flag, GitHub webhook/redirect URLs, suggested domains)
// and survives restarts. Clearing it falls back to the environment value.
const (
	settingPublicURL  = "instance.public_url"
	settingName       = "instance.name"
	settingPublicIPv4 = "instance.public_ipv4"
	settingPublicIPv6 = "instance.public_ipv6"
)

// publicURL returns the effective panel base URL: the Settings override
// when set, otherwise the PANEL_PUBLIC_URL environment value.
func (s *Server) publicURL(ctx context.Context) string {
	if s.store != nil {
		if v, err := s.store.GetSetting(ctx, settingPublicURL); err == nil && strings.TrimSpace(v) != "" {
			return strings.TrimRight(strings.TrimSpace(v), "/")
		}
	}
	if s.cfg != nil {
		return strings.TrimRight(strings.TrimSpace(s.cfg.PublicURL), "/")
	}
	return ""
}

type instanceSettingsResponse struct {
	PublicURL         string `json:"publicUrl"`
	PublicURLOverride bool   `json:"publicUrlOverride"`
	EnvPublicURL      string `json:"envPublicUrl,omitempty"`
	InstanceName      string `json:"instanceName"`
	PublicIPv4        string `json:"publicIpv4,omitempty"`
	PublicIPv6        string `json:"publicIpv6,omitempty"`
}

func (s *Server) instanceSettingsSnapshot(ctx context.Context) instanceSettingsResponse {
	resp := instanceSettingsResponse{}
	if s.cfg != nil {
		resp.EnvPublicURL = strings.TrimRight(strings.TrimSpace(s.cfg.PublicURL), "/")
	}
	resp.PublicURL = s.publicURL(ctx)
	resp.PublicURLOverride = resp.EnvPublicURL != "" && resp.PublicURL != resp.EnvPublicURL
	if s.store != nil {
		if v, err := s.store.GetSetting(ctx, settingName); err == nil {
			resp.InstanceName = strings.TrimSpace(v)
		}
		if v, err := s.store.GetSetting(ctx, settingPublicIPv4); err == nil {
			resp.PublicIPv4 = strings.TrimSpace(v)
		}
		if v, err := s.store.GetSetting(ctx, settingPublicIPv6); err == nil {
			resp.PublicIPv6 = strings.TrimSpace(v)
		}
		// An override equal to the env value is still an override; detect
		// it directly so the UI hint stays truthful after a save.
		if v, err := s.store.GetSetting(ctx, settingPublicURL); err == nil && strings.TrimSpace(v) != "" {
			resp.PublicURLOverride = true
		}
	}
	return resp
}

// instanceSettings returns the effective General settings.
func (s *Server) instanceSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.instanceSettingsSnapshot(r.Context()))
}

type updateInstanceSettingsRequest struct {
	PublicURL    string `json:"publicUrl"`
	InstanceName string `json:"instanceName"`
	PublicIPv4   string `json:"publicIpv4"`
	PublicIPv6   string `json:"publicIpv6"`
}

// updateInstanceSettings validates and stores the General settings.
func (s *Server) updateInstanceSettings(w http.ResponseWriter, r *http.Request) {
	var body updateInstanceSettingsRequest
	if err := decode(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	publicURL, err := normalizePublicURL(body.PublicURL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(body.InstanceName)
	if len([]rune(name)) > 40 {
		writeError(w, http.StatusBadRequest, "instance name must be at most 40 characters")
		return
	}
	for _, ch := range name {
		if unicode.IsControl(ch) {
			writeError(w, http.StatusBadRequest, "instance name contains control characters")
			return
		}
	}
	ipv4, err := normalizeIPField(body.PublicIPv4, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ipv6, err := normalizeIPField(body.PublicIPv6, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx := r.Context()
	for key, value := range map[string]string{
		settingPublicURL:  publicURL,
		settingName:       name,
		settingPublicIPv4: ipv4,
		settingPublicIPv6: ipv6,
	} {
		if err := s.store.SetSetting(ctx, key, value); err != nil {
			mapError(w, err)
			return
		}
	}
	s.audit(ctx, r, "instance.settings", "instance", "panel", map[string]any{
		"publicUrl":    publicURL,
		"instanceName": name,
	})
	writeJSON(w, http.StatusOK, s.instanceSettingsSnapshot(ctx))
}

// normalizePublicURL validates an origin-only URL (scheme + host, optional
// port) and returns it without a trailing slash. Empty clears the override.
func normalizePublicURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("instance URL is not a valid URL: %v", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("instance URL must start with http:// or https://")
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return "", fmt.Errorf("instance URL must include a host, e.g. https://panel.example.com")
	}
	if parsed.User != nil {
		return "", fmt.Errorf("instance URL must not contain credentials")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("instance URL must not contain a query or fragment")
	}
	if path := strings.Trim(parsed.Path, "/"); path != "" {
		return "", fmt.Errorf("instance URL must be an origin without a path, e.g. https://panel.example.com")
	}
	return scheme + "://" + parsed.Host, nil
}

func normalizeIPField(raw string, wantV6 bool) (string, error) {
	raw = strings.TrimSpace(raw)
	label := "public IPv4"
	if wantV6 {
		label = "public IPv6"
	}
	if raw == "" {
		return "", nil
	}
	ip := net.ParseIP(raw)
	if ip == nil {
		return "", fmt.Errorf("%s %q is not a valid IP address", label, raw)
	}
	if wantV6 != (ip.To4() == nil) {
		if wantV6 {
			return "", fmt.Errorf("%s %q is not an IPv6 address", label, raw)
		}
		return "", fmt.Errorf("%s %q is not an IPv4 address", label, raw)
	}
	return ip.String(), nil
}

// --- public address detection ------------------------------------------------

// Echo services queried (in order) for this server's public addresses.
// Variables so tests can point them at a local server.
var (
	publicIPv4EchoURLs = []string{
		"https://api.ipify.org",
		"https://icanhazip.com",
		"https://checkip.amazonaws.com",
	}
	publicIPv6EchoURLs = []string{
		"https://api6.ipify.org",
		"https://icanhazip.com",
	}
)

// detectNetworkAddresses asks public echo services what IP this server
// egresses from. Results are returned for the operator to review and save;
// detection alone persists nothing.
func (s *Server) detectNetworkAddresses(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ipv4 := fetchPublicIP(ctx, publicIPv4EchoURLs, false)
	if ipv4 == "" {
		ipv4 = s.panelIPv4(ctx)
	}
	ipv6 := fetchPublicIP(ctx, publicIPv6EchoURLs, true)
	if ipv4 == "" && ipv6 == "" {
		writeError(w, http.StatusBadGateway,
			"could not detect public IP addresses (outbound internet from the server may be unavailable); enter them manually")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"ipv4": ipv4,
		"ipv6": ipv6,
	})
}

func fetchPublicIP(ctx context.Context, urls []string, wantV6 bool) string {
	client := &http.Client{Timeout: 5 * time.Second}
	for _, rawURL := range urls {
		reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
		if err != nil {
			cancel()
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 128))
		_ = resp.Body.Close()
		cancel()
		if resp.StatusCode != http.StatusOK {
			continue
		}
		ip := net.ParseIP(strings.TrimSpace(string(body)))
		if ip == nil {
			continue
		}
		if wantV6 != (ip.To4() == nil) {
			continue
		}
		return ip.String()
	}
	return ""
}
