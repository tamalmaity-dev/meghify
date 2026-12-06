package patching

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/db"
)

type fakeManager struct {
	available []db.PackageUpdate
	held      []db.PackageUpdate
	applyErr  error
	applied   []string
	unused    []string
	removed   []string
}

func (f *fakeManager) Name() string { return "apt" }

func (f *fakeManager) Check(context.Context) ([]db.PackageUpdate, []db.PackageUpdate, error) {
	return f.available, f.held, nil
}

func (f *fakeManager) Apply(_ context.Context, names []string, onLine func(string)) error {
	f.applied = append([]string{}, names...)
	for _, name := range names {
		onLine("upgrading " + name)
	}
	return f.applyErr
}

func (*fakeManager) RemoveUnusedSupported() bool { return true }

func (f *fakeManager) UnusedPackages(context.Context) ([]string, error) { return f.unused, nil }

func (f *fakeManager) RemoveUnused(_ context.Context, names []string, onLine func(string)) error {
	f.removed = append([]string{}, names...)
	for _, name := range names {
		onLine("removing " + name)
	}
	return nil
}

func patchTestStore(t *testing.T) *db.Store {
	t.Helper()
	handle, err := db.OpenPath("file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "patch.db")))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	return db.OpenStore(handle)
}

func waitRun(t *testing.T, store *db.Store, id string) *db.PatchRun {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		run, err := store.Patching.GetRun(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if run.Status != db.PatchRunRunning {
			return run
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("run %s never finished", id)
	return nil
}

func TestServiceCheckSavesSnapshot(t *testing.T) {
	store := patchTestStore(t)
	fake := &fakeManager{available: []db.PackageUpdate{
		{Name: "openssl", CurrentVersion: "3.0.13-0ubuntu3.1", NewVersion: "3.0.13-0ubuntu3.4", Security: true},
	}}
	svc := &Service{Store: store, Manager: fake}
	run, err := svc.StartCheck(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	finished := waitRun(t, store, run.ID)
	if finished.Status != db.PatchRunCompleted {
		t.Fatalf("run = %+v", finished)
	}
	settings, err := store.Patching.Settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if settings.Manager != "apt" || len(settings.Packages) != 1 || settings.Packages[0].Name != "openssl" {
		t.Fatalf("settings = %+v", settings)
	}
	if settings.LastCheckedAt == nil {
		t.Error("lastCheckedAt not recorded")
	}
}

func TestServiceApplyValidatesTargets(t *testing.T) {
	store := patchTestStore(t)
	ctx := context.Background()
	if err := store.Patching.SaveCheckResults(ctx, "apt",
		[]db.PackageUpdate{{Name: "openssl", CurrentVersion: "1", NewVersion: "2", Security: true}},
		[]db.PackageUpdate{{Name: "cloud-init", CurrentVersion: "1", NewVersion: "2"}},
		time.Now()); err != nil {
		t.Fatal(err)
	}
	fake := &fakeManager{}
	svc := &Service{Store: store, Manager: fake}

	if _, err := svc.StartApply(ctx, []string{"cloud-init"}); !errors.Is(err, ErrPackageUnavailable) {
		t.Fatalf("held apply err = %v, want ErrPackageUnavailable", err)
	}
	if _, err := svc.StartApply(ctx, []string{"not-installed"}); !errors.Is(err, ErrPackageUnavailable) {
		t.Fatalf("unknown apply err = %v, want ErrPackageUnavailable", err)
	}
	if _, err := svc.StartApply(ctx, nil); err == nil {
		t.Fatal("empty apply should fail")
	}

	run, err := svc.StartApply(ctx, []string{"openssl", "openssl"})
	if err != nil {
		t.Fatal(err)
	}
	// A second launch while running is refused with the active run.
	if _, err := svc.StartCheck(ctx); !errors.Is(err, ErrRunActive) {
		t.Fatalf("concurrent start err = %v, want ErrRunActive", err)
	}
	finished := waitRun(t, store, run.ID)
	if finished.Status != db.PatchRunCompleted || finished.AppliedCount != 1 {
		t.Fatalf("finished = %+v", finished)
	}
	if len(fake.applied) != 1 || fake.applied[0] != "openssl" {
		t.Fatalf("applied = %v", fake.applied)
	}
}

func TestServiceSecurityUpdateAppliesOnlySecurity(t *testing.T) {
	store := patchTestStore(t)
	ctx := context.Background()
	fake := &fakeManager{available: []db.PackageUpdate{
		{Name: "openssl", CurrentVersion: "1", NewVersion: "2", Security: true},
		{Name: "nginx", CurrentVersion: "1", NewVersion: "2"},
	}}
	svc := &Service{Store: store, Manager: fake}
	run, err := svc.StartSecurityUpdate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if run == nil {
		t.Fatal("expected a run")
	}
	finished := waitRun(t, store, run.ID)
	if finished.Status != db.PatchRunCompleted || finished.AppliedCount != 1 {
		t.Fatalf("finished = %+v", finished)
	}
	if len(fake.applied) != 1 || fake.applied[0] != "openssl" {
		t.Fatalf("applied = %v, want [openssl]", fake.applied)
	}
	if len(finished.Packages) != 1 || finished.Packages[0] != "openssl" {
		t.Fatalf("run packages = %v", finished.Packages)
	}
}

func TestServiceRemoveUnused(t *testing.T) {
	store := patchTestStore(t)
	ctx := context.Background()
	fake := &fakeManager{unused: []string{"libfoo", "libbar"}}
	svc := &Service{Store: store, Manager: fake}

	// Unknown names are refused against the recomputed list.
	if _, err := svc.StartRemoveUnused(ctx, []string{"openssl"}); !errors.Is(err, ErrPackageUnavailable) {
		t.Fatalf("unknown remove err = %v, want ErrPackageUnavailable", err)
	}

	run, err := svc.StartRemoveUnused(ctx, []string{"libfoo"})
	if err != nil {
		t.Fatal(err)
	}
	if run.Kind != db.PatchRunRemoveUnused {
		t.Fatalf("kind = %q", run.Kind)
	}
	finished := waitRun(t, store, run.ID)
	if finished.Status != db.PatchRunCompleted || finished.AppliedCount != 1 {
		t.Fatalf("finished = %+v", finished)
	}
	if len(fake.removed) != 1 || fake.removed[0] != "libfoo" {
		t.Fatalf("removed = %v", fake.removed)
	}

	// Empty request removes everything currently unused.
	fake.removed = nil
	run, err = svc.StartRemoveUnused(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, store, run.ID)
	if len(fake.removed) != 2 {
		t.Fatalf("removed all = %v", fake.removed)
	}

	// Nothing left: a clear error, no run created.
	fake.unused = nil
	if _, err := svc.StartRemoveUnused(ctx, nil); !errors.Is(err, ErrNothingToRemove) {
		t.Fatalf("empty err = %v, want ErrNothingToRemove", err)
	}
}

func TestParsers(t *testing.T) {
	apt := parseAptUpgradable("Listing... Done\n" +
		"libnftables1/noble-updates 1.0.9-1ubuntu0.2 amd64 [upgradable from: 1.0.9-1ubuntu0.1]\n" +
		"openssl/noble-security 3.0.13-0ubuntu3.4 amd64 [upgradable from: 3.0.13-0ubuntu3.1]\n")
	if len(apt) != 2 || apt[0].Name != "libnftables1" || apt[0].CurrentVersion != "1.0.9-1ubuntu0.1" || apt[0].Security {
		t.Fatalf("apt[0] = %+v", apt)
	}
	if !apt[1].Security || apt[1].NewVersion != "3.0.13-0ubuntu3.4" {
		t.Fatalf("apt[1] = %+v", apt)
	}

	kept := parseAptKeptBack("The following packages have been kept back:\n" +
		"  cloud-init linux-image-generic\n" +
		"The following packages will be upgraded:\n  openssl\n")
	if len(kept) != 2 || kept[0] != "cloud-init" || kept[1] != "linux-image-generic" {
		t.Fatalf("kept = %v", kept)
	}

	dnf := parseDnfCheckUpdate("openssl.x86_64              3.0.12-5.el9            updates\n" +
		"Last metadata expiration check: 0:12:01 ago on Tue Dec  8 2025.\n" +
		"java-1.8.0-openjdk.noarch  1:1.8.0.402-1.el9_3   updates\n")
	if len(dnf) != 2 || dnf[0].Name != "openssl" || dnf[1].Name != "java-1.8.0-openjdk" {
		t.Fatalf("dnf = %+v", dnf)
	}

	apk := parseApkVersion("busybox-1.36.1-r5 < 1.36.1-r7\nopenssl-3.1.4-r0 < 3.2.0-r0\nwget < 1.0\n")
	if len(apk) != 2 || apk[0].Name != "busybox" || apk[0].NewVersion != "1.36.1-r7" {
		t.Fatalf("apk = %+v", apk)
	}

	pac := parsePacmanQu("linux 6.8.1.arch1-1 -> 6.8.2.arch1-1\ncurl 8.5.0-1 -> 8.6.0-1\n")
	if len(pac) != 2 || pac[1].Name != "curl" || pac[1].CurrentVersion != "8.5.0-1" {
		t.Fatalf("pacman = %+v", pac)
	}

	zyp := parseZypperListUpdates("Status | Repository | Name | Current Version | Available Version | Arch\n" +
		"v | updates | openssl | 3.0.13 | 3.0.14 | x86_64\n" +
		"- | updates | oldpkg | 1.0 | 1.1 | x86_64\n")
	if len(zyp) != 1 || zyp[0].Name != "openssl" || zyp[0].CurrentVersion != "3.0.13" || zyp[0].NewVersion != "3.0.14" {
		t.Fatalf("zypper = %+v", zyp)
	}

	autoremove := parseAptAutoremove("Reading package lists... Done\n" +
		"The following packages will be REMOVED:\n  libgbm1 libwayland-client0\n" +
		"0 upgraded, 0 newly installed, 2 to remove and 4 not upgraded.\n")
	if len(autoremove) != 2 || autoremove[1] != "libwayland-client0" {
		t.Fatalf("apt autoremove = %v", autoremove)
	}

	dnfOrphans := parseDnfAutoremove("Transaction Summary\nRemoving:\n" +
		"  kernel-core-5.14.0 x86_64  updates\n  foo-tools           noarch  @System\n" +
		"Complete!\n")
	if len(dnfOrphans) != 2 || dnfOrphans[0] != "kernel-core-5.14.0" {
		t.Fatalf("dnf autoremove = %v", dnfOrphans)
	}

	zypOrphans := parseZypperTable("Repository | Name | Version | Arch\n"+
		"updates | oldlib | 1.2.3 | x86_64\nupdates | stray-tool | 0.9 | noarch\n", false)
	if len(zypOrphans) != 2 || zypOrphans[1].Name != "stray-tool" {
		t.Fatalf("zypper orphans = %+v", zypOrphans)
	}
}

func TestDetectWithFakes(t *testing.T) {
	only := func(present map[string]bool) func(string) (string, error) {
		return func(name string) (string, error) {
			if present[name] {
				return "/usr/bin/" + name, nil
			}
			return "", errors.New("not found")
		}
	}
	ubuntu := func() map[string]string { return map[string]string{"ID": "ubuntu"} }

	manager, err := detectWith(only(map[string]bool{"apt-get": true}), ubuntu)
	if err != nil || manager.Name() != "apt" {
		t.Fatalf("ubuntu+apt-get = %v %v", manager, err)
	}
	// os-release says apt but the binary is missing: fall back to what exists.
	manager, err = detectWith(only(map[string]bool{"dnf": true}), ubuntu)
	if err != nil || manager.Name() != "dnf" {
		t.Fatalf("fallback = %v %v", manager, err)
	}
	if _, err := detectWith(only(map[string]bool{}), func() map[string]string { return nil }); !errors.Is(err, ErrNoManager) {
		t.Fatalf("none err = %v", err)
	}
}

func TestReachedWindow(t *testing.T) {
	at := func(hour, min int) time.Time { return time.Date(2026, 12, 7, hour, min, 0, 0, time.Local) }
	if reachedWindow(at(2, 59), "03:00") {
		t.Error("02:59 should not have reached 03:00 window")
	}
	if !reachedWindow(at(3, 0), "03:00") || !reachedWindow(at(23, 30), "03:00") {
		t.Error("03:00 and later should have reached the window")
	}
	if err := ValidWindow("25:99"); err == nil {
		t.Error("invalid window accepted")
	}
	if err := ValidWindow("03:30"); err != nil {
		t.Errorf("valid window rejected: %v", err)
	}
}
