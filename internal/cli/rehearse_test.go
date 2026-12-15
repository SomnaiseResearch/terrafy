package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestRehearseReadsTheBase: the merge base is found from a subdirectory and
// its files, not the working tree's, are written out for the rehearsal.
func TestRehearseReadsTheBase(t *testing.T) {
	r := newReviewRepo(t)
	r.write("envs/dev/main.tf", "# base\n")
	r.commit("base")
	r.git("checkout", "-q", "-b", "change")
	r.write("envs/dev/main.tf", "# change\n")
	r.write("envs/dev/new.tf", "# new\n")
	r.commit("change")
	top, mergeBase, err := gitMergeBase(context.Background(), filepath.Join(r.dir, "envs", "dev"), "main")
	if err != nil {
		t.Fatal(err)
	}
	if top != filepath.Clean(r.dir) && filepath.Base(top) != filepath.Base(r.dir) {
		t.Fatalf("top %s, repo %s", top, r.dir)
	}
	dst := t.TempDir()
	if err := extractRevision(context.Background(), top, mergeBase, dst); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dst, "envs", "dev", "main.tf"))
	if err != nil || string(data) != "# base\n" {
		t.Fatalf("base main.tf: %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(dst, "envs", "dev", "new.tf")); err == nil {
		t.Fatal("a file of the change appeared in the base")
	}
	if _, _, err := gitMergeBase(context.Background(), r.dir, "nope"); err == nil {
		t.Fatal("an unknown base was accepted")
	}
}
