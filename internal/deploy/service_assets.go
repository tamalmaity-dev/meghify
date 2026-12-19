package deploy

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/docker"
	"github.com/tamalmaity-dev/meghify/internal/services"
)

// serviceAssetHostRoot is the deterministic host-visible directory (on the
// target Docker engine) where a managed service's rendered config files are
// materialized. It is derived only from the server-side service ID.
func serviceAssetHostRoot(serviceID string) string {
	return "/opt/meghify/services/" + sanitizeName(serviceID) + "/assets"
}

// ServiceAssetHostRoot is the exported form used by the API when previewing
// the rendered compose file, so the displayed bind paths match deployment.
func ServiceAssetHostRoot(serviceID string) string {
	return serviceAssetHostRoot(serviceID)
}

func decodeServiceAssets(service *db.Service) (services.AssetBundle, error) {
	var bundle services.AssetBundle
	if strings.TrimSpace(service.Assets) == "" {
		return bundle, nil
	}
	if err := json.Unmarshal([]byte(service.Assets), &bundle); err != nil {
		return bundle, fmt.Errorf("decode service assets: %w", err)
	}
	return bundle, nil
}

func renderServiceCompose(service *db.Service, assetRoot string) string {
	return strings.ReplaceAll(service.Compose, services.AssetRootToken, filepath.ToSlash(assetRoot))
}

// writeLocalServiceAssets materializes the stack's config files on the panel
// filesystem for the host-fallback path.
func writeLocalServiceAssets(root string, files map[string]string) error {
	if len(files) == 0 {
		return nil
	}
	for rel, content := range files {
		clean := filepath.Clean(filepath.FromSlash(rel))
		if clean == "." || clean == ".." || filepath.IsAbs(clean) || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return fmt.Errorf("unsafe service asset path %q", rel)
		}
		target := filepath.Join(root, clean)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// seedHostServiceAssets creates a short-lived helper container with the
// target host directory bind-mounted, copies the files into it, then removes
// the container. This works for remote nodes and containerized panels because
// the Docker daemon on the target engine performs the bind mount.
func (p *Pipeline) seedHostServiceAssets(ctx context.Context, client *docker.Client, hostRoot string, files map[string]string) error {
	if len(files) == 0 {
		return nil
	}
	if p.helperImage == "" {
		return errors.New("build helper image is not configured; cannot materialize service config files")
	}
	archive, err := tarAssetFiles(files)
	if err != nil {
		return err
	}
	short := sanitizeName(filepath.Base(filepath.Dir(hostRoot)))
	if len(short) > 12 {
		short = short[:12]
	}
	spec := &docker.ContainerSpec{
		Name:   fmt.Sprintf("seed-%s-%d", short, time.Now().UnixNano()),
		Image:  p.helperImage,
		Cmd:    []string{"sh", "-c", "while true; do sleep 3600; done"},
		Labels: map[string]string{"meghify.role": "service-assets"},
		Volumes: []docker.Mount{{
			Source: hostRoot,
			Target: "/seed",
		}},
	}
	id, err := client.CreateContainer(ctx, spec)
	if err != nil {
		return fmt.Errorf("create asset seeder container: %w", err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		_ = client.RemoveContainer(cleanupCtx, id)
	}()
	if err := client.StartContainer(ctx, id); err != nil {
		return fmt.Errorf("start asset seeder container: %w", err)
	}
	if err := client.CopyToContainer(ctx, id, "/seed/", archive); err != nil {
		return fmt.Errorf("copy service config files: %w", err)
	}
	return nil
}

func tarAssetFiles(files map[string]string) (io.Reader, error) {
	var buffer bytes.Buffer
	writer := tar.NewWriter(&buffer)
	dirs := map[string]bool{}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	now := time.Now()
	for _, name := range names {
		clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(filepath.FromSlash(name))), "./")
		if clean == "" || clean == "." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
			return nil, fmt.Errorf("unsafe service asset path %q", name)
		}
		parts := strings.Split(clean, "/")
		for i := 1; i < len(parts); i++ {
			dir := strings.Join(parts[:i], "/")
			if dirs[dir] {
				continue
			}
			dirs[dir] = true
			if err := writer.WriteHeader(&tar.Header{Name: dir + "/", Mode: 0o755, Typeflag: tar.TypeDir, ModTime: now}); err != nil {
				return nil, err
			}
		}
		content := []byte(files[name])
		if err := writer.WriteHeader(&tar.Header{Name: clean, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg, ModTime: now}); err != nil {
			return nil, err
		}
		if _, err := writer.Write(content); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return &buffer, nil
}
