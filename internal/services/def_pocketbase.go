package services

func pocketbaseDefinition() *Definition {
	return &Definition{
		Kind:        KindPocketBase,
		Label:       "PocketBase",
		ImageHint:   "ghcr.io/coollabsio/pocketbase:0.42.2",
		Description: "Open-source realtime backend in a single file — SQLite database, Auth, file storage, admin dashboard and REST/realtime APIs.",
		Note:        "Sign in to the admin dashboard with the email and password above — the superuser is created automatically on first start. Change the password inside PocketBase after the first login.",
		// PocketBase serves its admin UI at /_/; the root path is API-only
		// and answers 404 "File not found" in a browser.
		DashboardPath: "/_/",
		TemplateFile:  "pocketbase.yaml",
		ConfigFields: []ConfigField{
			{
				Key:         "SERVICE_ADMIN_EMAIL",
				Label:       "Admin email",
				Type:        "email",
				Placeholder: "admin@example.com",
				Hint:        "Suggested superuser email stored with the auto-generated password in Credentials.",
				Required:    true,
			},
			{
				Key:         "SERVICE_PASSWORD_ADMIN",
				Label:       "Admin password (optional)",
				Type:        "password",
				Placeholder: "Auto-generated if left blank",
				Hint:        "Leave empty to generate a strong random password automatically.",
			},
		},
		Routes: []RouteSpec{
			{PathPrefix: "/", Service: "pocketbase", Role: "pocketbase", Port: 8080},
		},
		DefaultRole: "pocketbase",
		Generate: func() (*Secrets, error) {
			return generateFromSpec(secretSpec{
				users: map[string]string{
					"SERVICE_USER_ADMIN":  "admin",
					"SERVICE_ADMIN_EMAIL": "admin@meghify.local",
				},
				alnum: []namedSecret{
					{"SERVICE_PASSWORD_ADMIN", 24},
				},
			})
		},
		Credentials: func(values map[string]string) Credentials {
			email := values["SERVICE_ADMIN_EMAIL"]
			if email == "" {
				email = values["SERVICE_USER_ADMIN"] + "@meghify.local"
			}
			return Credentials{
				Username: email,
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
