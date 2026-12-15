package tftools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCredentialHint(t *testing.T) {
	for _, out := range []string{
		"Error: No valid credential sources found",
		"Error: building AzureRM Client: please run 'az login' to setup account",
		"google: could not find default credentials. See https://cloud.google.com/docs/authentication",
	} {
		if !strings.Contains(credentialHint(out), "credentials problem") {
			t.Errorf("no hint for %q", out)
		}
	}
	if credentialHint(`Error: Unsupported argument "bucket_name"`) != "" {
		t.Error("a configuration error got a credentials hint")
	}
}

func TestCredentialsLineNamesEveryCloud(t *testing.T) {
	line := CredentialsLine()
	for _, c := range []string{"AWS: ", "Azure: ", "Google Cloud: "} {
		if !strings.Contains(line, c) {
			t.Errorf("line lacks %s: %s", c, line)
		}
	}
}

// TestAWSConfigWithoutCredentials: a config file with only a region gives
// no credentials. Counting it told the model there were profiles, and it
// told the user so before cloud_context found none.
func TestAWSConfigWithoutCredentials(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, k := range []string{"AWS_ACCESS_KEY_ID", "AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_CONTAINER_CREDENTIALS_FULL_URI",
		"AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "AWS_PROFILE", "AWS_CONFIG_FILE", "AWS_SHARED_CREDENTIALS_FILE"} {
		t.Setenv(k, "")
	}
	dir := filepath.Join(home, ".aws")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("config", "[default]\nregion = eu-central-1\noutput = json\n")
	if got := Credentials()["AWS"]; got != "none detected" {
		t.Errorf("a config with a region only: %q", got)
	}
	write("config", "[default]\nregion = eu-central-1\n\n[profile dev]\nsso_session = acme\n")
	if got := Credentials()["AWS"]; !strings.HasPrefix(got, "profiles") {
		t.Errorf("an SSO profile: %q", got)
	}
	write("config", "[default]\nregion = eu-central-1\n")
	write("credentials", "[default]\naws_access_key_id = placeholder\n")
	if got := Credentials()["AWS"]; !strings.HasPrefix(got, "profiles") {
		t.Errorf("a credentials file with a key: %q", got)
	}
}
