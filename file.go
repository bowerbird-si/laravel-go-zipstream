package zipstream

import (
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// OpenRegularInRoots opens a regular file, using os.Root to enforce containment
// when roots are supplied. Relative paths are resolved from the working directory.
func OpenRegularInRoots(path string, roots []string) (*os.File, os.FileInfo, error) {
	if len(roots) == 0 {
		return openRegularFile(path)
	}
	var missing error
	for root, name := range candidateRoots(path, roots) {

		tree, err := os.OpenRoot(root)
		if err != nil {
			return nil, nil, failure("open allowed root", ErrPathNotAllowed, "", err)
		}
		f, info, err := openFile(name, tree.OpenFile, tree.Lstat)
		_ = tree.Close()
		if err == nil {
			return f, info, nil
		}
		missing = err
		if !errors.Is(err, ErrFileNotFound) {
			return nil, nil, err
		}
	}
	if missing != nil {
		return nil, nil, missing
	}
	return nil, nil, failure("open file", ErrPathNotAllowed, "", nil)
}

func candidateRoots(path string, roots []string) func(func(string, string) bool) {
	return func(yield func(string, string) bool) {
		// Cleaning untrusted '..' before opening could change the meaning of
		// a path through a symlink.
		if strings.ContainsRune(path, 0) || hasParentSegment(path) {
			return
		}
		absolute, err := filepath.Abs(path)
		if err != nil {
			return
		}
		for _, root := range roots {
			root, err = filepath.Abs(root)
			if err != nil {
				continue
			}
			relative, err := filepath.Rel(root, absolute)
			if err == nil && filepath.IsLocal(relative) && !yield(root, relative) {
				return
			}
		}
	}
}

func hasParentSegment(path string) bool {
	for part := range strings.SplitSeq(filepath.ToSlash(path), "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

func openRegularFile(path string) (*os.File, os.FileInfo, error) {
	return openFile(path, os.OpenFile, os.Lstat)
}

func openFile(path string, open func(string, int, os.FileMode) (*os.File, error), lstat func(string) (os.FileInfo, error)) (*os.File, os.FileInfo, error) {
	if strings.ContainsRune(path, 0) {
		return nil, nil, failure("open file", ErrFileNotReadable, "NUL in path", nil)
	}
	before, err := lstat(path)
	if err != nil {
		return nil, nil, localReadError(err)
	}
	if !before.Mode().IsRegular() {
		return nil, nil, failure("open file", ErrFileNotReadable, "expected a regular file", nil)
	}
	f, err := open(path, regularOpenFlags, 0)
	if err != nil {
		return nil, nil, localReadError(err)
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(info, before) {
		_ = f.Close()
		return nil, nil, failure("stat file", ErrFileNotReadable, "expected the same regular file", err)
	}
	return f, info, nil
}

func localReadError(err error) error {
	kind := ErrFileNotReadable
	if errors.Is(err, os.ErrNotExist) {
		kind = ErrFileNotFound
	}
	return failure("open file", kind, "", err)
}

// AtomicFile is a temporary output that becomes visible at the destination on Close.
// Call Abort to discard the output, including after any archive error.
type AtomicFile struct {
	dir          *os.Root
	file         *os.File
	temp, target string
	done         bool
	result       error
}

// CreateAtomicFile opens temporary output in the destination directory.
// When allowedRoots is nonempty, the destination must lie inside one of those roots.
func CreateAtomicFile(path string, allowedRoots []string) (*AtomicFile, error) {
	return createAtomicFile(path, allowedRoots, false)
}

// CreateAtomicFileWithParents creates the destination directories for PHP
// Builder::cache and Builder::saveTo, within allowedRoots when configured.
func CreateAtomicFileWithParents(path string, allowedRoots []string) (*AtomicFile, error) {
	return createAtomicFile(path, allowedRoots, true)
}

func createAtomicFile(path string, allowedRoots []string, parents bool) (*AtomicFile, error) {
	if path == "" || strings.ContainsRune(path, 0) || strings.HasSuffix(path, string(filepath.Separator)) {
		return nil, failure("create atomic file", ErrNotWritable, "invalid destination path", nil)
	}
	if len(allowedRoots) == 0 {
		parent := filepath.Dir(path)
		if parents {
			if err := os.MkdirAll(parent, 0700); err != nil {
				return nil, failure("create destination directory", ErrNotWritable, "", err)
			}
		}
		dir, err := os.OpenRoot(parent)
		if err != nil {
			return nil, failure("open destination directory", ErrNotWritable, "", err)
		}
		return newAtomicFile(dir, filepath.Base(path))
	}
	for root, name := range candidateRoots(path, allowedRoots) {
		tree, err := os.OpenRoot(root)
		if err != nil {
			return nil, failure("open allowed root", ErrPathNotAllowed, "", err)
		}
		parent := filepath.Dir(name)
		if parents {
			if err := tree.MkdirAll(parent, 0700); err != nil {
				_ = tree.Close()
				return nil, failure("create destination directory", ErrNotWritable, "", err)
			}
		}
		dir, err := tree.OpenRoot(parent)
		_ = tree.Close()
		if err != nil {
			return nil, failure("open destination directory", ErrNotWritable, "", err)
		}
		return newAtomicFile(dir, filepath.Base(name))
	}
	return nil, failure("create atomic file", ErrPathNotAllowed, "", nil)
}

func newAtomicFile(dir *os.Root, target string) (*AtomicFile, error) {
	if err := checkDestination(dir, target); err != nil {
		_ = dir.Close()
		return nil, err
	}
	for range 10 {
		name := ".zipstream-" + rand.Text()
		f, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			_ = dir.Close()
			return nil, failure("create temporary file", ErrNotWritable, "", err)
		}
		return &AtomicFile{dir: dir, file: f, temp: name, target: target}, nil
	}
	_ = dir.Close()
	return nil, failure("create temporary file", ErrNotWritable, "temporary name collisions", nil)
}

func checkDestination(dir *os.Root, name string) error {
	info, err := dir.Lstat(name)
	if errors.Is(err, os.ErrNotExist) || err == nil && info.Mode().IsRegular() {
		return nil
	}
	return failure("check destination", ErrNotWritable, "expected a regular destination", err)
}

// Write writes bytes to the temporary output. A write error discards the temporary file.
func (f *AtomicFile) Write(p []byte) (int, error) {
	if f.done {
		return 0, failure("write atomic file", ErrNotWritable, "", os.ErrClosed)
	}
	n, err := f.file.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	if err != nil {
		f.result = errors.Join(failure("write temporary file", ErrNotWritable, "", err), f.Abort())
		return n, f.result
	}
	return n, nil
}

// Close closes the temporary file and renames it into place.
func (f *AtomicFile) Close() error {
	if f.done {
		return f.result
	}
	f.done = true
	err := f.file.Close()
	if err == nil {
		err = checkDestination(f.dir, f.target)
	}
	if err == nil {
		err = f.dir.Rename(f.temp, f.target)
	}
	if err != nil {
		f.result = failure("commit atomic file", ErrNotWritable, "", errors.Join(err, removeTemp(f.dir, f.temp)))
	}
	_ = f.dir.Close()
	return f.result
}

// Abort discards the temporary file and leaves the destination as it was.
func (f *AtomicFile) Abort() error {
	if !f.done {
		f.done = true
		if err := errors.Join(f.file.Close(), removeTemp(f.dir, f.temp), f.dir.Close()); err != nil {
			f.result = failure("discard atomic file", ErrNotWritable, "", err)
		}
	}
	return f.result
}

func removeTemp(dir *os.Root, name string) error {
	err := dir.Remove(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
