package services

import "strings"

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
