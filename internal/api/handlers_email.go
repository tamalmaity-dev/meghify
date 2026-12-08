package api

import (
	"fmt"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strings"

	"github.com/tamalmaity-dev/meghify/internal/notify"
)

// Email notification settings (Settings → Email). The SMTP password is
// sealed at rest and never returned; an empty password field on save keeps
// the stored one unless clearPassword is set.

func (s *Server) emailService() *notify.Service {
	if s.notifier != nil {
		return s.notifier
	}
	if s.auth != nil {
		return notify.New(s.store, s.auth.Open, s.auth.Seal, s.logger)
	}
	return notify.New(s.store, nil, nil, s.logger)
}

type emailSettingsResponse struct {
	Enabled                 bool     `json:"enabled"`
	Mode                    string   `json:"mode"`
	Host                    string   `json:"host"`
	Port                    int      `json:"port"`
	Encryption              string   `json:"encryption"`
	Username                string   `json:"username"`
	PasswordSet             bool     `json:"passwordSet"`
	FromAddress             string   `json:"fromAddress"`
	FromName                string   `json:"fromName"`
	Recipients              []string `json:"recipients"`
	DirectDomain            string   `json:"directDomain"`
	DKIMSelector            string   `json:"dkimSelector"`
	DKIMPublicKey           string   `json:"dkimPublicKey,omitempty"`
	DkimDNSName             string   `json:"dkimDnsName,omitempty"`
	DkimDNSValue            string   `json:"dkimDnsValue,omitempty"`
	HasDKIMKey              bool     `json:"hasDkimKey"`
	NotifyDeploymentSuccess bool     `json:"notifyDeploymentSuccess"`
	NotifyDeploymentFailure bool     `json:"notifyDeploymentFailure"`
	NotifyResourceGuard     bool     `json:"notifyResourceGuard"`
	NotifyMalwareFindings   bool     `json:"notifyMalwareFindings"`
}

func emailResponse(cfg notify.Config) emailSettingsResponse {
	recipients := cfg.Recipients
	if recipients == nil {
		recipients = []string{}
	}
	resp := emailSettingsResponse{
		Enabled:                 cfg.Enabled,
		Mode:                    cfg.Mode,
		DirectDomain:            cfg.DirectDomain,
		DKIMSelector:            cfg.DKIMSelector,
		DKIMPublicKey:           cfg.DKIMPublicPEM,
		HasDKIMKey:              cfg.DKIMPrivatePEM != "",
		Host:                    cfg.Host,
		Port:                    cfg.Port,
		Encryption:              cfg.Encryption,
		Username:                cfg.Username,
		PasswordSet:             cfg.Password != "",
		FromAddress:             cfg.FromAddress,
		FromName:                cfg.FromName,
		Recipients:              recipients,
		NotifyDeploymentSuccess: cfg.NotifyDeploymentSuccess,
		NotifyDeploymentFailure: cfg.NotifyDeploymentFailure,
		NotifyResourceGuard:     cfg.NotifyResourceGuard,
		NotifyMalwareFindings:   cfg.NotifyMalwareFindings,
	}
	if cfg.DKIMPublicPEM != "" && cfg.DirectDomain != "" {
		selector := cfg.DKIMSelector
		if selector == "" {
			selector = "meghify"
		}
		resp.DkimDNSName = selector + "._domainkey." + cfg.DirectDomain
		resp.DkimDNSValue = notify.DKIMDNSValue(cfg.DKIMPublicPEM)
	}
	return resp
}

func (s *Server) emailSettings(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.emailService().LoadConfig(r.Context())
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, emailResponse(cfg))
}

type emailSettingsRequest struct {
	Enabled       bool     `json:"enabled"`
	Mode          string   `json:"mode"`
	DirectDomain  string   `json:"directDomain"`
	DKIMSelector  string   `json:"dkimSelector"`
	Host          string   `json:"host"`
	Port          int      `json:"port"`
	Encryption    string   `json:"encryption"`
	Username      string   `json:"username"`
	Password      string   `json:"password"`
	ClearPassword bool     `json:"clearPassword"`
	FromAddress   string   `json:"fromAddress"`
	FromName      string   `json:"fromName"`
	Recipients    []string `json:"recipients"`
	// RecipientsText is a tolerated alias for recipients (a single
	// comma/newline-separated string), kept so a cached older settings
	// page that still posts its textarea field keeps working.
	RecipientsText          string `json:"recipientsText"`
	NotifyDeploymentSuccess bool   `json:"notifyDeploymentSuccess"`
	NotifyDeploymentFailure bool   `json:"notifyDeploymentFailure"`
	NotifyResourceGuard     bool   `json:"notifyResourceGuard"`
	NotifyMalwareFindings   bool   `json:"notifyMalwareFindings"`
}

