// dojo is a command-line interface tool to create and manage a dynamic pool of
// Juutsu (jj) workspaces for a given repository
package main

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
	"text/tabwriter"
)

// This is the directory that all dojo managed workspaces are in
const DEFAULT_DOJO_MANAGEMENT_DIR_NAME = ".dojo/"

func main() {
	// Flag setup
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, "expected 'list' subcommand")
		os.Exit(1)
	}

	// Environment configed dojo directory and config
	envDojoDir := os.Getenv("DOJO_DIR")

	// We must confirm we are in a jj repo before continuing
	repoRootDir, err := getRepositoryRoot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error getting the repository root dir, ensure you are in a jj workspace: %v\n", err)
		os.Exit(1)
	}

	dojoDirectory := envDojoDir
	if dojoDirectory == "" {
		userHomePath, err := os.UserHomeDir()
		if err != nil {
			fmt.Fprintf(os.Stderr, "error getting the users home repository: %v\n", err)
			os.Exit(1)
		}
		dojoDirectory = filepath.Join(userHomePath, DEFAULT_DOJO_MANAGEMENT_DIR_NAME)
	}

	// Create the dojo direcotry if it doesnt exist
	err = maybeCreateDojoDirectory(dojoDirectory)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error while configuring dojo pool: %v\n", err)
		os.Exit(1)
	}

	switch os.Args[1] {
	case "init":
		initDojoPool(repoRootDir, dojoDirectory)
	case "list":
		listAllPoolWorkspaces(repoRootDir, dojoDirectory)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error listing dojo workspaces: %v\n", err)
			os.Exit(1)
		}
		return
	default:
		fmt.Fprintf(os.Stderr, "expected 'list' subcommand\n")
		os.Exit(1)
	}
}

func maybeCreateDojoDirectory(dojoDirectory string) error {
	exists, err := util.DirExists(dojoDirectory)
	if err != nil {
		return fmt.Errorf("error checking dojo directory existance: %w", err)
	}
	if exists {
		fmt.Printf("using dojo pool directory at '%s'...\n", dojoDirectory)
		return nil
	}

	fmt.Printf("No existing dojo pool direcotry, creating at '%s'...\n", dojoDirectory)
	err = os.MkdirAll(dojoDirectory, 0755)
	if err != nil {
		return fmt.Errorf("error creating dojo directory '%s': %w", dojoDirectory, err)
	}

	return nil
}

// Detects the underlying Jujutsu repository environment
func getRepositoryRoot() (string, error) {
	workspaceCmd := exec.Command("jj", "workspace", "root", "--no-pager")

	repoRootDirBytes, err := workspaceCmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("Error when getting workspace output: %w", err)
	}
	repoRootDir := string(repoRootDirBytes)

	return strings.TrimSpace(repoRootDir), nil
}

// Initializes a dojo pool under dojoDirPath.
//
// All dojo workspaces are found underneath dojoDirPath. repoRootDirPath and dojoDirPath
// is assumed to be a absolute path.
func initDojoPool(repoRootDirPath, dojoDirPath string) {
	// First check if repo is a dojo provisioned repo
	isDojoProvisionedRepo, err := util.IsSubpath(dojoDirPath, repoRootDirPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error while checking dojo directory: %v", err)
		os.Exit(1)
	}
	if isDojoProvisionedRepo {
		fmt.Fprintf(os.Stderr, "'%s' is a dojo provisioned repo under '%s'. Unable to intialize a dojo pool for it.", repoRootDirPath, dojoDirPath)
		os.Exit(1)
	}

	// Check if repo is already initalized
	homeRelativeRepoRootDirPath, err := util.GetPathRelativeToUserHome(repoRootDirPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error checking repo path: %v", err)
		os.Exit(1)
	}

	dojoPoolPath := filepath.Join(dojoDirPath, homeRelativeRepoRootDirPath)

	// Check if the pool path exists
	poolPathExists, err := util.DirExists(dojoPoolPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error checking repo path: %v", err)
		os.Exit(1)
	}

	if !poolPathExists {
		err = os.MkdirAll(dojoPoolPath, 0755)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error making dojo pool path: %v", err)
			os.Exit(1)
		}

		dojoPoolDefaultPath := filepath.Join(dojoPoolPath, "default")
		err := os.Symlink(repoRootDirPath, dojoPoolDefaultPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error symlinking project to dojo pool directory: %v", err)
			os.Exit(1)
		}
		fmt.Println("Successfully created dojo pool!")
		os.Exit(0)
	} else {
		// TODO: for now, we're going to pretend for now that this dojoPoolPath hasn't been tampered
		// with and that the "default" folder inside it has been properly symlinked.
		//
		// However, in the future we should check that everything is set up correctly and prompt
		// the user to confirm changes.

		fmt.Println("Dojo pool already initialized.")
		os.Exit(0)
	}

}

