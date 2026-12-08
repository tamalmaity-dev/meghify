package notify

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// lookupMXFn resolves a recipient domain's mail exchangers. A variable so
// tests can substitute a fake MX server.
var lookupMXFn = func(ctx context.Context, domain string) ([]*net.MX, error) {
	return net.DefaultResolver.LookupMX(ctx, domain)
}

// directPort is the SMTP port for direct delivery (standard 25; a variable
// so tests can point delivery at a fake MX on an ephemeral port).
var directPort = "25"

// directTLSConfig builds the client TLS config for a STARTTLS upgrade. A
// variable so tests can trust a self-signed fake-MX certificate; production
// always uses system roots with full verification.
var directTLSConfig = func(host string) *tls.Config {
	return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
}

// sendDirect delivers one message straight to the recipient domain's MX
// server on port 25 (opportunistic STARTTLS), DKIM-signed. This is the
// built-in sender: no external SMTP account involved. Deliverability
// still depends on the operator's DNS (SPF/DKIM records for the sending
// domain) and reputation — see docs/email-notifications.md.
func sendDirect(ctx context.Context, cfg Config, to string, msg Message) error {
	recipient, err := parseAddress(to)
	if err != nil {
		return fmt.Errorf("recipient %q: %w", to, err)
	}
	domain := recipient.Address[strings.LastIndex(recipient.Address, "@")+1:]
	mxs, err := lookupMXFn(ctx, domain)
	if err != nil || len(mxs) == 0 {
		// No MX record: fall back to the domain host itself, as SMTP
		// traditionally does.
		mxs = []*net.MX{{Host: domain, Pref: 0}}
	}
	if len(mxs) > 3 {
		mxs = mxs[:3]
	}
	var lastErr error
	for _, mx := range mxs {
		if err := deliverToMX(ctx, cfg, mx.Host, recipient.Address, msg); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}
	return fmt.Errorf("direct delivery to %s failed: %w", domain, lastErr)
}

func sanitizeHeaderValue(v string) string {
	v = strings.ReplaceAll(v, "\r", " ")
	v = strings.ReplaceAll(v, "\n", " ")
	return strings.TrimSpace(v)
}

