package services

func directusDefinition() *Definition {
	return &Definition{
		Kind:         KindDirectus,
		Label:        "Directus",
		ImageHint:    "directus/directus:12 + PostgreSQL",
		Description:  "Headless CMS that wraps your database with an instant API and admin app — Data Studio, granular roles, file storage and workflows.",
		Note:         "Sign in to Studio with the admin email and password above (created on first boot). Change the password inside Directus after the first login.",
		TemplateFile: "directus.yaml",
		ConfigFields: []ConfigField{
			{
				Key:         "SERVICE_ADMIN_EMAIL",
				Label:       "Admin email",
				Type:        "email",
				Placeholder: "admin@example.com",
				Hint:        "Used to sign in to Directus Studio on first boot. The password is generated automatically unless you set one below.",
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
			{PathPrefix: "/", Service: "directus", Role: "directus", Port: 8055},
		},
		DefaultRole: "directus",
		Generate: func() (*Secrets, error) {
			return generateFromSpec(secretSpec{
				users: map[string]string{
					"SERVICE_USER_ADMIN":      "admin",
					"SERVICE_ADMIN_EMAIL":     "admin@meghify.local",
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
			email := values["SERVICE_ADMIN_EMAIL"]
			if email == "" {
				email = values["SERVICE_USER_ADMIN"] + "@meghify.local"
			}
			return Credentials{
				Username:         email,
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
