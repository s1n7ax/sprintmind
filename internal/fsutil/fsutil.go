// Package fsutil deletes folders that programs outside the app wrote into.
package fsutil

import (
	"fmt"
	"io/fs"
	"os"
)

// RemoveAllIn deletes name in root and everything under it; a symlink is
// unlinked, never followed. A directory without write permission cannot be
// emptied (Go's module cache and files copied out of the Nix store are
// read-only), so when the delete fails, every directory under name is made
// writable by its owner and the delete is tried again. Files keep their
// mode: unlinking a file needs write permission on its directory only.
func RemoveAllIn(root *os.Root, name string) error {
	err := root.RemoveAll(name)
	if err == nil {
		return nil
	}
	if werr := makeDirsWritable(root, name); werr != nil {
		return fmt.Errorf("%w (making its folders writable: %v)", err, werr)
	}
	return root.RemoveAll(name)
}

// makeDirsWritable adds owner rwx to every directory under name in root,
// name included. It walks an os.Root opened on name itself: the walk never
// follows a symlink, and a mode change cannot reach outside name.
func makeDirsWritable(root *os.Root, name string) error {
	fi, err := root.Lstat(name)
	if err != nil || !fi.IsDir() {
		return err
	}
	// Opening name needs its read permission.
	if perm := fi.Mode().Perm(); perm&0o700 != 0o700 {
		if err := root.Chmod(name, perm|0o700); err != nil {
			return err
		}
	}
	sub, err := root.OpenRoot(name)
	if err != nil {
		return err
	}
	defer sub.Close()
	// WalkDir calls this for a directory before it reads the directory, so
	// a directory without read or search permission gets it in time.
	return fs.WalkDir(sub.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if perm := info.Mode().Perm(); perm&0o700 != 0o700 {
			return sub.Chmod(p, perm|0o700)
		}
		return nil
	})
}
