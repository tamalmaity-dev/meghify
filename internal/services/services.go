// Package services renders the built-in one-click managed services as Docker
// Compose stacks. Each kind is one Definition in catalog.go (template file,
// exposed routes, secret generation, credentials, display metadata): adding
// a service means registering a Definition and dropping a template into
// templates/ — rendering, routing and credential handling are shared.
//
// The reference templates are the Coolify compose templates with every
// template-time magic variable resolved by this package; generated
// credentials are persisted sealed by the caller and passed back in on every
// re-render.
package services

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	KindCompose    = "compose"
	KindAppwrite   = "appwrite"
	KindSupabase   = "supabase"
	KindDirectus   = "directus"
	KindPocketBase = "pocketbase"
)

// IsManaged reports whether kind is one of the built-in one-click stacks.
func IsManaged(kind string) bool {
	_, ok := DefinitionFor(kind)
	return ok
}

// Label returns the human-readable product name of a managed service kind.
func Label(kind string) string {
	if def, ok := DefinitionFor(kind); ok {
		return def.Label
	}
	return "Compose"
}

// Credentials is the subset of generated secrets that is safe and useful to
// show the operator on the service detail page (admin-only). Values needed
// only to re-render the stack stay in the sealed values map.
type Credentials struct {
	Username         string `json:"username,omitempty"`
	Password         string `json:"password,omitempty"`
	AnonKey          string `json:"anonKey,omitempty"`
	ServiceRoleKey   string `json:"serviceRoleKey,omitempty"`
	JWTSecret        string `json:"jwtSecret,omitempty"`
	PostgresPassword string `json:"postgresPassword,omitempty"`
}

// Secrets is the JSON payload sealed into services.credentials_enc.
type Secrets struct {
	Values      map[string]string `json:"values"`
	Credentials Credentials       `json:"credentials"`
}

// Route is one Traefik path route into a compose stack container.
type Route struct {
	PathPrefix    string
	ContainerName string
	Port          int
	// RedirectTo, when set, redirects bare-root requests on this route to
	// the given path (PocketBase serves its dashboard at /_/ and answers
	// API-style 404s at /).
	RedirectTo string
}

// RouteSpec is one published endpoint of a stack: the compose service and the
// container role (container_name suffix) Traefik routes the path to.
type RouteSpec struct {
	PathPrefix string
	Service    string
	Role       string
	Port       int
}

