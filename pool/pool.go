package pool

import (
	"context"
	"dojo/util"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/flock"
)

var (
	NotAJJRepo                        = errors.New("given path is not a valid jj repo")
	NotInitialized                    = errors.New("dojo pool has not be initalized for given jj repo")
	InitilaisedInDojoManagedWorkspace = errors.New("attempted to init dojo in a dojo managed workspace")
	DojoWorkspacePoolAlreadyExists    = errors.New("dojo workspace pool already exists")
	// ErrCannotDeleteDefaultWorkspace is returned when attempting to delete the default workspace.
	ErrCannotDeleteDefaultWorkspace = errors.New("cannot delete default workspace")
	// ErrWorkspaceNotFound is returned when the requested workspace does not exist in the pool.
	ErrWorkspaceNotFound = errors.New("workspace not found in pool")
)

// Pattern for dojo workspace dirs
var dojoPoolSubdirRegex = regexp.MustCompile(`^dojo-(\d+)$`)

const LOCK_FILE_FILE_NAME = ".lock"

// Represents a dojo workspace pool
type WorkspacePool struct {
	dojoDir    string      // dojo base directory that manages this pool
	path       string      // path inside dojo directory to this pool
	repoPath   string      // path to main/original jj repo that is being managed
	workspaces []Workspace //  workspace ids within "${dojoDir}/${path}"
}

// Returns path to original repo
func (wp *WorkspacePool) RepoPath() string {
	return wp.repoPath
}

// Returns path to dojo dir
func (wp *WorkspacePool) DojoDirPath() string {
	return wp.dojoDir
}

// Returns path to direcotry containing pooled jj workspaces
func (wp *WorkspacePool) WorkspacePoolPath() string {
	return filepath.Join(wp.dojoDir, wp.path)
}

// Metadata for a workspace
type Workspace struct {
	Name    string
	AbsPath string
	ID      int // -1 for default workspaces
}

// Returns workspace names and paths
func (wp *WorkspacePool) Workspaces() []Workspace {
	return slices.Clone(wp.workspaces)
}

func (wp *WorkspacePool) getLockFilePath() string {
	return filepath.Join(wp.dojoDir, wp.path, LOCK_FILE_FILE_NAME)
}

func (wp *WorkspacePool) CreateNewWorkspace(ctx context.Context) (Workspace, error) {
	fileLock := flock.New(wp.getLockFilePath())
	locked, err := fileLock.TryLockContext(ctx, 500*time.Millisecond)
	if err != nil {
		return Workspace{}, fmt.Errorf("error getting a lock on the workspace pool: %w", err)
	}
	if !locked {
		return Workspace{}, errors.New("cant get lock on workspace pool")
	}
	defer fileLock.Unlock()

	// Its possible that the number of workspaces might have changed while attaining the lock
	// requery the workspaces

	mostRecentWorkspaces, err := getWorkspaces(wp.WorkspacePoolPath())
	if err != nil {
		return Workspace{}, fmt.Errorf("error getting workspace names")
	}
	wp.workspaces = mostRecentWorkspaces

	highestID := 0
	for _, workspace := range wp.workspaces {
		if workspace.Name == "default" {
			continue
		}

		if workspace.ID > highestID {
			highestID = workspace.ID
		}
	}

	newWorkspaceID := highestID + 1
	newWorkspaceName := fmt.Sprintf("dojo-%d", newWorkspaceID)
	newWorkspaceAbsPath := filepath.Join(wp.dojoDir, wp.path, newWorkspaceName)

	workspaceCmd := exec.Command("jj", "workspace", "add", "--name", newWorkspaceName, "-r", "root()", newWorkspaceAbsPath)
	err = workspaceCmd.Run()
	if err != nil {
		return Workspace{}, fmt.Errorf("error creating new jj workspace: %w", err)
	}

	newWorkspace := Workspace{
		Name:    newWorkspaceName,
		AbsPath: newWorkspaceAbsPath,
		ID:      newWorkspaceID,
	}

	workspaces, err := getWorkspaces(wp.WorkspacePoolPath())
	if err != nil {
		return Workspace{}, fmt.Errorf("error getting pool workspaces: %w", err)
	}

	wp.workspaces = workspaces
	return newWorkspace, nil
}

