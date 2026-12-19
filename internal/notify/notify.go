// Package notify sends email notifications for panel events (deployment
// outcomes, resource-guard stops, critical malware findings) to operator
// configured recipients over SMTP. Configuration lives in the settings
// table with the SMTP password sealed at rest; the sender is plain stdlib
// net/smtp with StartTLS / implicit-TLS / AUTH LOGIN support.
package notify

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/db"
)

// Event kinds and their settings toggles.
const (
	EventDeploymentSuccess = "deployment_success"
	EventDeploymentFailure = "deployment_failure"
	EventResourceGuard     = "resource_guard"
	EventMalwareFindings   = "malware_findings"
)

// Encryption modes.
const (
	EncryptionNone     = "none"
	EncryptionStartTLS = "starttls"
	EncryptionTLS      = "tls"
)

// Sending modes.
const (
	ModeProvider = "provider" // through a configured SMTP provider (existing behavior)
	ModeDirect   = "direct"   // built-in sender: deliver straight to recipient MX servers on port 25, DKIM-signed
)

// Settings keys.
const (
	keyEnabled         = "email.enabled"
	keyHost            = "email.smtp_host"
	keyPort            = "email.smtp_port"
	keyEncryption      = "email.encryption"
	keyUsername        = "email.username"
	keyPasswordEnc     = "email.password_enc"
	keyFromAddress     = "email.from_address"
	keyFromName        = "email.from_name"
	keyRecipients      = "email.recipients"
	keyNotifyDeployOK  = "email.notify_deployment_success"
	keyNotifyDeployErr = "email.notify_deployment_failure"
	keyNotifyGuard     = "email.notify_resource_guard"
	keyNotifyMalware   = "email.notify_malware_findings"
	keyMode            = "email.mode"
	keyDirectDomain    = "email.direct_domain"
	keyDKIMSelector    = "email.dkim_selector"
	keyDKIMPrivateEnc  = "email.dkim_private_enc"
	keyDKIMPublic      = "email.dkim_public"
)

// Config is the full email configuration with the SMTP password decrypted.
type Config struct {
	Enabled     bool
	Host        string
	Port        int
	Encryption  string
	Username    string
	Password    string
	FromAddress string
	FromName    string
	Recipients  []string

	NotifyDeploymentSuccess bool
	NotifyDeploymentFailure bool
	NotifyResourceGuard     bool
	NotifyMalwareFindings   bool

	// Direct mode (built-in sender): deliver straight to recipient MX
	// servers on port 25, DKIM-signed. Host/Port/Username/Password are
	// ignored then; FromAddress's domain must equal DirectDomain.
	Mode           string
	DirectDomain   string
	DKIMSelector   string
	DKIMPrivatePEM string
	DKIMPublicPEM  string
}

// enabledFor reports whether the event kind passes its toggle. Unknown
// kinds default to enabled so new callers are not silently dropped.
func (c Config) enabledFor(kind string) bool {
	switch kind {
	case EventDeploymentSuccess:
		return c.NotifyDeploymentSuccess
	case EventDeploymentFailure:
		return c.NotifyDeploymentFailure
	case EventResourceGuard:
		return c.NotifyResourceGuard
	case EventMalwareFindings:
		return c.NotifyMalwareFindings
	default:
		return true
	}
}

// Event is one notification to send.
type Event struct {
	Kind    string
	Subject string
	Body    string
}

// Message is one outbound email.
type Message struct {
	Subject string
	Body    string
}

// Service loads config from the store and sends notifications. A nil
// *Service is safe to call Notify on (no-op), mirroring other panel seams.
type Service struct {
	store  *db.Store
	open   func(sealed string) (string, error)
	seal   func(plaintext string) (string, error)
	logger *slog.Logger

	// SendFunc overrides provider-mode delivery (tests). Nil uses SMTP.
	SendFunc func(ctx context.Context, cfg Config, msg Message) error
	// DeliverFunc overrides queued-email delivery (tests). Nil uses the
	// configured mode's sender.
	DeliverFunc func(ctx context.Context, cfg Config, row *db.EmailQueueRow) error
}

// New builds a Service. open/seal are the panel's secret box operations
// (auth.Service Open/Seal or the raw box); either may be nil only when no
// password is ever stored/loaded.
func New(store *db.Store, open, seal func(string) (string, error), logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{store: store, open: open, seal: seal, logger: logger}
}

