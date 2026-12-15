package terraform

import (
	"strings"
	"testing"
)

// TestCompareContract covers the changes the review test does not: a lost
// default, a changed type and removed moved blocks; an unchanged interface
// reports nothing.
func TestCompareContract(t *testing.T) {
	before := &Module{Moved: 2, Variables: []Variable{
		{Name: "size", Type: "number", HasDefault: true, Default: "2"},
		{Name: "tags", Type: "map(string)", HasDefault: true, Default: "{}"},
	}}
	after := &Module{Moved: 1, Variables: []Variable{
		{Name: "size", Type: "number"},
		{Name: "tags", Type: "map(any)", HasDefault: true, Default: "{ }"},
	}}
	var got []string
	for _, c := range CompareContract(before, after) {
		got = append(got, c.Message)
	}
	all := strings.Join(got, "\n")
	for _, want := range []string{
		"variable `size` lost its default",
		"variable `tags` changed its type from `map(string)` to `map(any)`",
		"1 moved block(s) were removed",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in\n%s", want, all)
		}
	}
	if strings.Contains(all, "changed its default") {
		t.Errorf("a default that only changed its layout was reported:\n%s", all)
	}
	if n := len(CompareContract(before, before)); n != 0 {
		t.Errorf("an unchanged interface reported %d changes", n)
	}
}