// buildDirectMessage renders the full RFC822 message with a DKIM
// signature appended last.
func buildDirectMessage(cfg Config, to string, msg Message) (string, error) {
	from, err := parseAddress(cfg.FromAddress)
	if err != nil {
		return "", fmt.Errorf("sender address: %w", err)
	}
	domain := strings.ToLower(strings.TrimSpace(cfg.DirectDomain))
	if domain == "" {
		domain = from.Address[strings.LastIndex(from.Address, "@")+1:]
	}
	if cfg.DKIMPrivatePEM == "" {
		return "", fmt.Errorf("DKIM key not generated — open Settings → Email → Direct sending and generate one, then publish its DNS record")
	}
	key, err := parseDKIMPrivateKey(cfg.DKIMPrivatePEM)
	if err != nil {
		return "", err
	}
	fromHeader := from.Address
	if name := sanitizeHeaderValue(cfg.FromName); name != "" {
		fromHeader = fmt.Sprintf("%s <%s>", name, from.Address)
	}
	headers := [][2]string{
		{"From", fromHeader},
		{"To", to},
		{"Subject", sanitizeHeaderValue(msg.Subject)},
		{"Date", time.Now().UTC().Format("Mon, 02 Jan 2006 15:04:05 +0000")},
		{"Message-ID", messageID(domain)},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=UTF-8"},
	}
	selector := cfg.DKIMSelector
	if selector == "" {
		selector = "meghify"
	}
	dkimLine, err := signDKIM(domain, selector, key, headers, msg.Body)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, h := range headers {
		b.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	b.WriteString(dkimLine + "\r\n")
	b.WriteString("\r\n")
	b.WriteString(canonicalBody(msg.Body))
	return b.String(), nil
}

// smtpDialogue is a minimal sequential SMTP client over one connection.
type smtpDialogue struct {
	conn net.Conn
	r    *bufio.Reader
	w    *bufio.Writer
}

func (c *smtpDialogue) readResponse() (int, string, error) {
	var lines []string
	for {
		line, err := c.r.ReadString('\n')
		if err != nil {
			return 0, "", err
		}
		trimmed := strings.TrimRight(line, "\r\n")
		if len(trimmed) < 3 {
			return 0, "", fmt.Errorf("short SMTP response %q", trimmed)
		}
		code, err := strconv.Atoi(trimmed[:3])
		if err != nil {
			return 0, "", fmt.Errorf("bad SMTP response %q", trimmed)
		}
		text := ""
		if len(trimmed) > 4 {
			text = trimmed[4:]
		}
		lines = append(lines, text)
		if len(trimmed) < 4 || trimmed[3] != '-' {
			return code, strings.Join(lines, "\n"), nil
		}
	}
}

func (c *smtpDialogue) cmd(format string, args ...any) (int, string, error) {
	if _, err := fmt.Fprintf(c.w, format+"\r\n", args...); err != nil {
		return 0, "", err
	}
	if err := c.w.Flush(); err != nil {
		return 0, "", err
	}
	return c.readResponse()
}

func (c *smtpDialogue) expect(want int, format string, args ...any) error {
	code, msg, err := c.cmd(format, args...)
	if err != nil {
		return err
	}
	if code != want {
		return fmt.Errorf("command %q: got %d %s, want %d", fmt.Sprintf(format, args...), code, msg, want)
	}
	return nil
}

// deliverToMX tries one MX host with STARTTLS when advertised; if the TLS
// upgrade itself fails (before anything was sent), it retries the same
// host in plaintext — opportunistic TLS must not become a hard failure
// when a receiver's certificate is broken.
func deliverToMX(ctx context.Context, cfg Config, mxHost, to string, msg Message) error {
	upgradeFailed, err := deliverToMXOnce(ctx, cfg, mxHost, to, msg, true)
	if err == nil {
		return nil
	}
	if !upgradeFailed {
		return err
	}
	_, err2 := deliverToMXOnce(ctx, cfg, mxHost, to, msg, false)
	if err2 == nil {
		return nil
	}
	return err
}

// deliverToMXOnce performs one full delivery attempt. The returned
// upgradeFailed is true only when the failure happened during the
// STARTTLS upgrade, before MAIL FROM — the only phase where a plaintext
// retry cannot double-deliver.
func deliverToMXOnce(ctx context.Context, cfg Config, mxHost, to string, msg Message, allowTLS bool) (bool, error) {
	from, err := parseAddress(cfg.FromAddress)
	if err != nil {
		return false, fmt.Errorf("sender address: %w", err)
	}
	ehloDomain := strings.ToLower(strings.TrimSpace(cfg.DirectDomain))
	if ehloDomain == "" {
		ehloDomain = from.Address[strings.LastIndex(from.Address, "@")+1:]
	}
	full, err := buildDirectMessage(cfg, to, msg)
	if err != nil {
		return false, err
	}

	host := strings.TrimSuffix(mxHost, ".")
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, directPort))
	if err != nil {
		return false, fmt.Errorf("connect %s:%s: %w", host, directPort, err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	dlg := &smtpDialogue{conn: conn, r: bufio.NewReader(conn), w: bufio.NewWriter(conn)}

	if code, greeting, err := dlg.readResponse(); err != nil {
		return false, fmt.Errorf("%s: %w", host, err)
	} else if code != 220 {
		return false, fmt.Errorf("%s: unexpected greeting %d %s", host, code, greeting)
	}

	ehlo := func() (string, error) {
		code, text, err := dlg.cmd("EHLO %s", ehloDomain)
		if err != nil {
			return "", err
		}
		if code != 250 {
			return "", fmt.Errorf("EHLO rejected: %d %s", code, text)
		}
		return text, nil
	}
	extensions, err := ehlo()
	if err != nil {
		return false, fmt.Errorf("%s: %w", host, err)
	}
	if allowTLS && strings.Contains(strings.ToUpper(extensions), "STARTTLS") {
		// The STARTTLS command comes first: the server answers 220, and
		// only then does the TLS handshake begin. Handshaking without
		// asking first feeds the plaintext 220 (or a command error) to
		// the TLS stack — "first record does not look like a TLS
		// handshake".
		if err := dlg.expect(220, "STARTTLS"); err != nil {
			return true, fmt.Errorf("%s: starttls command: %w", host, err)
		}
		tlsConn := tls.Client(conn, directTLSConfig(host))
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return true, fmt.Errorf("%s: starttls handshake: %w", host, err)
		}
		_ = tlsConn.SetDeadline(time.Now().Add(30 * time.Second))
		dlg = &smtpDialogue{conn: tlsConn, r: bufio.NewReader(tlsConn), w: bufio.NewWriter(tlsConn)}
		defer func() { _ = tlsConn.Close() }()
		if _, err := ehlo(); err != nil {
			return true, fmt.Errorf("%s: post-tls ehlo: %w", host, err)
		}
	}

	if err := dlg.expect(250, "MAIL FROM:<%s>", from.Address); err != nil {
		return false, fmt.Errorf("%s: %w", host, err)
	}
	if err := dlg.expect(250, "RCPT TO:<%s>", to); err != nil {
		return false, fmt.Errorf("%s: %w", host, err)
	}
	if err := dlg.expect(354, "DATA"); err != nil {
		return false, fmt.Errorf("%s: %w", host, err)
	}
	// Dot-stuff lines starting with '.' and terminate with a lone dot.
	for _, line := range strings.SplitAfter(full, "\r\n") {
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, ".") {
			line = "." + line
		}
		if _, err := dlg.w.WriteString(line); err != nil {
			return false, fmt.Errorf("%s: write data: %w", host, err)
		}
	}
	if _, err := dlg.w.WriteString(".\r\n"); err != nil {
		return false, fmt.Errorf("%s: write terminator: %w", host, err)
	}
	if err := dlg.w.Flush(); err != nil {
		return false, fmt.Errorf("%s: flush data: %w", host, err)
	}
	if code, text, err := dlg.readResponse(); err != nil {
		return false, fmt.Errorf("%s: %w", host, err)
	} else if code != 250 {
		return false, fmt.Errorf("%s: message rejected: %d %s", host, code, text)
	}
	_, _, _ = dlg.cmd("QUIT")
	return false, nil
}
