package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A variable that is already set wins: the environment over both files, and
// .env.local, read first, over .env.
func TestLoadDotEnvPrecedence(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".env", "RMN_DOTENV_A=env\nRMN_DOTENV_B=env\nRMN_DOTENV_C=env\n")
	write(".env.local", "RMN_DOTENV_A=local\nRMN_DOTENV_C=local\n")
	t.Chdir(dir)
	t.Setenv("RMN_DOTENV_C", "shell")
	for _, k := range []string{"RMN_DOTENV_A", "RMN_DOTENV_B"} {
		os.Unsetenv(k)
		t.Cleanup(func() { os.Unsetenv(k) })
	}

	loadDotEnv("")
	for k, want := range map[string]string{"RMN_DOTENV_A": "local", "RMN_DOTENV_B": "env", "RMN_DOTENV_C": "shell"} {
		if got := os.Getenv(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}