// Lists all dojo pool workspaces and displays their current status
//
// All dojo workspaces are found underneath dojoDirPath. repoRootDirPath and dojoDirPath
// is assumed to be a absolute path.
func listAllPoolWorkspaces(repoRootDirPath string, dojoDirPath string) {
	// Before we can list workspaces, dojo pool should be initalized
	dojoPoolPath, err := ensureDojoRepositoryIsInitalized(repoRootDirPath, dojoDirPath)
	if errors.Is(err, jjRepoNotInitalized) {
		fmt.Fprintf(os.Stderr, "dojo pool does not exist for '%s', make sure you have ran 'dojo init' in your project repo\n", repoRootDirPath)
		os.Exit(1)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error occured while checking for dojo pool: %v\n", err)
		os.Exit(1)
	}

	// This is the path where all a repos dojo repos are stored
	//
	// Folder higherarchy if dojoPoolPath = "$HOME/.dojo/path/to/orig/repo"
	// $HOME/.dojo/path/to/orig/repo/default -> symlinks to original repo
	// $HOME/.dojo/path/to/orig/repo/dojo-1
	// $HOME/.dojo/path/to/orig/repo/dojo-2
	// $HOME/.dojo/path/to/orig/repo/dojo-3
	_ = dojoPoolPath

	dojoPoolSubdirRegex := regexp.MustCompile(`^dojo-\d+$`)
	entries, err := os.ReadDir(dojoPoolPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error reading dojo pool path '%s': %v\n", dojoPoolPath, err)
		os.Exit(1)
	}

	dojoDirsSeq := util.Filter(slices.Values(entries), func(entry os.DirEntry) bool {
		fullPath := filepath.Join(dojoPoolPath, entry.Name())

		isDir := entry.IsDir()
		if !isDir && entry.Type()&os.ModeSymlink != 0 {
			info, err := os.Stat(fullPath)
			if err == nil && info.IsDir() {
				isDir = true
			}
		}
		if !(isDir && (dojoPoolSubdirRegex.MatchString(entry.Name()) || entry.Name() == "default")) {
			return false
		}

		// Check that the repo is actually a dojo repo
		rootCmd := exec.Command("jj", "root", "--no-pager")
		rootCmd.Dir = fullPath
		_, err := rootCmd.Output()
		return err == nil
	})
	dojoDirs := slices.Collect(dojoDirsSeq)

	// This should only occur if repoRootDirPath is NOT a provisioned dojo repo
	if len(dojoDirs) == 0 {
		fmt.Fprintf(os.Stderr, "No dojo pool workspaces currently exist for the project '%s'.\n", repoRootDirPath)
		os.Exit(1)
	}

	var output strings.Builder
	tableTitle := fmt.Sprintf("Dojo Workspace Pool for Project: %s", repoRootDirPath)
	subtitle := fmt.Sprintf("   managed under '%s'", dojoPoolPath)
	separator := strings.Repeat("-", len(tableTitle))
	output.WriteString(tableTitle)
	output.WriteString("\n")
	output.WriteString(subtitle)
	output.WriteString("\n")
	output.WriteString(separator)
	output.WriteString("\n")

	// Create columns for workspace details
	w := tabwriter.NewWriter(&output, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "WORKSPCE NAME\tSTATUS\tDETAILS")

	for _, entry := range dojoDirs {
		fullDojoWorkspacePath := filepath.Join(dojoPoolPath, entry.Name())

		// TODO: This operation is semi expensive, might be a good idea to run in parallel
		// for all workspaces
		processDetails := checkIfWorkspaceIsInUse(fullDojoWorkspacePath)

		var (
			status  string
			details string
		)
		if processDetails != nil {
			status = "[IN USE]"
			details = fmt.Sprintf("by %s", processDetails)
		} else {
			status = "[IDLE]"
			details = "--"
		}
		fmt.Fprintf(w, "%s\t%s\t%s", entry.Name(), status, details)
	}
	w.Flush()

	fmt.Print(output.String() + "\n")
	os.Exit(0)
}

var (
	jjRepoNotInitalized = errors.New("JJ repo is not initalized")
)

// Checks to see if repoRootDirPath is one of the following
//
// 1. A dojo provisioned jj workspace inside dojoDirPath
// 2. A jj repo that has been initialized within dojoDirPath
//
// If either are true, we return the dojo pool path
func ensureDojoRepositoryIsInitalized(repoRootDirPath, dojoDirPath string) (string, error) {
	// first check if this repo is inside the dojoDirPath, if it is then its a provisioned
	// dojo repo.
	isDojoProvisionedRepo, err := util.IsSubpath(dojoDirPath, repoRootDirPath)
	if err != nil {
		return "", err
	}

	// Return the repos parent directory
	if isDojoProvisionedRepo {
		return filepath.Dir(repoRootDirPath), nil
	}

	// If the repo isnt dojo provisioned, we have to then check
	// if it has been initalized in dojoDirPath
	homeRelativeRepoRootDirPath, err := util.GetPathRelativeToUserHome(repoRootDirPath)
	if err != nil {
		return "", fmt.Errorf("error getting repo path relative to user home: %w", err)
	}
	dojoPoolPath := filepath.Join(dojoDirPath, homeRelativeRepoRootDirPath)

	poolExists, err := util.DirExists(dojoPoolPath)
	if err != nil {
		return "", err
	}
	if !poolExists {
		return "", jjRepoNotInitalized
	}

	return dojoPoolPath, nil
}

type ProcessDetails struct {
}

func (p *ProcessDetails) String() string {
	return ""
}

func checkIfWorkspaceIsInUse(workspaceDirectoryPath string) *ProcessDetails {
	_ = workspaceDirectoryPath
	return nil
}
