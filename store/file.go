package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Snapshot is a file's content before a change, to undo it.
type Snapshot struct {
	Path    string
	Data    []byte
	Existed bool
}

// Take reads path (missing is fine).
func Take(path string) (Snapshot, error) {
	b, err := os.ReadFile(path)
	if err == nil {
		return Snapshot{path, b, true}, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return Snapshot{Path: path}, nil
	}
	return Snapshot{}, err
}

// Restore puts the file back as it was.
func (s Snapshot) Restore() error {
	if s.Existed {
		return WriteAtomic(s.Path, s.Data)
	}
	if err := os.Remove(s.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// WriteAtomic writes through a temporary file and a rename, so Hugo never
// reads half a file.
func WriteAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create directory: %w", err)
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".go-blog-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmp, 0o644)
	return os.Rename(tmp, path)
}
