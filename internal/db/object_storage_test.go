package db_test

import (
	"context"
	"testing"

	"github.com/tamalmaity-dev/meghify/internal/db"
)

// Regression: creating a storage on the local server (empty node ID)
// must not trip the NOT NULL constraint on s3_storages.node_id, and the
// configure fields (force path style, extra env) must round-trip.
func TestS3StorageLocalNodeInsertAndConfigureRoundTrip(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	st := &db.S3Storage{
		ID:             db.NewID(),
		EnvironmentID:  "env-1",
		NodeID:         "",
		Name:           "files",
		Engine:         db.S3EngineSeaweedFS,
		Status:         db.StatusRunning,
		Region:         "us-east-1",
		LoopbackPort:   18333,
		ForcePathStyle: true,
		ExtraEnv:       []db.S3EnvVar{{Key: "CUSTOM_FLAG", Value: "1"}},
		Swappiness:     -1,
	}
	if err := store.ObjectStorage.CreateS3Storage(ctx, st); err != nil {
		t.Fatalf("insert with empty node_id: %v", err)
	}

	got, err := store.ObjectStorage.S3StorageByID(ctx, st.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.NodeID != "" {
		t.Errorf("node_id = %q, want empty (local server)", got.NodeID)
	}
	if !got.ForcePathStyle {
		t.Error("force_path_style = false, want true")
	}
	if len(got.ExtraEnv) != 1 || got.ExtraEnv[0].Key != "CUSTOM_FLAG" || got.ExtraEnv[0].Value != "1" {
		t.Errorf("extra_env = %+v, want CUSTOM_FLAG=1", got.ExtraEnv)
	}

	got.Region = "eu-west-1"
	got.LoopbackPort = 19000
	got.ForcePathStyle = false
	got.ExtraEnv = []db.S3EnvVar{}
	if err := store.ObjectStorage.UpdateS3Storage(ctx, got); err != nil {
		t.Fatalf("update: %v", err)
	}
	again, err := store.ObjectStorage.S3StorageByID(ctx, st.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.Region != "eu-west-1" || again.LoopbackPort != 19000 || again.ForcePathStyle || len(again.ExtraEnv) != 0 {
		t.Errorf("after update: region=%q port=%d force=%v env=%+v", again.Region, again.LoopbackPort, again.ForcePathStyle, again.ExtraEnv)
	}

	bucket := &db.S3Bucket{
		ID: db.NewID(), StorageID: st.ID, ProjectID: "p1", EnvironmentID: "env-1",
		Name: "proj-env-uploads", EngineBucketID: "proj-env-uploads",
	}
	if err := store.ObjectStorage.CreateS3Bucket(ctx, bucket); err != nil {
		t.Fatalf("insert bucket: %v", err)
	}
	key := &db.S3AccessKey{
		ID: db.NewID(), BucketID: bucket.ID, Name: "app", AccessKeyID: "AK123",
		SecretEnc: "sealed", CanRead: true, CanWrite: true,
	}
	if err := store.ObjectStorage.CreateS3AccessKey(ctx, key); err != nil {
		t.Fatalf("insert key: %v", err)
	}
	if err := store.ObjectStorage.RevokeS3AccessKey(ctx, key.ID); err != nil {
		t.Fatalf("revoke key: %v", err)
	}
	loaded, err := store.ObjectStorage.S3AccessKeyByID(ctx, key.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.RevokedAt == nil {
		t.Error("expected revoked_at to be set")
	}
	if err := store.ObjectStorage.RestoreS3AccessKey(ctx, key.ID); err != nil {
		t.Fatalf("restore key: %v", err)
	}
	if restored, err := store.ObjectStorage.S3AccessKeyByID(ctx, key.ID); err != nil || restored.RevokedAt != nil {
		t.Fatalf("restored key = %+v, %v; want revoked_at nil", restored, err)
	}
	if err := store.ObjectStorage.SetS3AccessKeyApplication(ctx, key.ID, "app-1"); err != nil {
		t.Fatalf("link key app: %v", err)
	}
	if linked, err := store.ObjectStorage.S3AccessKeyByID(ctx, key.ID); err != nil || linked.ApplicationID != "app-1" {
		t.Fatalf("linked key = %+v, %v; want application app-1", linked, err)
	}

	if err := store.ObjectStorage.DeleteS3Storage(ctx, st.ID); err != nil {
		t.Fatalf("delete storage: %v", err)
	}
	if _, err := store.ObjectStorage.S3StorageByID(ctx, st.ID); err == nil {
		t.Error("storage should be gone after delete")
	}
}