func (s *Server) updateEmailSettings(w http.ResponseWriter, r *http.Request) {
	var body emailSettingsRequest
	if err := decode(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg := notify.Config{
		Enabled:                 body.Enabled,
		Mode:                    strings.ToLower(strings.TrimSpace(body.Mode)),
		DirectDomain:            strings.ToLower(strings.TrimSpace(body.DirectDomain)),
		DKIMSelector:            strings.ToLower(strings.TrimSpace(body.DKIMSelector)),
		Host:                    strings.TrimSpace(body.Host),
		Port:                    body.Port,
		Encryption:              strings.ToLower(strings.TrimSpace(body.Encryption)),
		Username:                strings.TrimSpace(body.Username),
		Password:                body.Password,
		FromAddress:             strings.TrimSpace(body.FromAddress),
		FromName:                strings.TrimSpace(body.FromName),
		NotifyDeploymentSuccess: body.NotifyDeploymentSuccess,
		NotifyDeploymentFailure: body.NotifyDeploymentFailure,
		NotifyResourceGuard:     body.NotifyResourceGuard,
		NotifyMalwareFindings:   body.NotifyMalwareFindings,
	}
	if cfg.Port == 0 {
		cfg.Port = 587
	}
	if cfg.Encryption == "" {
		cfg.Encryption = notify.EncryptionStartTLS
	}
	if cfg.Mode == "" {
		cfg.Mode = notify.ModeProvider
	}
	if cfg.DKIMSelector == "" {
		cfg.DKIMSelector = "meghify"
	}
	if err := validateEmailConfig(cfg); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	recipientInputs := body.Recipients
	if len(recipientInputs) == 0 && strings.TrimSpace(body.RecipientsText) != "" {
		recipientInputs = []string{body.RecipientsText}
	}
	recipients, err := normalizeRecipients(recipientInputs)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg.Recipients = recipients

	svc := s.emailService()
	if err := svc.SaveConfig(r.Context(), cfg); err != nil {
		mapError(w, err)
		return
	}
	if body.ClearPassword && body.Password == "" {
		if err := svc.ClearPassword(r.Context()); err != nil {
			mapError(w, err)
			return
		}
	}
	s.audit(r.Context(), r, "email.settings", "email_settings", "panel", map[string]any{
		"enabled": cfg.Enabled, "host": cfg.Host, "recipients": len(cfg.Recipients),
	})
	saved, err := svc.LoadConfig(r.Context())
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, emailResponse(saved))
}

var domainPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

func validateEmailConfig(cfg notify.Config) error {
	switch cfg.Mode {
	case notify.ModeProvider, notify.ModeDirect, "":
	default:
		return fmt.Errorf("mode must be %q or %q", notify.ModeProvider, notify.ModeDirect)
	}
	switch cfg.Encryption {
	case notify.EncryptionNone, notify.EncryptionStartTLS, notify.EncryptionTLS:
	default:
		return fmt.Errorf("encryption must be %q, %q or %q", notify.EncryptionNone, notify.EncryptionStartTLS, notify.EncryptionTLS)
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return fmt.Errorf("SMTP port must be between 1 and 65535")
	}
	if strings.ContainsAny(cfg.Host, " \t\r\n/") {
		return fmt.Errorf("SMTP host must be a hostname without scheme or path")
	}
	if strings.ContainsAny(cfg.FromName, "\r\n") {
		return fmt.Errorf("sender name contains invalid characters")
	}
	if cfg.DirectDomain != "" && !domainPattern.MatchString(cfg.DirectDomain) {
		return fmt.Errorf("sending domain %q is not a valid domain name", cfg.DirectDomain)
	}
	if cfg.Enabled {
		from, err := mail.ParseAddress(cfg.FromAddress)
		if err != nil {
			return fmt.Errorf("sender address is not a valid email address")
		}
		if cfg.Mode == notify.ModeDirect {
			domain := strings.ToLower(from.Address[strings.LastIndex(from.Address, "@")+1:])
			if cfg.DirectDomain == "" {
				return fmt.Errorf("sending domain is required in direct mode")
			}
			if domain != cfg.DirectDomain {
				return fmt.Errorf("sender address domain (@%s) must match the sending domain (@%s)", domain, cfg.DirectDomain)
			}
		} else if cfg.Host == "" {
			return fmt.Errorf("SMTP host is required when email notifications are enabled")
		}
	}
	return nil
}

