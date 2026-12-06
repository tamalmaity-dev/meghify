package api

import (
	"crypto/rand"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/docker"
)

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
	return spec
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
}

var (
	dbUserPattern     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.\-]{0,63}$`)
	dbNamePattern     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	dbInitArgsPattern = regexp.MustCompile(`^[A-Za-z0-9_=. ,:\-]*$`)
)

var postgresHostAuthMethods = map[string]bool{
	"": true, "trust": true, "scram-sha-256": true, "md5": true, "password": true,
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

// dockerSpec is the internal builder for a database container.
type dockerSpec struct {
	Name    string
	Image   string
	Env     []string
	Cmd     []string
	Labels  map[string]string
	Ports   map[int]int
	Restart string
	Volumes []mountSpec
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
		Name:          d.Name,
		Image:         d.Image,
		Env:           d.Env,
		Cmd:           d.Cmd,
		Labels:        d.Labels,
		Ports:         d.Ports,
		Volumes:       mounts,
		RestartPolicy: "unless-stopped",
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
	writeJSON(w, http.StatusOK, database)
}

// createDatabase provisions a database container from the catalog.
//
// Credentials are operator-chosen or generated; either way the password is
// written into the environment_vars table encrypted at rest and returned
// exactly once so the user can store it in their app config.
func (s *Server) createDatabase(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name            string `json:"name"`
		Kind            string `json:"kind"`
		Version         string `json:"version"`
		Image           string `json:"image"`
		Description     string `json:"description"`
		Username        string `json:"username"`
		Password        string `json:"password"`
		InitialDatabase string `json:"initialDatabase"`
		InitArgs        string `json:"initArgs"`
		HostAuthMethod  string `json:"hostAuthMethod"`
		EnvironmentID   string `json:"environmentId"`
		NodeID          string `json:"nodeId"`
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

	defaults := databaseSpec(kind, req.Version, imageRef)
	password := req.Password
	if password == "" {
		var err error
		password, err = randomSecret(24)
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
		ID:            db.NewID(),
		EnvironmentID: req.EnvironmentID,
		NodeID:        strings.TrimSpace(req.NodeID),
		Name:          strings.TrimSpace(req.Name),
		Kind:          kind,
		Version:       defaults.Version,
		Image:         defaults.Image,
		Description:   description,
		Status:        db.StatusDeploying,
	}
	if err := s.store.Resources.CreateDatabase(r.Context(), database); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	client, err := s.clientForNode(r.Context(), database.NodeID)
	if err != nil {
		s.store.Resources.PatchDatabaseStatus(r.Context(), database.ID, db.StatusError)
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}

	// Fresh VPS images are not local yet; pull the database image before creating
	// its container so the first create works without a manual docker pull.
	imageRef = defaults.Image
	if err := client.PullImage(r.Context(), imageRef, io.Discard); err != nil {
		s.store.Resources.PatchDatabaseStatus(r.Context(), database.ID, db.StatusError)
		writeError(w, http.StatusInternalServerError, "pull image: "+err.Error())
		return
	}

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
		s.store.Resources.PatchDatabaseStatus(r.Context(), database.ID, db.StatusError)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if err := client.StartContainer(r.Context(), containerID); err != nil {
		s.store.Resources.PatchDatabaseStatus(r.Context(), database.ID, db.StatusError)
		writeError(w, http.StatusInternalServerError, err.Error())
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

	internalURL := databaseConnectionURL(defaults.Scheme, creds.User, creds.Password,
		databaseContainerName(database), defaults.Port, creds.InitialDatabase)
	externalURL := ""
	if database.PublicPort > 0 {
		host := r.Host
		if h, _, err := net.SplitHostPort(r.Host); err == nil {
			host = h
		}
		externalURL = databaseConnectionURL(defaults.Scheme, creds.User, creds.Password,
			host, database.PublicPort, creds.InitialDatabase)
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
	database, derr := s.store.Resources.DatabaseByID(r.Context(), id)
	if derr == nil {
		s.teardownDatabase(r.Context(), database, true)
	}
	if err := s.store.Resources.DeleteDatabase(r.Context(), id); err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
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
		if action == "stop" {
			s.store.Resources.PatchDatabaseStatus(r.Context(), id, db.StatusStopped)
			writeJSON(w, http.StatusOK, map[string]string{"status": db.StatusStopped})
			return
		}
		// A prune or manual cleanup removed the container. Recreate it from the
		// stored definition: the data volume and the sealed root password survive.
		defaults := specForDatabase(database)
		imageRef := defaults.Image
		if err := client.PullImage(r.Context(), imageRef, io.Discard); err != nil {
			writeError(w, http.StatusInternalServerError, "pull image: "+err.Error())
			return
		}

		creds := databaseCredentials{User: defaults.User}
		if vars, verr := s.store.Applications.EnvVarsByTarget(r.Context(), db.TargetDatabase, id); verr == nil {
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
				}
			}
		}

		containerID, cerr := client.CreateContainer(r.Context(), dockerSpec{
			Name:    databaseContainerName(database),
			Image:   imageRef,
			Env:     databaseEnv(database.Kind, creds),
			Cmd:     databaseCmd(database.Kind, creds),
			Labels:  map[string]string{"meghify.resource": "database", "meghify.database": id},
			Ports:   map[int]int{defaults.Port: database.PublicPort},
			Restart: "unless-stopped",
			Volumes: []mountSpec{{Source: databaseVolumeName(database), Target: defaults.DataPath}},
		}.toDocker())
		if cerr != nil {
			writeError(w, http.StatusInternalServerError, cerr.Error())
			return
		}
		if serr := client.StartContainer(r.Context(), containerID); serr != nil {
			writeError(w, http.StatusInternalServerError, serr.Error())
			return
		}
		s.store.Resources.PatchDatabaseStatus(r.Context(), id, db.StatusRunning)
		writeJSON(w, http.StatusOK, map[string]string{"status": db.StatusRunning})
		return
	}

	if action == "start" {
		err = client.StartContainer(r.Context(), container.ID)
	} else {
		err = client.StopContainer(r.Context(), container.ID, 20*time.Second)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	status := db.StatusStopped
	if action == "start" {
		status = db.StatusRunning
	}
	s.store.Resources.PatchDatabaseStatus(r.Context(), id, status)
	writeJSON(w, http.StatusOK, map[string]string{"status": status})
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