// ConfigField describes one operator-configurable field for a managed service
// kind. The catalog API exposes these definitions so the frontend renders the
// create/configure modal dynamically without per-service hardcoded forms.
type ConfigField struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Type        string `json:"type"` // "text" | "email" | "password"
	Placeholder string `json:"placeholder,omitempty"`
	Hint        string `json:"hint,omitempty"`
	Default     string `json:"default,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// CatalogEntry is the API representation of one registered managed service.
type CatalogEntry struct {
	Kind         string        `json:"kind"`
	Label        string        `json:"label"`
	ImageHint    string        `json:"imageHint"`
	Description  string        `json:"description"`
	ConfigFields []ConfigField `json:"configFields,omitempty"`
}

// Definition is one managed service kind: everything the shared render,
// credential and routing machinery needs to know about it. Templates declare
// their exposed services by compose service name; the renderer attaches the
// unique container_name and shared network automatically.
type Definition struct {
	Kind        string
	Label       string
	ImageHint   string
	Description string
	// Note is shown in the credentials payload for the kind.
	Note string
	// ConfigFields declares optional/required inputs rendered dynamically in
	// the UI when creating this managed service (e.g. admin email).
	ConfigFields []ConfigField
	// TemplateFile is the embedded compose template (templates/<file>).
	TemplateFile string
	// Routes are the Traefik-published endpoints, in publish order.
	Routes []RouteSpec
	// DefaultRole names the container role (log/terminal default target).
	DefaultRole string
	// DashboardPath is the subpath of the kind's admin UI when it does not
	// live at "/" (PocketBase serves it at /_/; its root path is API-only).
	// The route renderer redirects bare-root visits there; panel URLs still
	// display the clean bare hostname.
	DashboardPath string
	// Generate creates the sealed secret set once at create time.
	Generate func() (*Secrets, error)
	// Credentials extracts the operator-facing subset of generated values;
	// nil means the kind has no login credentials to show.
	Credentials func(values map[string]string) Credentials
	// HostVars provides the SERVICE_FQDN_*/SERVICE_URL_* magic variables
	// for the public host; nil means the template needs none.
	HostVars func(host string) map[string]string
	// RewriteLine adjusts one template line before interpolation
	// (kind-specific container names and bind-mount rewrites); nil = identity.
	RewriteLine func(line, serviceID string) string
}

// AssetRootToken is the placeholder substituted with a host-visible directory
// at deploy time. Compose bind sources cannot point inside the build helper
// container, so the pipeline writes these files to a real host directory (or
// the local services directory in host-fallback mode) first.
const AssetRootToken = "__MEGHIFY_SERVICE_ASSETS__"

// AssetBundle carries the files a rendered stack needs on its target node.
// Files are written under the host-visible asset root and bind-mounted.
type AssetBundle struct {
	Files map[string]string `json:"files,omitempty"`
}

// Rendered is the output of Render: compose YAML with bind paths still using
// AssetRootToken, plus the files to materialize before deployment.
type Rendered struct {
	Compose string
	Bundle  AssetBundle
}

// ProjectName mirrors deploy.ComposeServiceProject: the compose project name
// for a service row. It is also used as the stack's private default network
// name so multiple stacks on one node never share DNS aliases.
func ProjectName(serviceID string) string {
	return "meghify-svc-" + sanitizeID(serviceID)
}

func sanitizeID(id string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(id)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

// ContainerName is the explicit container_name assigned to an exposed stack
// container so Traefik can address it by its unique global name on the shared
// meghify network.
func ContainerName(serviceID, role string) string {
	return ProjectName(serviceID) + "-" + role
}

// SupabaseRealtimeContainerName keeps the "realtime-dev." tenant prefix that
// the realtime service parses from its container hostname.
func SupabaseRealtimeContainerName(serviceID string) string {
	return "realtime-dev." + ContainerName(serviceID, "realtime")
}

// ExposedRoutes returns the path routes Traefik should publish for a managed
// service. The shared hidden network holds only the exposed containers; all
// other containers stay on the stack's private default network.
func ExposedRoutes(kind, serviceID string) []Route {
	def, ok := DefinitionFor(kind)
	if !ok {
		return nil
	}
	routes := make([]Route, 0, len(def.Routes))
	for _, spec := range def.Routes {
		route := Route{
			PathPrefix:    spec.PathPrefix,
			ContainerName: ContainerName(serviceID, spec.Role),
			Port:          spec.Port,
		}
		if spec.PathPrefix == "/" && def.DashboardPath != "" && def.DashboardPath != "/" {
			route.RedirectTo = def.DashboardPath
		}
		routes = append(routes, route)
	}
	return routes
}

// DashboardPath returns the kind's dashboard subpath ("" for kinds whose
// admin UI lives at the root). It drives the proxy root redirect only.
func DashboardPath(kind string) string {
	if def, ok := DefinitionFor(kind); ok {
		return def.DashboardPath
	}
	return ""
}

// ServiceImageHint returns the primary image shown in the UI card.
func ServiceImageHint(kind string) string {
	if def, ok := DefinitionFor(kind); ok {
		return def.ImageHint
	}
	return ""
}

// Kinds returns every managed kind in registry order (deterministic: the
// registry is built sorted by kind).
func Kinds() []string {
	out := make([]string, 0, len(catalog))
	for _, def := range catalog {
		out = append(out, def.Kind)
	}
	return out
}

// Catalog returns metadata and dynamic config fields for every registered
// managed service kind, sorted deterministically by kind.
func Catalog() []CatalogEntry {
	out := make([]CatalogEntry, 0, len(catalog))
	for _, def := range catalog {
		var fields []ConfigField
		if len(def.ConfigFields) > 0 {
			fields = append([]ConfigField(nil), def.ConfigFields...)
		}
		out = append(out, CatalogEntry{
			Kind:         def.Kind,
			Label:        def.Label,
			ImageHint:    def.ImageHint,
			Description:  def.Description,
			ConfigFields: fields,
		})
	}
	return out
}

// ApplyConfig validates and merges user-supplied config values onto generated
// secrets before rendering and sealing. Unknown keys are ignored; blank
// optional fields leave the auto-generated values intact.
func ApplyConfig(kind string, secrets *Secrets, config map[string]string) error {
	def, ok := DefinitionFor(kind)
	if !ok || secrets == nil {
		return nil
	}
	if secrets.Values == nil {
		secrets.Values = map[string]string{}
	}
	for _, field := range def.ConfigFields {
		val := strings.TrimSpace(config[field.Key])
		if val == "" {
			val = strings.TrimSpace(field.Default)
		}
		if val == "" {
			if field.Required && strings.TrimSpace(secrets.Values[field.Key]) == "" {
				return fmt.Errorf("%s is required", field.Label)
			}
			continue
		}
		if field.Type == "email" && (!strings.Contains(val, "@") || !strings.Contains(val, ".")) {
			return fmt.Errorf("%s must be a valid email address", field.Label)
		}
		secrets.Values[field.Key] = val
	}
	if def.Credentials != nil {
		secrets.Credentials = def.Credentials(secrets.Values)
	}
	return nil
}

func randomAlnum(n int) (string, error) {
	const charset = "abcdefghijklmnopqrstuvwxyz0123456789"
	raw := make([]byte, n)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	out := make([]byte, n)
	for i, b := range raw {
		out[i] = charset[int(b)%len(charset)]
	}
	return string(out), nil
}

func randomHex(n int) (string, error) {
	raw := make([]byte, n)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// namedSecret is one generated value: name and length in characters.
type namedSecret struct {
	name string
	n    int
}

// secretSpec drives the common secret generation: fixed users, alphanumeric
// passwords and hex tokens, then an optional kind-specific finisher (JWT
// signing, credential extraction).
type secretSpec struct {
	users  map[string]string
	alnum  []namedSecret
	hex    []namedSecret
	finish func(values map[string]string) (Credentials, error)
}

// generateFromSpec builds the sealed secret set for a spec-driven kind.
func generateFromSpec(spec secretSpec) (*Secrets, error) {
	values := map[string]string{}
	for k, v := range spec.users {
		values[k] = v
	}
	for _, p := range spec.alnum {
		value, err := randomAlnum(p.n)
		if err != nil {
			return nil, fmt.Errorf("generate %s: %w", p.name, err)
		}
		values[p.name] = value
	}
	for _, p := range spec.hex {
		value, err := randomHex(p.n)
		if err != nil {
			return nil, fmt.Errorf("generate %s: %w", p.name, err)
		}
		values[p.name] = value
	}
	var creds Credentials
	if spec.finish != nil {
		var err error
		creds, err = spec.finish(values)
		if err != nil {
			return nil, err
		}
	}
	return &Secrets{Values: values, Credentials: creds}, nil
}

// GenerateSecrets creates the credential set for a managed service kind.
// Values are generated once at create time and reused on every re-render so
// updating the public host never rotates database passwords or JWT keys.
func GenerateSecrets(kind string) (*Secrets, error) {
	def, ok := DefinitionFor(kind)
	if !ok || def.Generate == nil {
		return nil, fmt.Errorf("unsupported managed service kind %q", kind)
	}
	secrets, err := def.Generate()
	if err != nil {
		return nil, err
	}
	if def.Credentials != nil {
		secrets.Credentials = def.Credentials(secrets.Values)
	}
	return secrets, nil
}

// signJWT creates the legacy HS256 Supabase API keys expected by the upstream
// self-hosted stack.
func signJWT(secret, role string) (string, error) {
	header, err := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	if err != nil {
		return "", err
	}
	now := time.Now().Unix()
	claims := struct {
		Iss  string `json:"iss"`
		Ref  string `json:"ref"`
		Role string `json:"role"`
		Iat  int64  `json:"iat"`
		Exp  int64  `json:"exp"`
	}{
		Iss:  "supabase",
		Ref:  "meghify",
		Role: role,
		Iat:  now,
		Exp:  now + 10*365*24*3600,
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	signingInput := enc.EncodeToString(header) + "." + enc.EncodeToString(payload)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signingInput))
	return signingInput + "." + enc.EncodeToString(mac.Sum(nil)), nil
}

var (
	serviceURLDirective = regexp.MustCompile(`^\s*-\s+SERVICE_URL_[A-Z0-9_]+(=.*)?\s*$`)
	namedVolumeMount    = regexp.MustCompile(`^\s+-\s+([A-Za-z0-9_.-]+):/`)
	serviceHeaderRe     = regexp.MustCompile(`^  ([A-Za-z0-9_.-]+):\s*$`)
	bindItemRe          = regexp.MustCompile(`^(\s*)- type: bind\s*$`)
	contentFieldRe      = regexp.MustCompile(`^(\s*)content:\s*([|>][-+]?[0-9]*)\s*$`)
)

// Render interpolates the embedded template for a service instance. values is
// the sealed Values map produced by GenerateSecrets (or replayed after a host
// edit). host is the public hostname without scheme.
func Render(kind, serviceID, host string, values map[string]string) (*Rendered, error) {
	def, ok := DefinitionFor(kind)
	if !ok {
		return nil, fmt.Errorf("unsupported managed service kind %q", kind)
	}
	if strings.TrimSpace(serviceID) == "" {
		return nil, errors.New("service id is required")
	}
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if host == "" {
		return nil, errors.New("public endpoint host is required")
	}
	templateFile := def.TemplateFile
	if templateFile == "" {
		templateFile = kind + ".yaml"
	}
	rawBytes, err := templateFS.ReadFile("templates/" + templateFile)
	if err != nil {
		return nil, fmt.Errorf("load %s template: %w", kind, err)
	}
	raw := strings.ReplaceAll(string(rawBytes), "\r\n", "\n")

	magic := make(map[string]string, len(values)+5)
	for k, v := range values {
		magic[k] = v
	}
	project := ProjectName(serviceID)
	magic["COMPOSE_PROJECT_NAME"] = project
	magic["COOLIFY_RESOURCE_UUID"] = project
	if def.HostVars != nil {
		for k, v := range def.HostVars(host) {
			magic[k] = v
		}
	}

	exposed := def.exposedHeaders(serviceID)
	lines := strings.Split(raw, "\n")
	prepared := make([]string, 0, len(lines)+32)
	for _, line := range lines {
		if serviceURLDirective.MatchString(line) {
			continue
		}
		if strings.TrimSpace(line) == "exclude_from_hc: true" {
			continue
		}
		if def.RewriteLine != nil {
			line = def.RewriteLine(line, serviceID)
		}
		prepared = append(prepared, line)
		if containerName, isExposed := exposed[line]; isExposed {
			prepared = appendExposedService(prepared, containerName)
		}
	}
	prepared = pruneEmptyEnvBlocks(prepared)

	out, assets, err := extractInlineAssets(prepared, kind, serviceID, magic)
	if err != nil {
		return nil, err
	}

	rendered := make([]string, 0, len(out)+32)
	for _, line := range out {
		rendered = append(rendered, interpolateComposeLine(line, magic))
	}

	volumes := map[string]bool{}
	for _, line := range rendered {
		if m := namedVolumeMount.FindStringSubmatch(line); m != nil {
			volumes[m[1]] = true
		}
	}
	names := make([]string, 0, len(volumes))
	for name := range volumes {
		names = append(names, name)
	}
	sort.Strings(names)
	rendered = append(rendered, "", "volumes:")
	for _, name := range names {
		rendered = append(rendered,
			"  "+name+":",
			"    name: "+project+"_"+name,
		)
	}
	rendered = append(rendered,
		"",
		"networks:",
		"  default:",
		"    name: "+project,
		"  meghify:",
		"    external: true",
	)
	return &Rendered{
		Compose: strings.Join(rendered, "\n") + "\n",
		Bundle:  AssetBundle{Files: assets},
	}, nil
}

// extractInlineAssets converts Coolify's inline `content:` bind-mount blocks
// into ordinary short bind mounts served from the panel-managed asset root,
// and collects the files to write there. Edge-function files are placed under
// the same assets/functions directory mounted at /home/deno/functions.
func extractInlineAssets(lines []string, kind, serviceID string, magic map[string]string) ([]string, map[string]string, error) {
	out := make([]string, 0, len(lines))
	assets := map[string]string{}
	currentService := ""

	for i := 0; i < len(lines); {
		line := lines[i]
		if m := serviceHeaderRe.FindStringSubmatch(line); m != nil {
			currentService = m[1]
		}
		m := bindItemRe.FindStringSubmatch(line)
		if m == nil {
			out = append(out, line)
			i++
			continue
		}
		itemIndent := len(m[1])
		j := i + 1
		var source, target, indicator string
		inContent := false
		var contentIndent, contentBase int
		contentBase = -1
		var rawContent []string
		for j < len(lines) {
			l := lines[j]
			trimmed := strings.TrimSpace(l)
			if !inContent {
				if trimmed != "" && leadingSpaces(l) <= itemIndent {
					break
				}
				if strings.HasPrefix(trimmed, "source:") {
					source = strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "source:")), `"'`)
				}
				if strings.HasPrefix(trimmed, "target:") {
					target = strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "target:")), `"'`)
				}
				if cm := contentFieldRe.FindStringSubmatch(l); cm != nil && len(cm[1]) > itemIndent {
					inContent = true
					contentIndent = len(cm[1])
					indicator = cm[2]
				}
				j++
				continue
			}
			if trimmed != "" && leadingSpaces(l) <= contentIndent {
				inContent = false
				continue
			}
			if trimmed == "" {
				rawContent = append(rawContent, "")
				j++
				continue
			}
			if contentBase < 0 {
				contentBase = leadingSpaces(l)
			}
			rawContent = append(rawContent, l)
			j++
		}
		if target == "" || contentBase < 0 || source == "" {
			return nil, nil, fmt.Errorf("malformed inline config mount in %s template near line %d", kind, i+1)
		}
		contentLines := make([]string, 0, len(rawContent))
		for _, cl := range rawContent {
			if strings.TrimSpace(cl) == "" {
				contentLines = append(contentLines, "")
				continue
			}
			n := leadingSpaces(cl)
			if n > contentBase {
				n = contentBase
			}
			contentLines = append(contentLines, interpolateAssetLine(cl[n:], magic))
		}
		content := strings.Join(contentLines, "\n")
		if !strings.Contains(indicator, "-") {
			content += "\n"
		}
		if currentService == "supabase-edge-functions" && strings.HasPrefix(target, "/home/deno/functions/") {
			rel := strings.TrimPrefix(target, "/home/deno/functions/")
			key := "functions/" + rel
			if assetKey(key) == "" {
				return nil, nil, fmt.Errorf("unsafe edge function target %q in %s template", target, kind)
			}
			assets[key] = content
		} else {
			key := assetKey(source)
			if key == "" {
				return nil, nil, fmt.Errorf("unsafe inline config source %q in %s template", source, kind)
			}
			assets[key] = content
			out = append(out, strings.Repeat(" ", itemIndent)+"- "+AssetRootToken+"/"+key+":"+target+":ro")
		}
		i = j
	}
	return out, assets, nil
}

