package services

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
