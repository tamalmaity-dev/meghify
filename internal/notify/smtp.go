package notify

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// SendSMTP delivers msg using cfg. Encryption modes: "tls" is implicit TLS
// (usually port 465), "starttls" upgrades a plain connection when the
// server advertises it (usually 587), "none" is plaintext (25 / internal
// relays). AUTH uses PLAIN over TLS/StartTLS and LOGIN otherwise.
func SendSMTP(ctx context.Context, cfg Config, msg Message) error {
	if cfg.Host == "" {
		return fmt.Errorf("smtp host is not set")
	}
	port := cfg.Port
	if port <= 0 {
		port = 587
	}
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(port))
	dialer := &net.Dialer{Timeout: 10 * time.Second}

	var conn net.Conn
	var err error
	if cfg.Encryption == EncryptionTLS {
		tlsConf := &tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12}
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, tlsConf)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("connect to SMTP server: %w", err)
	}
	client, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("smtp handshake: %w", err)
	}
	defer func() { _ = client.Close() }()

	if cfg.Encryption == EncryptionStartTLS {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return fmt.Errorf("SMTP server does not offer STARTTLS")
		}
		if err := client.StartTLS(&tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12}); err != nil {
			return fmt.Errorf("smtp starttls: %w", err)
		}
	}

	if cfg.Username != "" {
		var auth smtp.Auth
		if _, isTLS := conn.(*tls.Conn); isTLS {
			auth = smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)
		} else {
			auth = &loginAuth{username: cfg.Username, password: cfg.Password}
		}
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}

	from, err := parseAddress(cfg.FromAddress)
	if err != nil {
		return fmt.Errorf("sender address: %w", err)
	}
	if err := client.Mail(from.Address); err != nil {
		return fmt.Errorf("smtp mail from: %w", err)
	}
	for _, recipient := range cfg.Recipients {
		addr, err := parseAddress(recipient)
		if err != nil {
			return fmt.Errorf("recipient %q: %w", recipient, err)
		}
		if err := client.Rcpt(addr.Address); err != nil {
			return fmt.Errorf("smtp rcpt %s: %w", addr.Address, err)
		}
	}

	writer, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	fromHeader := from.Address
	if name := strings.TrimSpace(cfg.FromName); name != "" {
		fromHeader = fmt.Sprintf("%s <%s>", name, from.Address)
	}
	senderDomain := from.Address[strings.LastIndex(from.Address, "@")+1:]
	headers := strings.Join([]string{
		"From: " + fromHeader,
		"To: " + strings.Join(cfg.Recipients, ", "),
		"Subject: " + msg.Subject,
		"Date: " + time.Now().UTC().Format("Mon, 02 Jan 2006 15:04:05 +0000"),
		"Message-ID: " + messageID(senderDomain),
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8",
		"",
		"",
	}, "\r\n")
	if _, err := writer.Write([]byte(headers)); err != nil {
		_ = writer.Close()
		return fmt.Errorf("smtp write: %w", err)
	}
	if _, err := writer.Write([]byte(msg.Body)); err != nil {
		_ = writer.Close()
		return fmt.Errorf("smtp write: %w", err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("smtp close data: %w", err)
	}
	return client.Quit()
}

func parseAddress(raw string) (*mail.Address, error) {
	parsed, err := mail.ParseAddress(strings.TrimSpace(raw))
	if err != nil {
		return nil, err
	}
	if parsed.Address == "" {
		return nil, fmt.Errorf("empty address")
	}
	return parsed, nil
}

// loginAuth implements AUTH LOGIN, which net/smtp lacks and many
// providers (and minimal local relays) expect instead of PLAIN. The
// exchange is a fixed two-step challenge (username, then password), so a
// step counter is more reliable than matching the base64 challenges.
type loginAuth struct {
	username string
	password string
	step     int
}

func (a *loginAuth) Start(_ *smtp.ServerInfo) (string, []byte, error) {
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(_ []byte, more bool) ([]byte, error) {
	if !more {
		// 235 received: returning (nil, nil) ends the exchange cleanly.
		return nil, nil
	}
	a.step++
	if a.step == 1 {
		return []byte(a.username), nil
	}
	return []byte(a.password), nil
}