// DeleteWorkspace removes the named dojo-managed workspace from jj and deletes
// its directory from the pool. The default workspace cannot be deleted.
func (wp *WorkspacePool) DeleteWorkspace(ctx context.Context, workspaceName string) error {
	if workspaceName == "default" {
		return ErrCannotDeleteDefaultWorkspace
	}

	fileLock := flock.New(wp.getLockFilePath())
	locked, err := fileLock.TryLockContext(ctx, 500*time.Millisecond)
	if err != nil {
		return fmt.Errorf("error getting a lock on the workspace pool: %w", err)
	}
	if !locked {
		return errors.New("cant get lock on workspace pool")
	}
	defer fileLock.Unlock()

	mostRecentWorkspaces, err := getWorkspaces(wp.WorkspacePoolPath())
	if err != nil {
		return fmt.Errorf("error getting pool workspaces: %w", err)
	}
	wp.workspaces = mostRecentWorkspaces

	var target Workspace
	found := false
	for _, ws := range wp.workspaces {
		if ws.Name == workspaceName {
			target = ws
			found = true
			break
		}
	}
	if !found {
		return ErrWorkspaceNotFound
	}

	forgetCmd := exec.Command("jj", "workspace", "forget", "--no-pager", target.Name)
	if output, err := forgetCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("error forgetting jj workspace %q: %w: %s", target.Name, err, strings.TrimSpace(string(output)))
	}

	if err := os.RemoveAll(target.AbsPath); err != nil {
		return fmt.Errorf("error removing workspace directory %q: %w", target.AbsPath, err)
	}

	workspaces, err := getWorkspaces(wp.WorkspacePoolPath())
	if err != nil {
		return fmt.Errorf("error getting pool workspaces: %w", err)
	}
	wp.workspaces = workspaces
	return nil
}

// Attempts to resolve a workspace pool from the current working direcotry
func ResolveDojoWorkspacePoolFromCWD(dojoDirPath string) (*WorkspacePool, error) {
	absJJRepoPath, err := getRepositoryRoot()
	if err != nil {
		return nil, err
	}

	return resolveDojoWorkspacePool(absJJRepoPath, dojoDirPath)
}

// Attempts to create a workspace pool from the cwd jj repo
func CreateWorkspacePoolFromCWD(dojoDirPath string) (*WorkspacePool, error) {
	absJJRepoPath, err := getRepositoryRoot()
	if err != nil {
		return nil, err
	}

	return createDojoWorkspacePool(absJJRepoPath, dojoDirPath)
}

// Given a path to a repo and a dojo dir path, attempt to create a dojo managed
// workspace pool
//
// Its assumed that repoAbsPath is a valid jj repo.
//
// Errors out when repoAbsPath is path to a dojo managd path
func createDojoWorkspacePool(repoAbsPath, dojoDirPath string) (*WorkspacePool, error) {
	isDojoProvisionedRepo, err := util.IsSubpath(dojoDirPath, repoAbsPath)
	if err != nil {
		return nil, err
	}

	if isDojoProvisionedRepo {
		return nil, InitilaisedInDojoManagedWorkspace
	}

	// Try to resolve this workspace
	workspacePool, err := resolveDojoWorkspacePool(repoAbsPath, dojoDirPath)
	if err == nil {
		return workspacePool, DojoWorkspacePoolAlreadyExists
	}

	// ATP, we know for sure that there is no initalized workspace (or
	// at the very least it was initilaized incorrectly)
	homeRelativeRepoRootDirPath, err := util.GetPathRelativeToUserHome(repoAbsPath)
	if err != nil {
		return nil, fmt.Errorf("error checking repo path: %w", err)
	}
	dojoPoolPath := filepath.Join(dojoDirPath, homeRelativeRepoRootDirPath)

	// 1. Create pool path
	err = os.MkdirAll(dojoPoolPath, 0755)
	if err != nil {
		return nil, fmt.Errorf("error making dojo pool path: %w", err)
	}

	// 2. Create pool symlink to for default repo
	dojoPoolDefaultPath := filepath.Join(dojoPoolPath, "default")
	err = os.Symlink(repoAbsPath, dojoPoolDefaultPath)
	if err != nil {
		return nil, fmt.Errorf("error symlinking project to dojo pool directory: %v", err)
	}

	// 3. Create write lockfile
	lockFile, err := os.Create(filepath.Join(dojoPoolPath, LOCK_FILE_FILE_NAME))
	if err != nil {
		return nil, fmt.Errorf("error creating pool lockfile: %w", err)
	}
	lockFile.Close()

	workspacePool = &WorkspacePool{
		dojoDir:  dojoDirPath,
		path:     homeRelativeRepoRootDirPath,
		repoPath: repoAbsPath,
	}

	// TODO: perform some validation to confirm that all workspaces
	// are valid jj repos.
	workspaces, err := getWorkspaces(dojoPoolPath)
	if err != nil {
		return nil, err
	}

	workspacePool.workspaces = workspaces
	return workspacePool, nil
}

