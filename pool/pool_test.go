package pool

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/flock"
)

// testEnv provides an isolated filesystem and HOME environment for a single test.
// All directories are cleaned up automatically when the test finishes.
type testEnv struct {
	t       *testing.T
	rootDir string // isolated per-test directory, also set as HOME
	dojoDir string // isolated .dojo directory inside rootDir
}

// setupTestEnv creates a per-test temporary directory, resolves symlinks so paths
// match jj's output (important on macOS where /var -> /private/var), and points
// HOME to the temp directory so os.UserHomeDir() and jj config stay isolated.
func setupTestEnv(t *testing.T) *testEnv {
	t.Helper()

	if _, err := exec.LookPath("jj"); err != nil {
		t.Fatalf("jj binary not found in PATH: %v", err)
	}

	rootDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("failed to resolve symlinks for temp dir: %v", err)
	}

	t.Setenv("HOME", rootDir)

	// Write a minimal jj config in the isolated HOME so jj commands do not warn
	// about missing user identity or read the host user's config.
	jjConfigDir := filepath.Join(rootDir, ".config", "jj")
	if err := os.MkdirAll(jjConfigDir, 0755); err != nil {
		t.Fatalf("failed to create jj config dir: %v", err)
	}
	jjConfigPath := filepath.Join(jjConfigDir, "config.toml")
	jjConfig := "[user]\nname = \"Test User\"\nemail = \"test@example.com\"\n"
	if err := os.WriteFile(jjConfigPath, []byte(jjConfig), 0644); err != nil {
		t.Fatalf("failed to write jj config: %v", err)
	}
	t.Setenv("JJ_CONFIG", jjConfigPath)

	dojoDir := filepath.Join(rootDir, ".dojo")
	if err := os.MkdirAll(dojoDir, 0755); err != nil {
		t.Fatalf("failed to create dojo dir: %v", err)
	}

	return &testEnv{
		t:       t,
		rootDir: rootDir,
		dojoDir: dojoDir,
	}
}

// createDir creates a plain directory relative to the test's rootDir and returns
// its absolute path.
func (e *testEnv) createDir(relPath string) string {
	e.t.Helper()

	absPath := filepath.Join(e.rootDir, relPath)
	if err := os.MkdirAll(absPath, 0755); err != nil {
		e.t.Fatalf("failed to create directory %q: %v", absPath, err)
	}
	return absPath
}

// createJJRepo initializes a new jj repository at relPath (relative to rootDir)
// and returns its absolute path.
func (e *testEnv) createJJRepo(relPath string) string {
	e.t.Helper()

	repoPath := e.createDir(relPath)
	e.runJJ(repoPath, "git", "init")
	return repoPath
}

// addJJWorkspace creates a new jj workspace for repoPath at workspacePath
// (which should be an absolute path) and returns workspacePath.
func (e *testEnv) addJJWorkspace(repoPath, workspacePath string) string {
	e.t.Helper()

	if err := os.MkdirAll(filepath.Dir(workspacePath), 0755); err != nil {
		e.t.Fatalf("failed to create parent dir for workspace %q: %v", workspacePath, err)
	}
	e.runJJ(repoPath, "workspace", "add", workspacePath)
	return workspacePath
}

// chdir changes the current working directory to dir for the duration of the test.
func (e *testEnv) chdir(dir string) {
	e.t.Helper()
	e.t.Chdir(dir)
}

// runJJ executes a jj command in dir with --no-pager and returns its trimmed output.
func (e *testEnv) runJJ(dir string, args ...string) string {
	e.t.Helper()

	cmdArgs := append([]string{"--no-pager"}, args...)
	cmd := exec.Command("jj", cmdArgs...)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		e.t.Fatalf("jj %s (in %s) failed: %v\noutput:\n%s", strings.Join(cmdArgs, " "), dir, err, string(output))
	}
	return strings.TrimSpace(string(output))
}

