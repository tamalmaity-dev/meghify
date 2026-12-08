package notify

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"strings"
	"time"
)

// DKIMRecord describes the DNS record an operator must publish for a
// generated signing key.
type DKIMRecord struct {
	Domain    string
	Selector  string
	PublicPEM string
	DNSName   string
	DNSValue  string
	SPFValue  string
}

// GenerateDKIMKey creates a 2048-bit RSA keypair, seals the private key,
// stores the public key + selector, and returns the DNS record to publish.
func (s *Service) GenerateDKIM(ctx context.Context, domain, selector string) (DKIMRecord, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	selector = strings.TrimSpace(selector)
	if selector == "" {
		selector = "meghify"
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return DKIMRecord{}, fmt.Errorf("generate DKIM key: %w", err)
	}
	privPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	pubDER := x509.MarshalPKCS1PublicKey(&key.PublicKey)
	pubPEM := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PUBLIC KEY", Bytes: pubDER}))
	if s.seal == nil {
		return DKIMRecord{}, fmt.Errorf("no secret sealing configured")
	}
	sealed, err := s.seal(string(privPEM))
	if err != nil {
		return DKIMRecord{}, fmt.Errorf("seal DKIM key: %w", err)
	}
	for key, value := range map[string]string{
		keyDKIMPrivateEnc: sealed,
		keyDKIMPublic:     pubPEM,
		keyDKIMSelector:   selector,
	} {
		if err := s.store.SetSetting(ctx, key, value); err != nil {
			return DKIMRecord{}, err
		}
	}
	if domain != "" {
		if err := s.store.SetSetting(ctx, keyDirectDomain, domain); err != nil {
			return DKIMRecord{}, err
		}
	}
	return DKIMRecord{
		Domain:    domain,
		Selector:  selector,
		PublicPEM: pubPEM,
		DNSName:   selector + "._domainkey." + domain,
		DNSValue:  "v=DKIM1; k=rsa; p=" + base64.StdEncoding.EncodeToString(pubDER),
	}, nil
}

// DKIMDNSValue renders the TXT value for a stored public key PEM.
func DKIMDNSValue(publicPEM string) string {
	block, _ := pem.Decode([]byte(publicPEM))
	if block == nil {
		return ""
	}
	return "v=DKIM1; k=rsa; p=" + base64.StdEncoding.EncodeToString(block.Bytes)
}

// messageID builds a unique RFC 5322 Message-ID for the sending domain.
// Receivers (notably Gmail MX) reject mail without one: 550 5.7.1
// "Messages missing a valid Message-ID header".
func messageID(domain string) string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	domain = strings.TrimSpace(domain)
	if domain == "" {
		domain = "localhost"
	}
	return fmt.Sprintf("<%d.%s@%s>", time.Now().Unix(), hex.EncodeToString(b[:]), domain)
}

func parseDKIMPrivateKey(pemText string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(pemText))
	if block == nil {
		return nil, fmt.Errorf("DKIM private key is not PEM")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse DKIM private key: %w", err)
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("DKIM private key is not RSA")
	}
	return key, nil
}

// canonicalBody applies DKIM relaxed body canonicalization: normalize to
// CRLF, strip trailing whitespace per line, and collapse trailing empty
// lines so the body ends with exactly one CRLF (empty body stays empty).
func canonicalBody(body string) string {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")
	lines := strings.Split(body, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\r\n") + "\r\n"
}

func canonicalHeader(name, value string) string {
	value = strings.Join(strings.Fields(value), " ")
	return strings.ToLower(strings.TrimSpace(name)) + ":" + strings.TrimSpace(value)
}

// signDKIM returns the full DKIM-Signature header line for headers (ordered
// name/value pairs, pre-DKIM) and body.
func signDKIM(domain, selector string, key *rsa.PrivateKey, headers [][2]string, body string) (string, error) {
	bodyHash := sha256.Sum256([]byte(canonicalBody(body)))
	signedNames := make([]string, len(headers))
	for i, h := range headers {
		signedNames[i] = strings.ToLower(h[0])
	}
	dkimTemplate := fmt.Sprintf(
		"v=1; a=rsa-sha256; c=relaxed/relaxed; d=%s; s=%s; h=%s; bh=%s; b=",
		domain, selector, strings.Join(signedNames, ":"),
		base64.StdEncoding.EncodeToString(bodyHash[:]))
	var signInput strings.Builder
	for _, h := range headers {
		signInput.WriteString(canonicalHeader(h[0], h[1]))
		signInput.WriteString("\r\n")
	}
	signInput.WriteString(canonicalHeader("DKIM-Signature", dkimTemplate))
	digest := sha256.Sum256([]byte(signInput.String()))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign DKIM: %w", err)
	}
	return "DKIM-Signature: " + dkimTemplate + base64.StdEncoding.EncodeToString(sig), nil
}
