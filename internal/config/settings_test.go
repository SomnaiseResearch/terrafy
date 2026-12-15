package config

import (
	"os"
	"strings"
	"testing"
)

func TestSettingsAndKeys(t *testing.T) {
	home := t.TempDir()
	if err := SetUserValue(home, "permissions.mode", "auto"); err != nil {
		t.Fatal(err)
	}
	if err := SetUserValue(home, "effort", "high"); err != nil {
		t.Fatal(err)
	}
	if err := SaveAPIKey(home, "deepseek", " sk-test "); err != nil {
		t.Fatal(err)
	}
	if got := APIKeys(home)["deepseek"]; got != "sk-test" {
		t.Fatalf("stored key %q", got)
	}
	st, err := os.Stat(CredentialsPath(home))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("credentials mode %v, %v", st.Mode().Perm(), err)
	}
	t.Setenv("TERRAFY_HOME", home)
	res, err := Load(Options{Cwd: t.TempDir(), SkipUser: false})
	if err != nil {
		t.Fatal(err)
	}
	c := res.Config
	if c.Permissions.Mode != "auto" || c.Effort != "high" || c.StoredKeys["deepseek"] != "sk-test" {
		t.Fatalf("loaded mode %q effort %q key %v", c.Permissions.Mode, c.Effort, c.StoredKeys)
	}
	protected := false
	for _, p := range c.Permissions.ProtectedPaths {
		if p == CredentialsPath(home) {
			protected = true
		}
	}
	if !protected {
		t.Fatal("the credentials file is not protected")
	}
	if err := SetUserValue(home, "permissions.mode", nil); err != nil {
		t.Fatal(err)
	}
	if res, _ := Load(Options{Cwd: t.TempDir()}); res.Config.Permissions.Mode != Defaults().Permissions.Mode {
		t.Fatal("removing a key did not restore the default")
	}
}

// TestClearingLeavesNoEmptyTables: removing the last key of a table
// removes the table; clearing the AWS region left [cloud] and [cloud.aws]
// behind.
func TestClearingLeavesNoEmptyTables(t *testing.T) {
	home := t.TempDir()
	if err := SetUserValue(home, "cloud.aws.region", "eu-central-1"); err != nil {
		t.Fatal(err)
	}
	if err := SetUserValue(home, "effort", "high"); err != nil {
		t.Fatal(err)
	}
	if err := SetUserValue(home, "cloud.aws.region", nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(UserConfigPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if s := string(data); strings.Contains(s, "cloud") || !strings.Contains(s, "effort") {
		t.Fatalf("config after clearing:\n%s", s)
	}
}