func TestCreateWorkspacePoolFromCWD(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	got, err := CreateWorkspacePoolFromCWD(env.dojoDir)
	if err != nil {
		t.Fatalf("CreateWorkspacePoolFromCWD(%q) unexpected err = %v", env.dojoDir, err)
	}

	if got.RepoPath() != repoPath {
		t.Errorf("got.RepoPath() = %q, want %q", got.RepoPath(), repoPath)
	}
	if got.DojoDirPath() != env.dojoDir {
		t.Errorf("got.DojoDirPath() = %q, want %q", got.DojoDirPath(), env.dojoDir)
	}

	wantDefaultPath := filepath.Join(env.dojoDir, "projects/my-repo", "default")
	wantWorkspaces := []Workspace{{Name: "default", AbsPath: wantDefaultPath, ID: -1}}
	gotWorkspaces, err := got.Workspaces()
	if err != nil {
		t.Errorf("got.Workspaces() unexpected err = %v", err)
	} else if !slices.Equal(gotWorkspaces, wantWorkspaces) {
		t.Errorf("got.Workspaces() = %+v, want %+v", gotWorkspaces, wantWorkspaces)
	}

	gotLinkTarget, err := os.Readlink(wantDefaultPath)
	if err != nil {
		t.Errorf("os.Readlink(%q) unexpected err = %v", wantDefaultPath, err)
	} else if gotLinkTarget != repoPath {
		t.Errorf("os.Readlink(%q) = %q, want %q", wantDefaultPath, gotLinkTarget, repoPath)
	}
}

func TestCreateWorkspacePoolFromCWD_AlreadyExists(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	if _, err := CreateWorkspacePoolFromCWD(env.dojoDir); err != nil {
		t.Fatalf("initial CreateWorkspacePoolFromCWD(%q) failed: %v", env.dojoDir, err)
	}

	got, err := CreateWorkspacePoolFromCWD(env.dojoDir)
	if !errors.Is(err, DojoWorkspacePoolAlreadyExists) {
		t.Errorf("CreateWorkspacePoolFromCWD(%q) err = %v, want %v", env.dojoDir, err, DojoWorkspacePoolAlreadyExists)
	}
	if got == nil {
		t.Fatalf("CreateWorkspacePoolFromCWD(%q) = nil, want non-nil WorkspacePool", env.dojoDir)
	}

	if got.RepoPath() != repoPath {
		t.Errorf("got.RepoPath() = %q, want %q", got.RepoPath(), repoPath)
	}
	if got.DojoDirPath() != env.dojoDir {
		t.Errorf("got.DojoDirPath() = %q, want %q", got.DojoDirPath(), env.dojoDir)
	}

	wantWorkspaces := []Workspace{{
		Name:    "default",
		AbsPath: filepath.Join(env.dojoDir, "projects/my-repo", "default"),
		ID:      -1,
	}}
	gotWorkspaces, err := got.Workspaces()
	if err != nil {
		t.Errorf("got.Workspaces() unexpected err = %v", err)
	} else if !slices.Equal(gotWorkspaces, wantWorkspaces) {
		t.Errorf("got.Workspaces() = %+v, want %+v", gotWorkspaces, wantWorkspaces)
	}
}

func TestCreateWorkspacePoolFromCWD_NotAJJRepo(t *testing.T) {
	env := setupTestEnv(t)
	nonRepoDir := env.createDir("not-a-repo")
	env.chdir(nonRepoDir)

	got, err := CreateWorkspacePoolFromCWD(env.dojoDir)
	if !errors.Is(err, NotAJJRepo) {
		t.Errorf("CreateWorkspacePoolFromCWD(%q) err = %v, want %v", env.dojoDir, err, NotAJJRepo)
	}
	if got != nil {
		t.Errorf("CreateWorkspacePoolFromCWD(%q) = %+v, want nil", env.dojoDir, got)
	}
}

func TestResolveDojoWorkspacePoolFromCWD(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	if _, err := CreateWorkspacePoolFromCWD(env.dojoDir); err != nil {
		t.Fatalf("CreateWorkspacePoolFromCWD(%q) failed: %v", env.dojoDir, err)
	}

	got, err := ResolveDojoWorkspacePoolFromCWD(env.dojoDir)
	if err != nil {
		t.Fatalf("ResolveDojoWorkspacePoolFromCWD(%q) unexpected err = %v", env.dojoDir, err)
	}

	if got.RepoPath() != repoPath {
		t.Errorf("got.RepoPath() = %q, want %q", got.RepoPath(), repoPath)
	}
	if got.DojoDirPath() != env.dojoDir {
		t.Errorf("got.DojoDirPath() = %q, want %q", got.DojoDirPath(), env.dojoDir)
	}

	wantWorkspaces := []Workspace{{
		Name:    "default",
		AbsPath: filepath.Join(env.dojoDir, "projects/my-repo", "default"),
		ID:      -1,
	}}
	gotWorkspaces, err := got.Workspaces()
	if err != nil {
		t.Errorf("got.Workspaces() unexpected err = %v", err)
	} else if !slices.Equal(gotWorkspaces, wantWorkspaces) {
		t.Errorf("got.Workspaces() = %+v, want %+v", gotWorkspaces, wantWorkspaces)
	}
}