func assetKey(source string) string {
	source = strings.TrimSpace(source)
	if strings.HasPrefix(source, "./") {
		source = strings.TrimPrefix(source, "./")
	}
	cleaned := path.Clean(source)
	if cleaned == "." || cleaned == "" || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return ""
	}
	return cleaned
}

// interpolateAssetLine substitutes template-time magic variables in a file
// that will be mounted verbatim. Runtime syntax ($VAR, ${VAR}, SQL $$ quotes,
// JS template literals) is left untouched because Compose never parses it.
func interpolateAssetLine(line string, lookup map[string]string) string {
	var b strings.Builder
	for i := 0; i < len(line); {
		if line[i] != '$' {
			b.WriteByte(line[i])
			i++
			continue
		}
		if i+1 < len(line) && line[i+1] == '$' {
			b.WriteString("$$")
			i += 2
			continue
		}
		if i+1 < len(line) && line[i+1] == '{' {
			expr, end, ok := parseBraced(line, i+2)
			if !ok {
				b.WriteByte('$')
				i++
				continue
			}
			name := leadingVarName(expr)
			if value, known := lookup[name]; known && name != "" {
				b.WriteString(value)
			} else {
				b.WriteString(line[i:end])
			}
			i = end
			continue
		}
		if name, end := parseBareName(line, i+1); name != "" {
			if value, known := lookup[name]; known {
				b.WriteString(value)
			} else {
				b.WriteString(line[i:end])
			}
			i = end
			continue
		}
		b.WriteByte('$')
		i++
	}
	return b.String()
}

