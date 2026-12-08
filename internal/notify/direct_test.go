package notify

import (
	"bufio"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/db"
)

func generateKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// verifyDKIM checks a captured message's DKIM-Signature against the public
// key, recomputing both hashes from the wire format independently.
func verifyDKIM(t *testing.T, pub *rsa.PublicKey, raw string) {
	t.Helper()
	head, body, found := strings.Cut(raw, "\r\n\r\n")
	if !found {
		t.Fatalf("message has no header/body separator:\n%s", raw)
	}
	lines := strings.Split(head, "\r\n")
	var dkimValue string
	var signedHeaders [][2]string
	for _, line := range lines {
		name, value, _ := strings.Cut(line, ":")
		if strings.EqualFold(name, "DKIM-Signature") {
			dkimValue = strings.TrimSpace(value)
			continue
		}
		signedHeaders = append(signedHeaders, [2]string{name, strings.TrimSpace(value)})
	}
	if dkimValue == "" {
		t.Fatal("no DKIM-Signature header")
	}
	fields := map[string]string{}
	for _, part := range strings.Split(dkimValue, ";") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		fields[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	// Body hash.
	bodyHash := sha256.Sum256([]byte(canonicalBody(body)))
	if fields["bh"] != base64.StdEncoding.EncodeToString(bodyHash[:]) {
		t.Fatalf("bh mismatch: got %s want %s (body %q)", fields["bh"], base64.StdEncoding.EncodeToString(bodyHash[:]), body)
	}
	// Signature over canonicalized headers + DKIM header with empty b=.
	var input strings.Builder
	for _, h := range signedHeaders {
		input.WriteString(canonicalHeader(h[0], h[1]) + "\r\n")
	}
	emptyB := fields["v"] // placeholder to keep compiler honest about unused guard below
	_ = emptyB
	dkimCanon := "dkim-signature:" + canonicalDKIMValue(fields)
	input.WriteString(dkimCanon)
	sig, err := base64.StdEncoding.DecodeString(fields["b"])
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(input.String()))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig); err != nil {
		t.Fatalf("DKIM signature does not verify: %v\nsigning input:\n%s", err, input.String())
	}
}

// canonicalDKIMValue rebuilds the DKIM-Signature value with an empty b= in
// canonical (relaxed) form from parsed fields.
func canonicalDKIMValue(fields map[string]string) string {
	parts := []string{
		"v=" + fields["v"],
		"a=" + fields["a"],
		"c=" + fields["c"],
		"d=" + fields["d"],
		"s=" + fields["s"],
		"h=" + fields["h"],
		"bh=" + fields["bh"],
		"b=",
	}
	return canonicalHeaderValue(strings.Join(parts, "; "))
}

func canonicalHeaderValue(v string) string {
	return strings.Join(strings.Fields(v), " ")
}

