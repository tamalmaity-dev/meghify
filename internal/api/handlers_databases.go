package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/deploy"
	"github.com/tamalmaity-dev/meghify/internal/docker"
)

// generateStrongPassword returns a 32-character password drawn from letters
// and digits, guaranteed to contain at least one lowercase letter, one
// uppercase letter and one digit. All randomness comes from crypto/rand with
// unbiased rejection sampling (big.Int based selection).
func generateStrongPassword() (string, error) {
	const (
		lower    = "abcdefghijklmnopqrstuvwxyz"
		upper    = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
		digits   = "0123456789"
		alphabet = lower + upper + digits
		length   = 32
	)
	pick := func(charset string) (byte, error) {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(charset))))
		if err != nil {
			return 0, err
		}
		return charset[n.Int64()], nil
	}

	chars := make([]byte, length)
	for i := range chars {
		c, err := pick(alphabet)
		if err != nil {
			return "", err
		}
		chars[i] = c
	}
	// Guarantee the three character classes, then shuffle everything.
	for i, class := range []string{lower, upper, digits} {
		c, err := pick(class)
		if err != nil {
			return "", err
		}
		chars[i] = c
	}
	for i := length - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return "", err
		}
		j := n.Int64()
		chars[i], chars[j] = chars[j], chars[i]
	}
	return string(chars), nil
}

