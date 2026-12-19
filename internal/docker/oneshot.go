package docker

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/pkg/stdcopy"
)

// RunOneShot creates, starts, waits for and removes a container, streaming its
// stdout to the writer and capturing a bounded stderr tail. It is meant for
// short utility containers (a pg_dump helper) whose output is the result and
// which must never outlive the request.
func (c *Client) RunOneShot(ctx context.Context, spec *ContainerSpec, stdout io.Writer, stderrLimit int) (int, string, error) {
	if spec == nil {
		return -1, "", fmt.Errorf("container spec is required")
	}
	if stdout == nil {
		stdout = io.Discard
	}
	id, err := c.CreateContainer(ctx, spec)
	if err != nil {
		return -1, "", err
	}
	defer func() {
		// The caller may have canceled the request; the helper still has to go.
		removeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		_ = c.RemoveContainer(removeCtx, id)
	}()

	if err := c.StartContainer(ctx, id); err != nil {
		return -1, "", err
	}

	logs, err := c.cli.ContainerLogs(ctx, id, container.LogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Follow:     true,
	})
	if err != nil {
		return -1, "", fmt.Errorf("helper container logs: %w", err)
	}
	defer logs.Close()

	stderr := &limitedBuffer{limit: stderrLimit}
	if _, err := stdcopy.StdCopy(stdout, stderr, logs); err != nil && ctx.Err() == nil {
		return -1, stderr.String(), fmt.Errorf("read helper output: %w", err)
	}

	exitCode, err := c.waitContainerExit(ctx, id)
	return exitCode, stderr.String(), err
}

// waitContainerExit polls until the container is no longer running.
func (c *Client) waitContainerExit(ctx context.Context, id string) (int, error) {
	for {
		info, err := c.InspectContainer(ctx, id)
		if err != nil {
			return -1, err
		}
		if info.State != nil && !info.State.Running {
			return info.State.ExitCode, nil
		}
		select {
		case <-ctx.Done():
			return -1, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// limitedBuffer keeps at most limit bytes and remembers that it truncated.
type limitedBuffer struct {
	limit     int
	buf       []byte
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		b.limit = 4096
	}
	if room := b.limit - len(b.buf); room > 0 {
		if len(p) > room {
			b.buf = append(b.buf, p[:room]...)
			b.truncated = true
		} else {
			b.buf = append(b.buf, p...)
		}
	} else if len(p) > 0 {
		b.truncated = true
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	if b.truncated {
		return string(b.buf) + "…"
	}
	return string(b.buf)
}
