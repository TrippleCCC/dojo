package pool

import (
	"dojo/util"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
)

var (
	NotAJJRepo                        = errors.New("given path is not a valid jj repo")
	NotInitialized                    = errors.New("dojo pool has not be initalized for given jj repo")
	InitilaisedInDojoManagedWorkspace = errors.New("attempted to init dojo in a dojo managed workspace")
	DojoWorkspacePoolAlreadyExists    = errors.New("dojo workspace pool already exists")
)

// Pattern for dojo workspace dirs
var dojoPoolSubdirRegex = regexp.MustCompile(`^dojo-\d+$`)

// Represents a dojo workspace pool
type WorkspacePool struct {
	dojoDir    string   // dojo base directory that manages this pool
	path       string   // path inside dojo directory to this pool
	repoPath   string   // path to main/original jj repo that is being managed
	workspaces []string //  workspace ids within "${dojoDir}/${path}"
}

// Returns path to original repo
func (wp *WorkspacePool) RepoPath() string {
	return wp.repoPath
}

// Returns path to dojo dir
func (wp *WorkspacePool) DojoDirPath() string {
	return wp.dojoDir
}

// Returns path to dojo dir
func (wp *WorkspacePool) WorkspacePoolPath() string {
	return filepath.Join(wp.dojoDir, wp.path)
}

type Workspace struct {
	Name    string
	AbsPath string
}

// Returns workspace names and paths
func (wp *WorkspacePool) Workspaces() []Workspace {
	var workspaces []Workspace
	for _, workspace := range wp.workspaces {
		workspaces = append(workspaces, Workspace{Name: workspace, AbsPath: filepath.Join(wp.dojoDir, wp.path, workspace)})
	}
	return workspaces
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
	lockFile, err := os.Create(filepath.Join(dojoPoolPath, ".lock"))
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
	workspaces, err := getWorkspaceNames(dojoPoolPath)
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
		workspaces, err := getWorkspaceNames(filepath.Dir(repoAbsPath))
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
	workspaces, err := getWorkspaceNames(expectedDojoPoolDir)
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

func getWorkspaceNames(dojoRepoPath string) ([]string, error) {
	subdirectories, err := util.GetDirectSubdirectories(dojoRepoPath, true)
	if err != nil {
		return nil, err
	}

	dojoPoolSubdirectories := util.Filter(slices.Values(subdirectories), func(subdir string) bool {
		return dojoPoolSubdirRegex.MatchString(subdir) || subdir == "default"
	})
	return slices.Collect(dojoPoolSubdirectories), nil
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
			fullRepoPath := filepath.Join(wp.WorkspacePoolPath(), workspace)
			rootCmd := exec.Command("jj", "root", "--no-pager")
			rootCmd.Dir = fullRepoPath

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
	_, err = os.Stat(filepath.Join(wp.dojoDir, wp.path, ".lock"))
	if err != nil {
		return NotInitialized
	}

	return nil
}