// randomSecret returns a URL-safe random credential.
func randomSecret(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// databaseDefaults describes how a database kind runs.
type databaseDefaults struct {
	Image    string // full image reference, repo:tag
	Version  string // tag portion of Image
	Port     int
	User     string
	DataPath string
	Scheme   string
}

// databaseVariant is one selectable image for a kind. The catalog is the
// allowlist for create requests: only these references can be provisioned.
type databaseVariant struct {
	Label       string
	Image       string
	Description string
	Note        string
	Default     bool
}

var databaseKindDefaults = map[string]databaseDefaults{
	db.DBPostgres:   {Port: 5432, User: "postgres", DataPath: "/var/lib/postgresql/data", Scheme: "postgresql"},
	db.DBMySQL:      {Port: 3306, User: "root", DataPath: "/var/lib/mysql", Scheme: "mysql"},
	db.DBMariaDB:    {Port: 3306, User: "root", DataPath: "/var/lib/mysql", Scheme: "mysql"},
	db.DBRedis:      {Port: 6379, User: "", DataPath: "/data", Scheme: "redis"},
	db.DBMongo:      {Port: 27017, User: "root", DataPath: "/data/db", Scheme: "mongodb"},
	db.DBKeyDB:      {Port: 6379, User: "", DataPath: "/data", Scheme: "redis"},
	db.DBDragonfly:  {Port: 6379, User: "", DataPath: "/data", Scheme: "redis"},
	db.DBClickHouse: {Port: 8123, User: "default", DataPath: "/var/lib/clickhouse", Scheme: "http"},
}

var databaseCatalog = map[string][]databaseVariant{
	db.DBPostgres: {
		{Label: "PostgreSQL 18", Image: "postgres:18-alpine", Description: "PostgreSQL 18 (Alpine image)", Default: true},
		{Label: "PostgreSQL 17", Image: "postgres:17-alpine", Description: "PostgreSQL 17 (Alpine image)"},
		{Label: "PostgreSQL 16", Image: "postgres:16-alpine", Description: "PostgreSQL 16 (Alpine image)"},
		{Label: "PostGIS", Image: "postgis/postgis:17-3.5", Description: "PostgreSQL with PostGIS geographic extensions", Note: "AMD only"},
		{Label: "PGVector 17", Image: "pgvector/pgvector:pg17", Description: "PostgreSQL with vector extensions for embeddings"},
		{Label: "PGVector 16", Image: "pgvector/pgvector:pg16", Description: "PostgreSQL with vector extensions for embeddings"},
	},
	db.DBMySQL: {
		{Label: "MySQL 8.4", Image: "mysql:8.4", Description: "MySQL 8.4 LTS", Default: true},
		{Label: "MySQL 8.0", Image: "mysql:8.0", Description: "MySQL 8.0 (previous LTS)"},
	},
	db.DBMariaDB: {
		{Label: "MariaDB 11.8", Image: "mariadb:11.8", Description: "MariaDB 11.8, a drop-in replacement for MySQL", Default: true},
		{Label: "MariaDB 11.4", Image: "mariadb:11.4", Description: "MariaDB 11.4 LTS"},
	},
	db.DBRedis: {
		{Label: "Redis 7", Image: "redis:7-alpine", Description: "Redis 7 (Alpine image)", Default: true},
		{Label: "Redis 8", Image: "redis:8-alpine", Description: "Redis 8 (Alpine image)"},
		{Label: "Valkey 8", Image: "valkey/valkey:8-alpine", Description: "Valkey 8, the open-source fork of Redis"},
	},
	db.DBMongo: {
		{Label: "MongoDB 8", Image: "mongo:8", Description: "MongoDB 8 NoSQL database", Default: true},
		{Label: "MongoDB 7", Image: "mongo:7", Description: "MongoDB 7 NoSQL database"},
	},
	db.DBKeyDB: {
		{Label: "KeyDB", Image: "eqalpha/keydb:latest", Description: "A multithreaded, Redis-compatible in-memory store", Default: true},
	},
	db.DBDragonfly: {
		{Label: "DragonflyDB", Image: "docker.dragonflydb.io/dragonflydb/dragonfly:latest", Description: "An in-memory datastore compatible with Redis and Memcached", Default: true},
	},
	db.DBClickHouse: {
		{Label: "ClickHouse 24.8", Image: "clickhouse/clickhouse-server:24.8", Description: "A column-oriented database for real-time analytics", Default: true},
		{Label: "ClickHouse 23.8", Image: "clickhouse/clickhouse-server:23.8", Description: "ClickHouse 23.8 LTS"},
	},
}

func databaseDefaultImage(kind string) string {
	for _, variant := range databaseCatalog[kind] {
		if variant.Default {
			return variant.Image
		}
	}
	if variants := databaseCatalog[kind]; len(variants) > 0 {
		return variants[0].Image
	}
	return ""
}

func databaseImageAllowed(kind, ref string) bool {
	for _, variant := range databaseCatalog[kind] {
		if variant.Image == ref {
			return true
		}
	}
	return false
}

// imageTag returns the tag portion of an image reference.
func imageTag(ref string) string {
	lastSlash := strings.LastIndex(ref, "/")
	lastColon := strings.LastIndex(ref, ":")
	if lastColon > lastSlash {
		return ref[lastColon+1:]
	}
	return "latest"
}

func imageRepo(ref string) string {
	lastSlash := strings.LastIndex(ref, "/")
	lastColon := strings.LastIndex(ref, ":")
	if lastColon > lastSlash {
		return ref[:lastColon]
	}
	return ref
}

// databaseSpec resolves the run spec for a kind. An explicit image wins; a
// bare version overrides the tag of the kind's default image (legacy rows).
func databaseSpec(kind, version, image string) databaseDefaults {
	spec := databaseKindDefaults[kind]
	ref := strings.TrimSpace(image)
	if ref == "" {
		ref = databaseDefaultImage(kind)
		if version != "" && ref != "" {
			ref = imageRepo(ref) + ":" + version
		}
	}
	spec.Image = ref
	spec.Version = imageTag(ref)
	// PostgreSQL 18+ images changed their data layout: PGDATA defaults to
	// /var/lib/postgresql/<major>/docker and the entrypoint REFUSES to start
	// (exit 1, restart loop) when a volume is mounted at the pre-18 path
	// /var/lib/postgresql/data. Mounting one level up at /var/lib/postgresql
	// is the supported layout for 18+; <=17 keeps the classic path so
	// existing volumes with data in .../data stay untouched.
	if kind == db.DBPostgres && postgresMajorVersion(ref) >= 18 {
		spec.DataPath = "/var/lib/postgresql"
	}
	return spec
}

// postgresMajorVersion extracts the major version from a postgres-family
// image reference: "postgres:18-alpine" -> 18, "pgvector/pgvector:pg17" -> 17,
// "postgis/postgis:17-3.5" -> 17.
func postgresMajorVersion(ref string) int {
	tag := strings.TrimLeft(imageTag(ref), "pg")
	end := 0
	for end < len(tag) && tag[end] >= '0' && tag[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0
	}
	major, _ := strconv.Atoi(tag[:end])
	return major
}

// specForDatabase resolves a stored record, preferring its exact image.
func specForDatabase(database *db.Database) databaseDefaults {
	return databaseSpec(database.Kind, database.Version, database.Image)
}

// databaseCredentials carries the operator-chosen (or generated/defaulted)
// login material for one database.
type databaseCredentials struct {
	User            string
	Password        string
	InitialDatabase string
	InitArgs        string
	HostAuthMethod  string
	// SSLEnabled/SSLMode are the stored client-TLS preference shown in the
	// Access section; for PostgreSQL the mode is also reflected in
	// connection URLs as ?sslmode=.
	SSLEnabled bool
	SSLMode    string
}

var (
	dbUserPattern     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.\-]{0,63}$`)
	dbNamePattern     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	dbInitArgsPattern = regexp.MustCompile(`^[A-Za-z0-9_=. ,:\-]*$`)
)

var postgresHostAuthMethods = map[string]bool{
	"": true, "trust": true, "scram-sha-256": true, "md5": true, "password": true,
}

// Client TLS modes offered in the Access section (PostgreSQL sslmode values).
var databaseSSLModes = map[string]bool{
	"require": true, "prefer": true, "verify-ca": true, "verify-full": true,
}

// databaseEnv sets the credential variables each image expects.
func databaseEnv(kind string, creds databaseCredentials) []string {
	var env []string
	switch kind {
	case db.DBPostgres:
		env = append(env, "POSTGRES_PASSWORD="+creds.Password)
		if creds.User != "" {
			env = append(env, "POSTGRES_USER="+creds.User)
		}
		if creds.InitialDatabase != "" {
			env = append(env, "POSTGRES_DB="+creds.InitialDatabase)
		}
		if creds.InitArgs != "" {
			env = append(env, "POSTGRES_INITDB_ARGS="+creds.InitArgs)
		}
		if creds.HostAuthMethod != "" {
			env = append(env, "POSTGRES_HOST_AUTH_METHOD="+creds.HostAuthMethod)
		}
	case db.DBMySQL:
		env = append(env, "MYSQL_ROOT_PASSWORD="+creds.Password)
		if creds.User != "" && creds.User != "root" {
			env = append(env, "MYSQL_USER="+creds.User, "MYSQL_PASSWORD="+creds.Password)
		}
		if creds.InitialDatabase != "" {
			env = append(env, "MYSQL_DATABASE="+creds.InitialDatabase)
		}
	case db.DBMariaDB:
		env = append(env, "MARIADB_ROOT_PASSWORD="+creds.Password)
		if creds.User != "" && creds.User != "root" {
			env = append(env, "MARIADB_USER="+creds.User, "MARIADB_PASSWORD="+creds.Password)
		}
		if creds.InitialDatabase != "" {
			env = append(env, "MARIADB_DATABASE="+creds.InitialDatabase)
		}
	case db.DBMongo:
		if creds.User != "" {
			env = append(env, "MONGO_INITDB_ROOT_USERNAME="+creds.User)
		}
		env = append(env, "MONGO_INITDB_ROOT_PASSWORD="+creds.Password)
		if creds.InitialDatabase != "" {
			env = append(env, "MONGO_INITDB_DATABASE="+creds.InitialDatabase)
		}
	case db.DBClickHouse:
		if creds.User != "" {
			env = append(env, "CLICKHOUSE_USER="+creds.User)
		}
		env = append(env, "CLICKHOUSE_PASSWORD="+creds.Password)
		if creds.InitialDatabase != "" {
			env = append(env, "CLICKHOUSE_DB="+creds.InitialDatabase)
		}
	}
	return env
}

// databaseCmd carries authentication for the Redis-family images, whose
// entrypoints take the password as a server flag rather than an env var.
func databaseCmd(kind string, creds databaseCredentials) []string {
	switch kind {
	case db.DBRedis, db.DBKeyDB:
		if creds.Password == "" {
			return nil
		}
		return []string{"--requirepass", creds.Password, "--appendonly", "yes"}
	case db.DBDragonfly:
		if creds.Password == "" {
			return nil
		}
		return []string{"--data_dir=/data", "--authkey=" + creds.Password}
	}
	return nil
}

// databaseConnectionURL builds scheme://user:pass@host:port/db.
func databaseConnectionURL(scheme, user, password, host string, port int, database string) string {
	u := &url.URL{Scheme: scheme, Host: net.JoinHostPort(host, strconv.Itoa(port))}
	switch {
	case password != "":
		u.User = url.UserPassword(user, password)
	case user != "":
		u.User = url.User(user)
	}
	if database != "" {
		u.Path = "/" + database
	}
	return u.String()
}

// connectionURLWithSSL reflects the stored SSL preference for PostgreSQL
// clients (?sslmode=) when SSL is enabled.
func connectionURLWithSSL(raw, kind string, creds databaseCredentials) string {
	if kind != db.DBPostgres || !creds.SSLEnabled {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	mode := creds.SSLMode
	if mode == "" {
		mode = "require"
	}
	query := u.Query()
	query.Set("sslmode", mode)
	u.RawQuery = query.Encode()
	return u.String()
}

// dockerSpec is the internal builder for a database container.
type dockerSpec struct {
	Name   string
	Image  string
	Env    []string
	Cmd    []string
	Labels map[string]string
	Ports  map[int]int
	// HostIP binds published ports to one host address (127.0.0.1 for
	// panel-managed engines); empty means 0.0.0.0.
	HostIP   string
	Networks []string
	Restart  string
	Volumes  []mountSpec
	// HealthCheck configures the container healthcheck (engines).
	HealthCheck *docker.HealthConfig
	// Resource constraints; zero/empty/nil keeps the engine default.
	CPULimit          float64
	MemoryLimit       int64
	CPUShares         int64
	CpusetCpus        string
	MemoryReservation int64
	MemorySwap        int64
	Swappiness        *int64
}

type mountSpec struct {
	Source string
	Target string
}

func (d dockerSpec) toDocker() *docker.ContainerSpec {
	mounts := make([]docker.Mount, 0, len(d.Volumes))
	for _, v := range d.Volumes {
		mounts = append(mounts, docker.Mount{Source: v.Source, Target: v.Target})
	}
	return &docker.ContainerSpec{
		Name:              d.Name,
		Image:             d.Image,
		Env:               d.Env,
		Cmd:               d.Cmd,
		Labels:            d.Labels,
		Ports:             d.Ports,
		HostIP:            d.HostIP,
		Networks:          d.Networks,
		Volumes:           mounts,
		HealthCheck:       d.HealthCheck,
		RestartPolicy:     "unless-stopped",
		CPULimit:          d.CPULimit,
		MemoryLimit:       d.MemoryLimit,
		CPUShares:         d.CPUShares,
		CpusetCpus:        d.CpusetCpus,
		MemoryReservation: d.MemoryReservation,
		MemorySwap:        d.MemorySwap,
		Swappiness:        d.Swappiness,
	}
}

// databaseContainerName derives the engine name from the immutable record ID.
// Using the display name let two databases called "cache" overwrite each
// other's container.
func databaseContainerName(database *db.Database) string {
	return "db-" + database.ID
}

func databaseVolumeName(database *db.Database) string {
	return "meghify-db-" + database.ID
}

func (s *Server) listDatabases(w http.ResponseWriter, r *http.Request) {
	databases, err := s.store.Resources.ListDatabases(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, databases)
}

func (s *Server) getDatabase(w http.ResponseWriter, r *http.Request) {
	database, err := s.store.Resources.DatabaseByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		mapError(w, err)
		return
	}
	// Breadcrumb context: databases live inside Project -> Environment, and
	// the detail page shows that trail like application pages do.
	payload := struct {
		*db.Database
		ProjectID       string `json:"projectId,omitempty"`
		ProjectName     string `json:"projectName,omitempty"`
		EnvironmentName string `json:"environmentName,omitempty"`
	}{Database: database}
	if env, err := s.store.Projects.EnvironmentByID(r.Context(), database.EnvironmentID); err == nil && env != nil {
		payload.EnvironmentName = env.Name
		payload.ProjectID = env.ProjectID
		if project, err := s.store.Projects.ProjectByID(r.Context(), env.ProjectID); err == nil && project != nil {
			payload.ProjectName = project.Name
		}
	}
	writeJSON(w, http.StatusOK, payload)
}

// getDatabaseCredentials returns the stored login material for the detail
// page. Admin-only (registered inside the RequireAdmin group) and audited:
// revealing a password is a privileged read.
func (s *Server) getDatabaseCredentials(w http.ResponseWriter, r *http.Request) {
	database, err := s.store.Resources.DatabaseByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		mapError(w, err)
		return
	}
	creds := s.databaseStoredCredentials(r.Context(), database)
	defaults := specForDatabase(database)

	internalURL := connectionURLWithSSL(databaseConnectionURL(defaults.Scheme, creds.User, creds.Password,
		databaseContainerName(database), defaults.Port, creds.InitialDatabase), database.Kind, creds)
	externalURL := ""
	if database.PublicPort > 0 {
		host := r.Host
		if h, _, err := net.SplitHostPort(r.Host); err == nil {
			host = h
		}
		externalURL = connectionURLWithSSL(databaseConnectionURL(defaults.Scheme, creds.User, creds.Password,
			host, database.PublicPort, creds.InitialDatabase), database.Kind, creds)
	}

	s.audit(r.Context(), r, "database.credentials.view", "database", database.ID, nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"user":            creds.User,
		"password":        creds.Password,
		"initialDatabase": creds.InitialDatabase,
		"initArgs":        creds.InitArgs,
		"hostAuthMethod":  creds.HostAuthMethod,
		"sslEnabled":      creds.SSLEnabled,
		"sslMode":         creds.SSLMode,
		"internalUrl":     internalURL,
		"externalUrl":     externalURL,
	})
}

// latestDatabaseOperation returns the newest lifecycle operation (with its
// live output tail) for the startup-logs view.
func (s *Server) latestDatabaseOperation(w http.ResponseWriter, r *http.Request) {
	op, err := s.store.Resources.LatestDatabaseOperation(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, op)
}

// latestOperationAnywhere returns the newest operation across all databases.
// The create wizard polls it while a creation is in flight (the new
// database ID is not known until the synchronous create responds).
func (s *Server) latestOperationAnywhere(w http.ResponseWriter, r *http.Request) {
	op, err := s.store.Resources.LatestDatabaseOperation(r.Context(), "")
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, op)
}

func (s *Server) listDatabaseOperations(w http.ResponseWriter, r *http.Request) {
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 50 {
		limit = 50
	}
	ops, err := s.store.Resources.ListDatabaseOperations(r.Context(), chi.URLParam(r, "id"), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ops)
}

// updateDatabase edits a database record from its detail page.
//
// Name, description and the stored credentials can change anytime — changing
// credentials here does NOT change them inside the running engine; it changes
// what the panel stores and uses when the container is recreated (the detail
// page warns about exactly that). Image and public-port changes need the
// container recreated: image changes require a stopped database, port
// changes stop+recreate immediately (data volume kept).
func (s *Server) updateDatabase(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	database, err := s.store.Resources.DatabaseByID(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}

	var req struct {
		Name                   *string  `json:"name"`
		Description            *string  `json:"description"`
		Image                  *string  `json:"image"`
		Username               *string  `json:"username"`
		Password               *string  `json:"password"`
		InitialDatabase        *string  `json:"initialDatabase"`
		InitArgs               *string  `json:"initArgs"`
		HostAuthMethod         *string  `json:"hostAuthMethod"`
		SSLEnabled             *bool    `json:"sslEnabled"`
		SSLMode                *string  `json:"sslMode"`
		PublicPort             *int     `json:"publicPort"`
		CPULimit               *float64 `json:"cpuLimit"`
		MemoryLimitBytes       *int64   `json:"memoryLimitBytes"`
		CPUShares              *int64   `json:"cpuShares"`
		CpusetCpus             *string  `json:"cpusetCpus"`
		MemoryReservationBytes *int64   `json:"memoryReservationBytes"`
		MemorySwapBytes        *int64   `json:"memorySwapBytes"`
		Swappiness             *int64   `json:"swappiness"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	wasRunning := database.Status == db.StatusRunning
	imageChanged := false
	portChanged := false

	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			writeError(w, http.StatusBadRequest, "database name is required")
			return
		}
		database.Name = name
	}
	if req.Description != nil {
		if len(strings.TrimSpace(*req.Description)) > 500 {
			writeError(w, http.StatusBadRequest, "description is too long")
			return
		}
		database.Description = strings.TrimSpace(*req.Description)
	}
	if req.Image != nil && strings.TrimSpace(*req.Image) != "" {
		ref := strings.TrimSpace(*req.Image)
		if !databaseImageAllowed(database.Kind, ref) {
			writeError(w, http.StatusBadRequest, "unsupported image for this database kind")
			return
		}
		if ref != database.Image {
			if database.Status == db.StatusDeploying {
				writeError(w, http.StatusConflict, "database is still being created")
				return
			}
			if wasRunning {
				writeError(w, http.StatusConflict, "stop the database before changing its image")
				return
			}
			imageChanged = true
			database.Image = ref
			database.Version = imageTag(ref)
		}
	}
	if req.PublicPort != nil {
		port := *req.PublicPort
		if port != 0 && (port < 1024 || port > 65535) {
			writeError(w, http.StatusBadRequest, "publicPort must be 0 (private) or between 1024 and 65535")
			return
		}
		if port != 0 && port != database.PublicPort {
			others, err := s.store.Resources.ListDatabases(r.Context())
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			for _, other := range others {
				if other.ID != database.ID && other.PublicPort == port {
					writeError(w, http.StatusConflict, "public port is already used by another database")
					return
				}
			}
		}
		if port != database.PublicPort {
			if database.Status == db.StatusDeploying {
				writeError(w, http.StatusConflict, "database is still being created")
				return
			}
			portChanged = true
			database.PublicPort = port
		}
	}

	// Credential fields are stored sealed, mirroring creation. A blank
	// password means "keep the current one".
	creds := s.databaseStoredCredentials(r.Context(), database)
	if req.Username != nil {
		user := strings.TrimSpace(*req.Username)
		if user != "" {
			if !dbUserPattern.MatchString(user) {
				writeError(w, http.StatusBadRequest, "invalid username")
				return
			}
			if (database.Kind == db.DBMySQL || database.Kind == db.DBMariaDB) && user == "root" {
				writeError(w, http.StatusBadRequest, "the root user is managed by the panel; choose a different username or leave it blank")
				return
			}
		}
		creds.User = user
	}
	if req.Password != nil && *req.Password != "" {
		if len(*req.Password) < 8 {
			writeError(w, http.StatusBadRequest, "password must be at least 8 characters")
			return
		}
		creds.Password = *req.Password
	}
	if req.InitialDatabase != nil {
		name := strings.TrimSpace(*req.InitialDatabase)
		if name != "" && !dbNamePattern.MatchString(name) {
			writeError(w, http.StatusBadRequest, "invalid initial database name")
			return
		}
		creds.InitialDatabase = name
	}
	if req.InitArgs != nil {
		args := strings.TrimSpace(*req.InitArgs)
		if args != "" {
			if database.Kind != db.DBPostgres {
				writeError(w, http.StatusBadRequest, "initArgs is only supported for PostgreSQL")
				return
			}
			if len(args) > 500 || !dbInitArgsPattern.MatchString(args) {
				writeError(w, http.StatusBadRequest, "invalid initArgs")
				return
			}
		}
		creds.InitArgs = args
	}
	if req.HostAuthMethod != nil {
		method := strings.TrimSpace(*req.HostAuthMethod)
		if method != "" {
			if database.Kind != db.DBPostgres {
				writeError(w, http.StatusBadRequest, "hostAuthMethod is only supported for PostgreSQL")
				return
			}
			if !postgresHostAuthMethods[method] {
				writeError(w, http.StatusBadRequest, "invalid hostAuthMethod")
				return
			}
		}
		creds.HostAuthMethod = method
	}
	sslChanged := false
	if req.SSLEnabled != nil && *req.SSLEnabled != creds.SSLEnabled {
		sslChanged = true
		creds.SSLEnabled = *req.SSLEnabled
	}
	if req.SSLMode != nil {
		mode := strings.TrimSpace(*req.SSLMode)
		if mode != "" {
			if !databaseSSLModes[mode] {
				writeError(w, http.StatusBadRequest, "invalid sslMode")
				return
			}
			if mode != creds.SSLMode {
				sslChanged = true
				creds.SSLMode = mode
			}
		}
	}
	if sslChanged && wasRunning {
		writeError(w, http.StatusConflict, "stop the database before changing SSL settings")
		return
	}

	limitsChanged := false
	if req.CPULimit != nil && *req.CPULimit != database.CPULimit {
		limitsChanged = true
		database.CPULimit = *req.CPULimit
	}
	if req.MemoryLimitBytes != nil && *req.MemoryLimitBytes != database.MemoryLimitBytes {
		limitsChanged = true
		database.MemoryLimitBytes = *req.MemoryLimitBytes
	}
	if req.CPUShares != nil && *req.CPUShares != database.CPUShares {
		limitsChanged = true
		database.CPUShares = *req.CPUShares
	}
	if req.CpusetCpus != nil && strings.TrimSpace(*req.CpusetCpus) != database.CpusetCpus {
		limitsChanged = true
		database.CpusetCpus = strings.TrimSpace(*req.CpusetCpus)
	}
	if req.MemoryReservationBytes != nil && *req.MemoryReservationBytes != database.MemoryReservationBytes {
		limitsChanged = true
		database.MemoryReservationBytes = *req.MemoryReservationBytes
	}
	if req.MemorySwapBytes != nil && *req.MemorySwapBytes != database.MemorySwapBytes {
		limitsChanged = true
		database.MemorySwapBytes = *req.MemorySwapBytes
	}
	if req.Swappiness != nil && *req.Swappiness != database.Swappiness {
		limitsChanged = true
		database.Swappiness = *req.Swappiness
	}
	if err := validateResourceConstraints(database.CPUShares, database.CpusetCpus, database.MemoryReservationBytes, database.MemorySwapBytes, database.Swappiness, database.MemoryLimitBytes); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if database.CPULimit < 0 {
		writeError(w, http.StatusBadRequest, "cpuLimit cannot be negative")
		return
	}

	needsRecreate := imageChanged || portChanged
	var op *databaseOperationRun
	opErrText := ""
	if needsRecreate {
		op = s.beginDatabaseOperation(r.Context(), database.ID, db.DBOpRecreate)
		defer func() { op.finish(opErrText) }()
		op.log("Recreating container for updated configuration…")
		if err := s.removeDatabaseContainer(r.Context(), database); err != nil {
			opErrText = "remove container: " + err.Error()
			writeError(w, http.StatusInternalServerError, opErrText)
			return
		}
		op.log("Container removed; data volume kept.")
		if wasRunning {
			_ = s.store.Resources.PatchDatabaseStatus(r.Context(), database.ID, db.StatusStopped)
			database.Status = db.StatusStopped
		}
	}

	if err := s.store.Resources.UpdateDatabase(r.Context(), database); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	storeVar := func(key, value string) {
		if sealed, serr := s.auth.Seal(value); serr == nil {
			_ = s.store.Applications.UpsertEnvVar(r.Context(), &db.EnvVar{
				ID: db.NewID(), Target: db.TargetDatabase, TargetID: database.ID,
				Key: key, ValueEnc: sealed, IsSecret: true,
			})
		}
	}
	if req.Password != nil && *req.Password != "" {
		storeVar("ROOT_PASSWORD", creds.Password)
	}
	if req.Username != nil {
		storeVar("DATABASE_USER", creds.User)
	}
	if req.InitialDatabase != nil {
		storeVar("DATABASE_NAME", creds.InitialDatabase)
	}
	if req.InitArgs != nil {
		storeVar("INITDB_ARGS", creds.InitArgs)
	}
	if req.HostAuthMethod != nil {
		storeVar("HOST_AUTH_METHOD", creds.HostAuthMethod)
	}
	if req.SSLEnabled != nil {
		storeVar("SSL_ENABLED", strconv.FormatBool(creds.SSLEnabled))
	}
	if req.SSLMode != nil && creds.SSLMode != "" {
		storeVar("SSL_MODE", creds.SSLMode)
	}

	// A port change on a running database recreates it right away (data kept
	// in the volume); an image change already required a stopped database,
	// so recreation waits for the next Start.
	if portChanged && wasRunning {
		if err := s.createDatabaseContainer(r.Context(), database, op); err != nil {
			opErrText = "recreate container: " + err.Error()
			writeError(w, http.StatusInternalServerError, opErrText)
			return
		}
		if refreshed, err := s.store.Resources.DatabaseByID(r.Context(), database.ID); err == nil {
			database = refreshed
		}
	} else if needsRecreate {
		_ = s.store.Resources.PatchDatabaseStatus(r.Context(), database.ID, db.StatusStopped)
		database.Status = db.StatusStopped
	}

	// Live-push changed limits to the running container (best
	// effort; the stored record applies on recreate regardless).
	if wasRunning && !needsRecreate && limitsChanged {
		if client, cerr := s.clientForNode(r.Context(), database.NodeID); cerr == nil {
			if container, cerr := client.ContainerByName(r.Context(), databaseContainerName(database)); cerr == nil && container != nil {
				_ = client.UpdateContainerResourcesFull(r.Context(), container.ID, docker.ResourceLimits{
					CPULimit:          database.CPULimit,
					MemoryLimit:       database.MemoryLimitBytes,
					CPUShares:         specCPUSharesFor(database.CPUShares),
					CpusetCpus:        database.CpusetCpus,
					MemoryReservation: database.MemoryReservationBytes,
					MemorySwap:        database.MemorySwapBytes,
					Swappiness:        specSwappinessFor(database.Swappiness),
				})
			}
		}
	}

	s.audit(r.Context(), r, "database.update", "database", database.ID, map[string]any{
		"imageChanged": imageChanged, "portChanged": portChanged,
	})
	writeJSON(w, http.StatusOK, database)
}

