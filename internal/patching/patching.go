// Package patching keeps the host's OS packages current: it discovers the
// available package manager (apt/dnf/apk/pacman/zypper), lists pending
// updates, applies operator-selected ones, and can apply security updates
// automatically inside a nightly maintenance window.
//
// Everything runs through the system package manager in a background
// goroutine with its output captured to a durable run record, so the panel
// can report progress and the operator (or the scheduler) never blocks an
// HTTP request on a multi-minute upgrade. Held-back packages (apt keeps
// some back to avoid removals) are reported but never auto-applied.
package patching

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/db"
)

// Manager is one OS package manager backend.
type Manager interface {
	Name() string
	// Check refreshes metadata and returns available updates plus any
	// held-back ones (apt only; others return nil held).
	Check(ctx context.Context) (available []db.PackageUpdate, held []db.PackageUpdate, err error)
	// Apply upgrades exactly the named packages, streaming output lines.
	Apply(ctx context.Context, names []string, onLine func(string)) error
	// UnusedPackages lists auto-installed orphans that nothing needs.
	UnusedPackages(ctx context.Context) ([]string, error)
	// RemoveUnused removes exactly the named unused packages.
	RemoveUnused(ctx context.Context, names []string, onLine func(string)) error
	// RemoveUnusedSupported reports whether orphan removal exists here
	// (apk has no such concept: its world file is explicit).
	RemoveUnusedSupported() bool
}

// SupportsAutoSecurity reports whether automatic security-only updates are
// implemented for this manager.
func SupportsAutoSecurity(manager string) bool {
	return manager == "apt" || manager == "dnf"
}

var (
	// ErrNoManager means no supported package manager was found on this host.
	ErrNoManager = errors.New("no supported package manager found on this host")
	// ErrRunActive means another patch run is already in flight.
	ErrRunActive = errors.New("a patch operation is already running")
	// ErrPackageUnavailable means an apply requested a package that is not in
	// the latest discovery snapshot (held-back packages included).
	ErrPackageUnavailable = errors.New("package is not available to update")
	// ErrNothingToRemove means the unused-package sweep found nothing.
	ErrNothingToRemove = errors.New("no unused packages found")
	// ErrRemoveUnusedUnsupported means this manager has no orphan removal.
	ErrRemoveUnusedUnsupported = errors.New("removing unused packages is not supported for this package manager")
)

// launchMu serialises run creation across Service instances in this process;
// the durable single-flight check is the running-run row itself.
var launchMu sync.Mutex

// Service drives patch checks and applies against the store.
type Service struct {
	Store   *db.Store
	Manager Manager // nil means detect per operation
	Logger  *slog.Logger
	Now     func() time.Time
}

// NewService builds a Service with production detection.
func NewService(store *db.Store) *Service {
	return &Service{Store: store, Logger: slog.Default(), Now: time.Now}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) manager() (Manager, error) {
	if s.Manager != nil {
		return s.Manager, nil
	}
	return Detect()
}

// StartCheck begins a background discovery run. When a run is already active
// it returns that run with ErrRunActive.
func (s *Service) StartCheck(ctx context.Context) (*db.PatchRun, error) {
	return s.start(ctx, db.PatchRunCheck, db.PatchTriggerManual, nil, false)
}

// StartApply begins a background upgrade of the named packages. Names are
// validated against the latest snapshot; held-back packages are refused.
func (s *Service) StartApply(ctx context.Context, names []string) (*db.PatchRun, error) {
	return s.start(ctx, db.PatchRunApply, db.PatchTriggerManual, names, false)
}

// StartScheduledCheck is StartCheck with the schedule trigger recorded.
func (s *Service) StartScheduledCheck(ctx context.Context) (*db.PatchRun, error) {
	return s.start(ctx, db.PatchRunCheck, db.PatchTriggerSchedule, nil, false)
}

// StartSecurityUpdate begins an automatic security-only apply. It returns
// (nil, nil) when the snapshot has no security updates pending — the fresh
// check inside the run may still find some, in which case it applies them.
func (s *Service) StartSecurityUpdate(ctx context.Context) (*db.PatchRun, error) {
	return s.start(ctx, db.PatchRunApply, db.PatchTriggerAutoSecurity, nil, true)
}

