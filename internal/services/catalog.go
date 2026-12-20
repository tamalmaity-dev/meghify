package services

import (
	"embed"
	"sort"
	"strings"
)

//go:embed templates/appwrite.yaml templates/supabase.yaml templates/directus.yaml templates/pocketbase.yaml
var templateFS embed.FS

// catalog is the managed-service registry, sorted by kind at init so Kinds()
// is deterministic. Adding a service: drop templates/<kind>.yaml in, add one
// Definition below — render, routing, secrets and the API/UI pick it up from
// here (LabelRoutes/Note fill credentials; DefaultRole feeds logs/terminal).
var catalog []*Definition

var catalogByKind = map[string]*Definition{}

// DefinitionFor returns the registered definition for a kind.
func DefinitionFor(kind string) (*Definition, bool) {
	def, ok := catalogByKind[kind]
	return def, ok
}

func register(def *Definition) {
	catalog = append(catalog, def)
	catalogByKind[def.Kind] = def
}

func init() {
	register(appwriteDefinition())
	register(supabaseDefinition())
	register(directusDefinition())
	register(pocketbaseDefinition())
	sort.Slice(catalog, func(i, j int) bool { return catalog[i].Kind < catalog[j].Kind })
}

// exposedHeaders maps a template service header line ("  <service>:") to the
// container_name its exposed block should carry.
func (d *Definition) exposedHeaders(serviceID string) map[string]string {
	headers := map[string]string{}
	for _, route := range d.Routes {
		headers["  "+route.Service+":"] = ContainerName(serviceID, route.Role)
	}
	return headers
}

func appwriteDefinition() *Definition {
	return &Definition{
		Kind:         KindAppwrite,
		Label:        "Appwrite",
		ImageHint:    "appwrite/appwrite:2.7.2",
		Description:  "Open-source backend platform with a self-hosted console, Auth, Databases, Storage, Functions, Realtime and an Appwrite-compatible API.",
		Note:         "Open the console to create the first administrator account and your first project. Use the API URL as the Appwrite endpoint in your apps.",
		TemplateFile: "appwrite.yaml",
		Routes: []RouteSpec{
			{PathPrefix: "/v1/realtime", Service: "appwrite-realtime", Role: "realtime", Port: 80},
			{PathPrefix: "/v1", Service: "appwrite", Role: "api", Port: 80},
			{PathPrefix: "/", Service: "appwrite-console", Role: "console", Port: 3000},
		},
		DefaultRole: "api",
		Generate: func() (*Secrets, error) {
			return generateFromSpec(secretSpec{
				users: map[string]string{
					"SERVICE_USER_POSTGRES": "postgres",
				},
				alnum: []namedSecret{
					{"SERVICE_PASSWORD_CLICKHOUSE", 32},
					{"SERVICE_PASSWORD_POSTGRES", 32},
					{"SERVICE_PASSWORD_64_APPWRITE", 64},
					{"SERVICE_PASSWORD_64_NOTIFICATIONS", 64},
					{"SERVICE_PASSWORD_64_EXECUTOR", 64},
					{"SERVICE_PASSWORD_64_JOBS", 64},
					{"SERVICE_PASSWORD_64_GEO", 64},
				},
			})
		},
		HostVars: func(host string) map[string]string {
			return map[string]string{
				"SERVICE_FQDN_APPWRITE": host,
				"SERVICE_URL_APPWRITE":  "https://" + host,
			}
		},
	}
}