func TestResolveDojoWorkspacePoolFromCWD_NotInitialized(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, env *testEnv, repoPath string)
	}{
		{
			name:  "no pool exists",
			setup: func(t *testing.T, env *testEnv, repoPath string) {},
		},
		{
			name: "missing default symlink",
			setup: func(t *testing.T, env *testEnv, repoPath string) {
				poolDir := filepath.Join(env.dojoDir, "projects/my-repo")
				if err := os.MkdirAll(poolDir, 0755); err != nil {
					t.Fatalf("os.MkdirAll(%q) failed: %v", poolDir, err)
				}
			},
		},
		{
			name: "missing lockfile",
			setup: func(t *testing.T, env *testEnv, repoPath string) {
				created, err := CreateWorkspacePoolFromCWD(env.dojoDir)
				if err != nil {
					t.Fatalf("CreateWorkspacePoolFromCWD(%q) failed: %v", env.dojoDir, err)
				}
				lockfilePath := filepath.Join(created.WorkspacePoolPath(), ".lock")
				if err := os.Remove(lockfilePath); err != nil {
					t.Fatalf("os.Remove(%q) failed: %v", lockfilePath, err)
				}
			},
		},
		{
			name: "non-jj workspace dir in pool",
			setup: func(t *testing.T, env *testEnv, repoPath string) {
				created, err := CreateWorkspacePoolFromCWD(env.dojoDir)
				if err != nil {
					t.Fatalf("CreateWorkspacePoolFromCWD(%q) failed: %v", env.dojoDir, err)
				}
				env.addJJWorkspace(repoPath, filepath.Join(created.WorkspacePoolPath(), "dojo-1"))
				nonJJDir := filepath.Join(created.WorkspacePoolPath(), "dojo-2")
				if err := os.MkdirAll(nonJJDir, 0755); err != nil {
					t.Fatalf("os.MkdirAll(%q) failed: %v", nonJJDir, err)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := setupTestEnv(t)
			repoPath := env.createJJRepo("projects/my-repo")
			env.chdir(repoPath)

			tc.setup(t, env, repoPath)

			got, err := ResolveDojoWorkspacePoolFromCWD(env.dojoDir)
			if !errors.Is(err, NotInitialized) {
				t.Errorf("ResolveDojoWorkspacePoolFromCWD(%q) err = %v, want %v", env.dojoDir, err, NotInitialized)
			}
			if got != nil {
				t.Errorf("ResolveDojoWorkspacePoolFromCWD(%q) = %+v, want nil", env.dojoDir, got)
			}
		})
	}
}

func TestWorkspacePool_CreateNewWorkspace(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	wp, err := CreateWorkspacePoolFromCWD(env.dojoDir)
	if err != nil {
		t.Fatalf("CreateWorkspacePoolFromCWD(%q) failed: %v", env.dojoDir, err)
	}

	got, err := wp.CreateNewWorkspace(context.Background())
	if err != nil {
		t.Fatalf("wp.CreateNewWorkspace(ctx) unexpected err = %v", err)
	}

	want := Workspace{
		Name:    "dojo-1",
		AbsPath: filepath.Join(wp.WorkspacePoolPath(), "dojo-1"),
		ID:      1,
	}
	if got != want {
		t.Errorf("wp.CreateNewWorkspace(ctx) = %+v, want %+v", got, want)
	}

	wantWorkspaces := []Workspace{
		{Name: "default", AbsPath: filepath.Join(wp.WorkspacePoolPath(), "default"), ID: -1},
		want,
	}
	gotWorkspaces, err := wp.Workspaces()
	if err != nil {
		t.Errorf("wp.Workspaces() unexpected err = %v", err)
	} else if !slices.Equal(gotWorkspaces, wantWorkspaces) {
		t.Errorf("wp.Workspaces() = %+v, want %+v", gotWorkspaces, wantWorkspaces)
	}

	if gotRoot := env.runJJ(got.AbsPath, "workspace", "root"); gotRoot != got.AbsPath {
		t.Errorf("jj workspace root in %q = %q, want %q", got.AbsPath, gotRoot, got.AbsPath)
	}

	if _, err := ResolveDojoWorkspacePoolFromCWD(env.dojoDir); err != nil {
		t.Errorf("ResolveDojoWorkspacePoolFromCWD(%q) after CreateNewWorkspace unexpected err = %v", env.dojoDir, err)
	}
}

