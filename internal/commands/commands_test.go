package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadAndExpand(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	write := func(path, s string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, "commands", "tag.md"), "---\ndescription: Add the standard tags\nargument-hint: <module>\n---\nAdd Name, Environment and Project tags to every taggable resource in $1. Owner: $2.")
	write(filepath.Join(home, "commands", "review.md"), "# Review\nReview the module.")
	write(filepath.Join(root, ".terrafy", "commands", "review.md"), "Project review: $ARGUMENTS")
	write(filepath.Join(root, ".terrafy", "commands", "aws", "drift.md"), "Check drift.")

	list, warnings := Load(home, root, false)
	if len(warnings) > 0 || len(list) != 2 {
		t.Fatalf("untrusted: %d commands, warnings %v", len(list), warnings)
	}
	list, _ = Load(home, root, true)
	names := []string{}
	for _, c := range list {
		names = append(names, c.Name+"("+c.Source+")")
	}
	if got := strings.Join(names, " "); got != "aws:drift(project) review(project) tag(user)" {
		t.Fatalf("commands: %s", got)
	}
	tag, _ := Find(list, "tag")
	if tag.Description != "Add the standard tags" || tag.ArgHint != "<module>" {
		t.Fatalf("front matter: %+v", tag)
	}
	if got := tag.Expand("modules/vpc platform-team"); got != "Add Name, Environment and Project tags to every taggable resource in modules/vpc. Owner: platform-team." {
		t.Fatalf("expand: %q", got)
	}
	review, _ := Find(list, "review")
	if got := review.Expand("networking"); got != "Project review: networking" {
		t.Fatalf("expand: %q", got)
	}
	drift, _ := Find(list, "aws:drift")
	if got := drift.Expand("prod"); got != "Check drift.\n\nArguments: prod" {
		t.Fatalf("expand: %q", got)
	}
}
