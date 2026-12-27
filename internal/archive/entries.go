package archive

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type Entry struct {
	Path string
	Name string
}

type Selection struct {
	Base        string
	Files       []string
	Directories []string
	Skip        []string
}

func (s Selection) Entries() ([]Entry, error) {
	var paths []string
	for _, pattern := range s.Files {
		matches, err := filepath.Glob(s.absolute(pattern))
		if err != nil {
			return nil, fmt.Errorf("the file pattern %q isn't valid", pattern)
		}
		if len(matches) == 0 {
			return nil, fmt.Errorf("no file matches %q", pattern)
		}
		for _, match := range matches {
			if info, err := os.Stat(match); err == nil && info.Mode().IsRegular() {
				paths = append(paths, match)
			}
		}
	}
	for _, directory := range s.Directories {
		found, err := s.walk(s.absolute(directory))
		if err != nil {
			return nil, fmt.Errorf("the directory %q couldn't be read: %w", directory, err)
		}
		paths = append(paths, found...)
	}
	slices.Sort(paths)

	entries := make([]Entry, 0, len(paths))
	for _, path := range slices.Compact(paths) {
		entries = append(entries, Entry{Path: path, Name: s.name(path)})
	}

	return entries, nil
}

func (s Selection) walk(root string) ([]string, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("it isn't a directory")
	}

	var paths []string
	err = filepath.WalkDir(root+string(filepath.Separator), func(path string, entry fs.DirEntry, err error) error {
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case err != nil:
			return err
		case entry.IsDir() && slices.Contains(s.Skip, filepath.Clean(path)):
			return filepath.SkipDir
		case entry.Type().IsRegular(), entry.Type()&fs.ModeSymlink != 0:
			paths = append(paths, filepath.Clean(path))
		}

		return nil
	})

	return paths, err
}

func (s Selection) absolute(path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}

	return filepath.Join(s.Base, path)
}

func (s Selection) name(path string) string {
	if relative, err := filepath.Rel(s.Base, path); err == nil && filepath.IsLocal(relative) {
		return filepath.ToSlash(relative)
	}

	return strings.TrimLeft(filepath.ToSlash(path), "/")
}
