//go:build !windows

package cost

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fixture = `{
 "version": "0.2",
 "currency": "USD",
 "projects": [{
   "name": "plan",
   "diff": {"resources": [
     {"name": "aws_db_instance.app", "monthlyCost": "12.41"},
     {"name": "aws_nat_gateway.main", "monthlyCost": "32.85"},
     {"name": "aws_instance.old", "monthlyCost": "-8.47"},
     {"name": "aws_iam_role.app", "monthlyCost": "0"}
   ]}
 }],
 "totalMonthlyCost": "124.79",
 "pastTotalMonthlyCost": "88.00",
 "diffTotalMonthlyCost": "36.79"
}`

// A fake infracost on PATH prints a breakdown in Infracost's JSON format.
func TestFromPlanWithFakeInfracost(t *testing.T) {
	bin := t.TempDir()
	data := filepath.Join(bin, "out.json")
	if err := os.WriteFile(data, []byte(fixture), 0o644); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ncat " + data + "\n"
	if err := os.WriteFile(filepath.Join(bin, "infracost"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("INFRACOST_API_KEY", "test")
	if !Available() {
		t.Fatal("not available with binary and key")
	}
	e, err := FromPlan(context.Background(), "plan.json")
	if err != nil {
		t.Fatal(err)
	}
	s := e.Summary()
	for _, want := range []string{
		"Cost: +36.79 USD per month (88.00 to 124.79)",
		"Largest changes: aws_nat_gateway.main +32.85, aws_db_instance.app +12.41, aws_instance.old -8.47",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("summary lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "aws_iam_role.app") {
		t.Errorf("a free resource is listed: %s", s)
	}
}

func TestAvailableNeedsKey(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "infracost"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("INFRACOST_API_KEY", "")
	t.Setenv("HOME", t.TempDir())
	if Available() {
		t.Error("available without an API key")
	}
}
