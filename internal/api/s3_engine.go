package api

// S3 engine layer: container specs, generated engine configuration, and
// the adapter operations (bucket create/delete/usage, key create/revoke)
// for the two supported engines — SeaweedFS (S3 API + generated s3.json
// identities) and Garage (Admin API v2 invoked inside the container via
// `garage json-api`, which needs no HTTP admin exposure).

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/deploy"
	"github.com/tamalmaity-dev/meghify/internal/docker"
)

// Engine defaults. Images are pinned (env overrides exist for operators
// mirroring the panel's other image settings).
func s3EngineImage(engine string) string {
	if engine == db.S3EngineGarage {
		if v := strings.TrimSpace(os.Getenv("S3_GARAGE_IMAGE")); v != "" {
			return v
		}
		return "dxflrs/garage:v2.6.0"
	}
	if v := strings.TrimSpace(os.Getenv("S3_SEAWEED_IMAGE")); v != "" {
		return v
	}
	return "chrislusf/seaweedfs:4.53"
}

func s3DefaultRegion(engine string) string {
	if engine == db.S3EngineGarage {
		return "meghify"
	}
	return "us-east-1"
}

// Naming mirrors databases: logical names derive from the immutable ID,
// the docker layer adds the meghify- prefix.
func s3ContainerName(s *db.S3Storage) string { return "s3-" + s.ID }
func s3DataVolume(s *db.S3Storage) string    { return "meghify-s3-" + s.ID + "-data" }
func s3ConfigVolume(s *db.S3Storage) string  { return "meghify-s3-" + s.ID + "-config" }

// SeaweedFS deployments mirror Coolify's two-service template: the
// master (all-in-one weed server with the S3 gateway) plus the `weed
// admin` web UI. Garage stays a single container.
func s3AdminContainerName(s *db.S3Storage) string { return "s3-" + s.ID + "-admin" }
func s3AdminVolume(s *db.S3Storage) string        { return "meghify-s3-" + s.ID + "-admin-data" }

func s3AdminLoopbackPort(s *db.S3Storage) int {
	if s.LoopbackPort <= 0 {
		return 0
	}
	p := s.LoopbackPort + 10000
	if p > 65535 {
		p = s.LoopbackPort - 10000
	}
	if p < 1024 {
		return s.LoopbackPort
	}
	return p
}

// s3HealthCheckShell mirrors the Coolify template's wget-spider probe:
// the S3 gateway answers 403 unauthenticated on /, which wget reports
// as exit 8 — anything <= 8 means the server is responding.
func s3HealthCheckShell(url string) *docker.HealthConfig {
	return &docker.HealthConfig{
		Test:     []string{"CMD-SHELL", "wget --spider -q " + url + "; [ $? -le 8 ]"},
		Interval: 10 * time.Second,
		Timeout:  5 * time.Second,
		Retries:  10,
	}
}

const s3ConfigDir = "/etc/meghify-s3"

// s3ConfigPerm is the mode for generated engine config files copied
// into the config volume. 0600 (root-only) breaks SeaweedFS, whose
// process runs as the non-root `weed` user and FATALs with
// "permission denied" reading s3.json — the volume itself is
// panel-only storage, so group/world-read inside the container is
// the right trade-off (same as Coolify's bind-mounted config).
const s3ConfigPerm = 0o644

// s3LoopbackPort deterministically picks the host loopback port the S3
// API publishes to (panel-side calls on the local server). Multiple
// storages on one node get different ports; the container also joins
// the app network, so publishing is only for the panel's own calls.
func s3LoopbackPort(id string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	return 18333 + int(h.Sum32()%8000)
}

func s3Slug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

// s3BucketName renders the global bucket name for a project+environment
// purpose: <project>-<environment>-<suffix>, truncated to the 63-char
// S3 limit from the suffix side.
func s3BucketName(projectName, envName, suffix string) string {
	suffix = s3Slug(suffix)
	if suffix == "" {
		suffix = "uploads"
	}
	base := s3Slug(projectName) + "-" + s3Slug(envName)
	if base == "-" || base == "" {
		base = "app"
	}
	name := base + "-" + suffix
	if len(name) > 63 {
		keep := 63 - len(base) - 1
		if keep < 4 {
			base = base[:max(4, 63-len(suffix)-1)]
			keep = 63 - len(base) - 1
		}
		name = base + "-" + suffix[:keep]
	}
	return strings.Trim(name, "-")
}

const s3RandomCharset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