func (s *Service) send(ctx context.Context, cfg Config, msg Message) error {
	if s.SendFunc != nil {
		return s.SendFunc(ctx, cfg, msg)
	}
	return SendSMTP(ctx, cfg, msg)
}

// LoadConfig reads and decrypts the stored configuration.
func (s *Service) LoadConfig(ctx context.Context) (Config, error) {
	cfg := Config{
		Port:                    587,
		Encryption:              EncryptionStartTLS,
		Mode:                    ModeProvider,
		DKIMSelector:            "meghify",
		NotifyDeploymentSuccess: true,
		NotifyDeploymentFailure: true,
	}
	get := func(key string) string {
		v, err := s.store.GetSetting(ctx, key)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(v)
	}
	cfg.Enabled = get(keyEnabled) == "1" || strings.EqualFold(get(keyEnabled), "true")
	cfg.Host = get(keyHost)
	if port := get(keyPort); port != "" {
		if n, err := strconv.Atoi(port); err == nil {
			cfg.Port = n
		}
	}
	if enc := get(keyEncryption); enc != "" {
		cfg.Encryption = enc
	}
	cfg.Username = get(keyUsername)
	cfg.FromAddress = get(keyFromAddress)
	cfg.FromName = get(keyFromName)
	if raw := get(keyRecipients); raw != "" {
		for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' || r == ';' }) {
			if part = strings.TrimSpace(part); part != "" {
				cfg.Recipients = append(cfg.Recipients, part)
			}
		}
	}
	cfg.NotifyDeploymentSuccess = settingBool(get(keyNotifyDeployOK), true)
	cfg.NotifyDeploymentFailure = settingBool(get(keyNotifyDeployErr), true)
	cfg.NotifyResourceGuard = settingBool(get(keyNotifyGuard), true)
	cfg.NotifyMalwareFindings = settingBool(get(keyNotifyMalware), true)
	if enc := get(keyPasswordEnc); enc != "" && s.open != nil {
		if plain, err := s.open(enc); err == nil {
			cfg.Password = plain
		} else {
			s.logger.Warn("could not decrypt SMTP password", "error", err)
		}
	}
	if mode := strings.ToLower(get(keyMode)); mode == ModeDirect {
		cfg.Mode = ModeDirect
	}
	cfg.DirectDomain = strings.ToLower(get(keyDirectDomain))
	if sel := get(keyDKIMSelector); sel != "" {
		cfg.DKIMSelector = sel
	}
	cfg.DKIMPublicPEM = get(keyDKIMPublic)
	if enc := get(keyDKIMPrivateEnc); enc != "" && s.open != nil {
		if plain, err := s.open(enc); err == nil {
			cfg.DKIMPrivatePEM = plain
		} else {
			s.logger.Warn("could not decrypt DKIM key", "error", err)
		}
	}
	return cfg, nil
}

func settingBool(v string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true":
		return true
	case "0", "false":
		return false
	default:
		return fallback
	}
}

