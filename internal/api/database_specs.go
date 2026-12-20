package api

import (
	"crypto/rand"
	"encoding/base64"
	"math/big"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/tamalmaity-dev/meghify/internal/db"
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

