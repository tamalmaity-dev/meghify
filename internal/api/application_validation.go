package api

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/tamalmaity-dev/meghify/internal/db"
)

type applicationRequest struct {
	Name          string `json:"name"`
	Description   string `json:"description"`
	GitRepository string `json:"gitRepository"`
	GitBranch     string `json:"gitBranch"`
	BuildPack     string `json:"buildPack"`
	Dockerfile    string `json:"dockerfile"`
	BaseDirectory string `json:"baseDirectory"`
	Port          int    `json:"port"`
	HealthCheck   string `json:"healthCheck"`
	NodeID        string `json:"nodeId"`
	FQDN          string `json:"fqdn"`
	// Runtime settings from the Networking and Runtime cards.
	PortMappings  string  `json:"portMappings"`
	RedirectHTTPS *bool   `json:"redirectHttps"`
	CPULimit      float64 `json:"cpuLimit"`
	MemoryLimit   int64   `json:"memoryLimit"`
	// Resource guard overrides; empty/zero inherits the panel policy.
	ResourceGuardEnabled       *bool  `json:"resourceGuardEnabled"`
	ResourceGuardCPUAction     string `json:"resourceGuardCpuAction"`
	ResourceGuardMemoryAction  string `json:"resourceGuardMemoryAction"`
	ResourceGuardCPUPercent    int    `json:"resourceGuardCpuPercent"`
	ResourceGuardMemoryPercent int    `json:"resourceGuardMemoryPercent"`
	PreDeployCommand           string `json:"preDeployCommand"`
	PostDeployCommand          string `json:"postDeployCommand"`
	CPUShares                  int64  `json:"cpuShares"`
	CpusetCpus                 string `json:"cpusetCpus"`
	MemoryReservationBytes     int64  `json:"memoryReservationBytes"`
	MemorySwapBytes            int64  `json:"memorySwapBytes"`
	Swappiness                 *int64 `json:"swappiness"`
	// Railpack command overrides; empty keeps Railpack's auto-detection.
	InstallCommand string `json:"installCommand"`
	BuildCommand   string `json:"buildCommand"`
	StartCommand   string `json:"startCommand"`
	// GitHub linkage, set when the application is created from the GitHub App
	// repository picker. AutoDeploy defaults to true for those applications.
	GitHubInstallationID int64  `json:"githubInstallationId"`
	RepositoryFullName   string `json:"repositoryFullName"`
	AutoDeploy           *bool  `json:"autoDeploy"`
}

func (req applicationRequest) validate() error {
	if strings.TrimSpace(req.Name) == "" {
		return errValidation("application name is required")
	}
	if len(req.Name) > 100 {
		return errValidation("application name is too long")
	}
	if req.BuildPack != "" {
		switch req.BuildPack {
		case db.BuildDockerfile, db.BuildCompose, db.BuildNixpacks, db.BuildRailpack, db.BuildImage:
		default:
			return errValidation("unsupported build pack")
		}
	}
	if req.Port < 0 || req.Port > 65535 {
		return errValidation("port must be between 0 and 65535")
	}
	if req.CPULimit < 0 {
		return errValidation("cpu limit cannot be negative")
	}
	if req.MemoryLimit < 0 {
		return errValidation("memory limit cannot be negative")
	}
	if err := validateGuardCPUAction(req.ResourceGuardCPUAction); err != nil {
		return err
	}
	if err := validateGuardMemoryAction(req.ResourceGuardMemoryAction); err != nil {
		return err
	}
	if req.ResourceGuardCPUPercent < 0 || req.ResourceGuardCPUPercent > 100 {
		return errValidation("resource guard CPU threshold must be between 0 and 100 percent")
	}
	if req.ResourceGuardMemoryPercent < 0 || req.ResourceGuardMemoryPercent > 100 {
		return errValidation("resource guard memory threshold must be between 0 and 100 percent")
	}
	if _, err := parsePortMappings(req.PortMappings); err != nil {
		return err
	}
	if err := validateResourceConstraints(req.CPUShares, strings.TrimSpace(req.CpusetCpus), req.MemoryReservationBytes, req.MemorySwapBytes, swappinessValue(req.Swappiness), req.MemoryLimit); err != nil {
		return err
	}
	for _, cmd := range []string{req.InstallCommand, req.BuildCommand, req.StartCommand} {
		if len(strings.TrimSpace(cmd)) > 1000 {
			return errValidation("railpack command overrides must be at most 1000 characters")
		}
	}
	return nil
}