func s3RandomString(n int, charset string) string {
	out := make([]byte, n)
	raw := make([]byte, n)
	if _, err := rand.Read(raw); err != nil {
		// crypto/rand failure is effectively impossible; fall back to
		// time-seeded bytes rather than failing credential generation.
		for i := range raw {
			raw[i] = byte(time.Now().UnixNano() >> (i % 8))
		}
	}
	for i, b := range raw {
		out[i] = charset[int(b)%len(charset)]
	}
	return string(out)
}

func s3RandomHex(bytesLen int) string {
	raw := make([]byte, bytesLen)
	if _, err := rand.Read(raw); err != nil {
		for i := range raw {
			raw[i] = byte(time.Now().UnixNano() >> (i % 8))
		}
	}
	return hex.EncodeToString(raw)
}

func s3RandomBase64(bytesLen int) string {
	raw := make([]byte, bytesLen)
	if _, err := rand.Read(raw); err != nil {
		for i := range raw {
			raw[i] = byte(time.Now().UnixNano() >> (i % 8))
		}
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// --- engine configuration generation ---

type seaweedCredential struct {
	AccessKey string `json:"accessKey"`
	SecretKey string `json:"secretKey"`
}

type seaweedIdentity struct {
	Name        string              `json:"name"`
	Credentials []seaweedCredential `json:"credentials"`
	Actions     []string            `json:"actions"`
}

type seaweedS3Config struct {
	Identities []seaweedIdentity `json:"identities"`
}

// seaweedConfigJSON renders s3.json: the panel admin identity plus one
// bucket-scoped identity per active access key. WriteAcp is included
// for writers because SeaweedFS >=4.49 requires it for uploads carrying
// canned ACL headers (many SDKs send `x-amz-acl: private` by default).
func seaweedConfigJSON(adminAccess, adminSecret string, keys []db.S3AccessKey, bucketNameByID map[string]string) ([]byte, error) {
	cfg := seaweedS3Config{Identities: []seaweedIdentity{
		{
			Name:        "meghify_admin",
			Credentials: []seaweedCredential{{AccessKey: adminAccess, SecretKey: adminSecret}},
			Actions:     []string{"Admin", "Read", "Write", "List", "Tagging"},
		},
	}}
	for _, key := range keys {
		if key.RevokedAt != nil {
			continue
		}
		bucket := bucketNameByID[key.BucketID]
		if bucket == "" {
			continue
		}
		actions := []string{}
		if key.CanRead {
			actions = append(actions, "Read:"+bucket, "List:"+bucket)
		}
		if key.CanWrite {
			actions = append(actions, "Write:"+bucket, "WriteAcp:"+bucket, "Tagging:"+bucket)
			if !key.CanRead {
				actions = append(actions, "List:"+bucket)
			}
		}
		cfg.Identities = append(cfg.Identities, seaweedIdentity{
			Name:        "meghify_key_" + key.ID[:min(8, len(key.ID))],
			Credentials: []seaweedCredential{{AccessKey: key.AccessKeyID, SecretKey: key.SecretEnc}},
			Actions:     actions,
		})
	}
	return json.MarshalIndent(cfg, "", "  ")
}

// tomlQuote renders a TOML basic string, escaping backslashes, quotes and
// control characters so interpolated values can never corrupt garage.toml.
func tomlQuote(value string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range value {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// garageConfigTOML renders garage.toml for a single-node Garage. The
// rpc secret persists across recreates (stored by the caller in the
// storage row) because it anchors the node's identity in the metadata
// directory. public_endpoint is set from the storage's public host.
func garageConfigTOML(rpcSecret, adminToken, region, endpointHost string) string {
	var b strings.Builder
	b.WriteString("metadata_dir = \"/data/meta\"\n")
	b.WriteString("data_dir = \"/data/data\"\n")
	b.WriteString("db_engine = \"sqlite\"\n")
	b.WriteString("replication_factor = 1\n")
	b.WriteString("rpc_bind_addr = \"[::]:3901\"\n")
	b.WriteString("rpc_public_addr = \"127.0.0.1:3901\"\n")
	b.WriteString("rpc_secret = " + tomlQuote(rpcSecret) + "\n")
	b.WriteString("\n[s3_api]\n")
	b.WriteString("s3_region = " + tomlQuote(region) + "\n")
	b.WriteString("api_bind_addr = \"[::]:3900\"\n")
	if endpointHost != "" {
		b.WriteString("public_endpoint = " + tomlQuote("https://"+endpointHost) + "\n")
	}
	b.WriteString("\n[admin]\n")
	b.WriteString("api_bind_addr = \"[::]:3903\"\n")
	b.WriteString("admin_token = " + tomlQuote(adminToken) + "\n")
	return b.String()
}

// s3EngineSpec builds the (not yet started) engine container for a
// storage, including its generated config file content. Keys for
// SeaweedFS must already carry plaintext secrets in SecretEnc at this
// point (the caller unseals from the DB into scratch copies).
func (s *Server) s3EngineSpec(st *db.S3Storage, keys []db.S3AccessKey, bucketNameByID map[string]string) (dockerSpec, string, string, error) {
	port := deploy.S3EnginePort(st.Engine)
	spec := dockerSpec{
		Name:     s3ContainerName(st),
		Image:    st.Image,
		Restart:  "unless-stopped",
		Ports:    map[int]int{port: st.LoopbackPort},
		HostIP:   "127.0.0.1",
		Networks: []string{deploy.ProxyNetwork},
		Volumes: []mountSpec{
			{Source: s3DataVolume(st), Target: "/data"},
			{Source: s3ConfigVolume(st), Target: s3ConfigDir},
		},
		Labels: map[string]string{
			"meghify.resource":   "s3-storage",
			"meghify.s3_storage": st.ID,
		},
		CPULimit:          st.CPULimit,
		MemoryLimit:       st.MemoryLimitBytes,
		CPUShares:         specCPUSharesFor(st.CPUShares),
		CpusetCpus:        st.CpusetCpus,
		MemoryReservation: st.MemoryReservationBytes,
		MemorySwap:        st.MemorySwapBytes,
		Swappiness:        specSwappinessFor(st.Swappiness),
	}
	switch st.Engine {
	case db.S3EngineGarage:
		adminToken, err := s.auth.Open(st.AdminSecretEnc)
		if err != nil {
			return spec, "", "", fmt.Errorf("open garage admin token: %w", err)
		}
		// For Garage the AdminAccessKey column carries the rpc secret.
		content := garageConfigTOML(st.AdminAccessKey, adminToken, st.Region, st.EndpointHost)
		spec.HealthCheck = &docker.HealthConfig{
			Test:     []string{"CMD", "/garage", "status"},
			Interval: 10 * time.Second,
			Timeout:  5 * time.Second,
			Retries:  10,
		}
		spec.Cmd = []string{"server", "--single-node"}
		spec.Env = []string{"GARAGE_CONFIG_FILE=" + s3ConfigDir + "/garage.toml"}
		for _, extra := range st.ExtraEnv {
			if extra.Key != "" {
				spec.Env = append(spec.Env, extra.Key+"="+extra.Value)
			}
		}
		return spec, "garage.toml", content, nil
	default: // seaweedfs
		adminSecret, err := s.auth.Open(st.AdminSecretEnc)
		if err != nil {
			return spec, "", "", fmt.Errorf("open seaweedfs admin secret: %w", err)
		}
		for i := range keys {
			if keys[i].SecretEnc != "" && keys[i].RevokedAt == nil {
				plain, err := s.auth.Open(keys[i].SecretEnc)
				if err != nil {
					return spec, "", "", fmt.Errorf("open secret for S3 key %s: %w", keys[i].ID, err)
				}
				keys[i].SecretEnc = plain
			}
		}
		content, err := seaweedConfigJSON(st.AdminAccessKey, adminSecret, keys, bucketNameByID)
		if err != nil {
			return spec, "", "", err
		}
		spec.HealthCheck = s3HealthCheckShell("http://127.0.0.1:8333")
		spec.Cmd = []string{"server", "-dir=/data", "-s3", "-s3.config=" + s3ConfigDir + "/s3.json"}
		for _, extra := range st.ExtraEnv {
			if extra.Key != "" {
				spec.Env = append(spec.Env, extra.Key+"="+extra.Value)
			}
		}
		return spec, "s3.json", string(content), nil
	}
}

// --- panel-side S3 client (SeaweedFS bucket operations) ---

func (s *Server) s3AdminSecret(ctx context.Context, st *db.S3Storage) (string, error) {
	return s.auth.Open(st.AdminSecretEnc)
}

// s3PanelEndpoint resolves where the panel itself reaches the S3 API:
// loopback on the local server, else the storage's public endpoint.
func (s *Server) s3PanelEndpoint(st *db.S3Storage) (string, error) {
	if st.NodeID == "" || st.NodeID == "local" {
		if st.LoopbackPort == 0 {
			return "", errors.New("storage has no loopback port configured")
		}
		return fmt.Sprintf("http://127.0.0.1:%d", st.LoopbackPort), nil
	}
	if st.EndpointHost != "" {
		return "https://" + st.EndpointHost, nil
	}
	return "", errors.New("set a public endpoint host on the storage so the panel can manage buckets on this server")
}

func hmacSHA256(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return h.Sum(nil)
}

// awsURIEncode implements the RFC 3986 encoding AWS SigV4 expects: every byte
// except unreserved characters is percent-encoded, with uppercase hex.
func awsURIEncode(value string) string {
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hexDigits[c>>4])
		b.WriteByte(hexDigits[c&0x0f])
	}
	return b.String()
}

// s3CanonicalURI encodes the path-style bucket and object key while keeping
// path separators intact.
func s3CanonicalURI(bucket, key string) string {
	uri := "/" + awsURIEncode(bucket)
	if key == "" {
		return uri
	}
	for _, segment := range strings.Split(key, "/") {
		uri += "/" + awsURIEncode(segment)
	}
	return uri
}

// s3SignedCallWithKey performs one SigV4-signed S3 request (path-style) for a
// bucket or object key and returns the status code and body. The empty-payload
// hash is used for all panel calls (GET/DELETE/PUT without a body).
func s3SignedCallWithKey(ctx context.Context, endpoint, region, accessKey, secretKey, method, bucket, key string, query map[string]string) (int, []byte, error) {
	u, err := url.Parse(strings.TrimRight(endpoint, "/"))
	if err != nil {
		return 0, nil, err
	}
	canonicalURI := s3CanonicalURI(bucket, key)

	type queryPair struct{ key, value string }
	pairs := make([]queryPair, 0, len(query))
	for k, v := range query {
		pairs = append(pairs, queryPair{key: awsURIEncode(k), value: awsURIEncode(v)})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].key != pairs[j].key {
			return pairs[i].key < pairs[j].key
		}
		return pairs[i].value < pairs[j].value
	})
	encodedPairs := make([]string, len(pairs))
	for i, pair := range pairs {
		encodedPairs[i] = pair.key + "=" + pair.value
	}
	canonicalQuery := strings.Join(encodedPairs, "&")

	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	emptyHash := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	host := u.Host
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"
	canonicalHeaders := "host:" + host + "\n" + "x-amz-content-sha256:" + emptyHash + "\n" + "x-amz-date:" + amzDate + "\n"
	canonicalRequest := strings.Join([]string{method, canonicalURI, canonicalQuery, canonicalHeaders, signedHeaders, emptyHash}, "\n")
	scope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, region)
	canonicalHash := sha256.Sum256([]byte(canonicalRequest))
	stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(canonicalHash[:])
	kDate := hmacSHA256([]byte("AWS4"+secretKey), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, "s3")
	kSigning := hmacSHA256(kService, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))
	auth := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s", accessKey, scope, signedHeaders, signature)

	reqURL := u.Scheme + "://" + host + canonicalURI
	if canonicalQuery != "" {
		reqURL += "?" + canonicalQuery
	}
	req, err := http.NewRequestWithContext(ctx, method, reqURL, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-SHA256", emptyHash)
	req.Header.Set("Authorization", auth)

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, body, nil
}

