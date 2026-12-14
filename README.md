<p align="center">
  <img src="assets/dojo.png" alt="dojo 8-bit emblem" width="160" />
</p>

<h1 align="center">dojo</h1>

> **Disclaimer:** Created by hand, managed by agents.

`dojo` is a CLI tool for creating and managing a dynamic pool of [Jujutsu (`jj`)](https://github.com/jj-vcs/jj) workspaces for a repository.

This project started as a Bash script I built for my day-to-day professional work and later ported to Go.

## Prerequisites

- [Jujutsu (`jj`)](https://github.com/jj-vcs/jj)
- `git` (>= 2.42.0)
- Go (for building/installing from source)
- macOS or Linux

## Installation

Install directly with `go install`:

```sh
go install github.com/TrippleCCC/dojo@latest
```

Or build from source:

```sh
git clone https://github.com/TrippleCCC/dojo.git
cd dojo
go build -o dojo .
```

## Configuration

By default, `dojo` stores managed workspace pools under `~/.dojo/`. You can override this location with the `DOJO_DIR` environment variable:

```sh
export DOJO_DIR="$HOME/.dojo"
```

## Usage

Run `dojo` commands from anywhere inside a `jj` repository (or one of its `dojo`-managed workspaces).

### `dojo init`

Initializes a workspace pool for the current `jj` repository under `$DOJO_DIR`, creating a `default` symlink pointing to the original repo and a `.lock` file for coordinating concurrent operations.

```sh
cd ~/projects/my-repo
dojo init
```

### `dojo` (default)

Finds an idle workspace in the pool (skipping whichever workspace you are currently in) and drops you into a new shell (`$SHELL`) inside it, replacing the `dojo` process. If all other workspaces are currently in use, `dojo` creates a new one automatically.

```sh
dojo
```

### `dojo list`

Lists all workspaces in the pool along with whether each workspace is `[IDLE]` or `[IN USE]` (showing the active process PID and name).

```sh
dojo list
```

Example output:

```text
Dojo Workspace Pool for Project: /Users/you/projects/my-repo
   managed under '/Users/you/.dojo'
-----------------------------------------------------------
WORKSPCE NAME   STATUS     DETAILS
default         [IN USE]   by 22232 (zsh)
dojo-1          [IDLE]     --
dojo-2          [IN USE]   by 31045 (hx)
```

### `dojo create`

Creates a new `dojo-<N>` workspace in the pool, branched off `root()`.

```sh
dojo create
```

### `dojo delete <workspace-name>`

Forgets the workspace in `jj` and deletes its directory from the pool. Refuses to delete the `default` workspace or any workspace that currently has a running process inside it.

```sh
dojo delete dojo-1
```
