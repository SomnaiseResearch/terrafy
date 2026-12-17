package iamsim

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"testing"
	"time"
)

// TestCorpus loads every module directory listed in the file that
// TERRAFY_IAMSIM_CORPUS names and checks the requirements of each: the
// gate runs them on every turn, so no configuration may panic or take
// long.
func TestCorpus(t *testing.T) {
	list := os.Getenv("TERRAFY_IAMSIM_CORPUS")
	if list == "" {
		t.Skip("set TERRAFY_IAMSIM_CORPUS to a file listing module directories")
	}
	data, err := os.ReadFile(list)
	if err != nil {
		t.Fatal(err)
	}
	dirs := strings.Fields(string(data))
	var loaded, failed, principals, reqs int
	type slow struct {
		dir string
		d   time.Duration
	}
	var slowest []slow
	errs := map[string]int{}
	for _, dir := range dirs {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: panic: %v\n%s", dir, r, debug.Stack())
				}
			}()
			start := time.Now()
			m, err := Load(dir, filepath.Dir(dir))
			if err != nil {
				failed++
				msg := err.Error()
				if i := strings.Index(msg, ": "); i >= 0 {
					msg = msg[i+2:]
				}
				if len(msg) > 60 {
					msg = msg[:60]
				}
				errs[msg]++
				return
			}
			loaded++
			principals += len(m.Principals)
			rs := append(m.Requirements(), m.NetworkRequirements()...)
			reqs += len(rs)
			if os.Getenv("TERRAFY_IAMSIM_CORPUS_SHOW") != "" {
				for _, r := range rs {
					t.Logf("REQ %s | %v | %s", dir, r.Blocking, r.Text)
				}
			}
			for p := range m.Principals {
				for _, a := range []string{"s3:GetObject", "sqs:SendMessage", "kms:Decrypt"} {
					_, _ = m.Simulate(p, a, "")
				}
			}
			slowest = append(slowest, slow{dir, time.Since(start)})
		}()
	}
	sort.Slice(slowest, func(i, j int) bool { return slowest[i].d > slowest[j].d })
	for i := 0; i < 5 && i < len(slowest); i++ {
		t.Logf("slow: %v %s", slowest[i].d, slowest[i].dir)
		if slowest[i].d > 5*time.Second {
			t.Errorf("%s took %v", slowest[i].dir, slowest[i].d)
		}
	}
	t.Logf("%d dirs: %d loaded, %d not parsed, %d principals, %d requirements", len(dirs), loaded, failed, principals, reqs)
	for msg, n := range errs {
		if n > 20 {
			t.Logf("not parsed (%d): %s", n, msg)
		}
	}
}