func s3SignedCall(ctx context.Context, endpoint, region, accessKey, secretKey, method, bucket string, query map[string]string) (int, []byte, error) {
	return s3SignedCallWithKey(ctx, endpoint, region, accessKey, secretKey, method, bucket, "", query)
}

type s3ListResult struct {
	XMLName               xml.Name `xml:"ListBucketResult"`
	IsTruncated           bool     `xml:"IsTruncated"`
	NextContinuationToken string   `xml:"NextContinuationToken"`
	Contents              []struct {
		Key string `xml:"Key"`
	} `xml:"Contents"`
}

// s3ListAndDeleteObjects empties one bucket through the S3 API, following
// continuation tokens so forced deletion also handles multi-page buckets.
func s3ListAndDeleteObjects(ctx context.Context, endpoint, region, accessKey, secretKey, bucket string) error {
	token := ""
	for {
		query := map[string]string{"list-type": "2", "max-keys": "1000"}
		if token != "" {
			query["continuation-token"] = token
		}
		status, body, err := s3SignedCallWithKey(ctx, endpoint, region, accessKey, secretKey, http.MethodGet, bucket, "", query)
		if err != nil {
			return err
		}
		if status != 200 {
			return fmt.Errorf("list bucket objects failed (%d): %s", status, strings.TrimSpace(string(body)))
		}
		var list s3ListResult
		if err := xml.Unmarshal(body, &list); err != nil {
			return fmt.Errorf("parse bucket listing: %w", err)
		}
		for _, object := range list.Contents {
			status, body, err := s3SignedCallWithKey(ctx, endpoint, region, accessKey, secretKey, http.MethodDelete, bucket, object.Key, nil)
			if err != nil {
				return err
			}
			if status != 204 && status != 200 && status != 404 {
				return fmt.Errorf("delete object %q failed (%d): %s", object.Key, status, strings.TrimSpace(string(body)))
			}
		}
		if !list.IsTruncated {
			return nil
		}
		if list.NextContinuationToken == "" {
			return errors.New("bucket listing was truncated without a continuation token")
		}
		token = list.NextContinuationToken
	}
}

