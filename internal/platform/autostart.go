package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/paradoxe35/encre/internal/logger"
)

type AutoStart interface {
	Enable() error
	Disable() error
	IsEnabled() bool
}

func GetAutoStart() AutoStart {
	return &autoStart{}
}

// launchPath is what starts Encre again: an AppImage runs from a mount that is gone once it exits.
// The AppImage runtime passes $APPIMAGE on to every program started from it, so it names Encre
// only when Encre itself runs from that AppImage's mount, $APPDIR.
func launchPath() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	if appImage := os.Getenv("APPIMAGE"); appImage != "" && runtime.GOOS == "linux" && within(executable, os.Getenv("APPDIR")) {
		return appImage, nil
	}
	return resolveSymlinks(executable), nil
}

func within(path, dir string) bool {
	if dir == "" {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func resolveSymlinks(path string) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		logger.Warn("Failed to resolve symlinks", "path", path, "error", err)
		return path
	}
	return resolved
}