func TestWorkspacePool_CreateNewWorkspace_SequentialAndGap(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	wp, err := CreateWorkspacePoolFromCWD(env.dojoDir)
	if err != nil {
		t.Fatalf("CreateWorkspacePoolFromCWD(%q) failed: %v", env.dojoDir, err)
	}

	for wantID := 1; wantID <= 2; wantID++ {
		got, err := wp.CreateNewWorkspace(context.Background())
		if err != nil {
			t.Fatalf("wp.CreateNewWorkspace(ctx) call %d unexpected err = %v", wantID, err)
		}
		wantName := fmt.Sprintf("dojo-%d", wantID)
		want := Workspace{
			Name:    wantName,
			AbsPath: filepath.Join(wp.WorkspacePoolPath(), wantName),
			ID:      wantID,
		}
		if got != want {
			t.Errorf("wp.CreateNewWorkspace(ctx) call %d = %+v, want %+v", wantID, got, want)
		}
	}

	// Introduce a gap by adding dojo-5 directly; next workspace should be dojo-6.
	env.addJJWorkspace(repoPath, filepath.Join(wp.WorkspacePoolPath(), "dojo-5"))

	got, err := wp.CreateNewWorkspace(context.Background())
	if err != nil {
		t.Fatalf("wp.CreateNewWorkspace(ctx) after gap unexpected err = %v", err)
	}
	want := Workspace{
		Name:    "dojo-6",
		AbsPath: filepath.Join(wp.WorkspacePoolPath(), "dojo-6"),
		ID:      6,
	}
	if got != want {
		t.Errorf("wp.CreateNewWorkspace(ctx) after gap = %+v, want %+v", got, want)
	}
}

func TestWorkspacePool_CreateNewWorkspace_StaleHandleRequeries(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	wp1, err := CreateWorkspacePoolFromCWD(env.dojoDir)
	if err != nil {
		t.Fatalf("CreateWorkspacePoolFromCWD(%q) failed: %v", env.dojoDir, err)
	}
	wp2, err := ResolveDojoWorkspacePoolFromCWD(env.dojoDir)
	if err != nil {
		t.Fatalf("ResolveDojoWorkspacePoolFromCWD(%q) failed: %v", env.dojoDir, err)
	}

	if _, err := wp1.CreateNewWorkspace(context.Background()); err != nil {
		t.Fatalf("wp1.CreateNewWorkspace(ctx) failed: %v", err)
	}

	got, err := wp2.CreateNewWorkspace(context.Background())
	if err != nil {
		t.Fatalf("wp2.CreateNewWorkspace(ctx) unexpected err = %v", err)
	}

	want := Workspace{
		Name:    "dojo-2",
		AbsPath: filepath.Join(wp2.WorkspacePoolPath(), "dojo-2"),
		ID:      2,
	}
	if got != want {
		t.Errorf("wp2.CreateNewWorkspace(ctx) = %+v, want %+v", got, want)
	}

	wantWorkspaces := []Workspace{
		{Name: "default", AbsPath: filepath.Join(wp2.WorkspacePoolPath(), "default"), ID: -1},
		{Name: "dojo-1", AbsPath: filepath.Join(wp2.WorkspacePoolPath(), "dojo-1"), ID: 1},
		want,
	}
	gotWorkspaces, err := wp2.Workspaces()
	if err != nil {
		t.Errorf("wp2.Workspaces() unexpected err = %v", err)
	} else if !slices.Equal(gotWorkspaces, wantWorkspaces) {
		t.Errorf("wp2.Workspaces() = %+v, want %+v", gotWorkspaces, wantWorkspaces)
	}
}