// --- Garage Admin API via in-container CLI ---

type garageBucketInfo struct {
	ID            string   `json:"id"`
	GlobalAliases []string `json:"globalAliases"`
	Bytes         int64    `json:"bytes"`
	Objects       int64    `json:"objects"`
}

type garageKeyInfo struct {
	AccessKeyID     string `json:"accessKeyId"`
	SecretAccessKey string `json:"secretAccessKey"`
}

// garageJSONAPI invokes one Admin API v2 operation inside the running
// Garage container (`garage json-api <Op> '<json>'`), which proxies the
// call over Garage's RPC — no admin HTTP surface is exposed at all.
func garageJSONAPI(ctx context.Context, client *docker.Client, containerID, op string, payload any) ([]byte, error) {
	args := []string{"/garage", "json-api", op}
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		args = append(args, string(raw))
	}
	target := &containerFilesTarget{client: client, containerID: containerID}
	out, code, err := runContainerExecOutput(ctx, target, args...)
	if err != nil {
		return nil, fmt.Errorf("garage %s: %w", op, err)
	}
	if code != 0 {
		return nil, fmt.Errorf("garage %s failed (exit %d): %s", op, code, strings.TrimSpace(extractJSON(out)))
	}
	return []byte(extractJSON(out)), nil
}

