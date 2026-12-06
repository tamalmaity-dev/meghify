package patching

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/tamalmaity-dev/meghify/internal/db"
)

var aptNonInteractive = []string{"DEBIAN_FRONTEND=noninteractive"}

// --- apt (Debian/Ubuntu) -----------------------------------------------------

type aptManager struct{ runner cmdRunner }

func (*aptManager) Name() string { return "apt" }

func (m *aptManager) Check(ctx context.Context) ([]db.PackageUpdate, []db.PackageUpdate, error) {
	out, code, err := m.runner.Run(ctx, aptNonInteractive, "apt-get", "update")
	if err != nil {
		return nil, nil, fmt.Errorf("apt-get update: %w", err)
	}
	if code != 0 {
		return nil, nil, fmt.Errorf("apt-get update exited %d: %s", code, outputTailText(out, 300))
	}

	out, code, err = m.runner.Run(ctx, aptNonInteractive, "apt", "list", "--upgradable")
	if err != nil {
		return nil, nil, fmt.Errorf("apt list: %w", err)
	}
	if code != 0 {
		return nil, nil, fmt.Errorf("apt list exited %d: %s", code, outputTailText(out, 300))
	}
	upgradable := parseAptUpgradable(out)
	byName := map[string]db.PackageUpdate{}
	for _, p := range upgradable {
		byName[p.Name] = p
	}

	// Kept-back packages never appear as plain upgrades; apt-get's simulation
	// names them. They are reported separately and excluded from applies.
	heldNames := []string{}
	if simOut, simCode, simErr := m.runner.Run(ctx, aptNonInteractive, "apt-get", "-s", "upgrade"); simErr == nil && simCode == 0 {
		heldNames = parseAptKeptBack(simOut)
	}
	heldSet := map[string]bool{}
	for _, name := range heldNames {
		heldSet[name] = true
	}

	available := make([]db.PackageUpdate, 0, len(upgradable))
	for _, p := range upgradable {
		if !heldSet[p.Name] {
			available = append(available, p)
		}
	}

	var held []db.PackageUpdate
	for _, name := range heldNames {
		if p, ok := byName[name]; ok {
			held = append(held, p)
			continue
		}
		installed, candidate := m.aptPolicy(ctx, name)
		held = append(held, db.PackageUpdate{Name: name, CurrentVersion: installed, NewVersion: candidate})
	}

	sortPackages(available)
	sortPackages(held)
	return available, held, nil
}

func (m *aptManager) aptPolicy(ctx context.Context, name string) (installed, candidate string) {
	out, code, err := m.runner.Run(ctx, aptNonInteractive, "apt-cache", "policy", name)
	if err != nil || code != 0 {
		return "", ""
	}
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		if rest, found := strings.CutPrefix(trimmed, "Installed:"); found {
			installed = strings.TrimSpace(rest)
		}
		if rest, found := strings.CutPrefix(trimmed, "Candidate:"); found {
			candidate = strings.TrimSpace(rest)
		}
	}
	return installed, candidate
}

func (m *aptManager) Apply(ctx context.Context, names []string, onLine func(string)) error {
	args := append([]string{"install", "-y", "--only-upgrade"}, names...)
	return m.runner.Stream(ctx, aptNonInteractive, "apt-get", args, onLine)
}

func (*aptManager) RemoveUnusedSupported() bool { return true }

// UnusedPackages lists what `apt-get -s autoremove` would remove.
func (m *aptManager) UnusedPackages(ctx context.Context) ([]string, error) {
	out, code, err := m.runner.Run(ctx, aptNonInteractive, "apt-get", "-s", "autoremove")
	if err != nil {
		return nil, fmt.Errorf("apt-get -s autoremove: %w", err)
	}
	if code != 0 {
		return nil, fmt.Errorf("apt-get -s autoremove exited %d: %s", code, outputTailText(out, 300))
	}
	return parseAptAutoremove(out), nil
}

func (m *aptManager) RemoveUnused(ctx context.Context, names []string, onLine func(string)) error {
	args := append([]string{"remove", "-y", "--auto-remove"}, names...)
	return m.runner.Stream(ctx, aptNonInteractive, "apt-get", args, onLine)
}

// parseAptAutoremove reads the REMOVED section of an autoremove simulation:
//
//	The following packages will be REMOVED:
//	  libgbm1 libwayland-client0
//	0 upgraded, 0 newly installed, 2 to remove and 4 not upgraded.
func parseAptAutoremove(out string) []string {
	var names []string
	inList := false
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "will be REMOVED:") {
			inList = true
			continue
		}
		if !inList {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if len(names) > 0 {
				break
			}
			continue
		}
		if strings.HasPrefix(trimmed, "The following") || strings.Contains(trimmed, "to remove and") {
			break
		}
		names = append(names, strings.Fields(trimmed)...)
	}
	return names
}

var aptFromVersion = regexp.MustCompile(`\[upgradable from: ([^\]]+)\]`)

// parseAptUpgradable reads `apt list --upgradable` output:
//
//	openssl/noble-security 3.0.13-0ubuntu3.4 amd64 [upgradable from: 3.0.13-0ubuntu3.1]
func parseAptUpgradable(out string) []db.PackageUpdate {
	var packages []db.PackageUpdate
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		name, suite, found := strings.Cut(fields[0], "/")
		if !found || name == "" || strings.HasPrefix(line, "Listing") {
			continue
		}
		current := ""
		if m := aptFromVersion.FindStringSubmatch(line); m != nil {
			current = m[1]
		}
		packages = append(packages, db.PackageUpdate{
			Name:           name,
			CurrentVersion: current,
			NewVersion:     fields[1],
			Security:       strings.Contains(suite, "security"),
		})
	}
	return packages
}

