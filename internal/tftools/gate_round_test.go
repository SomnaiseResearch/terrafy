package tftools

import "testing"

func TestCompareRound(t *testing.T) {
	g := &Gate{}
	isNew, resolved := g.compareRound("m", map[string]string{"a": "main.tf", "b": "main.tf"}, []string{"main.tf"})
	if len(isNew) != 0 || resolved != 0 {
		t.Fatalf("first round: new %v resolved %d", isNew, resolved)
	}
	// b fixed, c introduced in a checked file, d in a file not checked before.
	isNew, resolved = g.compareRound("m", map[string]string{"a": "main.tf", "c": "main.tf", "d": "iam.tf"}, []string{"main.tf", "iam.tf"})
	if !isNew["c"] || isNew["a"] || isNew["d"] || resolved != 1 {
		t.Fatalf("second round: new %v resolved %d", isNew, resolved)
	}
	// Other modules are independent.
	isNew, _ = g.compareRound("other", map[string]string{"x": "main.tf"}, nil)
	if len(isNew) != 0 {
		t.Fatalf("other module: new %v", isNew)
	}
}
