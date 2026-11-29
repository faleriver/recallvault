package agent

import (
	"path/filepath"
	"strings"
)

var (
	allowedImageExts = map[string]struct{}{
		".png":  {},
		".jpg":  {},
		".jpeg": {},
		".webp": {},
	}
	ignoredTempSuffixes = []string{
		".tmp",
		".part",
		".crdownload",
		".download",
		".swp",
		".swx",
		"~",
	}
)

// IsCandidateImage filters out hidden dotfiles, browser/OS partial-download temporary files,
// and non-image extensions; accepts only .png, .jpg, .jpeg, and .webp.
func IsCandidateImage(path string) bool {
	base := filepath.Base(path)
	if base == "" || base == "." || base == ".." {
		return false
	}
	// Ignore hidden dotfiles (macOS .DS_Store, ._Screenshot, Linux .goutputstream, etc.)
	if strings.HasPrefix(base, ".") {
		return false
	}
	lower := strings.ToLower(base)
	for _, suf := range ignoredTempSuffixes {
		if strings.HasSuffix(lower, suf) {
			return false
		}
	}
	ext := filepath.Ext(lower)
	_, ok := allowedImageExts[ext]
	return ok
}
