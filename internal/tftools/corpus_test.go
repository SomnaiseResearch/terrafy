package tftools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/policy"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// TestCorpusOffline runs the gate's offline analyses on every module
// directory listed in the file that TERRAFY_CORPUS names: the gate runs
// them on every turn, so no configuration may panic or take long.
func TestCorpusOffline(t *testing.T) {
	list := os.Getenv("TERRAFY_CORPUS")
	if list == "" {
		t.Skip("set TERRAFY_CORPUS to a file listing module directories")
	}
	data, err := os.ReadFile(list)
	if err != nil {
		t.Fatal(err)
	}
	eng, err := policy.Default(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	type took struct {
		what string
		d    time.Duration
	}
	var slow []took
	stats := map[string]int{}
	run := func(dir, what string, f func()) {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("%s: %s panicked: %v\n%s", dir, what, r, debug.Stack())
			}
		}()
		start := time.Now()
		f()
		slow = append(slow, took{what + " " + dir, time.Since(start)})
	}
	for _, dir := range strings.Fields(string(data)) {
		var m *terraform.Module
		run(dir, "ScanModule", func() {
			var err error
			if m, err = terraform.ScanModule(dir); err != nil {
				stats["ScanModule error"]++
				m = nil
			}
		})
		if m != nil {
			run(dir, "CheckStructure", func() {
				stats["structure issues"] += len(terraform.CheckStructure(m, false)) + len(terraform.CheckStructure(m, true))
			})
			run(dir, "CheckFile", func() {
				for _, name := range m.Files {
					if src, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
						stats["file issues"] += len(terraform.CheckFile(filepath.Join(dir, name), src, m, nil))
					}
				}
			})
		}
		run(dir, "policy", func() {
			in, err := policy.FromConfig(dir)
			if err != nil {
				stats["FromConfig error"]++
				return
			}
			fs, err := eng.Eval(context.Background(), in, "cis")
			if err != nil {
				stats["Eval error"]++
				return
			}
			stats["policy findings"] += len(fs)
		})
		run(dir, "conventions", func() {
			if ws, err := terraform.Scan(dir); err == nil {
				stats["convention lines"] += len(terraform.LearnConventions(ws).Lines)
			}
		})
	}
	sort.Slice(slow, func(i, j int) bool { return slow[i].d > slow[j].d })
	for i := 0; i < 8 && i < len(slow); i++ {
		t.Logf("slow: %v %s", slow[i].d, slow[i].what)
		if slow[i].d > 10*time.Second {
			t.Errorf("%s took %v", slow[i].what, slow[i].d)
		}
	}
	var keys []string
	for k := range stats {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s %d", k, stats[k]))
	}
	t.Logf("%s", strings.Join(parts, ", "))
}