// parseAptKeptBack extracts package names from the "kept back" section of an
// `apt-get -s upgrade` simulation.
func parseAptKeptBack(out string) []string {
	var names []string
	inList := false
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "have been kept back:") {
			inList = true
			continue
		}
		if !inList {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if len(names) > 0 {
				break
			}
			continue
		}
		if strings.HasPrefix(trimmed, "The following") {
			break
		}
		names = append(names, strings.Fields(trimmed)...)
	}
	return names
}

// --- dnf / yum (RHEL family) -------------------------------------------------

type dnfManager struct {
	runner cmdRunner
	binary string // "dnf" or "yum"
}

func (*dnfManager) Name() string { return "dnf" }

func (m *dnfManager) Check(ctx context.Context) ([]db.PackageUpdate, []db.PackageUpdate, error) {
	out, code, err := m.runner.Run(ctx, nil, m.binary, "check-update")
	if err != nil {
		return nil, nil, fmt.Errorf("%s check-update: %w", m.binary, err)
	}
	// Exit 100 is dnf's "updates available", not an error.
	if code != 0 && code != 100 {
		return nil, nil, fmt.Errorf("%s check-update exited %d: %s", m.binary, code, outputTailText(out, 300))
	}
	packages := parseDnfCheckUpdate(out)

	if secOut, secCode, secErr := m.runner.Run(ctx, nil, m.binary, "check-update", "--security"); secErr == nil && (secCode == 0 || secCode == 100) {
		security := map[string]bool{}
		for _, p := range parseDnfCheckUpdate(secOut) {
			security[p.Name] = true
		}
		for i := range packages {
			if security[packages[i].Name] {
				packages[i].Security = true
			}
		}
	}

	for i := range packages {
		packages[i].CurrentVersion = m.installedVersion(ctx, packages[i].Name)
	}
	sortPackages(packages)
	return packages, nil, nil
}

func (m *dnfManager) installedVersion(ctx context.Context, name string) string {
	out, code, err := m.runner.Run(ctx, nil, "rpm", "-q", "--qf", "%{VERSION}-%{RELEASE}\n", name)
	if err != nil || code != 0 {
		return ""
	}
	return strings.TrimSpace(out)
}

func (*dnfManager) RemoveUnusedSupported() bool { return true }

// UnusedPackages dry-runs `dnf autoremove --assumeno` and parses its
// transaction list. dnf accepts the listed name-version specs back as
// removal arguments, so no further normalisation is needed.
func (m *dnfManager) UnusedPackages(ctx context.Context) ([]string, error) {
	out, _, err := m.runner.Run(ctx, nil, m.binary, "autoremove", "--assumeno")
	if err != nil {
		return nil, fmt.Errorf("%s autoremove: %w", m.binary, err)
	}
	return parseDnfAutoremove(out), nil
}

func (m *dnfManager) RemoveUnused(ctx context.Context, names []string, onLine func(string)) error {
	args := append([]string{"remove", "-y"}, names...)
	return m.runner.Stream(ctx, nil, m.binary, args, onLine)
}

// parseDnfAutoremove extracts package specs from the Removing section of a
// dnf autoremove dry run.
func parseDnfAutoremove(out string) []string {
	var names []string
	inList := false
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		if !inList {
			if trimmed == "Removing:" || strings.HasPrefix(trimmed, "Removing:") {
				inList = true
			}
			continue
		}
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "Complete") || strings.HasPrefix(trimmed, "Transaction Summary") ||
			strings.HasPrefix(trimmed, "No errors") || strings.HasPrefix(trimmed, "Operation aborted") {
			break
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			continue
		}
		// Transaction rows are indented; summary prose is not a package spec
		// when it starts with a capitalised word followed by more prose.
		names = append(names, fields[0])
	}
	return names
}

func (m *dnfManager) Apply(ctx context.Context, names []string, onLine func(string)) error {
	verb := "upgrade"
	if m.binary == "yum" {
		verb = "update"
	}
	args := append([]string{verb, "-y"}, names...)
	return m.runner.Stream(ctx, nil, m.binary, args, onLine)
}

var dnfKnownArches = []string{
	".x86_64", ".noarch", ".i686", ".aarch64", ".ppc64le", ".ppc64",
	".s390x", ".src", ".arm64", ".armv7l", ".armv6l", ".riscv64", ".loongarch64",
}

func stripDnfArch(nameArch string) string {
	for _, suffix := range dnfKnownArches {
		if strings.HasSuffix(nameArch, suffix) {
			return strings.TrimSuffix(nameArch, suffix)
		}
	}
	return nameArch
}

// parseDnfCheckUpdate reads `dnf check-update` rows:
//
//	openssl.x86_64          3.0.12-5.el9          updates
func parseDnfCheckUpdate(out string) []db.PackageUpdate {
	var packages []db.PackageUpdate
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "Last metadata") || strings.HasPrefix(trimmed, "Obsolete") ||
			strings.HasPrefix(trimmed, "Updating") || strings.HasPrefix(trimmed, "Installing") {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) < 3 {
			continue
		}
		// The version column always contains a digit; dependency/error
		// chatter on stderr-merged output generally does not fit the shape.
		if !strings.ContainsAny(fields[1], "0123456789") {
			continue
		}
		packages = append(packages, db.PackageUpdate{
			Name:       stripDnfArch(fields[0]),
			NewVersion: fields[1],
		})
	}
	return packages
}
