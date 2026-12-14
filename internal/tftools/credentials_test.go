package tftools

import (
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
