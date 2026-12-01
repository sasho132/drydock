package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

// refreshLocked reloads the state file if another process has replaced it
// since it was last read or written here. A missing file is not an error: the
// state in memory is kept and written back on the next save.
func (s *Store) refreshLocked() error {
	fi, err := os.Stat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("stat state file: %w", err)
	}
	// Saves replace the file, so a foreign write always shows up here.
	if s.seen != nil && os.SameFile(s.seen, fi) && s.seen.ModTime().Equal(fi.ModTime()) && s.seen.Size() == fi.Size() {
		return nil
	}
	return s.loadLocked()
}

func (s *Store) loadLocked() error {
	f, err := os.Open(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read state file %q: %w", s.path, err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat state file: %w", err)
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return fmt.Errorf("read state file %q: %w", s.path, err)
	}
	var data Data
	if err := json.Unmarshal(b, &data); err != nil {
		return fmt.Errorf("parse state file %q: %w", s.path, err)
	}
	if data.Images == nil {
		data.Images = map[string][]string{}
	}
	if data.Pending == nil {
		data.Pending = map[string]Pending{}
	}
	data.Version = formatVersion
	s.data, s.seen = data, fi
	return nil
}
