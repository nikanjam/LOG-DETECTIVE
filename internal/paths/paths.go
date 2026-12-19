package paths

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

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
	for _, root := range allowRoots {
		rootAbs, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		if resolved == rootAbs || strings.HasPrefix(resolved, rootAbs+string(os.PathSeparator)) {
			return resolved, nil
		}
		// The configured path may not exist yet. Allow the cleaned path if it
		// stays under an allow root, then let the collector report missing.
		if clean == rootAbs || strings.HasPrefix(clean, rootAbs+string(os.PathSeparator)) {
			return clean, nil
		}
	}
	return "", fmt.Errorf("path %s is outside allow roots", path)
}
