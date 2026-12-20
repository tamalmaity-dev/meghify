package api

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/deploy"
	"github.com/tamalmaity-dev/meghify/internal/docker"
)

type s3BucketPayload struct {
	*db.S3Bucket
	Bytes    *int64 `json:"bytes,omitempty"`
	Objects  *int64 `json:"objects,omitempty"`
	KeyCount int    `json:"keyCount"`
}

func (s *Server) s3BucketPayloadWithRuntime(ctx context.Context, st *db.S3Storage, bucket *db.S3Bucket, client *docker.Client, containerID string) s3BucketPayload {
	payload := s3BucketPayload{S3Bucket: bucket}
	if keys, err := s.store.ObjectStorage.S3AccessKeysByBucket(ctx, bucket.ID); err == nil {
		for _, key := range keys {
			if key != nil && key.RevokedAt == nil {
				payload.KeyCount++
			}
		}
	}
	if client != nil && containerID != "" && st.Engine == db.S3EngineGarage {
		if bytesUsed, objects, known := s.s3BucketInfo(ctx, st, client, containerID, bucket); known {
			payload.Bytes = &bytesUsed
			payload.Objects = &objects
		}
	}
	return payload
}

func (s *Server) s3BucketPayload(ctx context.Context, st *db.S3Storage, bucket *db.S3Bucket) s3BucketPayload {
	var client *docker.Client
	var containerID string
	if c, container, err := s.s3RunningContainer(ctx, st); err == nil && container != nil {
		client = c
		containerID = container.ID
	}
	return s.s3BucketPayloadWithRuntime(ctx, st, bucket, client, containerID)
}

