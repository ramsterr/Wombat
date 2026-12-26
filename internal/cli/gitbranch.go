package cli

import (
	"os"
	"path/filepath"
	"strings"
)

// gitBranch reads the current branch from the nearest .git directory. It is
// deliberately cheap and silent: no git process, no errors on disk.
func gitBranch(dir string) string {
	for i := 0; i < 8 && dir != ""; i++ {
		head := filepath.Join(dir, ".git", "HEAD")
		if data, err := os.ReadFile(head); err == nil {
			line := strings.TrimSpace(string(data))
			if strings.HasPrefix(line, "ref: refs/heads/") {
				return strings.TrimPrefix(line, "ref: refs/heads/")
			}
			if len(line) >= 7 {
				return line[:7]
			}
			return ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}