func supabaseDefinition() *Definition {
	return &Definition{
		Kind:         KindSupabase,
		Label:        "Supabase",
		ImageHint:    "supabase/postgres + Envoy gateway",
		Description:  "Postgres backend platform with Studio, Auth, REST and GraphQL, Realtime, Storage, Edge Functions and a connection pooler behind one Envoy gateway.",
		Note:         "Studio and the API gateway share this URL. Studio asks for the HTTP basic auth username and password above; use the anon key in client apps and keep the service role key on the server.",
		TemplateFile: "supabase.yaml",
		Routes: []RouteSpec{
			{PathPrefix: "/", Service: "supabase-envoy", Role: "envoy", Port: 8000},
		},
		DefaultRole: "envoy",
		Generate: func() (*Secrets, error) {
			return generateFromSpec(secretSpec{
				users: map[string]string{
					"SERVICE_USER_ADMIN": "admin",
					"SERVICE_USER_MINIO": "supabase",
				},
				alnum: []namedSecret{
					{"SERVICE_PASSWORD_JWT", 48},
					{"SERVICE_PASSWORD_POSTGRES", 32},
					{"SERVICE_PASSWORD_LOGFLARE", 32},
					{"SERVICE_PASSWORD_LOGFLAREPRIVATE", 32},
					{"SERVICE_PASSWORD_PGMETACRYPTO", 32},
					{"SERVICE_PASSWORD_MINIO", 32},
					{"SERVICE_PASSWORD_ADMIN", 24},
					{"SERVICE_PASSWORD_SUPAVISORSECRET", 64},
					{"SERVICE_PASSWORD_VAULTENC", 32},
					{"SERVICE_PASSWORD_64_REALTIME", 64},
				},
				hex: []namedSecret{
					{"SERVICE_HEX_32_S3PROTOCOLID", 16},
					{"SERVICE_HEX_64_S3PROTOCOLSECRET", 32},
				},
				finish: func(values map[string]string) (Credentials, error) {
					anonKey, err := signJWT(values["SERVICE_PASSWORD_JWT"], "anon")
					if err != nil {
						return Credentials{}, err
					}
					serviceKey, err := signJWT(values["SERVICE_PASSWORD_JWT"], "service_role")
					if err != nil {
						return Credentials{}, err
					}
					values["SERVICE_SUPABASEANON_KEY"] = anonKey
					values["SERVICE_SUPABASESERVICE_KEY"] = serviceKey
					return Credentials{
						Username:         values["SERVICE_USER_ADMIN"],
						Password:         values["SERVICE_PASSWORD_ADMIN"],
						AnonKey:          anonKey,
						ServiceRoleKey:   serviceKey,
						JWTSecret:        values["SERVICE_PASSWORD_JWT"],
						PostgresPassword: values["SERVICE_PASSWORD_POSTGRES"],
					}, nil
				},
			})
		},
		HostVars: func(host string) map[string]string {
			return map[string]string{
				"SERVICE_FQDN_SUPABASEENVOY": host,
				"SERVICE_URL_SUPABASEENVOY":  "https://" + host,
			}
		},
		RewriteLine: func(line, serviceID string) string {
			line = strings.ReplaceAll(line, "realtime-dev.supabase-realtime", SupabaseRealtimeContainerName(serviceID))
			line = strings.ReplaceAll(line, "./volumes/snippets:/app/snippets", "supabase-studio-snippets:/app/snippets")
			line = strings.ReplaceAll(line, "./volumes/functions:/app/edge-functions", AssetRootToken+"/functions:/app/edge-functions")
			line = strings.ReplaceAll(line, "./volumes/functions:/home/deno/functions", AssetRootToken+"/functions:/home/deno/functions")
			line = strings.ReplaceAll(line, "./volumes/storage:/var/lib/storage", "supabase-storage:/var/lib/storage")
			return line
		},
	}
}

func directusDefinition() *Definition {
	return &Definition{
		Kind:         KindDirectus,
		Label:        "Directus",
		ImageHint:    "directus/directus:12 + PostgreSQL",
		Description:  "Headless CMS that wraps your database with an instant API and admin app — Data Studio, granular roles, file storage and workflows.",
		Note:         "Sign in to Studio with the admin email and password above (created on first boot). Change the password inside Directus after the first login.",
		TemplateFile: "directus.yaml",
		Routes: []RouteSpec{
			{PathPrefix: "/", Service: "directus", Role: "directus", Port: 8055},
		},
		DefaultRole: "directus",
		Generate: func() (*Secrets, error) {
			return generateFromSpec(secretSpec{
				users: map[string]string{
					"SERVICE_USER_ADMIN":      "admin",
					"SERVICE_USER_POSTGRESQL": "directus",
				},
				alnum: []namedSecret{
					{"SERVICE_PASSWORD_ADMIN", 32},
					{"SERVICE_PASSWORD_POSTGRESQL", 32},
				},
				hex: []namedSecret{
					{"SERVICE_HEX_128_KEY", 64},
					{"SERVICE_HEX_128_SECRET", 64},
				},
			})
		},
		Credentials: func(values map[string]string) Credentials {
			return Credentials{
				Username:         values["SERVICE_USER_ADMIN"] + "@meghify.local",
				Password:         values["SERVICE_PASSWORD_ADMIN"],
				PostgresPassword: values["SERVICE_PASSWORD_POSTGRESQL"],
			}
		},
		HostVars: func(host string) map[string]string {
			return map[string]string{
				"SERVICE_FQDN_DIRECTUS": host,
				"SERVICE_URL_DIRECTUS":  "https://" + host,
			}
		},
	}
}

func pocketbaseDefinition() *Definition {
	return &Definition{
		Kind:         KindPocketBase,
		Label:        "PocketBase",
		ImageHint:    "ghcr.io/coollabsio/pocketbase:0.42.2",
		Description:  "Open-source realtime backend in a single file — SQLite database, Auth, file storage, admin dashboard and REST/realtime APIs.",
		Note:         "Open the admin dashboard and create the first superuser account, or use the PocketBase CLI inside the container (pocketbase superuser upsert) with the credentials above.",
		TemplateFile: "pocketbase.yaml",
		Routes: []RouteSpec{
			{PathPrefix: "/", Service: "pocketbase", Role: "pocketbase", Port: 8080},
		},
		DefaultRole: "pocketbase",
		Generate: func() (*Secrets, error) {
			return generateFromSpec(secretSpec{
				users: map[string]string{
					"SERVICE_USER_ADMIN": "admin",
				},
				alnum: []namedSecret{
					{"SERVICE_PASSWORD_ADMIN", 24},
				},
			})
		},
		Credentials: func(values map[string]string) Credentials {
			return Credentials{
				Username: values["SERVICE_USER_ADMIN"] + "@meghify.local",
				Password: values["SERVICE_PASSWORD_ADMIN"],
			}
		},
		HostVars: func(host string) map[string]string {
			return map[string]string{
				"SERVICE_FQDN_POCKETBASE": host,
				"SERVICE_URL_POCKETBASE":  "https://" + host,
			}
		},
	}
}
