package sampler

import (
	"errors"
	"fmt"
	"os"
	"sync"
)

// StateRecorder writes sysfs files and records what each held before its
// first write, so Restore can put the device back as it was. The zero value
// is ready to use, and it is safe for concurrent use.
type StateRecorder struct {
	mu    sync.Mutex
	saved []savedFile // in first-write order
	seen  map[string]bool
	write func(path string, b []byte) error // nil uses writeExisting; set before first use
}

type savedFile struct {
	path string
	orig []byte
}

// Write writes value to path. Before the first write to a path it reads and
// records the file's contents; a file that can't be read is not written. A
// write that fails is not recorded, since it changed nothing.
func (s *StateRecorder) Write(path, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	first := !s.seen[path]
	var orig []byte
	if first {
		var err error
		if orig, err = os.ReadFile(path); err != nil {
			return fmt.Errorf("sampler: %w", err)
		}
	}
	if err := s.writeFile(path, []byte(value)); err != nil {
		return fmt.Errorf("sampler: %w", err)
	}
	if first {
		if s.seen == nil {
			s.seen = map[string]bool{}
		}
		s.seen[path] = true
		s.saved = append(s.saved, savedFile{path: path, orig: orig})
	}
	return nil
}

// Restore writes back every recorded file in reverse write order, so a
// setting that depends on earlier ones (buffer/enable on the scan elements
// and the trigger) is undone first. It tries every file, joins the errors,
// and forgets what it recorded, so a second Restore does nothing.
//
// An empty original (trigger/current_trigger with no trigger set reads as
// 0 bytes) is written back as "\n". Linux ignores a zero-length write to a
// sysfs attribute, so writing "" would leave the attribute set; the kernel
// strips the newline, which clears it. Every other original is written back
// byte for byte.
func (s *StateRecorder) Restore() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var errs []error
	for i := len(s.saved) - 1; i >= 0; i-- {
		f := s.saved[i]
		orig := f.orig
		if len(orig) == 0 {
			orig = []byte("\n")
		}
		if err := s.writeFile(f.path, orig); err != nil {
			errs = append(errs, fmt.Errorf("sampler: restore: %w", err))
		}
	}
	s.saved, s.seen = nil, nil
	return errors.Join(errs...)
}

func (s *StateRecorder) writeFile(path string, b []byte) error {
	if s.write != nil {
		return s.write(path, b)
	}
	return writeExisting(path, b)
}

// writeExisting writes b to an existing file in one write. It never creates
// the file: sysfs attributes can't be created, and a device that went away
// must not leave stray files behind in a fake tree.
func writeExisting(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	_, werr := f.Write(b)
	return errors.Join(werr, f.Close())
}