func TestWorkspacePool_CreateNewWorkspace_Concurrent(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	basePool, err := CreateWorkspacePoolFromCWD(env.dojoDir)
	if err != nil {
		t.Fatalf("CreateWorkspacePoolFromCWD(%q) failed: %v", env.dojoDir, err)
	}

	const numWorkers = 3
	pools := make([]*WorkspacePool, numWorkers)
	for i := range numWorkers {
		wp, err := ResolveDojoWorkspacePoolFromCWD(env.dojoDir)
		if err != nil {
			t.Fatalf("ResolveDojoWorkspacePoolFromCWD(%q) worker %d failed: %v", env.dojoDir, i, err)
		}
		pools[i] = wp
	}

	results := make([]Workspace, numWorkers)
	errs := make([]error, numWorkers)

	var wg sync.WaitGroup
	wg.Add(numWorkers)
	for i := range numWorkers {
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = pools[idx].CreateNewWorkspace(context.Background())
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("worker %d CreateNewWorkspace(ctx) unexpected err = %v", i, err)
		}
	}

	slices.SortFunc(results, func(a, b Workspace) int {
		return a.ID - b.ID
	})

	want := make([]Workspace, numWorkers)
	for i := range numWorkers {
		id := i + 1
		name := fmt.Sprintf("dojo-%d", id)
		want[i] = Workspace{
			Name:    name,
			AbsPath: filepath.Join(basePool.WorkspacePoolPath(), name),
			ID:      id,
		}
	}
	if !slices.Equal(results, want) {
		t.Errorf("concurrent CreateNewWorkspace results = %+v, want %+v", results, want)
	}
}

func TestWorkspacePool_CreateNewWorkspace_LockTimeout(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	wp, err := CreateWorkspacePoolFromCWD(env.dojoDir)
	if err != nil {
		t.Fatalf("CreateWorkspacePoolFromCWD(%q) failed: %v", env.dojoDir, err)
	}

	lock := flock.New(wp.getLockFilePath())
	if err := lock.Lock(); err != nil {
		t.Fatalf("lock.Lock() failed: %v", err)
	}
	defer lock.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	got, err := wp.CreateNewWorkspace(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("wp.CreateNewWorkspace(ctx) err = %v, want %v", err, context.DeadlineExceeded)
	}
	if got != (Workspace{}) {
		t.Errorf("wp.CreateNewWorkspace(ctx) = %+v, want zero Workspace", got)
	}

	wantWorkspaces := []Workspace{
		{Name: "default", AbsPath: filepath.Join(wp.WorkspacePoolPath(), "default"), ID: -1},
	}
	gotWorkspaces, err := wp.Workspaces()
	if err != nil {
		t.Errorf("wp.Workspaces() unexpected err = %v", err)
	} else if !slices.Equal(gotWorkspaces, wantWorkspaces) {
		t.Errorf("wp.Workspaces() = %+v, want %+v", gotWorkspaces, wantWorkspaces)
	}
}