func extractJSON(s string) string {
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start < 0 || end < start {
		return strings.TrimSpace(s)
	}
	return s[start : end+1]
}

// s3AdminSpec builds the SeaweedFS admin UI container (`weed admin`),
// mirroring the Coolify template's second service.
func (s *Server) s3AdminSpec(st *db.S3Storage) (dockerSpec, error) {
	var spec dockerSpec
	secret, err := s.auth.Open(st.AdminSecretEnc)
	if err != nil {
		return spec, fmt.Errorf("open seaweedfs admin secret: %w", err)
	}
	spec = dockerSpec{
		Name:  s3AdminContainerName(st),
		Image: st.Image,
		Cmd: []string{
			"admin",
			"-master=" + docker.ManagedName(s3ContainerName(st)) + ":9333",
			"-adminUser=" + st.AdminAccessKey,
			"-adminPassword=" + secret,
			"-port=23646",
			"-dataDir=/admin-data",
		},
		Ports:       map[int]int{deploy.S3AdminPort: s3AdminLoopbackPort(st)},
		HostIP:      "127.0.0.1",
		Networks:    []string{deploy.ProxyNetwork},
		Volumes:     []mountSpec{{Source: s3AdminVolume(st), Target: "/admin-data"}},
		Restart:     "unless-stopped",
		HealthCheck: s3HealthCheckShell("http://127.0.0.1:23646"),
		Labels: map[string]string{
			"meghify.resource":         "s3-storage-admin",
			"meghify.s3_storage_admin": st.ID,
		},
		CPULimit:          st.CPULimit,
		MemoryLimit:       st.MemoryLimitBytes,
		CPUShares:         specCPUSharesFor(st.CPUShares),
		CpusetCpus:        st.CpusetCpus,
		MemoryReservation: st.MemoryReservationBytes,
		MemorySwap:        st.MemorySwapBytes,
		Swappiness:        specSwappinessFor(st.Swappiness),
	}
	return spec, nil
}

// s3RedactEnvValue hides operator-provided extra env values in the compose
// preview: values are not guaranteed to be non-secret, so only the panel-set
// Garage config path is shown verbatim. Keys are validated identifiers.
func s3RedactEnvValue(key, _ string) string {
	if key == "GARAGE_CONFIG_FILE" {
		return s3ConfigDir + "/garage.toml"
	}
	return "${" + key + "}"
}

