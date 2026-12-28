package studioapp

import (
	"fmt"
	"os"
	"path/filepath"
)

type profile struct {
	configDir string
	cacheDir  string
}

// userProfile does not use Motty's profile resolver or MOTTY_DATA_DIR.
func userProfile() (profile, error) {
	configHome, err := os.UserConfigDir()
	if err != nil {
		return profile{}, fmt.Errorf("resolve Studio configuration directory: %w", err)
	}
	if !filepath.IsAbs(configHome) {
		return profile{}, fmt.Errorf("Studio configuration root must be absolute: %q", configHome)
	}
	cacheHome, err := os.UserCacheDir()
	if err != nil {
		return profile{}, fmt.Errorf("resolve Studio cache directory: %w", err)
	}
	if !filepath.IsAbs(cacheHome) {
		return profile{}, fmt.Errorf("Studio cache root must be absolute: %q", cacheHome)
	}
	return profile{
		configDir: filepath.Join(configHome, profileName),
		cacheDir:  filepath.Join(cacheHome, profileName),
	}, nil
}

func (p profile) openLog() (*os.File, error) {
	dir := filepath.Join(p.configDir, "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create Studio log directory: %w", err)
	}
	file, err := os.OpenFile(filepath.Join(dir, "studio.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open Studio log: %w", err)
	}
	return file, nil
}