func TestWorkspacePool_CreateNewWorkspace_WaitsForLockRelease(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	wp, err := CreateWorkspacePoolFromCWD(env.dojoDir)
	if err != nil {
		t.Fatalf("CreateWorkspacePoolFromCWD(%q) failed: %v", env.dojoDir, err)
	}

	lock := flock.New(wp.getLockFilePath())
	if err := lock.Lock(); err != nil {
		t.Fatalf("lock.Lock() failed: %v", err)
	}

	unlocked := make(chan struct{})
	go func() {
		defer close(unlocked)
		time.Sleep(100 * time.Millisecond)
		_ = lock.Unlock()
	}()
	t.Cleanup(func() {
		<-unlocked
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	got, err := wp.CreateNewWorkspace(ctx)
	if err != nil {
		t.Fatalf("wp.CreateNewWorkspace(ctx) unexpected err = %v", err)
	}

	want := Workspace{
		Name:    "dojo-1",
		AbsPath: filepath.Join(wp.WorkspacePoolPath(), "dojo-1"),
		ID:      1,
	}
	if got != want {
		t.Errorf("wp.CreateNewWorkspace(ctx) = %+v, want %+v", got, want)
	}
}

func TestWorkspacePool_DeleteWorkspace(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	wp, err := CreateWorkspacePoolFromCWD(env.dojoDir)
	if err != nil {
		t.Fatalf("CreateWorkspacePoolFromCWD(%q) failed: %v", env.dojoDir, err)
	}

	ws1, err := wp.CreateNewWorkspace(context.Background())
	if err != nil {
		t.Fatalf("first CreateNewWorkspace(ctx) failed: %v", err)
	}
	ws2, err := wp.CreateNewWorkspace(context.Background())
	if err != nil {
		t.Fatalf("second CreateNewWorkspace(ctx) failed: %v", err)
	}

	if err := wp.DeleteWorkspace(context.Background(), ws1.Name); err != nil {
		t.Fatalf("wp.DeleteWorkspace(ctx, %q) unexpected err = %v", ws1.Name, err)
	}

	wantWorkspaces := []Workspace{
		{Name: "default", AbsPath: filepath.Join(wp.WorkspacePoolPath(), "default"), ID: -1},
		ws2,
	}
	gotWorkspaces, err := wp.Workspaces()
	if err != nil {
		t.Errorf("wp.Workspaces() unexpected err = %v", err)
	} else if !slices.Equal(gotWorkspaces, wantWorkspaces) {
		t.Errorf("wp.Workspaces() = %+v, want %+v", gotWorkspaces, wantWorkspaces)
	}

	if _, err := os.Stat(ws1.AbsPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("os.Stat(%q) err = %v, want %v", ws1.AbsPath, err, os.ErrNotExist)
	}

	jjWorkspaces := env.runJJ(repoPath, "workspace", "list")
	if strings.Contains(jjWorkspaces, ws1.Name+":") {
		t.Errorf("jj workspace list still contains %q:\n%s", ws1.Name, jjWorkspaces)
	}

	resolved, err := ResolveDojoWorkspacePoolFromCWD(env.dojoDir)
	if err != nil {
		t.Fatalf("ResolveDojoWorkspacePoolFromCWD(%q) after DeleteWorkspace unexpected err = %v", env.dojoDir, err)
	}
	gotResolvedWorkspaces, err := resolved.Workspaces()
	if err != nil {
		t.Errorf("resolved.Workspaces() unexpected err = %v", err)
	} else if !slices.Equal(gotResolvedWorkspaces, wantWorkspaces) {
		t.Errorf("resolved.Workspaces() = %+v, want %+v", gotResolvedWorkspaces, wantWorkspaces)
	}
}

func TestWorkspacePool_DeleteWorkspace_Errors(t *testing.T) {
	tests := []struct {
		name          string
		workspaceName string
		wantErr       error
	}{
		{
			name:          "default workspace",
			workspaceName: "default",
			wantErr:       ErrCannotDeleteDefaultWorkspace,
		},
		{
			name:          "nonexistent workspace",
			workspaceName: "dojo-99",
			wantErr:       ErrWorkspaceNotFound,
		},
		{
			name:          "empty workspace name",
			workspaceName: "",
			wantErr:       ErrWorkspaceNotFound,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := setupTestEnv(t)
			repoPath := env.createJJRepo("projects/my-repo")
			env.chdir(repoPath)

			wp, err := CreateWorkspacePoolFromCWD(env.dojoDir)
			if err != nil {
				t.Fatalf("CreateWorkspacePoolFromCWD(%q) failed: %v", env.dojoDir, err)
			}

			err = wp.DeleteWorkspace(context.Background(), tc.workspaceName)
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("wp.DeleteWorkspace(ctx, %q) err = %v, want %v", tc.workspaceName, err, tc.wantErr)
			}

			wantWorkspaces := []Workspace{
				{Name: "default", AbsPath: filepath.Join(wp.WorkspacePoolPath(), "default"), ID: -1},
			}
			gotWorkspaces, err := wp.Workspaces()
			if err != nil {
				t.Errorf("wp.Workspaces() unexpected err = %v", err)
			} else if !slices.Equal(gotWorkspaces, wantWorkspaces) {
				t.Errorf("wp.Workspaces() = %+v, want %+v", gotWorkspaces, wantWorkspaces)
			}
		})
	}
}

func TestWorkspacePool_DeleteWorkspace_StaleHandleRequeries(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	wp1, err := CreateWorkspacePoolFromCWD(env.dojoDir)
	if err != nil {
		t.Fatalf("CreateWorkspacePoolFromCWD(%q) failed: %v", env.dojoDir, err)
	}
	wp2, err := ResolveDojoWorkspacePoolFromCWD(env.dojoDir)
	if err != nil {
		t.Fatalf("ResolveDojoWorkspacePoolFromCWD(%q) failed: %v", env.dojoDir, err)
	}

	ws, err := wp1.CreateNewWorkspace(context.Background())
	if err != nil {
		t.Fatalf("wp1.CreateNewWorkspace(ctx) failed: %v", err)
	}

	if err := wp2.DeleteWorkspace(context.Background(), ws.Name); err != nil {
		t.Fatalf("wp2.DeleteWorkspace(ctx, %q) unexpected err = %v", ws.Name, err)
	}

	wantWorkspaces := []Workspace{
		{Name: "default", AbsPath: filepath.Join(wp2.WorkspacePoolPath(), "default"), ID: -1},
	}
	gotWorkspaces, err := wp2.Workspaces()
	if err != nil {
		t.Errorf("wp2.Workspaces() unexpected err = %v", err)
	} else if !slices.Equal(gotWorkspaces, wantWorkspaces) {
		t.Errorf("wp2.Workspaces() = %+v, want %+v", gotWorkspaces, wantWorkspaces)
	}
}

