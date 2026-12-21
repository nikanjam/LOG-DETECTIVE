package paths

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// ResolveAllowed returns a cleaned path that stays inside allowRoots after
// symlink resolution. A missing path is allowed only when the unresolved path
// itself is inside an allow root.
func ResolveAllowed(path string, allowRoots []string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("path must be absolute: %s", path)
	}
	clean := filepath.Clean(path)
	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		if os.IsNotExist(err) {
			resolved = clean
		} else {
			return "", err
		}
	}
	if insideAllowRoots(resolved, allowRoots) || (os.IsNotExist(err) && insideAllowRoots(clean, allowRoots)) {
		if err == nil {
			return resolved, nil
		}
		return clean, nil
	}
	return "", fmt.Errorf("path %s is outside allow roots", path)
}

// OpenAllowed opens a regular file and re-checks the opened descriptor against
// allowRoots. Path checks alone are not sufficient because the target can change
// between lookup and open.
func OpenAllowed(path string, allowRoots []string) (*os.File, error) {
	resolved, err := ResolveAllowed(path, allowRoots)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(resolved)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("path %s is not a regular file", path)
	}
	if len(allowRoots) == 0 {
		return f, nil
	}
	fdPath := fmt.Sprintf("/proc/self/fd/%d", f.Fd())
	opened, err := os.Readlink(fdPath)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("cannot verify opened descriptor for %s: %w", path, err)
	}
	opened = strings.TrimSuffix(opened, " (deleted)")
	if !filepath.IsAbs(opened) {
		_ = f.Close()
		return nil, fmt.Errorf("opened descriptor for %s is not an absolute path", path)
	}
	if !insideAllowRoots(opened, allowRoots) {
		// A renamed file may now sit beside the original path. Accept it only if
		// the opened inode still matches the path we resolved before open, or the
		// opened path itself is inside an allow root.
		same, matchErr := sameInode(f, resolved)
		if matchErr != nil || !same {
			_ = f.Close()
			return nil, fmt.Errorf("opened path %s is outside allow roots", opened)
		}
	}
	return f, nil
}

func insideAllowRoots(path string, allowRoots []string) bool {
	clean := filepath.Clean(path)
	for _, root := range allowRoots {
		rootAbs, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		rootAbs = filepath.Clean(rootAbs)
		if clean == rootAbs || strings.HasPrefix(clean, rootAbs+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

func sameInode(f *os.File, path string) (bool, error) {
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false, fmt.Errorf("stat data unavailable")
	}
	other, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	ost, ok := other.Sys().(*syscall.Stat_t)
	if !ok {
		return false, fmt.Errorf("stat data unavailable")
	}
	return st.Dev == ost.Dev && st.Ino == ost.Ino, nil
}
