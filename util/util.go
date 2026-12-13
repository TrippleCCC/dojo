package util

import (
	"errors"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"strings"
)

func IsSubpath(dir, target string) (bool, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return false, err
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return false, err
	}

	rel, err := filepath.Rel(absDir, absTarget)
	if err != nil {
		return false, err
	}

	// If rel is ".." or starts with "../" (or "..\"), target is outside dir.
	// If rel is ".", target is the exact same directory as dir.
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false, nil
	}

	return true, nil
}

func DirExists(dirPath string) (bool, error) {
	info, err := os.Stat(dirPath)
	if err == nil {
		return info.IsDir(), nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func GetPathRelativeToUserHome(path string) (string, error) {
	userHomePath, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("error getting user homepath: %w", err)
	}
	relativePath, err := filepath.Rel(userHomePath, path)
	if err != nil {
		return "", fmt.Errorf("error contstructing relative path to user home: %w", err)
	}

	return relativePath, nil
}

// Filter wraps an iter.Seq[T] and yields only elements where keep(v) is true.
func Filter[T any](seq iter.Seq[T], keep func(T) bool) iter.Seq[T] {
	return func(yield func(T) bool) {
		for v := range seq {
			if keep(v) && !yield(v) {
				return
			}
		}
	}
}

// Returns top-level subdirectories under path
func GetDirectSubdirectories(path string, includeSymlinks bool) ([]string, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}

	var subdirNames []string
	for _, entry := range entries {
		if entry.IsDir() {
			subdirNames = append(subdirNames, entry.Name())
			continue
		}

		if includeSymlinks {

			if entry.Type()&os.ModeSymlink != 0 {
				fullPath := filepath.Join(path, entry.Name())
				info, err := os.Stat(fullPath)
				if err == nil && info.IsDir() {
					subdirNames = append(subdirNames, entry.Name())
				}
			}
		}
	}
	return subdirNames, nil
}
