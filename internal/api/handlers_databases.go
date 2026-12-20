package api

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/deploy"
	"github.com/tamalmaity-dev/meghify/internal/docker"
)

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
// Name, description and the stored credentials can change anytime â€” changing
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
		op.log("Recreating container for updated configurationâ€¦")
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
		op.log("Container not found â€” recreating from the stored definitionâ€¦")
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

	// Start and restart redeploy the container (pull â†’ recreate â†’ start),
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

// databaseLogs streams the database container's log output (Postgres
// notices, slow-query lines, crash reasons). Docker logs stay readable
// after the container stops, so any existing container serves requests â€”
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
