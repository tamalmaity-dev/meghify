package patching

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/tamalmaity-dev/meghify/internal/db"
)

// --- apk (Alpine) ------------------------------------------------------------

type apkManager struct{ runner cmdRunner }

func (*apkManager) Name() string { return "apk" }

func (m *apkManager) Check(ctx context.Context) ([]db.PackageUpdate, []db.PackageUpdate, error) {
	if out, code, err := m.runner.Run(ctx, nil, "apk", "update"); err != nil {
		return nil, nil, fmt.Errorf("apk update: %w", err)
	} else if code != 0 {
		return nil, nil, fmt.Errorf("apk update exited %d: %s", code, outputTailText(out, 300))
	}
	out, code, err := m.runner.Run(ctx, nil, "apk", "version")
	if err != nil {
		return nil, nil, fmt.Errorf("apk version: %w", err)
	}
	if code != 0 {
		return nil, nil, fmt.Errorf("apk version exited %d: %s", code, outputTailText(out, 300))
	}
	packages := parseApkVersion(out)
	sortPackages(packages)
	return packages, nil, nil
}

func (m *apkManager) Apply(ctx context.Context, names []string, onLine func(string)) error {
	args := append([]string{"add", "--upgrade", "--no-cache"}, names...)
	return m.runner.Stream(ctx, nil, "apk", args, onLine)
}

// apk keeps an explicit world file, so "auto-installed orphans" do not exist
// as a concept; removal stays a manual `apk del`.

func (*apkManager) RemoveUnusedSupported() bool { return false }

func (*apkManager) UnusedPackages(context.Context) ([]string, error) {
	return nil, ErrRemoveUnusedUnsupported
}

func (*apkManager) RemoveUnused(context.Context, []string, func(string)) error {
	return ErrRemoveUnusedUnsupported
}

var apkVersionLine = regexp.MustCompile(`^(.+)-([0-9][^\s<]*)\s+<\s+(\S+)$`)

// parseApkVersion reads `apk version` upgrade lines:
//
//	busybox-1.36.1-r5 < 1.36.1-r7
func parseApkVersion(out string) []db.PackageUpdate {
	var packages []db.PackageUpdate
	for _, line := range strings.Split(out, "\n") {
		m := apkVersionLine.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		packages = append(packages, db.PackageUpdate{
			Name:           m[1],
			CurrentVersion: m[2],
			NewVersion:     m[3],
		})
	}
	return packages
}

// --- pacman (Arch) -----------------------------------------------------------

type pacmanManager struct{ runner cmdRunner }

func (*pacmanManager) Name() string { return "pacman" }

func (m *pacmanManager) Check(ctx context.Context) ([]db.PackageUpdate, []db.PackageUpdate, error) {
	if out, code, err := m.runner.Run(ctx, nil, "pacman", "-Sy", "--noconfirm"); err != nil {
		return nil, nil, fmt.Errorf("pacman -Sy: %w", err)
	} else if code != 0 {
		return nil, nil, fmt.Errorf("pacman -Sy exited %d: %s", code, outputTailText(out, 300))
	}
	out, code, err := m.runner.Run(ctx, nil, "pacman", "-Qu")
	if err != nil {
		return nil, nil, fmt.Errorf("pacman -Qu: %w", err)
	}
	if code != 0 {
		return nil, nil, fmt.Errorf("pacman -Qu exited %d: %s", code, outputTailText(out, 300))
	}
	packages := parsePacmanQu(out)
	sortPackages(packages)
	return packages, nil, nil
}

func (*pacmanManager) RemoveUnusedSupported() bool { return true }

// UnusedPackages lists orphans via `pacman -Qtdq` (exit 1 simply means none).
func (m *pacmanManager) UnusedPackages(ctx context.Context) ([]string, error) {
	out, code, err := m.runner.Run(ctx, nil, "pacman", "-Qtdq")
	if err != nil {
		return nil, fmt.Errorf("pacman -Qtdq: %w", err)
	}
	if code != 0 && strings.TrimSpace(out) != "" {
		return nil, fmt.Errorf("pacman -Qtdq exited %d: %s", code, outputTailText(out, 300))
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		if name := strings.TrimSpace(line); name != "" {
			names = append(names, strings.Fields(name)[0])
		}
	}
	return names, nil
}

func (m *pacmanManager) RemoveUnused(ctx context.Context, names []string, onLine func(string)) error {
	args := append([]string{"-Rns", "--noconfirm"}, names...)
	return m.runner.Stream(ctx, nil, "pacman", args, onLine)
}

func (m *pacmanManager) Apply(ctx context.Context, names []string, onLine func(string)) error {
	args := append([]string{"-S", "--noconfirm"}, names...)
	return m.runner.Stream(ctx, nil, "pacman", args, onLine)
}

