package process

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/TrippleCCC/dojo/util"
)

// Details describes whether a workspace directory is currently in use by a process.
type Details struct {
	InUse bool
	PID   int
	Name  string
}

type info struct {
	pid  int
	name string
	cwd  string
}

// CheckWorkspaceInUse reports whether any process owned by the current user
// (excluding the current process and its parent) has a working directory inside
// workspacePath. Symlinks on workspacePath are resolved before checking.
// It returns nil if no matching process is found.
func CheckWorkspaceInUse(workspacePath string) *Details {
	processes, err := listUserProcessCWDs()
	if err != nil {
		return nil
	}

	return findProcessInWorkspace(workspacePath, processes, os.Getpid(), os.Getppid())
}

func findProcessInWorkspace(workspacePath string, processes []info, skipPIDs ...int) *Details {
	resolvedWorkspacePath, err := filepath.EvalSymlinks(workspacePath)
	if err != nil {
		return nil
	}

	for _, proc := range processes {
		if slices.Contains(skipPIDs, proc.pid) || !filepath.IsAbs(proc.cwd) {
			continue
		}

		procCWD := proc.cwd
		if resolvedCWD, err := filepath.EvalSymlinks(proc.cwd); err == nil {
			procCWD = resolvedCWD
		}

		inWorkspace, err := util.IsSubpath(resolvedWorkspacePath, procCWD)
		if err != nil {
			continue
		}
		if inWorkspace {
			return &Details{
				InUse: true,
				PID:   proc.pid,
				Name:  proc.name,
			}
		}
	}

	return nil
}

func listUserProcessCWDs() ([]info, error) {
	uid := strconv.Itoa(os.Getuid())

	switch runtime.GOOS {
	case "darwin":
		cmd := exec.Command("lsof", "-a", "-d", "cwd", "-u", uid, "-Fpcn")
		cmd.Dir = "/"
		output, err := cmd.Output()
		if err != nil && len(output) == 0 {
			return nil, fmt.Errorf("error running lsof: %w", err)
		}
		return parseLsofCWDOutput(string(output)), nil

	case "linux":
		cmd := exec.Command("pgrep", "-u", uid)
		cmd.Dir = "/"
		output, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("error running pgrep: %w", err)
		}
		var processes []info
		scanner := bufio.NewScanner(strings.NewReader(string(output)))
		for scanner.Scan() {
			pid, err := strconv.Atoi(strings.TrimSpace(scanner.Text()))
			if err != nil {
				continue
			}
			cwd, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid))
			if err != nil {
				continue
			}
			var name string
			if comm, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid)); err == nil {
				name = strings.TrimSpace(string(comm))
			}
			processes = append(processes, info{pid: pid, name: name, cwd: cwd})
		}
		return processes, nil

	default:
		return nil, fmt.Errorf("unsupported OS for process CWD lookup: %s", runtime.GOOS)
	}
}

func parseLsofCWDOutput(output string) []info {
	var processes []info
	currentPID := 0
	currentName := ""

	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := scanner.Text()
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			pid, err := strconv.Atoi(line[1:])
			if err != nil {
				currentPID = 0
				currentName = ""
				continue
			}
			currentPID = pid
			currentName = ""
		case 'c':
			if currentPID != 0 {
				currentName = line[1:]
			}
		case 'n':
			if currentPID != 0 {
				cwd := line[1:]
				if filepath.IsAbs(cwd) {
					processes = append(processes, info{
						pid:  currentPID,
						name: currentName,
						cwd:  cwd,
					})
				}
				currentPID = 0
				currentName = ""
			}
		}
	}

	return processes
}