// s3ComposeYAML renders the effective deployment as a Docker Compose
// file (the Coolify "Edit Compose File" view), built from the same
// specs the panel provisions. Secrets are redacted; editing happens
// on the Configure page, not here.
func (s *Server) s3ComposeYAML(ctx context.Context, st *db.S3Storage) (string, error) {
	keys, err := s.s3ActiveKeys(ctx, st)
	if err != nil {
		return "", err
	}
	names, err := s.s3BucketNames(ctx, st)
	if err != nil {
		return "", err
	}
	spec, _, _, err := s.s3EngineSpec(st, keys, names)
	if err != nil {
		return "", err
	}
	enginePort := deploy.S3EnginePort(st.Engine)
	masterService := "seaweedfs-master"
	if st.Engine == db.S3EngineGarage {
		masterService = "garage"
	}
	var b strings.Builder
	b.WriteString("# Generated by Meghify from this storage's configuration.\n")
	b.WriteString("# Secrets are redacted; edit settings on the Configure page instead.\n")
	b.WriteString("services:\n")
	b.WriteString("  " + masterService + ":\n")
	b.WriteString("    image: " + yamlSingleQuoted(spec.Image) + "\n")
	if len(spec.Env) > 0 {
		b.WriteString("    environment:\n")
		for _, kv := range spec.Env {
			key, value, _ := strings.Cut(kv, "=")
			b.WriteString("      - " + yamlSingleQuoted(key+"="+s3RedactEnvValue(key, value)) + "\n")
		}
	}
	b.WriteString("    command: [" + quoteJoin(spec.Cmd) + "]\n")
	b.WriteString("    volumes:\n")
	b.WriteString("      - " + yamlSingleQuoted(s3DataVolume(st)+":/data") + "\n")
	b.WriteString("      - " + yamlSingleQuoted(s3ConfigVolume(st)+":"+s3ConfigDir) + "\n")
	if st.LoopbackPort > 0 {
		b.WriteString("    ports:\n")
		b.WriteString("      - " + yamlSingleQuoted("127.0.0.1:"+fmt.Sprint(st.LoopbackPort)+":"+fmt.Sprint(enginePort)) + "\n")
	}
	b.WriteString("    networks: [meghify]\n")
	b.WriteString("    restart: unless-stopped\n")
	if spec.HealthCheck != nil && len(spec.HealthCheck.Test) > 0 {
		b.WriteString("    healthcheck:\n")
		b.WriteString("      test: [" + quoteJoin(spec.HealthCheck.Test) + "]\n")
		b.WriteString("      interval: 10s\n      timeout: 5s\n      retries: 10\n")
	}

	if st.Engine == db.S3EngineSeaweedFS {
		adminSpec, err := s.s3AdminSpec(st)
		if err != nil {
			return "", err
		}
		// Redact the admin password in the rendered command.
		redactedCmd := make([]string, len(adminSpec.Cmd))
		for i, arg := range adminSpec.Cmd {
			if strings.HasPrefix(arg, "-adminPassword=") {
				arg = "-adminPassword=${SERVICE_PASSWORD_ADMIN}"
			}
			redactedCmd[i] = arg
		}
		b.WriteString("  seaweedfs-admin:\n")
		b.WriteString("    image: " + yamlSingleQuoted(adminSpec.Image) + "\n")
		b.WriteString("    command: [" + quoteJoin(redactedCmd) + "]\n")
		b.WriteString("    volumes:\n")
		b.WriteString("      - " + yamlSingleQuoted(s3AdminVolume(st)+":/admin-data") + "\n")
		if p := s3AdminLoopbackPort(st); p > 0 {
			b.WriteString("    ports:\n")
			b.WriteString("      - " + yamlSingleQuoted("127.0.0.1:"+fmt.Sprint(p)+":23646") + "\n")
		}
		b.WriteString("    networks: [meghify]\n")
		b.WriteString("    restart: unless-stopped\n")
		b.WriteString("    depends_on:\n      seaweedfs-master:\n        condition: service_healthy\n")
		b.WriteString("    healthcheck:\n")
		b.WriteString("      test: [\"CMD-SHELL\", \"wget --spider -q http://127.0.0.1:23646; [ $? -le 8 ]\"]\n")
		b.WriteString("      interval: 10s\n      timeout: 5s\n      retries: 10\n")
	}

	b.WriteString("volumes:\n")
	b.WriteString("  " + s3DataVolume(st) + ":\n    external: true\n")
	b.WriteString("  " + s3ConfigVolume(st) + ":\n    external: true\n")
	if st.Engine == db.S3EngineSeaweedFS {
		b.WriteString("  " + s3AdminVolume(st) + ":\n    external: true\n")
	}
	b.WriteString("networks:\n  meghify:\n    external: true\n")
	return b.String(), nil
}