// Given a path to a repo and a dojo dir path, attempt to resolve the associated
// workspace pool.
//
// Its assumed that repoAbsPath is a valid jj repo.
//
// Note that repoAbsPath can be a path to any jj repo on the system, INCLUDING ones
// managed by dojo.
func resolveDojoWorkspacePool(repoAbsPath, dojoDirPath string) (*WorkspacePool, error) {
	// Check if repoAbsPath is managed by dojo
	isManagedByDojo, err := util.IsSubpath(dojoDirPath, repoAbsPath)
	if err != nil {
		return nil, err
	}

	if isManagedByDojo {
		dojoRelativePath, err := filepath.Rel(dojoDirPath, repoAbsPath)
		if err != nil {
			return nil, err
		}

		workspacePool := WorkspacePool{
			dojoDir:  dojoDirPath,
			path:     filepath.Dir(dojoRelativePath), // path to dojo pool repo
			repoPath: repoAbsPath,
		}
		workspaces, err := getWorkspaces(filepath.Dir(repoAbsPath))
		if err != nil {
			return nil, err
		}
		workspacePool.workspaces = workspaces

		err = workspacePool.validateDojoWorkspacePool()
		if err != nil {
			return nil, err
		}

		return &workspacePool, nil
	}

	// See if the dojo has been initialized for repo
	homeRelativeRepoPath, err := util.GetPathRelativeToUserHome(repoAbsPath)
	if err != nil {
		return nil, err
	}

	expectedDojoPoolDir := filepath.Join(dojoDirPath, homeRelativeRepoPath)
	dojoPoolDirExists, err := util.DirExists(expectedDojoPoolDir)
	if err != nil {
		return nil, err
	}

	if !dojoPoolDirExists {
		return nil, NotInitialized
	}

	workspacePool := WorkspacePool{
		dojoDir:  dojoDirPath,
		path:     homeRelativeRepoPath,
		repoPath: repoAbsPath,
	}
	workspaces, err := getWorkspaces(expectedDojoPoolDir)
	if err != nil {
		return nil, err
	}
	workspacePool.workspaces = workspaces

	err = workspacePool.validateDojoWorkspacePool()
	if err != nil {
		return nil, err
	}

	return &workspacePool, nil
}

// Detects the underlying Jujutsu repository environment.
//
// Returns jj workspace/repo root path (absolute path) if the
// cwd is a jj repo.
func getRepositoryRoot() (string, error) {
	workspaceCmd := exec.Command("jj", "workspace", "root", "--no-pager")
	repoRootDirBytes, err := workspaceCmd.CombinedOutput()
	if err != nil {
		// This means that the cwd is not a workspace
		return "", NotAJJRepo
	}

	return strings.TrimSpace(string(repoRootDirBytes)), nil
}

func getWorkspaces(dojoPoolPath string) ([]Workspace, error) {
	subdirectories, err := util.GetDirectSubdirectories(dojoPoolPath, true)
	if err != nil {
		return nil, err
	}

	var workspaces []Workspace
	for _, dir := range subdirectories {
		if dir == "default" {
			workspace := Workspace{
				Name:    "default",
				AbsPath: filepath.Join(dojoPoolPath, "default"),
				ID:      -1,
			}
			workspaces = append(workspaces, workspace)
			continue
		}

		matches := dojoPoolSubdirRegex.FindStringSubmatch(dir)
		if len(matches) <= 1 {
			continue
		}

		id, err := strconv.Atoi(matches[1])
		if err != nil {
			continue
		}

		workspace := Workspace{
			Name:    dir,
			AbsPath: filepath.Join(dojoPoolPath, dir),
			ID:      id,
		}
		workspaces = append(workspaces, workspace)
	}

	return workspaces, nil
}

// Performs validations to confirm that workspace in in a valid state
func (wp *WorkspacePool) validateDojoWorkspacePool() error {
	// Check that the default symlinked workspace exists
	target, err := os.Readlink(filepath.Join(wp.WorkspacePoolPath(), "default"))
	if err != nil || target != wp.repoPath {
		return NotInitialized
	}

	// ensure that all workspaces are valid dojo repos, we do this concurrently...
	var wg sync.WaitGroup
	isValidWorkspace := make([]bool, len(wp.workspaces))
	wg.Add(len(wp.workspaces))
	for i, workspace := range wp.workspaces {
		go func() {
			rootCmd := exec.Command("jj", "root", "--no-pager")
			rootCmd.Dir = workspace.AbsPath

			_, cmdErr := rootCmd.Output()
			isValidWorkspace[i] = cmdErr == nil

			wg.Done()
		}()
	}
	wg.Wait()

	for _, valid := range isValidWorkspace {
		if !valid {
			return NotInitialized
		}
	}

	// ensure lock file exists
	_, err = os.Stat(filepath.Join(wp.dojoDir, wp.path, LOCK_FILE_FILE_NAME))
	if err != nil {
		return NotInitialized
	}

	return nil
}
