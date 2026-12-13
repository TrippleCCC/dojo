package pool

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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

func TestCreateWorkspacePoolFromCWDSucceeds(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	wp, err := CreateWorkspacePoolFromCWD(env.dojoDir)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if wp.RepoPath() != repoPath {
		t.Errorf("RepoPath() = %q, want %q", wp.RepoPath(), repoPath)
	}
	if wp.DojoDirPath() != env.dojoDir {
		t.Errorf("DojoDirPath() = %q, want %q", wp.DojoDirPath(), env.dojoDir)
	}

	expectedDefaultPath := filepath.Join(env.dojoDir, "projects/my-repo", "default")
	workspaces := wp.Workspaces()
	if len(workspaces) != 1 {
		t.Fatalf("expected 1 workspace, got %d: %+v", len(workspaces), workspaces)
	}
	if workspaces[0].Name != "default" {
		t.Errorf("workspace name = %q, want %q", workspaces[0].Name, "default")
	}
	if workspaces[0].AbsPath != expectedDefaultPath {
		t.Errorf("workspace AbsPath = %q, want %q", workspaces[0].AbsPath, expectedDefaultPath)
	}

	linkTarget, err := os.Readlink(expectedDefaultPath)
	if err != nil {
		t.Fatalf("expected default symlink at %q: %v", expectedDefaultPath, err)
	}
	if linkTarget != repoPath {
		t.Errorf("default symlink target = %q, want %q", linkTarget, repoPath)
	}
}

func TestCreateWorkspacePoolFromCWDSuccedsWhenWorkspacePoolAlreadyExists(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	if _, err := CreateWorkspacePoolFromCWD(env.dojoDir); err != nil {
		t.Fatalf("initial CreateWorkspacePoolFromCWD failed: %v", err)
	}

	wp, err := CreateWorkspacePoolFromCWD(env.dojoDir)
	if !errors.Is(err, DojoWorkspacePoolAlreadyExists) {
		t.Fatalf("expected error %v, got %v", DojoWorkspacePoolAlreadyExists, err)
	}
	if wp == nil {
		t.Fatalf("expected non-nil WorkspacePool when pool already exists")
	}

	if wp.RepoPath() != repoPath {
		t.Errorf("RepoPath() = %q, want %q", wp.RepoPath(), repoPath)
	}
	if wp.DojoDirPath() != env.dojoDir {
		t.Errorf("DojoDirPath() = %q, want %q", wp.DojoDirPath(), env.dojoDir)
	}

	expectedDefaultPath := filepath.Join(env.dojoDir, "projects/my-repo", "default")
	workspaces := wp.Workspaces()
	if len(workspaces) != 1 {
		t.Fatalf("expected 1 workspace, got %d: %+v", len(workspaces), workspaces)
	}
	if workspaces[0].Name != "default" || workspaces[0].AbsPath != expectedDefaultPath {
		t.Errorf("workspace = %+v, want Name=%q AbsPath=%q", workspaces[0], "default", expectedDefaultPath)
	}
}

func TestCreateWorkspacePoolFromCWDFailsWhenCWDIsNotAJJRepo(t *testing.T) {
	env := setupTestEnv(t)
	nonRepoDir := env.createDir("not-a-repo")
	env.chdir(nonRepoDir)

	wp, err := CreateWorkspacePoolFromCWD(env.dojoDir)
	if !errors.Is(err, NotAJJRepo) {
		t.Fatalf("expected error %v, got %v", NotAJJRepo, err)
	}
	if wp != nil {
		t.Errorf("expected nil WorkspacePool, got %+v", wp)
	}
}