// pruneEmptyEnvBlocks drops `environment:` block headers that have no
// entries left (e.g. a service whose only env entry was the stripped
// SERVICE_URL routing directive). Compose rejects an empty environment
// value ("must be a mapping"), so the header must go with its last entry.
func pruneEmptyEnvBlocks(lines []string) []string {
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		if strings.TrimSpace(line) == "environment:" {
			indent := leadingSpaces(line)
			empty := true
			for j := i + 1; j < len(lines); j++ {
				trimmed := strings.TrimSpace(lines[j])
				if trimmed == "" || strings.HasPrefix(trimmed, "#") {
					continue
				}
				if leadingSpaces(lines[j]) > indent {
					empty = false
				}
				break
			}
			if empty {
				continue
			}
		}
		out = append(out, line)
	}
	return out
}

func appendExposedService(lines []string, containerName string) []string {
	return append(lines,
		"    container_name: "+containerName,
		"    networks:",
		"      - default",
		"      - meghify",
	)
}

func leadingSpaces(line string) int {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	return i
}

// interpolateComposeLine resolves Compose-style variable references the way
// `docker compose` would against the generated magic map, except that missing
// plain variables resolve to empty (the templates carry all defaults with
// :-). Existing $$ escapes are preserved so the final compose file still
// passes a single literal $ to the container.
func interpolateComposeLine(line string, lookup map[string]string) string {
	out, _ := resolveComposeString(line, lookup)
	return out
}

