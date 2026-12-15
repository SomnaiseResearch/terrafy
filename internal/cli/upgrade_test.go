package cli

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestUpgradeRejectsABadVersion before loading anything.
func TestUpgradeRejectsABadVersion(t *testing.T) {
	cmd := newUpgradeCmd()
	cmd.SetArgs([]string{"aws", t.TempDir(), "--to", "six"})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "is not a version") {
		t.Fatalf("got %v", err)
	}
}

// TestUpgradeLive checks a real major upgrade: tls 3.4.0 lets a module set
// key_algorithm on tls_self_signed_cert, 4.x computes it, so the report
// says the code must change and the command exits 2. Set TERRAFY_UPGRADE_IT
// to run it; it downloads two tls provider versions.
func TestUpgradeLive(t *testing.T) {
	if os.Getenv("TERRAFY_UPGRADE_IT") == "" {
		t.Skip("set TERRAFY_UPGRADE_IT to run against the registry")
	}
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("terraform is not installed")
	}
	dir := t.TempDir()
	src := `terraform {
  required_providers {
    tls = {
      source  = "hashicorp/tls"
      version = "= 3.4.0"
    }
  }
}

resource "tls_private_key" "ca" {
  algorithm = "RSA"
}

resource "tls_self_signed_cert" "ca" {
  key_algorithm         = "RSA"
  private_key_pem       = tls_private_key.ca.private_key_pem
  validity_period_hours = 12
  allowed_uses          = ["cert_signing"]

  subject {
    common_name = "example.com"
  }
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TERRAFY_HOME", t.TempDir())
	out := upgradeStdout(t, func() error {
		cmd := newUpgradeCmd()
		cmd.SetArgs([]string{"tls", dir, "--to", "4"})
		err := cmd.Execute()
		var ee exitError
		if !errors.As(err, &ee) || ee.code != 2 {
			t.Errorf("exit: %v", err)
		}
		return nil
	})
	if !strings.Contains(out, "from 3.4.0 to 4.") || !strings.Contains(out, `main.tf:15 tls_self_signed_cert.ca: "key_algorithm" is read-only`) {
		t.Fatalf("report:\n%s", out)
	}
}

// upgradeStdout runs f and returns what it printed to standard output.
func upgradeStdout(t *testing.T, f func() error) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() {
		var b bytes.Buffer
		_, _ = b.ReadFrom(r)
		done <- b.String()
	}()
	ferr := f()
	os.Stdout = old
	w.Close()
	if ferr != nil {
		t.Fatal(ferr)
	}
	return <-done
}
