package scan

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// rdsTrivyReport is Trivy 0.67's report on rdsModule, cut to its finding
// about public access.
const rdsTrivyReport = `{"Results":[{"Target":"main.tf","Misconfigurations":[{"ID":"AVD-AWS-0180","AVDID":"AVD-AWS-0180",` +
	`"Title":"RDS Publicly Accessible","Message":"Instance has Public Access enabled",` +
	`"Resolution":"Remove the public endpoint from the RDS instance.","Severity":"HIGH",` +
	`"PrimaryURL":"https://avd.aquasec.com/misconfig/avd-aws-0180","Status":"FAIL",` +
	`"CauseMetadata":{"Resource":"aws_db_instance.db","StartLine":8,"EndLine":8}}]}]}`

const rdsModule = `resource "aws_db_instance" "db" {
  identifier        = "db"
  allocated_storage = 20
  engine            = "postgres"
  instance_class    = "db.t4g.micro"
  storage_encrypted = true
  # terrafy:ignore:TFY-AWS-006 internal test database behind a VPN
  publicly_accessible = true
}
`

// TestSuppressionByPackIDCoversOtherScanners: one reasoned comment with
// the pack's rule id accepts every scanner's report of the problem. The
// pack's finding must reach the merge for its id to be part of the group.
func TestSuppressionByPackIDCoversOtherScanners(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands in for trivy")
	}
	bin := t.TempDir()
	script := "#!/bin/sh\ncat <<'EOF'\n" + rdsTrivyReport + "\nEOF\n"
	if err := os.WriteFile(filepath.Join(bin, "trivy"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	dir := t.TempDir()
	scanRDS := func(src string) *Finding {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		rep := Run(context.Background(), dir, Options{Only: []string{"policy", "trivy"}, Env: Env{CacheDir: t.TempDir(), PolicyProfile: "baseline"}})
		if len(rep.Ran) != 2 {
			t.Fatalf("ran %v, errors %v", rep.Ran, rep.Errors)
		}
		for i, f := range rep.Findings {
			if f.Resource == "aws_db_instance.db" && f.Topic == "public storage access" {
				return &rep.Findings[i]
			}
		}
		return nil
	}
	if f := scanRDS(rdsModule); f != nil {
		t.Fatalf("the suppressed problem is still reported: %s %s, also %v", f.Tool, f.RuleID, f.Also)
	}
	// Without the comment, both scanners report it as one finding.
	f := scanRDS(strings.Replace(rdsModule, "  # terrafy:ignore:TFY-AWS-006 internal test database behind a VPN\n", "", 1))
	if f == nil || !slices.Contains(f.IDs(), "TFY-AWS-006") || !slices.Contains(f.IDs(), "AVD-AWS-0180") {
		t.Fatalf("want one finding from both scanners, got %+v", f)
	}
}
