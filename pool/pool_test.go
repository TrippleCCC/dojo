package pool

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	wantWorkspaces := []Workspace{{Name: "default", AbsPath: wantDefaultPath}}
	if gotWorkspaces := got.Workspaces(); !slices.Equal(gotWorkspaces, wantWorkspaces) {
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
	}}
	if gotWorkspaces := got.Workspaces(); !slices.Equal(gotWorkspaces, wantWorkspaces) {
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
	}}
	if gotWorkspaces := got.Workspaces(); !slices.Equal(gotWorkspaces, wantWorkspaces) {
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