func resolveComposeString(s string, lookup map[string]string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] != '$' {
			b.WriteByte(s[i])
			i++
			continue
		}
		if i+1 < len(s) && s[i+1] == '$' {
			b.WriteString("$$")
			i += 2
			continue
		}
		if i+1 < len(s) && s[i+1] == '{' {
			expr, end, ok := parseBraced(s, i+2)
			if !ok {
				b.WriteString("$$")
				i++
				continue
			}
			value, defined := resolveExpression(expr, lookup)
			if defined {
				b.WriteString(escapeInserted(value))
			}
			i = end
			continue
		}
		if name, end := parseBareName(s, i+1); name != "" {
			if value, ok := lookup[name]; ok {
				b.WriteString(escapeInserted(value))
			}
			i = end
			continue
		}
		// A literal $ (for example $1 in a shell command): keep it visible to
		// the container after Compose interpolation.
		b.WriteString("$$")
		i++
	}
	return b.String(), true
}

// resolveExpression evaluates the inside of ${...}. defined=false means the
// variable/operator produced an empty expansion which the caller omits.
func resolveExpression(expr string, lookup map[string]string) (string, bool) {
	nameEnd := 0
	for nameEnd < len(expr) {
		c := expr[nameEnd]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' {
			nameEnd++
			continue
		}
		break
	}
	name := expr[:nameEnd]
	rest := expr[nameEnd:]
	value, ok := lookup[name]
	switch {
	case rest == "":
		if ok {
			return value, true
		}
		return "", false
	case strings.HasPrefix(rest, ":-"):
		if ok && value != "" {
			return value, true
		}
		resolved, _ := resolveComposeString(rest[2:], lookup)
		return resolved, resolved != ""
	case strings.HasPrefix(rest, "-"):
		if ok {
			return value, true
		}
		resolved, _ := resolveComposeString(rest[1:], lookup)
		return resolved, resolved != ""
	case strings.HasPrefix(rest, ":?"):
		if ok && value != "" {
			return value, true
		}
		return "", false
	case strings.HasPrefix(rest, "?"):
		if ok && value != "" {
			return value, true
		}
		return "", false
	case strings.HasPrefix(rest, ":+"):
		if ok && value != "" {
			resolved, _ := resolveComposeString(rest[2:], lookup)
			return resolved, resolved != ""
		}
		return "", false
	case strings.HasPrefix(rest, "+"):
		if ok {
			resolved, _ := resolveComposeString(rest[1:], lookup)
			return resolved, resolved != ""
		}
		return "", false
	default:
		if ok {
			return value, true
		}
		return "", false
	}
}