func quoteJoin(parts []string) string {
	quoted := make([]string, len(parts))
	for i, p := range parts {
		p = strings.ReplaceAll(p, `\`, `\\`)
		p = strings.ReplaceAll(p, `"`, `\"`)
		p = strings.ReplaceAll(p, "\n", `\n`)
		p = strings.ReplaceAll(p, "\r", `\r`)
		quoted[i] = `"` + p + `"`
	}
	return strings.Join(quoted, ", ")
}

// yamlSingleQuoted renders a single-quoted YAML scalar, doubling embedded
// single quotes so values cannot break out of their scalar.
func yamlSingleQuoted(value string) string {
	value = strings.ReplaceAll(value, "\r", "")
	value = strings.ReplaceAll(value, "\n", " ")
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

// --- adapter operations ---

func (s *Server) s3CreateBucket(ctx context.Context, st *db.S3Storage, client *docker.Client, containerID, name string) (string, error) {
	if st.Engine == db.S3EngineGarage {
		raw, err := garageJSONAPI(ctx, client, containerID, "CreateBucket", map[string]any{"globalAlias": name})
		if err != nil {
			return "", err
		}
		var info garageBucketInfo
		if err := json.Unmarshal(raw, &info); err != nil {
			return "", fmt.Errorf("parse garage bucket response: %w", err)
		}
		return info.ID, nil
	}
	endpoint, err := s.s3PanelEndpoint(st)
	if err != nil {
		return "", err
	}
	secret, err := s.s3AdminSecret(ctx, st)
	if err != nil {
		return "", err
	}
	status, body, err := s3SignedCall(ctx, endpoint, st.Region, st.AdminAccessKey, secret, http.MethodPut, name, nil)
	if err != nil {
		return "", err
	}
	if status == 409 {
		return "", fmt.Errorf("bucket %q already exists in the S3 engine outside the panel's records", name)
	}
	if status != 200 && status != 204 {
		return "", fmt.Errorf("create bucket failed (%d): %s", status, strings.TrimSpace(string(body)))
	}
	return name, nil
}

// s3EmptyBucket removes every object from a bucket. SeaweedFS uses the panel
// admin identity; Garage uses a short-lived panel key scoped to the bucket
// (Garage refuses DeleteBucket while the bucket still contains objects).
func (s *Server) s3EmptyBucket(ctx context.Context, st *db.S3Storage, client *docker.Client, containerID string, bucket *db.S3Bucket) error {
	endpoint, err := s.s3PanelEndpoint(st)
	if err != nil {
		return err
	}
	if st.Engine != db.S3EngineGarage {
		secret, err := s.s3AdminSecret(ctx, st)
		if err != nil {
			return err
		}
		return s3ListAndDeleteObjects(ctx, endpoint, st.Region, st.AdminAccessKey, secret, bucket.Name)
	}
	raw, err := garageJSONAPI(ctx, client, containerID, "CreateKey", map[string]any{"name": "meghify-cleanup-" + strings.ToLower(s3RandomHex(4))})
	if err != nil {
		return err
	}
	var info garageKeyInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return fmt.Errorf("parse garage cleanup key response: %w", err)
	}
	defer func() {
		_, _ = garageJSONAPI(ctx, client, containerID, "DeleteKey", map[string]any{"id": info.AccessKeyID})
	}()
	if _, err := garageJSONAPI(ctx, client, containerID, "AllowBucketKey", map[string]any{
		"bucketId":    bucket.EngineBucketID,
		"accessKeyId": info.AccessKeyID,
		"permissions": map[string]bool{"read": true, "write": true, "owner": false},
	}); err != nil {
		return err
	}
	return s3ListAndDeleteObjects(ctx, endpoint, st.Region, info.AccessKeyID, info.SecretAccessKey, bucket.Name)
}

func (s *Server) s3DeleteBucket(ctx context.Context, st *db.S3Storage, client *docker.Client, containerID string, bucket *db.S3Bucket, force bool) error {
	if force {
		if err := s.s3EmptyBucket(ctx, st, client, containerID, bucket); err != nil {
			return fmt.Errorf("empty bucket: %w", err)
		}
	}
	if st.Engine == db.S3EngineGarage {
		raw, err := garageJSONAPI(ctx, client, containerID, "DeleteBucket", map[string]any{"id": bucket.EngineBucketID})
		if err != nil {
			return err
		}
		_ = raw
		return nil
	}
	endpoint, err := s.s3PanelEndpoint(st)
	if err != nil {
		return err
	}
	secret, err := s.s3AdminSecret(ctx, st)
	if err != nil {
		return err
	}
	status, body, err := s3SignedCall(ctx, endpoint, st.Region, st.AdminAccessKey, secret, http.MethodDelete, bucket.Name, nil)
	if err != nil {
		return err
	}
	if status == 409 {
		return fmt.Errorf("bucket is not empty: %s", strings.TrimSpace(string(body)))
	}
	if status != 204 && status != 200 && status != 404 {
		return fmt.Errorf("delete bucket failed (%d): %s", status, strings.TrimSpace(string(body)))
	}
	return nil
}

// s3BucketInfo returns (bytes, objects, known). Garage reports real
// usage via the Admin API; SeaweedFS has no equivalent call, so usage
// stays unknown there (the UI shows "—").
func (s *Server) s3BucketInfo(ctx context.Context, st *db.S3Storage, client *docker.Client, containerID string, bucket *db.S3Bucket) (int64, int64, bool) {
	if st.Engine != db.S3EngineGarage {
		return 0, 0, false
	}
	alias := bucket.Name
	raw, err := garageJSONAPI(ctx, client, containerID, "GetBucketInfo", map[string]any{"globalAlias": alias})
	if err != nil {
		return 0, 0, false
	}
	var info garageBucketInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return 0, 0, false
	}
	return info.Bytes, info.Objects, true
}