func (s *Server) listS3Buckets(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, ok := s.s3StorageFromParam(w, r)
	if !ok {
		return
	}
	buckets, err := s.store.ObjectStorage.S3BucketsByStorage(ctx, st.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Resolve the running container once instead of issuing a Docker inspect
	// per bucket on every Buckets panel load.
	var client *docker.Client
	var containerID string
	if c, container, cerr := s.s3RunningContainer(ctx, st); cerr == nil && container != nil {
		client = c
		containerID = container.ID
	}
	out := make([]s3BucketPayload, 0, len(buckets))
	for _, bucket := range buckets {
		out = append(out, s.s3BucketPayloadWithRuntime(ctx, st, bucket, client, containerID))
	}
	writeJSON(w, http.StatusOK, out)
}

type createS3BucketRequest struct {
	Suffix string `json:"suffix"`
}

func (s *Server) createS3Bucket(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, ok := s.s3StorageFromParam(w, r)
	if !ok {
		return
	}
	var req createS3BucketRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	client, container, err := s.s3RunningContainer(ctx, st)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	env, err := s.store.Projects.EnvironmentByID(ctx, st.EnvironmentID)
	if err != nil {
		mapError(w, err)
		return
	}
	project, err := s.store.Projects.ProjectByID(ctx, env.ProjectID)
	if err != nil {
		mapError(w, err)
		return
	}
	name := s3BucketName(project.Name, env.Name, req.Suffix)
	if _, err := s.store.ObjectStorage.S3BucketByName(ctx, name); err == nil {
		writeError(w, http.StatusConflict, "bucket already exists: "+name)
		return
	}
	engineID, err := s.s3CreateBucket(ctx, st, client, container.ID, name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	bucket := &db.S3Bucket{
		ID:             db.NewID(),
		StorageID:      st.ID,
		ProjectID:      env.ProjectID,
		EnvironmentID:  st.EnvironmentID,
		Name:           name,
		EngineBucketID: engineID,
	}
	if err := s.store.ObjectStorage.CreateS3Bucket(ctx, bucket); err != nil {
		// Roll back the engine bucket so a failed DB insert does not leave an
		// untracked bucket behind.
		_ = s.s3DeleteBucket(ctx, st, client, container.ID, bucket, false)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(ctx, r, "s3.bucket_create", "s3_bucket", bucket.ID, map[string]any{"bucket": name, "storage": st.ID})
	writeJSON(w, http.StatusCreated, s.s3BucketPayload(ctx, st, bucket))
}

func (s *Server) deleteS3Bucket(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, ok := s.s3StorageFromParam(w, r)
	if !ok {
		return
	}
	bucket, err := s.store.ObjectStorage.S3BucketByID(ctx, chi.URLParam(r, "bucketId"))
	if err != nil || bucket.StorageID != st.ID {
		writeError(w, http.StatusNotFound, "bucket not found")
		return
	}
	force := r.URL.Query().Get("force") == "1"
	client, container, rerr := s.s3RunningContainer(ctx, st)
	if rerr != nil || container == nil {
		// Deleting the panel row while the engine still holds the bucket (and
		// its objects) would let a later create silently adopt old data.
		writeError(w, http.StatusConflict, "start the storage before deleting a bucket")
		return
	}
	empty, err := s.s3BucketIsEmpty(ctx, st, client, container.ID, bucket)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !empty && !force {
		writeError(w, http.StatusConflict, "bucket is not empty â€” delete its objects first, or confirm the forced delete")
		return
	}
	if err := s.s3DeleteBucket(ctx, st, client, container.ID, bucket, force); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.ObjectStorage.DeleteS3Bucket(ctx, bucket.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if st.Engine == db.S3EngineSeaweedFS {
		// Drop the bucket's identities from the generated config.
		if err := s.applyEngineConfig(ctx, st); err != nil {
			writeError(w, http.StatusInternalServerError, "bucket deleted, but refreshing the engine configuration failed: "+err.Error())
			return
		}
	}
	s.audit(ctx, r, "s3.bucket_delete", "s3_bucket", bucket.ID, map[string]any{"bucket": bucket.Name, "force": force})
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// --- access keys ---

type createS3KeyRequest struct {
	Name          string `json:"name"`
	ApplicationID string `json:"applicationId"`
	CanRead       bool   `json:"canRead"`
	CanWrite      bool   `json:"canWrite"`
}

func (s *Server) listS3Keys(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, ok := s.s3StorageFromParam(w, r)
	if !ok {
		return
	}
	bucket, err := s.store.ObjectStorage.S3BucketByID(ctx, chi.URLParam(r, "bucketId"))
	if err != nil || bucket.StorageID != st.ID {
		writeError(w, http.StatusNotFound, "bucket not found")
		return
	}
	keys, err := s.store.ObjectStorage.S3AccessKeysByBucket(ctx, bucket.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if keys == nil {
		keys = []*db.S3AccessKey{}
	}
	writeJSON(w, http.StatusOK, keys)
}

type createdS3Key struct {
	*db.S3AccessKey
	Secret string `json:"secret"`
}

func (s *Server) createS3Key(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, ok := s.s3StorageFromParam(w, r)
	if !ok {
		return
	}
	bucket, err := s.store.ObjectStorage.S3BucketByID(ctx, chi.URLParam(r, "bucketId"))
	if err != nil || bucket.StorageID != st.ID {
		writeError(w, http.StatusNotFound, "bucket not found")
		return
	}
	var req createS3KeyRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !req.CanRead && !req.CanWrite {
		writeError(w, http.StatusBadRequest, "grant at least read or write permission")
		return
	}
	if req.ApplicationID != "" {
		if _, err := s.store.Applications.ApplicationByID(ctx, req.ApplicationID); err != nil {
			mapError(w, err)
			return
		}
	}
	client, container, err := s.s3RunningContainer(ctx, st)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	keyName := strings.TrimSpace(req.Name)
	if keyName == "" {
		keyName = "key-" + strings.ToLower(s3RandomString(4, "abcdefghijklmnopqrstuvwxyz0123456789"))
	}

	var accessKeyID, secret string
	if st.Engine == db.S3EngineGarage {
		accessKeyID, secret, err = s.s3CreateKey(ctx, st, client, container.ID, keyName, bucket, req.CanRead, req.CanWrite, "", "")
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	} else {
		accessKeyID = s3RandomString(20, s3RandomCharset)
		pw, perr := generateStrongPassword()
		if perr != nil {
			writeError(w, http.StatusInternalServerError, perr.Error())
			return
		}
		secret = pw
	}
	cleanupGarageKey := func() {
		if st.Engine == db.S3EngineGarage {
			_ = s.s3RevokeKey(ctx, st, client, container.ID, bucket, &db.S3AccessKey{AccessKeyID: accessKeyID})
		}
	}
	sealed, err := s.auth.Seal(secret)
	if err != nil {
		cleanupGarageKey()
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	key := &db.S3AccessKey{
		ID:            db.NewID(),
		BucketID:      bucket.ID,
		ApplicationID: req.ApplicationID,
		Name:          keyName,
		AccessKeyID:   accessKeyID,
		SecretEnc:     sealed,
		CanRead:       req.CanRead,
		CanWrite:      req.CanWrite,
	}
	if err := s.store.ObjectStorage.CreateS3AccessKey(ctx, key); err != nil {
		cleanupGarageKey()
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if st.Engine == db.S3EngineSeaweedFS {
		if err := s.applyEngineConfig(ctx, st); err != nil {
			_ = s.store.ObjectStorage.RevokeS3AccessKey(ctx, key.ID)
			// Best effort: reapply after revocation so a partly-applied
			// identity is removed from the running engine too.
			_ = s.applyEngineConfig(ctx, st)
			writeError(w, http.StatusInternalServerError, "key created in the panel but the engine failed to apply it: "+err.Error())
			return
		}
	}
	s.audit(ctx, r, "s3.key_create", "s3_access_key", key.ID, map[string]any{
		"bucket": bucket.Name, "canRead": req.CanRead, "canWrite": req.CanWrite, "applicationId": req.ApplicationID,
	})
	writeJSON(w, http.StatusCreated, createdS3Key{S3AccessKey: key, Secret: secret})
}

// s3KeyFromParam resolves the key nested under the storage in the URL and
// verifies the key actually belongs to that storage's bucket.
func (s *Server) s3KeyFromParam(w http.ResponseWriter, r *http.Request) (*db.S3Storage, *db.S3Bucket, *db.S3AccessKey, bool) {
	ctx := r.Context()
	st, ok := s.s3StorageFromParam(w, r)
	if !ok {
		return nil, nil, nil, false
	}
	key, err := s.store.ObjectStorage.S3AccessKeyByID(ctx, chi.URLParam(r, "keyId"))
	if err != nil {
		mapError(w, err)
		return nil, nil, nil, false
	}
	bucket, err := s.store.ObjectStorage.S3BucketByID(ctx, key.BucketID)
	if err != nil || bucket.StorageID != st.ID {
		writeError(w, http.StatusNotFound, "access key not found")
		return nil, nil, nil, false
	}
	return st, bucket, key, true
}

func (s *Server) revokeS3Key(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, bucket, key, ok := s.s3KeyFromParam(w, r)
	if !ok {
		return
	}
	if key.RevokedAt != nil {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}
	if st.Engine == db.S3EngineGarage {
		client, container, err := s.s3RunningContainer(ctx, st)
		if err != nil || container == nil {
			writeError(w, http.StatusConflict, "start the storage before revoking a Garage access key")
			return
		}
		if err := s.s3RevokeKey(ctx, st, client, container.ID, bucket, key); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := s.store.ObjectStorage.RevokeS3AccessKey(ctx, key.ID); err != nil {
			mapError(w, err)
			return
		}
	} else {
		if err := s.store.ObjectStorage.RevokeS3AccessKey(ctx, key.ID); err != nil {
			mapError(w, err)
			return
		}
		if err := s.applyEngineConfig(ctx, st); err != nil {
			_ = s.store.ObjectStorage.RestoreS3AccessKey(ctx, key.ID)
			writeError(w, http.StatusInternalServerError, "could not apply the key revocation to the engine: "+err.Error())
			return
		}
	}
	s.audit(ctx, r, "s3.key_revoke", "s3_access_key", key.ID, map[string]any{"bucket": bucket.Name})
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) revealS3Key(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, _, key, ok := s.s3KeyFromParam(w, r)
	if !ok {
		return
	}
	if key.RevokedAt != nil {
		writeError(w, http.StatusConflict, "this key has been revoked")
		return
	}
	secret, err := s.auth.Open(key.SecretEnc)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(ctx, r, "s3.key_reveal", "s3_access_key", key.ID, nil)
	writeJSON(w, http.StatusOK, map[string]string{"accessKeyId": key.AccessKeyID, "secret": secret})
}

type attachS3KeyRequest struct {
	ApplicationID string `json:"applicationId"`
}

func sameNodeID(a, b string) bool {
	norm := func(s string) string {
		if s == "" {
			return "local"
		}
		return s
	}
	return norm(a) == norm(b)
}

func (s *Server) attachS3Key(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, bucket, key, ok := s.s3KeyFromParam(w, r)
	if !ok {
		return
	}
	if key.RevokedAt != nil {
		writeError(w, http.StatusConflict, "this key has been revoked")
		return
	}
	var req attachS3KeyRequest
	if err := decode(r, &req); err != nil || req.ApplicationID == "" {
		writeError(w, http.StatusBadRequest, "applicationId is required")
		return
	}
	app, err := s.store.Applications.ApplicationByID(ctx, req.ApplicationID)
	if err != nil {
		mapError(w, err)
		return
	}
	secret, err := s.auth.Open(key.SecretEnc)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	internal := fmt.Sprintf("http://%s:%d", docker.ManagedName(s3ContainerName(st)), deploy.S3EnginePort(st.Engine))
	public := internal
	if st.EndpointHost != "" {
		public = "https://" + st.EndpointHost
	}
	endpoint := public
	if sameNodeID(app.NodeID, st.NodeID) {
		endpoint = internal
	} else if st.EndpointHost == "" {
		writeError(w, http.StatusBadRequest, "this application runs on another server and the storage has no public endpoint host set")
		return
	}
	vars := []struct {
		key    string
		value  string
		secret bool
	}{
		{"S3_ENDPOINT_URL", endpoint, false},
		{"S3_PUBLIC_ENDPOINT_URL", public, false},
		{"S3_BUCKET", bucket.Name, false},
		{"S3_REGION", st.Region, false},
		{"AWS_ACCESS_KEY_ID", key.AccessKeyID, false},
		{"AWS_SECRET_ACCESS_KEY", secret, true},
		{"S3_FORCE_PATH_STYLE", strconv.FormatBool(st.ForcePathStyle), false},
	}
	names := make([]string, 0, len(vars))
	for _, v := range vars {
		sealed, err := s.auth.Seal(v.value)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := s.store.Applications.UpsertEnvVar(ctx, &db.EnvVar{
			ID:       db.NewID(),
			Target:   db.TargetApplication,
			TargetID: app.ID,
			Key:      v.key,
			ValueEnc: sealed,
			IsSecret: v.secret,
		}); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		names = append(names, v.key)
	}
	if err := s.store.ObjectStorage.SetS3AccessKeyApplication(ctx, key.ID, app.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(ctx, r, "s3.key_attach", "s3_access_key", key.ID, map[string]any{"applicationId": app.ID, "bucket": bucket.Name})
	writeJSON(w, http.StatusOK, map[string]any{
		"applicationId": app.ID,
		"vars":          names,
		"endpoint":      endpoint,
	})
}

// --- files (container filesystem, like databases/apps) ---

func (s *Server) s3StorageFilesList(w http.ResponseWriter, r *http.Request) {
	s.listContainerFiles(w, r, "s3storage")
}

func (s *Server) s3StorageFileRead(w http.ResponseWriter, r *http.Request) {
	s.readContainerFileHandler(w, r, "s3storage")
}

func (s *Server) s3StorageFileWrite(w http.ResponseWriter, r *http.Request) {
	s.writeContainerFileHandler(w, r, "s3storage")
}

func (s *Server) s3StorageFileDownload(w http.ResponseWriter, r *http.Request) {
	s.downloadContainerFile(w, r, "s3storage")
}

func (s *Server) s3StorageFileMkdir(w http.ResponseWriter, r *http.Request) {
	s.mkdirContainerFile(w, r, "s3storage")
}

func (s *Server) s3StorageFileUpload(w http.ResponseWriter, r *http.Request) {
	s.uploadContainerFile(w, r, "s3storage")
}

func (s *Server) s3StorageFileDelete(w http.ResponseWriter, r *http.Request) {
	s.deleteContainerFile(w, r, "s3storage")
}

func titleFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