// parseBraced returns the expression inside ${...} starting after `${` and the
// index just past the closing brace. Nested braces (defaults containing JSON
// or nested ${}) are balanced.
func parseBraced(s string, start int) (string, int, bool) {
	depth := 1
	for i := start; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[start:i], i + 1, true
			}
		}
	}
	return "", len(s), false
}

func parseBareName(s string, start int) (string, int) {
	if start >= len(s) {
		return "", start
	}
	c := s[start]
	if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_') {
		return "", start
	}
	i := start + 1
	for i < len(s) {
		c = s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' {
			i++
			continue
		}
		break
	}
	return s[start:i], i
}

func escapeInserted(value string) string {
	// Generated values never contain $, but keep a literal $ safe if an
	// operator-supplied value ever does.
	return strings.ReplaceAll(value, "$", "$$")
}

func leadingVarName(expr string) string {
	i := 0
	for i < len(expr) {
		c := expr[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' {
			i++
			continue
		}
		break
	}
	return expr[:i]
}

// escapeLoneDollars turns every single $ into $$ while leaving existing $$
// pairs untouched, so Compose hands the container the original literal text.
func escapeLoneDollars(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); i++ {
		if s[i] != '$' {
			b.WriteByte(s[i])
			continue
		}
		if i+1 < len(s) && s[i+1] == '$' {
			b.WriteString("$$")
			i++
			continue
		}
		b.WriteString("$$")
	}
	return b.String()
}
