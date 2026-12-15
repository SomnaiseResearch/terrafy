package terraform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCheckState: an older copy (backup newer, or a serial seen before)
// and a state from another history are reported; a normal state is not.
func TestCheckState(t *testing.T) {
	write := func(dir, name, lineage string, serial int) {
		t.Helper()
		body := `{"version":4,"lineage":"` + lineage + `","serial":` + itoa(serial) + `,"resources":[{"type":"aws_db_instance","instances":[{"attributes":{"password":"secret"}}]}]}`
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name    string
		state   [2]any
		backup  *[2]any
		seen    map[string]int
		want    string
		wantNot bool
	}{
		{"normal", [2]any{"aaaa-1111", 8}, &[2]any{"aaaa-1111", 7}, map[string]int{"aaaa-1111": 8}, "", true},
		{"older than backup", [2]any{"aaaa-1111", 640}, &[2]any{"aaaa-1111", 812}, nil, "serial 640) is older than its backup (serial 812)", false},
		{"other history", [2]any{"bbbb-2222", 3}, &[2]any{"aaaa-1111", 9}, nil, "comes from another history", false},
		{"seen newer", [2]any{"aaaa-1111", 5}, nil, map[string]int{"aaaa-1111": 9}, "Terrafy saw serial 9 of this state before", false},
	}
	for _, c := range cases {
		dir := t.TempDir()
		write(dir, "terraform.tfstate", c.state[0].(string), c.state[1].(int))
		if c.backup != nil {
			write(dir, "terraform.tfstate.backup", c.backup[0].(string), c.backup[1].(int))
		}
		id, warnings, ok := CheckState(dir, c.seen)
		if !ok || id.Lineage != c.state[0].(string) || id.Serial != c.state[1].(int) {
			t.Fatalf("%s: identity %+v ok %v", c.name, id, ok)
		}
		all := strings.Join(warnings, "\n")
		if c.wantNot && all != "" {
			t.Errorf("%s: unexpected warnings %q", c.name, all)
		}
		if c.want != "" && !strings.Contains(all, c.want) {
			t.Errorf("%s: no %q in %q", c.name, c.want, all)
		}
		if strings.Contains(all, "secret") {
			t.Errorf("%s: a warning shows state contents", c.name)
		}
	}
	if _, _, ok := CheckState(t.TempDir(), nil); ok {
		t.Error("a directory without state was checked")
	}
}

func itoa(n int) string {
	var b []byte
	if n == 0 {
		return "0"
	}
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
