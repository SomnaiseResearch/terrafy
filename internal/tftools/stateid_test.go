package tftools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestStateSerialsAreRemembered: after a plan the engine remembers the
// state's serial, so putting an older copy back later is reported even
// without a backup file.
func TestStateSerialsAreRemembered(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	e := &Engine{Home: home}
	state := func(serial string) {
		if err := os.WriteFile(filepath.Join(dir, "terraform.tfstate"), []byte(`{"version":4,"lineage":"aaaa-1111","serial":`+serial+`}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	state("12")
	if w := e.StateWarnings(dir); len(w) != 0 {
		t.Fatalf("a first look warned: %v", w)
	}
	e.RecordState(dir)
	state("7")
	w := e.StateWarnings(dir)
	if len(w) != 1 || !strings.Contains(w[0], "Terrafy saw serial 12") {
		t.Fatalf("warnings %v", w)
	}
	e.RecordState(dir)
	if data, _ := os.ReadFile(filepath.Join(home, "state-serials.json")); !strings.Contains(string(data), `"aaaa-1111":12`) {
		t.Fatalf("an older serial replaced the newer one: %s", data)
	}
	if !strings.HasPrefix(stateMark(w), "STATE WARNING") || stateMark(nil) != "" {
		t.Fatal("summary mark")
	}
}
