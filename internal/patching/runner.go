package patching

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"

	"github.com/tamalmaity-dev/meghify/internal/db"
)

// cmdRunner is the seam between managers and the OS. Run collects output and
// reports the exit code without failing on non-zero exits (dnf check-update
// uses exit 100 for "updates available"); Stream forwards output line by line
// for long applies.
type cmdRunner interface {
	Run(ctx context.Context, env []string, name string, args ...string) (string, int, error)
	Stream(ctx context.Context, env []string, name string, args []string, onLine func(string)) error
}

type execRunner struct{}

func (execRunner) Run(ctx context.Context, env []string, name string, args ...string) (string, int, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return string(out), exitErr.ExitCode(), nil
		}
		return string(out), -1, err
	}
	return string(out), 0, nil
}

// lineSink reassembles pipe chunks into lines. Stdout and stderr share one
// sink so interleaved upgrade output stays in order.
type lineSink struct {
	mu     sync.Mutex
	buf    []byte
	onLine func(string)
}

func (s *lineSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.buf = append(s.buf, p...)
	for {
		idx := -1
		for i, b := range s.buf {
			if b == '\n' {
				idx = i
				break
			}
		}
		if idx < 0 {
			break
		}
		line := strings.TrimRight(string(s.buf[:idx]), "\r")
		s.buf = s.buf[idx+1:]
		s.onLine(line)
	}
	return len(p), nil
}

func (s *lineSink) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.buf) > 0 {
		s.onLine(strings.TrimRight(string(s.buf), "\r"))
		s.buf = nil
	}
}

func (execRunner) Stream(ctx context.Context, env []string, name string, args []string, onLine func(string)) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), env...)
	sink := &lineSink{onLine: onLine}
	cmd.Stdout = sink
	cmd.Stderr = sink
	err := cmd.Run()
	sink.Flush()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return fmt.Errorf("%s exited %d", name, exitErr.ExitCode())
		}
		return err
	}
	return nil
}

// --- detection ---------------------------------------------------------------

// Detect finds the host's package manager, preferring the distro declared in
// /etc/os-release and falling back to whichever tool exists.
func Detect() (Manager, error) {
	return detectWith(exec.LookPath, readOSRelease)
}

func detectWith(lookPath func(string) (string, error), readOSRelease func() map[string]string) (Manager, error) {
	runner := execRunner{}
	if name := managerForOSRelease(readOSRelease()); name != "" {
		if manager, ok := managerByName(name, lookPath, runner); ok {
			return manager, nil
		}
	}
	for _, name := range []string{"apt", "dnf", "apk", "pacman", "zypper"} {
		if manager, ok := managerByName(name, lookPath, runner); ok {
			return manager, nil
		}
	}
	return nil, ErrNoManager
}

func managerByName(name string, lookPath func(string) (string, error), runner cmdRunner) (Manager, bool) {
	switch name {
	case "apt":
		if _, err := lookPath("apt-get"); err == nil {
			return &aptManager{runner: runner}, true
		}
	case "dnf":
		if _, err := lookPath("dnf"); err == nil {
			return &dnfManager{runner: runner, binary: "dnf"}, true
		}
		if _, err := lookPath("yum"); err == nil {
			return &dnfManager{runner: runner, binary: "yum"}, true
		}
	case "apk":
		if _, err := lookPath("apk"); err == nil {
			return &apkManager{runner: runner}, true
		}
	case "pacman":
		if _, err := lookPath("pacman"); err == nil {
			return &pacmanManager{runner: runner}, true
		}
	case "zypper":
		if _, err := lookPath("zypper"); err == nil {
			return &zypperManager{runner: runner}, true
		}
	}
	return nil, false
}

func readOSRelease() map[string]string {
	fields := map[string]string{}
	file, err := os.Open("/etc/os-release")
	if err != nil {
		return fields
	}
	defer func() { _ = file.Close() }()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		key, value, found := strings.Cut(scanner.Text(), "=")
		if !found {
			continue
		}
		fields[strings.TrimSpace(key)] = strings.Trim(strings.TrimSpace(value), `"`)
	}
	return fields
}

// managerForOSRelease maps distro IDs to a manager name.
func managerForOSRelease(fields map[string]string) string {
	candidates := []string{fields["ID"]}
	candidates = append(candidates, strings.Fields(fields["ID_LIKE"])...)
	for _, id := range candidates {
		switch id {
		case "debian", "ubuntu", "linuxmint", "raspbian":
			return "apt"
		case "fedora", "rhel", "centos", "rocky", "almalinux", "ol":
			return "dnf"
		case "alpine":
			return "apk"
		case "arch", "archlinux", "manjaro", "endeavouros":
			return "pacman"
		case "opensuse", "opensuse-leap", "opensuse-tumbleweed", "sles", "suse":
			return "zypper"
		}
	}
	return ""
}

// sortPackages gives snapshots a stable order for the UI and tests.
func sortPackages(packages []db.PackageUpdate) {
	sort.Slice(packages, func(i, j int) bool { return packages[i].Name < packages[j].Name })
}

// outputTailText renders the last chunk of command output for error messages.
func outputTailText(out string, max int) string {
	out = strings.TrimSpace(out)
	if len(out) > max {
		out = out[len(out)-max:]
	}
	return out
}
