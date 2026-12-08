package notify

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tamalmaity-dev/meghify/internal/db"
)

func testStore(t *testing.T) *db.Store {
	t.Helper()
	handle, err := db.OpenPath("file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "notify.db")))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	return db.OpenStore(handle)
}

func fakeSeal(plain string) (string, error) { return "sealed:" + plain, nil }
func fakeOpen(sealed string) (string, error) {
	return strings.TrimPrefix(sealed, "sealed:"), nil
}

func TestNotifyRespectsEnabledAndToggles(t *testing.T) {
	store := testStore(t)
	svc := New(store, fakeOpen, fakeSeal, slog.Default())
	cfg := Config{
		Enabled: true, Host: "smtp.example.com", Port: 587,
		Encryption: EncryptionStartTLS, FromAddress: "panel@example.com",
		Recipients:              []string{"ops@example.com"},
		NotifyDeploymentSuccess: false, NotifyDeploymentFailure: true,
		NotifyResourceGuard: true, NotifyMalwareFindings: true,
	}
	if err := svc.SaveConfig(context.Background(), cfg); err != nil {
		t.Fatalf("save: %v", err)
	}

	var sent []Message
	svc.SendFunc = func(_ context.Context, _ Config, msg Message) error {
		sent = append(sent, msg)
		return nil
	}
	svc.Notify(context.Background(), Event{Kind: EventDeploymentSuccess, Subject: "ok", Body: "x"})
	if len(sent) != 0 {
		t.Fatalf("success event sent despite toggle off: %+v", sent)
	}
	svc.Notify(context.Background(), Event{Kind: EventDeploymentFailure, Subject: "bad", Body: "x"})
	if len(sent) != 1 || sent[0].Subject != "bad" {
		t.Fatalf("failure event sent = %+v, want 1", sent)
	}

	// Disabled master switch silences everything.
	cfg.Enabled = false
	if err := svc.SaveConfig(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	svc.Notify(context.Background(), Event{Kind: EventDeploymentFailure, Subject: "bad2", Body: "x"})
	if len(sent) != 1 {
		t.Fatalf("disabled service sent mail: %+v", sent)
	}
}

func TestConfigPasswordSealedAndKept(t *testing.T) {
	store := testStore(t)
	svc := New(store, fakeOpen, fakeSeal, slog.Default())
	ctx := context.Background()

	if err := svc.SaveConfig(ctx, Config{
		Enabled: true, Host: "smtp.example.com", Port: 25, Encryption: EncryptionNone,
		Username: "u", Password: "s3cret", FromAddress: "a@example.com",
		Recipients: []string{"b@example.com"},
	}); err != nil {
		t.Fatal(err)
	}
	stored, err := store.GetSetting(ctx, "email.password_enc")
	if err != nil {
		t.Fatal(err)
	}
	if stored != "sealed:s3cret" {
		t.Fatalf("stored password = %q, want sealed form", stored)
	}
	loaded, err := svc.LoadConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Password != "s3cret" {
		t.Fatalf("loaded password = %q, want decrypted", loaded.Password)
	}

	// Saving again with an empty password keeps the stored one.
	loaded.Password = ""
	loaded.Host = "other.example.com"
	if err := svc.SaveConfig(ctx, loaded); err != nil {
		t.Fatal(err)
	}
	again, _ := svc.LoadConfig(ctx)
	if again.Password != "s3cret" || again.Host != "other.example.com" {
		t.Fatalf("after keep-password save: %+v", again)
	}

	if err := svc.ClearPassword(ctx); err != nil {
		t.Fatal(err)
	}
	cleared, _ := svc.LoadConfig(ctx)
	if cleared.Password != "" {
		t.Fatalf("password after clear = %q, want empty", cleared.Password)
	}
}

// fakeSMTPServer speaks just enough SMTP (EHLO, AUTH LOGIN, MAIL/RCPT/DATA)
// to exercise SendSMTP end to end over a real socket.
type fakeSMTPServer struct {
	addr     string
	user     string
	pass     string
	gotUser  string
	gotPass  string
	rcpts    []string
	data     strings.Builder
	accepted bool
}

func startFakeSMTP(t *testing.T, user, pass string) *fakeSMTPServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	srv := &fakeSMTPServer{addr: ln.Addr().String(), user: user, pass: pass}
	go srv.serve(ln)
	return srv
}

func (s *fakeSMTPServer) serve(ln net.Listener) {
	conn, err := ln.Accept()
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	rw := bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
	write := func(line string) {
		fmt.Fprintf(rw, "%s\r\n", line)
		_ = rw.Flush()
	}
	write("220 localhost ESMTP ready")
	for {
		line, err := rw.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case strings.HasPrefix(line, "EHLO"), strings.HasPrefix(line, "HELO"):
			write("250-localhost greets")
			write("250 AUTH LOGIN PLAIN")
		case strings.HasPrefix(line, "AUTH LOGIN"):
			write("334 VXNlcm5hbWU6")
			uline, _ := rw.ReadString('\n')
			decoded, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(uline))
			s.gotUser = string(decoded)
			write("334 UGFzc3dvcmQ6")
			pline, _ := rw.ReadString('\n')
			decoded, _ = base64.StdEncoding.DecodeString(strings.TrimSpace(pline))
			s.gotPass = string(decoded)
			if s.gotUser == s.user && s.gotPass == s.pass {
				s.accepted = true
				write("235 Authentication successful")
			} else {
				write("535 Authentication failed")
			}
		case strings.HasPrefix(line, "MAIL FROM:"):
			write("250 OK")
		case strings.HasPrefix(line, "RCPT TO:"):
			s.rcpts = append(s.rcpts, line)
			write("250 OK")
		case line == "DATA":
			write("354 End data with <CR><LF>.<CR><LF>")
			for {
				dataLine, err := rw.ReadString('\n')
				if err != nil {
					return
				}
				if strings.TrimRight(dataLine, "\r\n") == "." {
					break
				}
				s.data.WriteString(dataLine)
			}
			write("250 Message accepted")
		case line == "QUIT":
			write("221 Bye")
			return
		default:
			write("250 OK")
		}
	}
}

func TestSendSMTPPlainWithLoginAuth(t *testing.T) {
	srv := startFakeSMTP(t, "panel-user", "s3cret")
	host, portStr, err := net.SplitHostPort(srv.addr)
	if err != nil {
		t.Fatal(err)
	}
	var port int
	if _, err := fmt.Sscanf(portStr, "%d", &port); err != nil {
		t.Fatal(err)
	}
	cfg := Config{
		Host: host, Port: port, Encryption: EncryptionNone,
		Username: "panel-user", Password: "s3cret",
		FromAddress: "panel@example.com", FromName: "Meghify",
		Recipients: []string{"ops@example.com", "dev@example.com"},
	}
	ctx := context.Background()
	if err := SendSMTP(ctx, cfg, Message{Subject: "Deploy failed", Body: "boom\n"}); err != nil {
		t.Fatalf("send: %v", err)
	}
	if !srv.accepted || srv.gotUser != "panel-user" || srv.gotPass != "s3cret" {
		t.Fatalf("auth = user %q pass %q accepted %v", srv.gotUser, srv.gotPass, srv.accepted)
	}
	if len(srv.rcpts) != 2 {
		t.Fatalf("rcpts = %v, want 2", srv.rcpts)
	}
	data := srv.data.String()
	if !strings.Contains(data, "Subject: Deploy failed") || !strings.Contains(data, "From: Meghify <panel@example.com>") ||
		!strings.Contains(data, "boom") || !strings.Contains(data, "Message-ID: <") {
		t.Fatalf("data = %q", data)
	}
}