func TestDKIMSignAndVerify(t *testing.T) {
	key := generateKey(t)
	cfg := Config{
		Mode: ModeDirect, DirectDomain: "sender.example", DKIMSelector: "meghify",
		FromAddress: "panel@sender.example", FromName: "Meghify",
	}
	cfg.DKIMPrivatePEM = pemEncodePrivate(t, key)
	msg := Message{Subject: "Deploy failed", Body: "line one\nline two  \n\n"}
	raw, err := buildDirectMessage(cfg, "ops@dest.example", msg)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^Message-ID: <\d+\.[0-9a-f]{32}@sender\.example>\r?$`).MatchString(raw) {
		t.Fatalf("message is missing a valid Message-ID header:\n%s", raw)
	}
	verifyDKIM(t, &key.PublicKey, raw)
}

func pemEncodePrivate(t *testing.T, key *rsa.PrivateKey) string {
	t.Helper()
	return string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	}))
}

type fakeMX struct {
	addr string
	port string
	data strings.Builder
	ehlo string
	from string
	rcpt string
}

func startFakeMX(t *testing.T) *fakeMX {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	mx := &fakeMX{addr: ln.Addr().String(), port: port}
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		rw := bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
		write := func(line string) { fmt.Fprintf(rw, "%s\r\n", line); _ = rw.Flush() }
		write("220 mx.example ESMTP ready")
		for {
			line, err := rw.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			switch {
			case strings.HasPrefix(line, "EHLO"):
				mx.ehlo = line
				write("250-localhost")
				write("250 HELP")
			case strings.HasPrefix(line, "MAIL FROM:"):
				mx.from = line
				write("250 OK")
			case strings.HasPrefix(line, "RCPT TO:"):
				mx.rcpt = line
				write("250 OK")
			case line == "DATA":
				write("354 go ahead")
				for {
					dataLine, err := rw.ReadString('\n')
					if err != nil {
						return
					}
					if strings.TrimRight(dataLine, "\r\n") == "." {
						break
					}
					mx.data.WriteString(strings.TrimPrefix(dataLine, "."))
				}
				write("250 accepted")
			case line == "QUIT":
				write("221 bye")
				return
			default:
				write("250 OK")
			}
		}
	}()
	return mx
}

func TestSendDirectToFakeMX(t *testing.T) {
	store := testStore(t)
	svc := New(store, fakeOpen, fakeSeal, slog.Default())
	ctx := context.Background()
	key := generateKey(t)
	cfg := Config{
		Enabled: true, Mode: ModeDirect, DirectDomain: "sender.example", DKIMSelector: "meghify",
		FromAddress: "panel@sender.example", FromName: "Meghify",
		Recipients: []string{"ops@dest.example"},
	}
	cfg.DKIMPrivatePEM = pemEncodePrivate(t, key)
	if err := svc.SaveConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	// SaveConfig doesn't persist the key (GenerateDKIM owns that), so seed
	// the loaded config directly for the delivery call.
	loaded, err := svc.LoadConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	loaded.DKIMPrivatePEM = cfg.DKIMPrivatePEM

	mx := startFakeMX(t)
	oldLookup, oldPort := lookupMXFn, directPort
	lookupMXFn = func(_ context.Context, _ string) ([]*net.MX, error) {
		return []*net.MX{{Host: "127.0.0.1"}}, nil
	}
	directPort = mx.port
	defer func() { lookupMXFn, directPort = oldLookup, oldPort }()

	if err := sendDirect(ctx, loaded, "ops@dest.example", Message{Subject: "Deploy failed", Body: "boom\n"}); err != nil {
		t.Fatalf("sendDirect: %v", err)
	}
	if mx.ehlo != "EHLO sender.example" {
		t.Fatalf("ehlo = %q, want EHLO sender.example", mx.ehlo)
	}
	if mx.from != "MAIL FROM:<panel@sender.example>" || mx.rcpt != "RCPT TO:<ops@dest.example>" {
		t.Fatalf("envelope from=%q rcpt=%q", mx.from, mx.rcpt)
	}
	verifyDKIM(t, &key.PublicKey, mx.data.String())
}

func TestQueueRetryThenSent(t *testing.T) {
	store := testStore(t)
	svc := New(store, fakeOpen, fakeSeal, slog.Default())
	ctx := context.Background()

	cfg := Config{
		Enabled: true, Mode: ModeDirect, DirectDomain: "sender.example",
		FromAddress:             "panel@sender.example",
		Recipients:              []string{"ops@dest.example"},
		NotifyDeploymentFailure: true,
	}
	if err := svc.SaveConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}

	calls := 0
	svc.DeliverFunc = func(_ context.Context, _ Config, _ *db.EmailQueueRow) error {
		calls++
		if calls == 1 {
			return fmt.Errorf("temporary MX failure")
		}
		return nil
	}

	svc.Notify(ctx, Event{Kind: EventDeploymentFailure, Subject: "failed", Body: "boom"})
	svc.processDue(ctx)
	if calls != 1 {
		t.Fatalf("deliver calls = %d, want 1", calls)
	}
	row := claimOnlyForTest(t, store)
	if row.Status != db.EmailQueued || row.Attempts != 1 {
		t.Fatalf("after failure: status=%s attempts=%d, want queued/1", row.Status, row.Attempts)
	}

	// Force the retry due and deliver successfully.
	if _, err := store.Handle().ExecContext(ctx,
		`UPDATE email_queue SET next_attempt_at = ? WHERE id = ?`,
		db.Text(time.Now().UTC().Add(-time.Minute)), row.ID); err != nil {
		t.Fatal(err)
	}
	svc.processDue(ctx)
	if calls != 2 {
		t.Fatalf("deliver calls = %d, want 2", calls)
	}
	row = claimOnlyForTest(t, store)
	if row.Status != db.EmailSent {
		t.Fatalf("after retry: status=%s, want sent", row.Status)
	}
}

// startFakeTLSMX speaks STARTTLS properly: it advertises STARTTLS, waits
// for the client's STARTTLS command, replies 220, then upgrades to TLS
// (self-signed cert for 127.0.0.1) before accepting the message. A client
// that handshakes without asking first — the bug behind "first record
// does not look like a TLS handshake" against real Gmail MX — stalls here
// and fails the test.
func startFakeTLSMX(t *testing.T) (port string, captured *strings.Builder, sawStartTLS *bool, certParsed *x509.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  key,
	}
	certParsed, err = x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	_, port, _ = net.SplitHostPort(ln.Addr().String())
	data := &strings.Builder{}
	saw := new(bool)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		rw := bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
		write := func(c *bufio.ReadWriter, line string) { fmt.Fprintf(c, "%s\r\n", line); _ = c.Flush() }
		write(rw, "220 mx.example ESMTP ready")
		line, err := rw.ReadString('\n')
		if err != nil || !strings.HasPrefix(line, "EHLO") {
			return
		}
		write(rw, "250-localhost")
		write(rw, "250 STARTTLS")
		line, err = rw.ReadString('\n')
		if err != nil || !strings.HasPrefix(line, "STARTTLS") {
			return
		}
		*saw = true
		write(rw, "220 Ready to start TLS")
		tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}})
		if err := tlsConn.Handshake(); err != nil {
			return
		}
		defer func() { _ = tlsConn.Close() }()
		trw := bufio.NewReadWriter(bufio.NewReader(tlsConn), bufio.NewWriter(tlsConn))
		for {
			line, err := trw.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			switch {
			case strings.HasPrefix(line, "EHLO"):
				write(trw, "250 HELP")
			case strings.HasPrefix(line, "MAIL FROM:"), strings.HasPrefix(line, "RCPT TO:"):
				write(trw, "250 OK")
			case line == "DATA":
				write(trw, "354 go ahead")
				for {
					dataLine, err := trw.ReadString('\n')
					if err != nil {
						return
					}
					if strings.TrimRight(dataLine, "\r\n") == "." {
						break
					}
					data.WriteString(strings.TrimPrefix(dataLine, "."))
				}
				write(trw, "250 accepted")
			case line == "QUIT":
				write(trw, "221 bye")
				return
			default:
				write(trw, "250 OK")
			}
		}
	}()
	return port, data, saw, certParsed
}

func TestSendDirectStartTLSHandshake(t *testing.T) {
	key := generateKey(t)
	port, captured, sawStartTLS, certParsed := startFakeTLSMX(t)

	oldLookup, oldPort, oldTLS := lookupMXFn, directPort, directTLSConfig
	lookupMXFn = func(_ context.Context, _ string) ([]*net.MX, error) {
		return []*net.MX{{Host: "127.0.0.1"}}, nil
	}
	directPort = port
	directTLSConfig = func(host string) *tls.Config {
		pool := x509.NewCertPool()
		pool.AddCert(certParsed)
		return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, RootCAs: pool}
	}
	defer func() { lookupMXFn, directPort, directTLSConfig = oldLookup, oldPort, oldTLS }()

	cfg := Config{
		Mode: ModeDirect, DirectDomain: "sender.example", DKIMSelector: "meghify",
		FromAddress: "panel@sender.example", FromName: "Meghify",
		DKIMPrivatePEM: pemEncodePrivate(t, key),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := sendDirect(ctx, cfg, "ops@dest.example", Message{Subject: "Deploy failed", Body: "boom\n"}); err != nil {
		t.Fatalf("sendDirect over STARTTLS: %v", err)
	}
	if !*sawStartTLS {
		t.Fatal("server never received the STARTTLS command")
	}
	verifyDKIM(t, &key.PublicKey, captured.String())
}

func claimOnlyForTest(t *testing.T, store *db.Store) *db.EmailQueueRow {
	t.Helper()
	row := &db.EmailQueueRow{}
	var nextAttempt, created, updated string
	var sentAt sql.NullString
	err := store.Handle().QueryRowContext(context.Background(),
		`SELECT id, recipient, from_address, from_name, subject, body, status, attempts, next_attempt_at, last_error, created_at, updated_at, sent_at FROM email_queue LIMIT 1`).
		Scan(&row.ID, &row.Recipient, &row.FromAddress, &row.FromName, &row.Subject, &row.Body,
			&row.Status, &row.Attempts, &nextAttempt, &row.LastError, &created, &updated, &sentAt)
	if err != nil {
		t.Fatalf("read queue row: %v", err)
	}
	row.NextAttemptAt = db.Parse(nextAttempt)
	row.CreatedAt = db.Parse(created)
	row.UpdatedAt = db.Parse(updated)
	if sentAt.Valid && sentAt.String != "" {
		sent := db.Parse(sentAt.String)
		row.SentAt = &sent
	}
	return row
}