func normalizeRecipients(raw []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, entry := range raw {
		for _, part := range strings.FieldsFunc(entry, func(r rune) bool {
			return r == ',' || r == ';' || r == '\n' || r == '\r'
		}) {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			parsed, err := mail.ParseAddress(part)
			if err != nil {
				return nil, fmt.Errorf("recipient %q is not a valid email address", part)
			}
			if seen[parsed.Address] {
				continue
			}
			seen[parsed.Address] = true
			out = append(out, parsed.Address)
		}
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

type generateDKIMRequest struct {
	Domain   string `json:"domain"`
	Selector string `json:"selector"`
}

// generateDKIM creates (or replaces) the DKIM signing key and returns the
// DNS records the operator must publish for direct sending to be trusted.
func (s *Server) generateDKIM(w http.ResponseWriter, r *http.Request) {
	var body generateDKIMRequest
	_ = decode(r, &body)
	svc := s.emailService()
	cfg, err := svc.LoadConfig(r.Context())
	if err != nil {
		mapError(w, err)
		return
	}
	domain := strings.ToLower(strings.TrimSpace(body.Domain))
	if domain == "" {
		domain = strings.ToLower(cfg.DirectDomain)
	}
	if domain == "" && cfg.FromAddress != "" {
		if parsed, perr := mail.ParseAddress(cfg.FromAddress); perr == nil {
			domain = strings.ToLower(parsed.Address[strings.LastIndex(parsed.Address, "@")+1:])
		}
	}
	if domain == "" {
		if parsed, perr := url.Parse(s.publicURL(r.Context())); perr == nil {
			domain = strings.ToLower(parsed.Hostname())
		}
	}
	if domain == "" || !domainPattern.MatchString(domain) {
		writeError(w, http.StatusBadRequest, "set a sending domain first (your domain, e.g. example.com)")
		return
	}
	selector := strings.ToLower(strings.TrimSpace(body.Selector))
	if selector == "" {
		selector = cfg.DKIMSelector
	}
	if selector == "" {
		selector = "meghify"
	}
	if !regexp.MustCompile(`^[a-z0-9_-]+$`).MatchString(selector) {
		writeError(w, http.StatusBadRequest, "selector may contain only lowercase letters, digits, hyphens and underscores")
		return
	}
	record, err := svc.GenerateDKIM(r.Context(), domain, selector)
	if err != nil {
		mapError(w, err)
		return
	}
	snapshot := s.instanceSettingsSnapshot(r.Context())
	ipv4 := snapshot.PublicIPv4
	if ipv4 == "" {
		ipv4 = s.panelIPv4(r.Context())
	}
	ipv6 := snapshot.PublicIPv6
	if ipv6 == "" {
		ipv6 = fetchPublicIP(r.Context(), publicIPv6EchoURLs, true)
	}
	// SPF must cover whichever family the server actually connects from —
	// Go's dialer prefers IPv6 when available, and an ip4-only record
	// fails SPF for those deliveries at Gmail (550 5.7.26).
	spfParts := []string{"v=spf1"}
	if ipv4 != "" {
		spfParts = append(spfParts, "ip4:"+ipv4)
	}
	if ipv6 != "" {
		spfParts = append(spfParts, "ip6:"+ipv6)
	}
	spfParts = append(spfParts, "-all")
	spf := strings.Join(spfParts, " ")
	s.audit(r.Context(), r, "email.dkim.generate", "email_settings", "panel", map[string]any{
		"domain": domain, "selector": selector,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"domain":    record.Domain,
		"selector":  record.Selector,
		"publicKey": record.PublicPEM,
		"dnsName":   record.DNSName,
		"dnsValue":  record.DNSValue,
		"spfValue":  spf,
		"spfName":   domain,
	})
}

// testEmailSettings sends one test message with the stored configuration.
func (s *Server) testEmailSettings(w http.ResponseWriter, r *http.Request) {
	if err := s.emailService().Test(r.Context()); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.audit(r.Context(), r, "email.test", "email_settings", "panel", nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