func TestResolveDojoWorkspacePoolFromCWDSucceeds(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	if _, err := CreateWorkspacePoolFromCWD(env.dojoDir); err != nil {
		t.Fatalf("CreateWorkspacePoolFromCWD failed: %v", err)
	}

	wp, err := ResolveDojoWorkspacePoolFromCWD(env.dojoDir)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if wp.RepoPath() != repoPath {
		t.Errorf("RepoPath() = %q, want %q", wp.RepoPath(), repoPath)
	}
	if wp.DojoDirPath() != env.dojoDir {
		t.Errorf("DojoDirPath() = %q, want %q", wp.DojoDirPath(), env.dojoDir)
	}

	expectedDefaultPath := filepath.Join(env.dojoDir, "projects/my-repo", "default")
	workspaces := wp.Workspaces()
	if len(workspaces) != 1 {
		t.Fatalf("expected 1 workspace, got %d: %+v", len(workspaces), workspaces)
	}
	if workspaces[0].Name != "default" || workspaces[0].AbsPath != expectedDefaultPath {
		t.Errorf("workspace = %+v, want Name=%q AbsPath=%q", workspaces[0], "default", expectedDefaultPath)
	}
}

func TestResolveDojoWorkspacePoolFromCWDFailsWhenNoPoolExists(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	wp, err := ResolveDojoWorkspacePoolFromCWD(env.dojoDir)
	if !errors.Is(err, NotInitialized) {
		t.Fatalf("expected error %v, got %v", NotInitialized, err)
	}
	if wp != nil {
		t.Errorf("expected nil WorkspacePool, got %+v", wp)
	}
}

func TestResolveDojoWorkspacePoolFromCWDFailsWhenPoolDirDoesntHaveDefaultSymlink(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	poolDir := filepath.Join(env.dojoDir, "projects/my-repo")
	if err := os.MkdirAll(poolDir, 0755); err != nil {
		t.Fatalf("failed to create pool dir %q: %v", poolDir, err)
	}

	wp, err := ResolveDojoWorkspacePoolFromCWD(env.dojoDir)
	if !errors.Is(err, NotInitialized) {
		t.Fatalf("expected error %v, got %v", NotInitialized, err)
	}
	if wp != nil {
		t.Errorf("expected nil WorkspacePool, got %+v", wp)
	}
}

func TestResolveDojoWorkspacePoolFromCWDFailsWhenPoolDirDoesntHaveLockfile(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	createdPool, err := CreateWorkspacePoolFromCWD(env.dojoDir)
	if err != nil {
		t.Fatalf("CreateWorkspacePoolFromCWD failed: %v", err)
	}

	lockfilePath := filepath.Join(createdPool.WorkspacePoolPath(), ".lock")
	if err := os.Remove(lockfilePath); err != nil {
		t.Fatalf("failed to remove lockfile %q: %v", lockfilePath, err)
	}

	wp, err := ResolveDojoWorkspacePoolFromCWD(env.dojoDir)
	if !errors.Is(err, NotInitialized) {
		t.Fatalf("expected error %v, got %v", NotInitialized, err)
	}
	if wp != nil {
		t.Errorf("expected nil WorkspacePool, got %+v", wp)
	}
}

func TestResolveDojoWorkspacePoolFromCWDFailsWhenSomePoolReposAreNotJJRepos(t *testing.T) {
	env := setupTestEnv(t)
	repoPath := env.createJJRepo("projects/my-repo")
	env.chdir(repoPath)

	createdPool, err := CreateWorkspacePoolFromCWD(env.dojoDir)
	if err != nil {
		t.Fatalf("CreateWorkspacePoolFromCWD failed: %v", err)
	}

	env.addJJWorkspace(repoPath, filepath.Join(createdPool.WorkspacePoolPath(), "dojo-1"))

	nonJJWorkspaceDir := filepath.Join(createdPool.WorkspacePoolPath(), "dojo-2")
	if err := os.MkdirAll(nonJJWorkspaceDir, 0755); err != nil {
		t.Fatalf("failed to create non-jj workspace dir %q: %v", nonJJWorkspaceDir, err)
	}

	wp, err := ResolveDojoWorkspacePoolFromCWD(env.dojoDir)
	if !errors.Is(err, NotInitialized) {
		t.Fatalf("expected error %v, got %v", NotInitialized, err)
	}
	if wp != nil {
		t.Errorf("expected nil WorkspacePool, got %+v", wp)
	}
}
