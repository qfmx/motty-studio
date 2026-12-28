package studioapp

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestUserProfileIsIndependentOfMotty(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("APPDATA", filepath.Join(home, "roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "local"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))

	configHome, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	cacheHome, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	mottyProfile := filepath.Join(configHome, "motty-dev")
	t.Setenv("MOTTY_DATA_DIR", mottyProfile)

	p, err := userProfile()
	if err != nil {
		t.Fatal(err)
	}
	name := "motty-studio"
	if ProductName == "Motty Studio Dev" {
		name = "motty-studio-dev"
	}
	if want := filepath.Join(configHome, name); p.configDir != want {
		t.Fatalf("config directory = %q, want %q", p.configDir, want)
	}
	if want := filepath.Join(cacheHome, name); p.cacheDir != want {
		t.Fatalf("cache directory = %q, want %q", p.cacheDir, want)
	}

	file, err := p.openLog()
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(configHome, name, "logs", "studio.log")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{mottyProfile, filepath.Join(configHome, "motty")} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Motty directory %q should remain absent, got %v", path, err)
		}
	}
}

func TestUserProfileRejectsRelativeConfigRoot(t *testing.T) {
	t.Setenv("APPDATA", "relative-config")
	t.Setenv("XDG_CONFIG_HOME", "relative-config")
	t.Setenv("HOME", "relative-home")
	if p, err := userProfile(); err == nil {
		t.Fatalf("userProfile returned a profile for a relative config root: %+v", p)
	}
}

func TestOpenLogReportsUnavailableProfile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if file, err := (profile{configDir: path}).openLog(); err == nil {
		file.Close()
		t.Fatal("openLog succeeded with a regular file as the profile directory")
	}
}