// ListUnused returns the currently unused packages and whether this manager
// supports removing them at all.
func (s *Service) ListUnused(ctx context.Context) ([]string, bool, error) {
	manager, err := s.manager()
	if err != nil {
		return nil, false, err
	}
	if !manager.RemoveUnusedSupported() {
		return nil, false, nil
	}
	list, err := manager.UnusedPackages(ctx)
	if err != nil {
		return nil, true, err
	}
	if list == nil {
		list = []string{}
	}
	return list, true, nil
}

// StartRemoveUnused begins a background removal of the named unused
// packages. The list is recomputed server-side and the request must be a
// subset of it, so a stale UI cannot remove arbitrary packages. An empty
// request means "everything currently unused".
func (s *Service) StartRemoveUnused(ctx context.Context, names []string) (*db.PatchRun, error) {
	manager, err := s.manager()
	if err != nil {
		return nil, err
	}
	if !manager.RemoveUnusedSupported() {
		return nil, ErrRemoveUnusedUnsupported
	}
	if len(names) > 0 {
		if err := ValidatePackageNames(names); err != nil {
			return nil, err
		}
	}

	launchMu.Lock()
	defer launchMu.Unlock()

	if active, err := s.Store.Patching.RunningRun(ctx); err == nil && active != nil {
		return active, ErrRunActive
	} else if err != nil && !errors.Is(err, db.ErrNotFound) {
		return nil, err
	}

	checkCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	unused, err := manager.UnusedPackages(checkCtx)
	cancel()
	if err != nil {
		return nil, err
	}
	if len(unused) == 0 {
		return nil, ErrNothingToRemove
	}

	targets := unused
	if len(names) > 0 {
		available := map[string]bool{}
		for _, name := range unused {
			available[name] = true
		}
		targets = nil
		seen := map[string]bool{}
		for _, name := range names {
			if !available[name] {
				return nil, fmt.Errorf("%w: %s", ErrPackageUnavailable, name)
			}
			if !seen[name] {
				seen[name] = true
				targets = append(targets, name)
			}
		}
	}

	run := &db.PatchRun{
		ID:        db.NewID(),
		Kind:      db.PatchRunRemoveUnused,
		Status:    db.PatchRunRunning,
		Trigger:   db.PatchTriggerManual,
		Packages:  targets,
		StartedAt: s.now().UTC(),
	}
	if err := s.Store.Patching.CreateRun(ctx, run); err != nil {
		return nil, err
	}
	go s.executeRemoveUnused(run.ID, manager, targets)
	return run, nil
}

func (s *Service) start(ctx context.Context, kind, trigger string, names []string, securityOnly bool) (*db.PatchRun, error) {
	manager, err := s.manager()
	if err != nil {
		return nil, err
	}

	launchMu.Lock()
	defer launchMu.Unlock()

	if active, err := s.Store.Patching.RunningRun(ctx); err == nil && active != nil {
		return active, ErrRunActive
	} else if err != nil && !errors.Is(err, db.ErrNotFound) {
		return nil, err
	}

	settings, err := s.Store.Patching.Settings(ctx)
	if err != nil {
		return nil, err
	}

	targets := names
	if kind == db.PatchRunApply && !securityOnly {
		targets, err = validateApplyTargets(settings, names)
		if err != nil {
			return nil, err
		}
	}
	if kind == db.PatchRunApply && securityOnly {
		// Resolved after the fresh check inside the run; start with the
		// snapshot subset so the record is meaningful immediately.
		targets = securityNames(settings.Packages)
	}

	run := &db.PatchRun{
		ID:        db.NewID(),
		Kind:      kind,
		Status:    db.PatchRunRunning,
		Trigger:   trigger,
		Packages:  targets,
		StartedAt: s.now().UTC(),
	}
	if err := s.Store.Patching.CreateRun(ctx, run); err != nil {
		return nil, err
	}

	if kind == db.PatchRunCheck {
		go s.executeCheck(run.ID, manager)
	} else {
		go s.executeApply(run.ID, manager, targets, securityOnly)
	}
	return run, nil
}

var packageNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+._:-]*$`)

// ValidatePackageNames checks an apply request's names are well-formed.
func ValidatePackageNames(names []string) error {
	if len(names) == 0 {
		return errors.New("no packages selected")
	}
	if len(names) > 500 {
		return errors.New("too many packages selected")
	}
	for _, name := range names {
		if !packageNamePattern.MatchString(name) {
			return fmt.Errorf("invalid package name %q", name)
		}
	}
	return nil
}

func validateApplyTargets(settings *db.PatchSettings, names []string) ([]string, error) {
	if err := ValidatePackageNames(names); err != nil {
		return nil, err
	}
	available := map[string]bool{}
	for _, p := range settings.Packages {
		available[p.Name] = true
	}
	seen := map[string]bool{}
	var targets []string
	for _, name := range names {
		if !available[name] {
			return nil, fmt.Errorf("%w: %s", ErrPackageUnavailable, name)
		}
		if !seen[name] {
			seen[name] = true
			targets = append(targets, name)
		}
	}
	return targets, nil
}

func securityNames(packages []db.PackageUpdate) []string {
	var names []string
	for _, p := range packages {
		if p.Security {
			names = append(names, p.Name)
		}
	}
	return names
}

// --- execution ---------------------------------------------------------------

type outputTail struct {
	mu   sync.Mutex
	text string
	max  int
}

func (o *outputTail) add(line string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.text += line + "\n"
	if len(o.text) > o.max {
		o.text = o.text[len(o.text)-o.max:]
	}
}

func (o *outputTail) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return strings.TrimRight(o.text, "\n")
}

func (s *Service) log() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

func (s *Service) executeCheck(runID string, manager Manager) {
	started := s.now()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()

	available, held, err := manager.Check(ctx)
	finished := s.now()
	errText := ""
	updatesFound := 0
	if err != nil {
		errText = err.Error()
		s.log().Warn("patch check failed", "run", runID, "error", err)
	} else {
		updatesFound = len(available)
		if saveErr := s.Store.Patching.SaveCheckResults(context.Background(), manager.Name(), available, held, finished.UTC()); saveErr != nil {
			errText = saveErr.Error()
			s.log().Warn("could not save patch check results", "run", runID, "error", saveErr)
		}
	}
	_ = s.Store.Patching.FinishRun(context.Background(), runID, finished.UTC(),
		finished.Sub(started).Milliseconds(), updatesFound, 0, "", errText)
}

func (s *Service) executeApply(runID string, manager Manager, targets []string, securityOnly bool) {
	started := s.now()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	tail := &outputTail{max: 16_000}
	onLine := func(line string) { tail.add(line) }

	applyTargets := targets
	if securityOnly {
		// Fresh discovery first: the nightly run should act on current
		// security fixes, not last week's snapshot.
		available, held, checkErr := manager.Check(ctx)
		if checkErr != nil {
			s.finishApply(runID, started, 0, 0, tail, checkErr.Error())
			return
		}
		_ = s.Store.Patching.SaveCheckResults(context.Background(), manager.Name(), available, held, s.now().UTC())
		applyTargets = securityNames(available)
		_ = s.Store.Patching.UpdateRunPackages(context.Background(), runID, applyTargets)
		if len(applyTargets) == 0 {
			s.finishApply(runID, started, len(available), 0, tail, "")
			return
		}
	}

	applyErr := s.streamRun(runID, tail, func(emit func(string)) error {
		return manager.Apply(ctx, applyTargets, emit)
	})

	// Refresh the snapshot either way: a partial upgrade still changes what
	// is pending.
	if available, held, checkErr := manager.Check(ctx); checkErr == nil {
		_ = s.Store.Patching.SaveCheckResults(context.Background(), manager.Name(), available, held, s.now().UTC())
	} else {
		onLine("note: could not refresh the package list afterwards: " + checkErr.Error())
	}

	if applyErr != nil {
		s.log().Warn("patch apply failed", "run", runID, "error", applyErr)
		s.finishApply(runID, started, 0, 0, tail, applyErr.Error())
		return
	}
	s.finishApply(runID, started, 0, len(applyTargets), tail, "")
}

// streamRun executes work while periodically persisting its output tail, so
// the panel can show live output instead of a blind spinner.
func (s *Service) streamRun(runID string, tail *outputTail, work func(onLine func(string)) error) error {
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				_ = s.Store.Patching.UpdateRunOutput(context.Background(), runID, tail.String())
			}
		}
	}()
	err := work(func(line string) { tail.add(line) })
	close(done)
	return err
}

func (s *Service) executeRemoveUnused(runID string, manager Manager, targets []string) {
	started := s.now()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	tail := &outputTail{max: 16_000}
	err := s.streamRun(runID, tail, func(onLine func(string)) error {
		return manager.RemoveUnused(ctx, targets, onLine)
	})
	if err != nil {
		s.log().Warn("removing unused packages failed", "run", runID, "error", err)
		s.finishApply(runID, started, 0, 0, tail, err.Error())
		return
	}
	s.finishApply(runID, started, 0, len(targets), tail, "")
}

func (s *Service) finishApply(runID string, started time.Time, updatesFound, applied int, tail *outputTail, errText string) {
	finished := s.now()
	_ = s.Store.Patching.FinishRun(context.Background(), runID, finished.UTC(),
		finished.Sub(started).Milliseconds(), updatesFound, applied, tail.String(), errText)
}

// --- scheduling --------------------------------------------------------------

// MaybeScheduled runs due periodic work: a refresh check at the configured
// frequency, and automatic security updates inside the maintenance window.
// Called every minute from the panel scheduler; cheap when nothing is due.
func MaybeScheduled(ctx context.Context, store *db.Store, logger *slog.Logger) {
	svc := &Service{Store: store, Logger: logger, Now: time.Now}
	settings, err := store.Patching.Settings(ctx)
	if err != nil {
		return
	}
	if active, err := store.Patching.RunningRun(ctx); err == nil && active != nil {
		return
	} else if err != nil && !errors.Is(err, db.ErrNotFound) {
		return
	}

	now := time.Now() // server-local: windows and dates are operator-local

	if settings.AutoSecurity {
		if manager, err := svc.manager(); err == nil && SupportsAutoSecurity(manager.Name()) {
			today := now.Format("2006-01-02")
			if settings.LastAutoDate != today && reachedWindow(now, settings.MaintenanceWindow) {
				if err := store.Patching.MarkAutoRun(ctx, today); err == nil {
					if _, err := svc.StartSecurityUpdate(ctx); err != nil && logger != nil {
						logger.Warn("scheduled security update could not start", "error", err)
					}
					return
				}
			}
		}
	}

	var due bool
	switch settings.CheckFrequency {
	case db.PatchFrequencyDaily:
		due = settings.LastCheckedAt == nil || now.Sub(*settings.LastCheckedAt) >= 24*time.Hour
	case db.PatchFrequencyWeekly:
		due = settings.LastCheckedAt == nil || now.Sub(*settings.LastCheckedAt) >= 7*24*time.Hour
	}
	if due {
		if _, err := svc.StartScheduledCheck(ctx); err != nil && logger != nil {
			logger.Warn("scheduled patch check could not start", "error", err)
		}
	}
}

// reachedWindow reports whether the local time-of-day is at or past HH:MM.
func reachedWindow(now time.Time, window string) bool {
	hour, minute, err := parseWindow(window)
	if err != nil {
		hour, minute = 3, 0
	}
	if now.Hour() != hour {
		return now.Hour() > hour
	}
	return now.Minute() >= minute
}

func parseWindow(window string) (hour, minute int, err error) {
	parts := strings.Split(window, ":")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid maintenance window %q", window)
	}
	if _, err := fmt.Sscanf(parts[0], "%d", &hour); err != nil || hour < 0 || hour > 23 {
		return 0, 0, fmt.Errorf("invalid maintenance window hour %q", parts[0])
	}
	if _, err := fmt.Sscanf(parts[1], "%d", &minute); err != nil || minute < 0 || minute > 59 {
		return 0, 0, fmt.Errorf("invalid maintenance window minute %q", parts[1])
	}
	return hour, minute, nil
}

// ValidWindow checks an operator-supplied HH:MM maintenance window.
func ValidWindow(window string) error {
	_, _, err := parseWindow(window)
	return err
}