// createDatabase provisions a database container from the catalog.
//
// Credentials are operator-chosen or generated; either way the password is
// written into the environment_vars table encrypted at rest and returned
// exactly once so the user can store it in their app config.
func (s *Server) createDatabase(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name                   string  `json:"name"`
		Kind                   string  `json:"kind"`
		Version                string  `json:"version"`
		Image                  string  `json:"image"`
		Description            string  `json:"description"`
		Username               string  `json:"username"`
		Password               string  `json:"password"`
		InitialDatabase        string  `json:"initialDatabase"`
		InitArgs               string  `json:"initArgs"`
		HostAuthMethod         string  `json:"hostAuthMethod"`
		EnvironmentID          string  `json:"environmentId"`
		NodeID                 string  `json:"nodeId"`
		CPULimit               float64 `json:"cpuLimit"`
		MemoryLimitBytes       int64   `json:"memoryLimitBytes"`
		CPUShares              int64   `json:"cpuShares"`
		CpusetCpus             string  `json:"cpusetCpus"`
		MemoryReservationBytes int64   `json:"memoryReservationBytes"`
		MemorySwapBytes        int64   `json:"memorySwapBytes"`
		Swappiness             *int64  `json:"swappiness"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	kind := strings.TrimSpace(strings.ToLower(req.Kind))
	if _, ok := databaseKindDefaults[kind]; !ok {
		writeError(w, http.StatusBadRequest, "unsupported database kind")
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "database name is required")
		return
	}
	if req.EnvironmentID == "" {
		writeError(w, http.StatusBadRequest, "environmentId is required")
		return
	}
	if _, err := s.store.Projects.EnvironmentByID(r.Context(), req.EnvironmentID); err != nil {
		mapError(w, err)
		return
	}
	if err := s.validateNodeSelection(r.Context(), req.NodeID); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	imageRef := strings.TrimSpace(req.Image)
	if imageRef != "" && !databaseImageAllowed(kind, imageRef) {
		writeError(w, http.StatusBadRequest, "unsupported image for this database kind")
		return
	}
	username := strings.TrimSpace(req.Username)
	if username != "" {
		if !dbUserPattern.MatchString(username) {
			writeError(w, http.StatusBadRequest, "invalid username: use letters, digits, underscores or hyphens, starting with a letter or underscore")
			return
		}
		if (kind == db.DBMySQL || kind == db.DBMariaDB) && username == "root" {
			writeError(w, http.StatusBadRequest, "the root user is managed by the panel; choose a different username or leave it blank")
			return
		}
	}
	if req.Password != "" && len(req.Password) < 8 {
		writeError(w, http.StatusBadRequest, "password must be at least 8 characters")
		return
	}
	initialDatabase := strings.TrimSpace(req.InitialDatabase)
	if initialDatabase != "" && !dbNamePattern.MatchString(initialDatabase) {
		writeError(w, http.StatusBadRequest, "invalid initial database name")
		return
	}
	initArgs := strings.TrimSpace(req.InitArgs)
	if initArgs != "" {
		if kind != db.DBPostgres {
			writeError(w, http.StatusBadRequest, "initArgs is only supported for PostgreSQL")
			return
		}
		if len(initArgs) > 500 || !dbInitArgsPattern.MatchString(initArgs) {
			writeError(w, http.StatusBadRequest, "invalid initArgs")
			return
		}
	}
	hostAuthMethod := strings.TrimSpace(req.HostAuthMethod)
	if hostAuthMethod != "" {
		if kind != db.DBPostgres {
			writeError(w, http.StatusBadRequest, "hostAuthMethod is only supported for PostgreSQL")
			return
		}
		if !postgresHostAuthMethods[hostAuthMethod] {
			writeError(w, http.StatusBadRequest, "invalid hostAuthMethod")
			return
		}
	}
	description := strings.TrimSpace(req.Description)
	if len(description) > 500 {
		writeError(w, http.StatusBadRequest, "description is too long")
		return
	}
	if req.CPULimit < 0 {
		writeError(w, http.StatusBadRequest, "cpuLimit cannot be negative")
		return
	}
	if err := validateResourceConstraints(req.CPUShares, strings.TrimSpace(req.CpusetCpus), req.MemoryReservationBytes, req.MemorySwapBytes, swappinessValue(req.Swappiness), req.MemoryLimitBytes); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	defaults := databaseSpec(kind, req.Version, imageRef)
	password := req.Password
	if password == "" {
		var err error
		password, err = generateStrongPassword()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	effectiveUser := username
	if effectiveUser == "" {
		effectiveUser = defaults.User
	}
	effectiveInitial := initialDatabase
	if effectiveInitial == "" {
		switch kind {
		case db.DBPostgres:
			effectiveInitial = effectiveUser
		case db.DBClickHouse:
			effectiveInitial = "default"
		}
	}
	creds := databaseCredentials{
		User:            effectiveUser,
		Password:        password,
		InitialDatabase: effectiveInitial,
		InitArgs:        initArgs,
		HostAuthMethod:  hostAuthMethod,
	}

	database := &db.Database{
		ID:                     db.NewID(),
		EnvironmentID:          req.EnvironmentID,
		NodeID:                 strings.TrimSpace(req.NodeID),
		Name:                   strings.TrimSpace(req.Name),
		Kind:                   kind,
		Version:                defaults.Version,
		Image:                  defaults.Image,
		Description:            description,
		Status:                 db.StatusDeploying,
		CPULimit:               req.CPULimit,
		MemoryLimitBytes:       req.MemoryLimitBytes,
		CPUShares:              req.CPUShares,
		CpusetCpus:             strings.TrimSpace(req.CpusetCpus),
		MemoryReservationBytes: req.MemoryReservationBytes,
		MemorySwapBytes:        req.MemorySwapBytes,
		Swappiness:             swappinessValue(req.Swappiness),
	}
	if err := s.store.Resources.CreateDatabase(r.Context(), database); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	op := s.beginDatabaseOperation(r.Context(), database.ID, db.DBOpCreate)
	errText := ""
	defer func() { op.finish(errText) }()
	op.log("Starting database.")
	op.log("Creating directories.")
	op.log("Directories created successfully.")

	client, err := s.clientForNode(r.Context(), database.NodeID)
	if err != nil {
		errText = err.Error()
		s.store.Resources.PatchDatabaseStatus(r.Context(), database.ID, db.StatusError)
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}

	// Fresh VPS images are not local yet; pull the database image before creating
	// its container so the first create works without a manual docker pull.
	// Pull progress streams into the operation log the UI polls.
	imageRef = defaults.Image
	op.log("Pulling " + imageRef + " image.")
	if err := client.PullImage(r.Context(), imageRef, newPullLogWriter(op, imageRef)); err != nil {
		errText = "pull image: " + err.Error()
		s.store.Resources.PatchDatabaseStatus(r.Context(), database.ID, db.StatusError)
		writeError(w, http.StatusInternalServerError, errText)
		return
	}
	op.log("  Image " + imageRef + " Pulled")
	op.log("Volume " + databaseVolumeName(database) + " Creating")

	spec := dockerSpec{
		Name:    databaseContainerName(database),
		Image:   imageRef,
		Env:     databaseEnv(kind, creds),
		Cmd:     databaseCmd(kind, creds),
		Labels:  map[string]string{"meghify.resource": "database", "meghify.database": database.ID},
		Ports:   map[int]int{defaults.Port: database.PublicPort},
		Restart: "unless-stopped",
		Volumes: []mountSpec{{Source: databaseVolumeName(database), Target: defaults.DataPath}},
	}
	containerID, err := client.CreateContainer(r.Context(), spec.toDocker())
	if err != nil {
		errText = err.Error()
		s.store.Resources.PatchDatabaseStatus(r.Context(), database.ID, db.StatusError)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	op.log("Volume " + databaseVolumeName(database) + " Created")
	op.log("Container " + databaseContainerName(database) + " Creating")
	op.log("Container " + databaseContainerName(database) + " Created")
	op.log("Container " + databaseContainerName(database) + " Starting")
	if err := client.StartContainer(r.Context(), containerID); err != nil {
		errText = err.Error()
		s.store.Resources.PatchDatabaseStatus(r.Context(), database.ID, db.StatusError)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	op.log("Database started.")
	op.log("  Container " + databaseContainerName(database) + " Started")
	if err := confirmDatabaseStartup(r.Context(), client, containerID); err != nil {
		errText = "container failed to stay running: " + err.Error()
		op.log(errText)
		if tail, terr := client.TailContainerLogs(r.Context(), containerID, "40", 8*1024); terr == nil && strings.TrimSpace(tail) != "" {
			op.log("Recent container output:\n" + tail)
		}
		s.store.Resources.PatchDatabaseStatus(r.Context(), database.ID, db.StatusError)
		writeError(w, http.StatusInternalServerError, errText+" (see Startup logs)")
		return
	}
	s.store.Resources.PatchDatabaseStatus(r.Context(), database.ID, db.StatusRunning)

	// Store the credentials encrypted so a recreated container (and linked
	// apps) can recover them without ever exposing the password again.
	storeVar := func(key, value string) {
		if value == "" {
			return
		}
		if sealed, serr := s.auth.Seal(value); serr == nil {
			_ = s.store.Applications.UpsertEnvVar(r.Context(), &db.EnvVar{
				ID:       db.NewID(),
				Target:   db.TargetDatabase,
				TargetID: database.ID,
				Key:      key,
				ValueEnc: sealed,
				IsSecret: true,
			})
		}
	}
	storeVar("ROOT_PASSWORD", creds.Password)
	storeVar("DATABASE_USER", creds.User)
	storeVar("DATABASE_NAME", creds.InitialDatabase)
	storeVar("INITDB_ARGS", creds.InitArgs)
	storeVar("HOST_AUTH_METHOD", creds.HostAuthMethod)

	s.audit(r.Context(), r, "database.create", "database", database.ID,
		map[string]any{"kind": kind, "image": defaults.Image})

	internalURL := connectionURLWithSSL(databaseConnectionURL(defaults.Scheme, creds.User, creds.Password,
		databaseContainerName(database), defaults.Port, creds.InitialDatabase), database.Kind, creds)
	externalURL := ""
	if database.PublicPort > 0 {
		host := r.Host
		if h, _, err := net.SplitHostPort(r.Host); err == nil {
			host = h
		}
		externalURL = connectionURLWithSSL(databaseConnectionURL(defaults.Scheme, creds.User, creds.Password,
			host, database.PublicPort, creds.InitialDatabase), database.Kind, creds)
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"database":        database,
		"password":        creds.Password,
		"port":            defaults.Port,
		"user":            creds.User,
		"initialDatabase": creds.InitialDatabase,
		"image":           defaults.Image,
		"internalUrl":     internalURL,
		"externalUrl":     externalURL,
	})
}

func (s *Server) deleteDatabase(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	// The delete dialog's data options. Volumes default on when the
	// parameter is absent, keeping the previous full-teardown behaviour for
	// older callers; cleanup prunes unused images/build cache afterwards.
	removeVolumes := r.URL.Query().Get("volumes") != "0"
	removeBackups := r.URL.Query().Get("backups") != "0"
	cleanup := r.URL.Query().Get("cleanup") == "1"
	database, derr := s.store.Resources.DatabaseByID(r.Context(), id)
	if derr == nil {
		s.teardownDatabase(r.Context(), database, removeVolumes, removeBackups)
	}
	if err := s.store.Resources.DeleteDatabase(r.Context(), id); err != nil {
		mapError(w, err)
		return
	}
	result := map[string]any{"status": "ok"}
	if cleanup && s.docker != nil {
		if cleanupResult, err := deploy.RunDockerCleanup(r.Context(), s.docker, s.store, s.cfg, "manual", false); err == nil {
			result["spaceReclaimed"] = cleanupResult.Reclaimed
		}
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) startDatabase(w http.ResponseWriter, r *http.Request) {
	s.databaseAction(w, r, "start")
}

func (s *Server) stopDatabase(w http.ResponseWriter, r *http.Request) {
	s.databaseAction(w, r, "stop")
}

func (s *Server) databaseAction(w http.ResponseWriter, r *http.Request, action string) {
	id := chi.URLParam(r, "id")
	database, err := s.store.Resources.DatabaseByID(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	op := s.beginDatabaseOperation(r.Context(), id, action)
	errText := ""
	defer func() { op.finish(errText) }()

	client, err := s.clientForNode(r.Context(), database.NodeID)
	if err != nil {
		errText = err.Error()
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}

	container, err := client.ContainerByName(r.Context(), databaseContainerName(database))
	if err != nil {
		errText = err.Error()
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if container == nil {
		if action == "stop" {
			s.store.Resources.PatchDatabaseStatus(r.Context(), id, db.StatusStopped)
			writeJSON(w, http.StatusOK, map[string]string{"status": db.StatusStopped})
			return
		}
		// A prune or manual cleanup removed the container. Recreate it from the
		// stored definition: the data volume and the sealed credentials survive.
		op.log("Container not found — recreating from the stored definition…")
		if err := s.createDatabaseContainer(r.Context(), database, op); err != nil {
			errText = err.Error()
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": db.StatusRunning})
		return
	}

	containerName := databaseContainerName(database)
	if action == "stop" {
		op.log("Container " + containerName + " Stopping")
		err = client.StopContainer(r.Context(), container.ID, 20*time.Second)
		if err != nil {
			errText = err.Error()
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		op.log("Container " + containerName + " Stopped")
		s.store.Resources.PatchDatabaseStatus(r.Context(), id, db.StatusStopped)
		writeJSON(w, http.StatusOK, map[string]string{"status": db.StatusStopped})
		return
	}

	// Start and restart redeploy the container (pull → recreate → start),
	// like Coolify: configuration and image changes take effect, and the
	// startup log shows the full sequence instead of three lines. The data
	// volume is always kept.
	if action == "restart" {
		op.log("Container " + containerName + " Stopping")
		_ = client.StopContainer(r.Context(), container.ID, 20*time.Second)
		op.log("Container " + containerName + " Stopped")
	}
	if err := client.RemoveContainer(r.Context(), container.ID); err != nil {
		errText = err.Error()
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.createDatabaseContainer(r.Context(), database, op); err != nil {
		errText = err.Error()
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": db.StatusRunning})
}

func (s *Server) restartDatabase(w http.ResponseWriter, r *http.Request) {
	s.databaseAction(w, r, "restart")
}

// --- database operations (startup logs) --------------------------------------

// databaseOpWriter captures streamed output (image pull progress, lifecycle
// lines) into a capped tail, flushing to the operation row at most every
// 400ms so the UI can poll live logs during a long pull.
type databaseOpWriter struct {
	mu        sync.Mutex
	tail      string
	lastFlush time.Time
	flush     func(string)
}

func (w *databaseOpWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tail += string(p)
	if len(w.tail) > 64_000 {
		w.tail = w.tail[len(w.tail)-64_000:]
	}
	if time.Since(w.lastFlush) >= 400*time.Millisecond {
		w.flushLocked()
	}
	return len(p), nil
}

func (w *databaseOpWriter) flushLocked() {
	if w.flush != nil {
		w.flush(w.tail)
	}
	w.lastFlush = time.Now()
}

// Flush persists the current tail immediately.
func (w *databaseOpWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.flushLocked()
}

func (w *databaseOpWriter) tailText() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.tail
}

// databaseOperationRun tracks one recorded lifecycle operation and its log.
type databaseOperationRun struct {
	server  *Server
	id      string
	writer  *databaseOpWriter
	started time.Time
}

func (s *Server) beginDatabaseOperation(ctx context.Context, databaseID, action string) *databaseOperationRun {
	op := &db.DatabaseOperation{
		ID: db.NewID(), DatabaseID: databaseID, Action: action,
		Status: db.DBOpRunning, StartedAt: time.Now().UTC(),
	}
	_ = s.store.Resources.CreateDatabaseOperation(ctx, op)
	run := &databaseOperationRun{server: s, id: op.ID, started: op.StartedAt}
	run.writer = &databaseOpWriter{
		flush: func(tail string) {
			_ = s.store.Resources.UpdateDatabaseOperationOutput(context.Background(), op.ID, tail)
		},
	}
	return run
}

func (r *databaseOperationRun) log(line string) {
	if r == nil || r.writer == nil {
		return
	}
	_, _ = r.writer.Write([]byte(line + "\n"))
}

func (r *databaseOperationRun) finish(errText string) {
	if r == nil {
		return
	}
	r.writer.Flush()
	finished := time.Now().UTC()
	_ = r.server.store.Resources.FinishDatabaseOperation(context.Background(), r.id,
		finished, finished.Sub(r.started).Milliseconds(), r.writer.tailText(), errText)
}

// pullProgressLine matches daemon layer-progress lines
// ("1645cfdb7f22 Downloading 67.11MB") which stay unindented in the log.
var pullProgressLinePattern = regexp.MustCompile(`^(?:sha256:)?[0-9a-f]{12,64} (Downloading|Download complete|Extracting|Pull complete|Already exists|Verifying Checksum|Waiting|Retrying)( |$)`)

// pullLogWriter reshapes raw pull output into the familiar startup-log
// format: a summary "Image <ref> Pulling" line, layer progress lines kept
// verbatim, other daemon lines indented, and the noisy Digest/Status tail
// dropped (the caller logs the "Pulled" summary itself).
type pullLogWriter struct {
	op        *databaseOperationRun
	ref       string
	buf       string
	announced bool
}

func newPullLogWriter(op *databaseOperationRun, ref string) io.Writer {
	if op == nil {
		return io.Discard
	}
	return &pullLogWriter{op: op, ref: ref}
}

func (w *pullLogWriter) Write(p []byte) (int, error) {
	w.buf += string(p)
	for {
		idx := strings.IndexByte(w.buf, '\n')
		if idx < 0 {
			break
		}
		line := w.buf[:idx]
		w.buf = w.buf[idx+1:]
		if out := w.transform(line); out != "" {
			w.op.log(out)
		}
	}
	return len(p), nil
}

func (w *pullLogWriter) transform(line string) string {
	t := strings.TrimRight(line, "\r")
	if strings.HasPrefix(t, "Digest:") || strings.HasPrefix(t, "sha256:") ||
		strings.HasPrefix(t, "Status: Image is up to date") {
		return ""
	}
	if strings.Contains(t, "Pulling from ") {
		if w.announced {
			return ""
		}
		w.announced = true
		return "  Image " + w.ref + " Pulling"
	}
	if pullProgressLinePattern.MatchString(t) {
		return t
	}
	return "  " + t
}

// databaseStoredCredentials reads the sealed credential variables back. The
// kind default user fills in when nothing was stored (legacy rows).
func (s *Server) databaseStoredCredentials(ctx context.Context, database *db.Database) databaseCredentials {
	creds := databaseCredentials{User: specForDatabase(database).User}
	if vars, err := s.store.Applications.EnvVarsByTarget(ctx, db.TargetDatabase, database.ID); err == nil {
		for _, variable := range vars {
			plain, oerr := s.auth.Open(variable.ValueEnc)
			if oerr != nil {
				continue
			}
			switch variable.Key {
			case "ROOT_PASSWORD":
				creds.Password = plain
			case "DATABASE_USER":
				creds.User = plain
			case "DATABASE_NAME":
				creds.InitialDatabase = plain
			case "INITDB_ARGS":
				creds.InitArgs = plain
			case "HOST_AUTH_METHOD":
				creds.HostAuthMethod = plain
			case "SSL_ENABLED":
				creds.SSLEnabled = plain == "true"
			case "SSL_MODE":
				creds.SSLMode = plain
			}
		}
	}
	if creds.SSLMode == "" {
		creds.SSLMode = "require"
	}
	return creds
}

// createDatabaseContainer (re)creates and starts the container for a stored
// database definition, pulling its image first. Data volume and credentials
// always come from the stored record.
func (s *Server) createDatabaseContainer(ctx context.Context, database *db.Database, op *databaseOperationRun) error {
	client, err := s.clientForNode(ctx, database.NodeID)
	if err != nil {
		return err
	}
	defaults := specForDatabase(database)
	var sink io.Writer = io.Discard
	if op != nil {
		sink = newPullLogWriter(op, defaults.Image)
		op.log("Starting database.")
		op.log("Pulling " + defaults.Image + " image.")
	}
	if err := client.PullImage(ctx, defaults.Image, sink); err != nil {
		return fmt.Errorf("pull image: %w", err)
	}
	if op != nil {
		op.log("  Image " + defaults.Image + " Pulled")
		op.log("Volume " + databaseVolumeName(database) + " Creating")
	}
	creds := s.databaseStoredCredentials(ctx, database)
	containerID, err := client.CreateContainer(ctx, dockerSpec{
		Name:              databaseContainerName(database),
		Image:             defaults.Image,
		Env:               databaseEnv(database.Kind, creds),
		Cmd:               databaseCmd(database.Kind, creds),
		Labels:            map[string]string{"meghify.resource": "database", "meghify.database": database.ID},
		Ports:             map[int]int{defaults.Port: database.PublicPort},
		Restart:           "unless-stopped",
		Volumes:           []mountSpec{{Source: databaseVolumeName(database), Target: defaults.DataPath}},
		CPULimit:          database.CPULimit,
		MemoryLimit:       database.MemoryLimitBytes,
		CPUShares:         specCPUSharesFor(database.CPUShares),
		CpusetCpus:        database.CpusetCpus,
		MemoryReservation: database.MemoryReservationBytes,
		MemorySwap:        database.MemorySwapBytes,
		Swappiness:        specSwappinessFor(database.Swappiness),
	}.toDocker())
	if err != nil {
		return err
	}
	if op != nil {
		op.log("Volume " + databaseVolumeName(database) + " Created")
		op.log("Container " + databaseContainerName(database) + " Creating")
		op.log("Container " + databaseContainerName(database) + " Created")
		op.log("Container " + databaseContainerName(database) + " Starting")
	}
	if err := client.StartContainer(ctx, containerID); err != nil {
		return err
	}
	if op != nil {
		op.log("Database started.")
		op.log("  Container " + databaseContainerName(database) + " Started")
	}
	// StartContainer returning only means the process launched — an image
	// whose entrypoint rejects its configuration (e.g. Postgres 18 with a
	// pre-18 volume path) exits a moment later and restart-loops, which used
	// to leave the record claiming "running" while Terminal/Files/Metrics
	// all (correctly) reported a dead container. Verify briefly and fail
	// loudly with the container's own output instead.
	if err := confirmDatabaseStartup(ctx, client, containerID); err != nil {
		if op != nil {
			op.log("Container failed to stay running: " + err.Error())
			if tail, terr := client.TailContainerLogs(ctx, containerID, "40", 8*1024); terr == nil && strings.TrimSpace(tail) != "" {
				op.log("Recent container output:\n" + tail)
			}
		}
		s.store.Resources.PatchDatabaseStatus(ctx, database.ID, db.StatusError)
		return fmt.Errorf("container failed to stay running: %w (see Startup logs)", err)
	}
	s.store.Resources.PatchDatabaseStatus(ctx, database.ID, db.StatusRunning)
	return nil
}

// confirmDatabaseStartup polls the freshly started container for a short
// window, failing on exit/death/restart-loop. Mirrors the deploy pipeline's
// confirmStartup, with a shorter window suited to synchronous start actions.
func confirmDatabaseStartup(ctx context.Context, client *docker.Client, containerID string) error {
	deadline := time.Now().Add(4 * time.Second)
	for {
		info, err := client.InspectContainer(ctx, containerID)
		if err != nil {
			return err
		}
		if info.State != nil {
			status := info.State.Status
			if status == "exited" || status == "dead" || status == "restarting" || info.RestartCount > 0 {
				reason := status
				if info.RestartCount > 0 {
					reason = fmt.Sprintf("restart loop (%d restarts)", info.RestartCount)
				}
				if info.State.OOMKilled {
					reason += "; killed because its memory limit was reached"
				}
				if info.State.ExitCode != 0 && status == "exited" {
					reason += fmt.Sprintf(" (exit %d)", info.State.ExitCode)
				}
				return fmt.Errorf("container %s", reason)
			}
		}
		if time.Now().After(deadline) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
	}
}

// removeDatabaseContainer stops and deletes the container (never the data
// volume), so the next start recreates it from the current record.
func (s *Server) removeDatabaseContainer(ctx context.Context, database *db.Database) error {
	client, err := s.clientForNode(ctx, database.NodeID)
	if err != nil {
		return err
	}
	container, err := client.ContainerByName(ctx, databaseContainerName(database))
	if err != nil || container == nil {
		return err
	}
	_ = client.StopContainer(ctx, container.ID, 20*time.Second)
	return client.RemoveContainer(ctx, container.ID)
}

// databaseLogs streams the database container's log output (Postgres
// notices, slow-query lines, crash reasons). Docker logs stay readable
// after the container stops, so any existing container serves requests —
// unlike the terminal/files endpoints which require a running process.
func (s *Server) databaseLogs(w http.ResponseWriter, r *http.Request) {
	database, err := s.store.Resources.DatabaseByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		mapError(w, err)
		return
	}
	client, err := s.clientForNode(r.Context(), database.NodeID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	container, err := client.ContainerByName(r.Context(), databaseContainerName(database))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if container == nil {
		writeError(w, http.StatusNotFound, "container not found (start the database to create it)")
		return
	}

	tail := r.URL.Query().Get("tail")
	if tail == "" {
		tail = "500"
	}
	follow := r.URL.Query().Get("follow") == "1"
	timestamps := r.URL.Query().Get("timestamps") == "1"
	reader, err := client.ContainerLogs(r.Context(), container.ID, tail, follow, timestamps)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer reader.Close()

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	streamDockerLogs(w, reader)
}

type databaseLastBackup struct {
	Status    string    `json:"status"`
	At        time.Time `json:"at"`
	SizeBytes int64     `json:"sizeBytes"`
}

type databaseStorageInfo struct {
	Name        string              `json:"name"`
	Destination string              `json:"destination"`
	Exists      bool                `json:"exists"`
	Mountpoint  string              `json:"mountpoint,omitempty"`
	SizeBytes   *int64              `json:"sizeBytes"`
	BackupCount int                 `json:"backupCount"`
	LastBackup  *databaseLastBackup `json:"lastBackup,omitempty"`
}

// databaseStorage describes the volume holding this database's data for the
// Persistent storage section: engine volume name, in-container destination,
// on-disk size while the container runs (best effort), and backup rollup.
func (s *Server) databaseStorage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	database, err := s.store.Resources.DatabaseByID(ctx, chi.URLParam(r, "id"))
	if err != nil {
		mapError(w, err)
		return
	}
	client, err := s.clientForNode(ctx, database.NodeID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	defaults := specForDatabase(database)
	info := databaseStorageInfo{
		Name:        databaseVolumeName(database),
		Destination: defaults.DataPath,
	}
	exists, mountpoint, err := client.VolumeInfo(ctx, info.Name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	info.Exists = exists
	info.Mountpoint = mountpoint

	if backups, err := s.store.Resources.BackupsByTarget(ctx, db.TargetDatabase, database.ID); err == nil {
		info.BackupCount = len(backups)
		for _, backup := range backups {
			if backup == nil {
				continue
			}
			at := backup.CreatedAt
			if backup.LastRunAt != nil {
				at = *backup.LastRunAt
			}
			if info.LastBackup == nil || at.After(info.LastBackup.At) {
				info.LastBackup = &databaseLastBackup{Status: backup.Status, At: at, SizeBytes: backup.SizeBytes}
			}
		}
	}

	// On-disk size via du inside the running container (best effort: any
	// failure just leaves sizeBytes null). -sb is bytes on GNU du; BusyBox
	// du may reject it, so fall back to KiB units.
	if container, err := client.ContainerByName(ctx, databaseContainerName(database)); err == nil && container != nil && container.State == "running" {
		target := &containerFilesTarget{client: client, containerID: container.ID}
		if out, code, err := runContainerExecOutput(ctx, target, "du", "-sb", "--", defaults.DataPath); err == nil && code == 0 {
			if n, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64); err == nil {
				info.SizeBytes = &n
			}
		}
		if info.SizeBytes == nil {
			if out, code, err := runContainerExecOutput(ctx, target, "du", "-sk", "--", defaults.DataPath); err == nil && code == 0 {
				if fields := strings.Fields(out); len(fields) > 0 {
					if kib, err := strconv.ParseInt(fields[0], 10, 64); err == nil {
						size := kib * 1024
						info.SizeBytes = &size
					}
				}
			}
		}
	}

	writeJSON(w, http.StatusOK, info)
}

// --- backups ---

func (s *Server) listBackups(w http.ResponseWriter, r *http.Request) {
	backups, err := s.store.Resources.BackupsByTarget(r.Context(), db.TargetDatabase, chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if backups == nil {
		backups = []*db.Backup{}
	}
	writeJSON(w, http.StatusOK, backups)
}

type backupRequest struct {
	Schedule string `json:"schedule"`
}

func (s *Server) createBackup(w http.ResponseWriter, r *http.Request) {
	databaseID := chi.URLParam(r, "id")
	if _, err := s.store.Resources.DatabaseByID(r.Context(), databaseID); err != nil {
		mapError(w, err)
		return
	}
	var req backupRequest
	if r.ContentLength > 0 {
		if err := decode(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	backup := &db.Backup{
		ID:       db.NewID(),
		Target:   db.TargetDatabase,
		TargetID: databaseID,
		Status:   "pending",
		Schedule: strings.TrimSpace(req.Schedule),
	}
	if err := s.store.Resources.CreateBackup(r.Context(), backup); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Always enqueue a run. A row that never enters the queue would sit
	// pending forever; the handler currently fails the job with a clear
	// "not implemented" error until dump/upload exists.
	payload := `{"backupId":"` + backup.ID + `"}`
	if _, err := s.store.Jobs.Enqueue(r.Context(), db.JobBackup, payload, time.Now(), 1); err != nil {
		_ = s.store.Resources.DeleteBackup(r.Context(), backup.ID)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, backup)
}

func (s *Server) deleteBackup(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Resources.DeleteBackup(r.Context(), chi.URLParam(r, "backupID")); err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// teardownDatabase removes a database container from its target node and, when
// requested, the named data volume behind it. Backup rows are removed when
// removeBackups is set; no backup artifact is uploaded in this version, so
// there is no file to unlink.
func (s *Server) teardownDatabase(ctx context.Context, database *db.Database, removeData, removeBackups bool) {
	if database == nil {
		return
	}
	client, err := s.clientForNode(ctx, database.NodeID)
	if err != nil {
		s.logger.Warn("could not reach node while deleting database",
			"database", database.ID, "node", database.NodeID, "error", err)
	} else {
		containers, listErr := client.ListContainers(ctx, "meghify.database", database.ID)
		if listErr != nil {
			s.logger.Warn("could not list database containers", "database", database.ID, "error", listErr)
		}
		for _, container := range containers {
			_ = client.StopContainer(ctx, container.ID, 20)
			_ = client.RemoveContainer(ctx, container.ID)
		}
		if removeData {
			if err := client.RemoveVolume(ctx, databaseVolumeName(database)); err != nil {
				s.logger.Warn("could not remove database volume", "database", database.ID, "error", err)
			}
		}
	}
	if removeBackups {
		if backups, err := s.store.Resources.BackupsByTarget(ctx, db.TargetDatabase, database.ID); err == nil {
			for _, backup := range backups {
				_ = s.store.Resources.DeleteBackup(ctx, backup.ID)
			}
		}
	}
}