func boolSetting(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// SaveConfig persists cfg. An empty cfg.Password keeps the stored password
// (the settings UI never round-trips the secret); callers that want to
// clear it must do so explicitly via ClearPassword handling in their layer
// by passing a sentinel — see handlers.
func (s *Service) SaveConfig(ctx context.Context, cfg Config) error {
	values := map[string]string{
		keyEnabled:         boolSetting(cfg.Enabled),
		keyHost:            strings.TrimSpace(cfg.Host),
		keyPort:            strconv.Itoa(cfg.Port),
		keyEncryption:      cfg.Encryption,
		keyUsername:        strings.TrimSpace(cfg.Username),
		keyFromAddress:     strings.TrimSpace(cfg.FromAddress),
		keyFromName:        strings.TrimSpace(cfg.FromName),
		keyRecipients:      strings.Join(cfg.Recipients, "\n"),
		keyNotifyDeployOK:  boolSetting(cfg.NotifyDeploymentSuccess),
		keyNotifyDeployErr: boolSetting(cfg.NotifyDeploymentFailure),
		keyNotifyGuard:     boolSetting(cfg.NotifyResourceGuard),
		keyNotifyMalware:   boolSetting(cfg.NotifyMalwareFindings),
		keyMode:            cfg.Mode,
		keyDirectDomain:    strings.ToLower(strings.TrimSpace(cfg.DirectDomain)),
		keyDKIMSelector:    cfg.DKIMSelector,
	}
	for key, value := range values {
		if err := s.store.SetSetting(ctx, key, value); err != nil {
			return err
		}
	}
	if cfg.Password != "" {
		if s.seal == nil {
			return fmt.Errorf("no secret sealing configured")
		}
		sealed, err := s.seal(cfg.Password)
		if err != nil {
			return fmt.Errorf("seal SMTP password: %w", err)
		}
		return s.store.SetSetting(ctx, keyPasswordEnc, sealed)
	}
	return nil
}

// ClearPassword removes the stored SMTP password.
func (s *Service) ClearPassword(ctx context.Context) error {
	if s == nil || s.store == nil {
		return nil
	}
	return s.store.SetSetting(ctx, keyPasswordEnc, "")
}

// Notify sends ev if email is enabled, configured, and the event's toggle
// is on. Failures are logged, never returned: notifications must not break
// the operation they report on.
func (s *Service) Notify(ctx context.Context, ev Event) {
	if s == nil || s.store == nil {
		return
	}
	cfg, err := s.LoadConfig(ctx)
	if err != nil || !cfg.Enabled || !cfg.enabledFor(ev.Kind) || len(cfg.Recipients) == 0 {
		return
	}
	if cfg.Mode == ModeDirect {
		// Built-in sender: queue one row per recipient for the delivery
		// worker (MX lookups and retries happen there, off the caller's path).
		for _, recipient := range cfg.Recipients {
			row := &db.EmailQueueRow{
				ID: db.NewID(), Recipient: recipient,
				FromAddress: cfg.FromAddress, FromName: cfg.FromName,
				Subject: ev.Subject, Body: ev.Body,
			}
			if err := s.store.EnqueueEmail(ctx, row); err != nil {
				s.logger.Warn("email notification failed", "kind", ev.Kind, "error", err)
			}
		}
		return
	}
	sendCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := s.send(sendCtx, cfg, Message{Subject: ev.Subject, Body: ev.Body}); err != nil {
		s.logger.Warn("email notification failed", "kind", ev.Kind, "error", err)
	}
}

// Test sends a test message using the stored configuration (master toggle
// aside: testing a not-yet-enabled setup is the point). Recipients must be
// configured.
func (s *Service) Test(ctx context.Context) error {
	if s == nil || s.store == nil {
		return fmt.Errorf("email service is not configured")
	}
	cfg, err := s.LoadConfig(ctx)
	if err != nil {
		return err
	}
	msg := Message{
		Subject: "Meghify test notification",
		Body:    "This is a test email from your Meghify panel.\n\nIf you received it, email notifications are working.\n",
	}
	if cfg.Mode == ModeDirect {
		if cfg.FromAddress == "" || len(cfg.Recipients) == 0 {
			return fmt.Errorf("set the sender address and at least one recipient first")
		}
		sendCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		return sendDirect(sendCtx, cfg, cfg.Recipients[0], msg)
	}
	if cfg.Host == "" || cfg.FromAddress == "" || len(cfg.Recipients) == 0 {
		return fmt.Errorf("set the SMTP server, sender and at least one recipient first")
	}
	sendCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return s.send(sendCtx, cfg, msg)
}

// SendTo delivers a message to a single explicit recipient using the stored
// email configuration (SMTP or direct mode). Used for account flows such as
// password reset links.
func (s *Service) SendTo(ctx context.Context, to string, msg Message) error {
	if s == nil || s.store == nil {
		return fmt.Errorf("email service is not configured")
	}
	cfg, err := s.LoadConfig(ctx)
	if err != nil {
		return err
	}
	if !cfg.Enabled {
		return fmt.Errorf("email notifications are disabled")
	}
	if cfg.Mode == ModeDirect {
		if cfg.FromAddress == "" {
			return fmt.Errorf("email sender address is not configured")
		}
		sendCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		return sendDirect(sendCtx, cfg, to, msg)
	}
	if cfg.Host == "" || cfg.FromAddress == "" {
		return fmt.Errorf("SMTP server is not configured")
	}
	cfg.Recipients = []string{to}
	sendCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return s.send(sendCtx, cfg, msg)
}