// parsePacmanQu reads `pacman -Qu` lines:
//
//	linux 6.8.1.arch1-1 -> 6.8.2.arch1-1
func parsePacmanQu(out string) []db.PackageUpdate {
	var packages []db.PackageUpdate
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[2] != "->" {
			continue
		}
		packages = append(packages, db.PackageUpdate{
			Name:           fields[0],
			CurrentVersion: fields[1],
			NewVersion:     fields[3],
		})
	}
	return packages
}

// --- zypper (openSUSE/SLES) --------------------------------------------------

type zypperManager struct{ runner cmdRunner }

func (*zypperManager) Name() string { return "zypper" }

func (m *zypperManager) Check(ctx context.Context) ([]db.PackageUpdate, []db.PackageUpdate, error) {
	out, code, err := m.runner.Run(ctx, nil, "zypper", "--non-interactive", "--quiet", "list-updates")
	if err != nil {
		return nil, nil, fmt.Errorf("zypper list-updates: %w", err)
	}
	if code != 0 {
		return nil, nil, fmt.Errorf("zypper list-updates exited %d: %s", code, outputTailText(out, 300))
	}
	packages := parseZypperListUpdates(out)
	sortPackages(packages)
	return packages, nil, nil
}

func (*zypperManager) RemoveUnusedSupported() bool { return true }

// UnusedPackages lists unneeded packages via `zypper packages --unneeded`.
func (m *zypperManager) UnusedPackages(ctx context.Context) ([]string, error) {
	out, code, err := m.runner.Run(ctx, nil, "zypper", "--non-interactive", "packages", "--unneeded")
	if err != nil {
		return nil, fmt.Errorf("zypper packages: %w", err)
	}
	if code != 0 {
		return nil, fmt.Errorf("zypper packages exited %d: %s", code, outputTailText(out, 300))
	}
	var names []string
	for _, p := range parseZypperTable(out, false) {
		names = append(names, p.Name)
	}
	return names, nil
}

func (m *zypperManager) RemoveUnused(ctx context.Context, names []string, onLine func(string)) error {
	args := append([]string{"--non-interactive", "remove", "-y"}, names...)
	return m.runner.Stream(ctx, nil, "zypper", args, onLine)
}

func (m *zypperManager) Apply(ctx context.Context, names []string, onLine func(string)) error {
	args := append([]string{"--non-interactive", "update", "-y"}, names...)
	return m.runner.Stream(ctx, nil, "zypper", args, onLine)
}

// parseZypperListUpdates reads the pipe table from `zypper list-updates`,
// locating columns by the header row rather than fixed positions.
func parseZypperListUpdates(out string) []db.PackageUpdate {
	return parseZypperTable(out, true)
}

// parseZypperTable is the shared pipe-table reader. With requireAvailable it
// only returns rows zypper marks "v" (available) and needs an Available
// Version column; without it, every row counts (used for --unneeded).
func parseZypperTable(out string, requireAvailable bool) []db.PackageUpdate {
	lines := strings.Split(out, "\n")
	headerIdx := -1
	var headers []string
	for i, line := range lines {
		cells := strings.Split(line, "|")
		lower := make([]string, len(cells))
		for j, cell := range cells {
			lower[j] = strings.ToLower(strings.TrimSpace(cell))
		}
		hasName, hasAvailable := false, false
		for _, c := range lower {
			if c == "name" {
				hasName = true
			}
			if c == "available version" {
				hasAvailable = true
			}
		}
		if hasName && (!requireAvailable || hasAvailable) {
			headerIdx = i
			headers = lower
			break
		}
	}
	if headerIdx < 0 {
		return nil
	}
	col := map[string]int{}
	for i, h := range headers {
		col[h] = i
	}
	nameIdx, okName := col["name"]
	curIdx, okCur := col["current version"]
	if !okCur {
		curIdx, okCur = col["version"]
	}
	newIdx, okNew := col["available version"]
	statusIdx, hasStatus := col["status"]
	if !okName {
		return nil
	}

	var packages []db.PackageUpdate
	for _, line := range lines[headerIdx+1:] {
		cells := strings.Split(line, "|")
		if len(cells) != len(headers) {
			continue
		}
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if requireAvailable && hasStatus && !strings.Contains(cells[statusIdx], "v") {
			continue
		}
		if cells[nameIdx] == "" || cells[nameIdx] == "Name" {
			continue
		}
		p := db.PackageUpdate{Name: cells[nameIdx]}
		if okNew {
			p.NewVersion = cells[newIdx]
		}
		if okCur {
			p.CurrentVersion = cells[curIdx]
		}
		packages = append(packages, p)
	}
	return packages
}