func TestWorkspacePool_DeleteWorkspace_LockTimeout(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	wp, err := CreateWorkspacePoolFromCWD(env.dojoDir)
	if err != nil {
		t.Fatalf("CreateWorkspacePoolFromCWD(%q) failed: %v", env.dojoDir, err)
	}
	ws, err := wp.CreateNewWorkspace(context.Background())
	if err != nil {
		t.Fatalf("wp.CreateNewWorkspace(ctx) failed: %v", err)
	}

	lock := flock.New(wp.getLockFilePath())
	if err := lock.Lock(); err != nil {
		t.Fatalf("lock.Lock() failed: %v", err)
	}
	defer lock.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	err = wp.DeleteWorkspace(ctx, ws.Name)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("wp.DeleteWorkspace(ctx, %q) err = %v, want %v", ws.Name, err, context.DeadlineExceeded)
	}

	if _, err := os.Stat(ws.AbsPath); err != nil {
		t.Errorf("os.Stat(%q) after failed delete unexpected err = %v", ws.AbsPath, err)
	}
}

func TestWorkspacePool_DeleteWorkspace_WaitsForLockRelease(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	wp, err := CreateWorkspacePoolFromCWD(env.dojoDir)
	if err != nil {
		t.Fatalf("CreateWorkspacePoolFromCWD(%q) failed: %v", env.dojoDir, err)
	}
	ws, err := wp.CreateNewWorkspace(context.Background())
	if err != nil {
		t.Fatalf("wp.CreateNewWorkspace(ctx) failed: %v", err)
	}

	lock := flock.New(wp.getLockFilePath())
	if err := lock.Lock(); err != nil {
		t.Fatalf("lock.Lock() failed: %v", err)
	}

	unlocked := make(chan struct{})
	go func() {
		defer close(unlocked)
		time.Sleep(100 * time.Millisecond)
		_ = lock.Unlock()
	}()
	t.Cleanup(func() {
		<-unlocked
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := wp.DeleteWorkspace(ctx, ws.Name); err != nil {
		t.Fatalf("wp.DeleteWorkspace(ctx, %q) unexpected err = %v", ws.Name, err)
	}

	if _, err := os.Stat(ws.AbsPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("os.Stat(%q) err = %v, want %v", ws.AbsPath, err, os.ErrNotExist)
	}
}

func TestWorkspacePool_DeleteWorkspace_InUse(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	wp, err := CreateWorkspacePoolFromCWD(env.dojoDir)
	if err != nil {
		t.Fatalf("CreateWorkspacePoolFromCWD(%q) failed: %v", env.dojoDir, err)
	}
	ws, err := wp.CreateNewWorkspace(context.Background())
	if err != nil {
		t.Fatalf("wp.CreateNewWorkspace(ctx) failed: %v", err)
	}

	cmd := exec.Command("sleep", "30")
	cmd.Dir = ws.AbsPath
	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start sleep process: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	err = wp.DeleteWorkspace(context.Background(), ws.Name)
	if !errors.Is(err, ErrWorkspaceInUse) {
		t.Errorf("wp.DeleteWorkspace(ctx, %q) err = %v, want %v", ws.Name, err, ErrWorkspaceInUse)
	}

	if _, err := os.Stat(ws.AbsPath); err != nil {
		t.Errorf("os.Stat(%q) after rejected delete unexpected err = %v", ws.AbsPath, err)
	}

	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("failed to kill sleep process: %v", err)
	}
	_ = cmd.Wait()

	if err := wp.DeleteWorkspace(context.Background(), ws.Name); err != nil {
		t.Errorf("wp.DeleteWorkspace(ctx, %q) after process exit unexpected err = %v", ws.Name, err)
	}
}