func (s *Server) s3BucketIsEmpty(ctx context.Context, st *db.S3Storage, client *docker.Client, containerID string, bucket *db.S3Bucket) (bool, error) {
	if st.Engine == db.S3EngineGarage {
		_, objects, known := s.s3BucketInfo(ctx, st, client, containerID, bucket)
		if !known {
			return false, errors.New("could not read bucket state from garage")
		}
		return objects == 0, nil
	}
	endpoint, err := s.s3PanelEndpoint(st)
	if err != nil {
		return false, err
	}
	secret, err := s.s3AdminSecret(ctx, st)
	if err != nil {
		return false, err
	}
	status, body, err := s3SignedCall(ctx, endpoint, st.Region, st.AdminAccessKey, secret, http.MethodGet, bucket.Name, map[string]string{"list-type": "2", "max-keys": "1"})
	if err != nil {
		return false, err
	}
	if status != 200 {
		return false, fmt.Errorf("list bucket failed (%d): %s", status, strings.TrimSpace(string(body)))
	}
	var list s3ListResult
	if err := xml.Unmarshal(body, &list); err != nil {
		return false, fmt.Errorf("parse bucket listing: %w", err)
	}
	return len(list.Contents) == 0, nil
}

// s3CreateKey registers a credential engine-side and returns its
// access key ID + plaintext secret. SeaweedFS credentials are chosen
// by the panel (the handler persists keys first, then calls
// s3ApplySeaweedKeys); Garage generates them in-engine.
func (s *Server) s3CreateKey(ctx context.Context, st *db.S3Storage, client *docker.Client, containerID, keyName string, bucket *db.S3Bucket, canRead, canWrite bool, presetAccess, presetSecret string) (string, string, error) {
	if st.Engine == db.S3EngineGarage {
		raw, err := garageJSONAPI(ctx, client, containerID, "CreateKey", map[string]any{"name": keyName})
		if err != nil {
			return "", "", err
		}
		var info garageKeyInfo
		if err := json.Unmarshal(raw, &info); err != nil {
			return "", "", fmt.Errorf("parse garage key response: %w", err)
		}
		if _, err := garageJSONAPI(ctx, client, containerID, "AllowBucketKey", map[string]any{
			"bucketId":    bucket.EngineBucketID,
			"accessKeyId": info.AccessKeyID,
			"permissions": map[string]bool{"read": canRead, "write": canWrite, "owner": false},
		}); err != nil {
			_, _ = garageJSONAPI(ctx, client, containerID, "DeleteKey", map[string]any{"id": info.AccessKeyID})
			return "", "", err
		}
		return info.AccessKeyID, info.SecretAccessKey, nil
	}
	return presetAccess, presetSecret, nil
}

func (s *Server) s3RevokeKey(ctx context.Context, st *db.S3Storage, client *docker.Client, containerID string, bucket *db.S3Bucket, key *db.S3AccessKey) error {
	if st.Engine == db.S3EngineGarage {
		_, err := garageJSONAPI(ctx, client, containerID, "DeleteKey", map[string]any{"id": key.AccessKeyID})
		return err
	}
	// SeaweedFS: the identity lives in s3.json; the handler marks the
	// row revoked and reapplies the config (config restart).
	return nil
}