func validateGuardCPUAction(action string) error {
	switch strings.TrimSpace(action) {
	case "", db.GuardActionNotify, db.GuardActionThrottle, db.GuardActionStop:
		return nil
	default:
		return errValidation("resource guard CPU action must be notify, throttle or stop")
	}
}

var cpusetPattern = regexp.MustCompile(`^[0-9]+(-[0-9]+)?(,[0-9]+(-[0-9]+)?)*$`)

// validateResourceConstraints checks the advanced Docker constraint fields
// shared by applications and databases. Zero means the engine default;
// swappiness -1 means unset.
func validateResourceConstraints(cpuShares int64, cpuset string, memoryReservation, memorySwap, swappiness, memoryLimit int64) error {
	if cpuShares != 0 && (cpuShares < 2 || cpuShares > 262144) {
		return errValidation("cpuShares must be 0 (auto) or between 2 and 262144")
	}
	if cpuset != "" && !cpusetPattern.MatchString(cpuset) {
		return errValidation("cpusetCpus must look like 0-2 or 0,2,4")
	}
	if memoryReservation < 0 {
		return errValidation("memoryReservationBytes cannot be negative")
	}
	if memorySwap < 0 {
		return errValidation("memorySwapBytes cannot be negative")
	}
	if memorySwap > 0 && memoryLimit > 0 && memorySwap < memoryLimit {
		return errValidation("memorySwapBytes must be at least the memory limit when both are set")
	}
	if swappiness < -1 || swappiness > 100 {
		return errValidation("swappiness must be -1 (auto) or between 0 and 100")
	}
	return nil
}

func swappinessValue(v *int64) int64 {
	if v == nil {
		return -1
	}
	return *v
}

func specCPUSharesFor(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}

func specSwappinessFor(v int64) *int64 {
	if v < 0 {
		return nil
	}
	value := v
	return &value
}

func validateGuardMemoryAction(action string) error {
	switch strings.TrimSpace(action) {
	case "", db.GuardActionNotify, db.GuardActionStop:
		return nil
	default:
		return errValidation("resource guard memory action must be notify or stop")
	}
}

// parsePortMappings accepts "8080:3000" or a comma/space separated list of
// host:container pairs. It returns container â†’ host, the shape the container
// spec expects.
func parsePortMappings(raw string) (map[int]int, error) {
	mappings := map[int]int{}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return mappings, nil
	}
	for _, entry := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' }) {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		hostRaw, containerRaw, found := strings.Cut(entry, ":")
		if !found {
			return nil, errValidation("port mappings look like hostPort:containerPort, got " + entry)
		}
		host, err := strconv.Atoi(strings.TrimSpace(hostRaw))
		if err != nil || host < 1 || host > 65535 {
			return nil, errValidation("invalid host port in mapping " + entry)
		}
		container, err := strconv.Atoi(strings.TrimSpace(containerRaw))
		if err != nil || container < 1 || container > 65535 {
			return nil, errValidation("invalid container port in mapping " + entry)
		}
		mappings[container] = host
	}
	return mappings, nil
}

// cleanHealthCheck accepts an optional URL path used by the container health
// probe. The probe is built as a shell command, so shell metacharacters are
// rejected rather than escaped twice; the default is empty (no probe).
func cleanHealthCheck(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	if len(value) > 512 || !strings.HasPrefix(value, "/") {
		return "", errValidation("health check must be an absolute URL path such as /health")
	}
	for _, r := range value {
		allowed := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			strings.ContainsRune("/._~%?=&+-", r)
		if !allowed {
			return "", errValidation("health check contains unsupported characters")
		}
	}
	return value, nil
}

func errValidation(message string) error { return &validationError{message} }

type validationError struct{ message string }

func (e *validationError) Error() string { return e.message }

