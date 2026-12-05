package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSaveIsOwnerOnlyAndEnvironmentOverridesIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "planectl", "config.json")
	t.Setenv("PLANECTL_CONFIG", path)
	t.Setenv("PLANE_URL", "")
	t.Setenv("PLANE_API_KEY", "")
	t.Setenv("PLANE_WORKSPACE", "env-ws")

	if _, err := Save(Config{URL: "https://saved", APIKey: "saved-key", Workspace: "saved-ws"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows has no permission bits; %AppData% is private to the user.
	if mode := info.Mode().Perm(); mode != 0o600 && runtime.GOOS != "windows" {
		t.Errorf("config mode %o, want 600: it holds the API key", mode)
	}
	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if want := (Config{URL: "https://saved", APIKey: "saved-key", Workspace: "env-ws"}); got != want {
		t.Errorf("Load() = %+v, want %+v", got, want)
	}
}

func TestEnvironmentAloneConfiguresWithoutAConfigDirectory(t *testing.T) {
	for _, env := range []string{"PLANECTL_CONFIG", "HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(env, "")
	}
	t.Setenv("PLANE_URL", "https://env")
	t.Setenv("PLANE_API_KEY", "env-key")
	t.Setenv("PLANE_WORKSPACE", "env-ws")
	got, err := Load()
	if want := (Config{URL: "https://env", APIKey: "env-key", Workspace: "env-ws"}); err != nil || got != want {
		t.Errorf("Load() = %+v, %v; want %+v", got, err, want)
	}
}
