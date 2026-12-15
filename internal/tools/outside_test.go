package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBashOutsidePaths(t *testing.T) {
	root := t.TempDir()
	allowed := t.TempDir()
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.tf"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	env := &Env{Root: root, WorkDir: root, Allowed: []string{allowed}}
	describe := func(cmd string) Action {
		t.Helper()
		in, _ := json.Marshal(map[string]string{"command": cmd})
		a, err := BashTool{}.Describe(env, in)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	for cmd, wantOutside := range map[string]bool{
		"grep -rn acme " + other:                    true,
		"ls " + other + "/*.json":                   true,
		"cat main.tf":                               false,
		"grep -rn \"/aws/lambda\" .":                false, // a pattern, not a path
		"terraform fmt -check > /dev/null":          false,
		"ls " + allowed:                             false,
		"find " + root + " -name '*.tf'":            false,
		"curl -s https://registry.terraform.io/v1/": false,
		"cat ../" + filepath.Base(other) + "/x":     false, // does not exist
	} {
		a := describe(cmd)
		if got := len(a.Outside) > 0; got != wantOutside {
			t.Errorf("%s: outside = %v (%v), want %v", cmd, got, a.Outside, wantOutside)
		}
		if wantOutside && !strings.Contains(strings.Join(a.Reasons, " "), "outside the project") {
			t.Errorf("%s: risk %v reasons %v", cmd, a.Risk, a.Reasons)
		}
	}
}

func TestReadOutsideIsMarked(t *testing.T) {
	root := t.TempDir()
	env := &Env{Root: root, WorkDir: root}
	in, _ := json.Marshal(map[string]string{"path": "/etc/hosts"})
	a, err := ReadTool{}.Describe(env, in)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Outside) != 1 {
		t.Errorf("read outside the project not marked: %+v", a)
	}
}

func TestBashOutputMarksShownFilesRead(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("shell commands")
	}
	root := t.TempDir()
	long := "resource \"aws_s3_bucket\" \"a\" {\n  bucket = \"a\"\n}\n\nresource \"aws_s3_bucket\" \"b\" {\n  bucket = \"b\"\n}\n"
	files := map[string]string{"main.tf": long, "variables.tf": "variable \"name\" {\n  type = string\n}\n", "outputs.tf": "output \"x\" {\n  value = 1\n}\n"}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(cmd string) *Env {
		env := &Env{Root: root, WorkDir: root, Files: NewFileTracker()}
		in, _ := json.Marshal(map[string]string{"command": cmd})
		if r := (BashTool{}).Run(context.Background(), env, in); r.IsError {
			t.Fatalf("%s: %s", cmd, r.Content)
		}
		return env
	}
	read := func(env *Env, name string) bool { return env.Files.CheckFresh(filepath.Join(root, name)) == nil }

	env := run(`for f in *.tf; do echo "=== $f"; cat "$f"; done`)
	for name := range files {
		if !read(env, name) {
			t.Errorf("loop: %s not marked read", name)
		}
	}
	env = run("cat -n main.tf")
	if !read(env, "main.tf") || read(env, "variables.tf") {
		t.Errorf("cat -n: main.tf %v, variables.tf %v", read(env, "main.tf"), read(env, "variables.tf"))
	}
	env = run("head -3 main.tf")
	if read(env, "main.tf") {
		t.Error("partial output marked main.tf read")
	}
}

func TestScratchFilesInTmp(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("unix temp paths")
	}
	f, err := os.CreateTemp("/tmp", "terrafy-scratch-*.log")
	if err != nil {
		t.Skip("no /tmp")
	}
	f.Close()
	defer os.Remove(f.Name())
	sub, err := os.MkdirTemp("/tmp", "terrafy-scratch-dir-*")
	if err != nil {
		t.Skip("no /tmp")
	}
	defer os.RemoveAll(sub)
	nested := filepath.Join(sub, "x.log")
	_ = os.WriteFile(nested, []byte("x"), 0o644)
	root := t.TempDir()
	env := &Env{Root: root, WorkDir: root}
	describe := func(cmd string) Action {
		in, _ := json.Marshal(map[string]string{"command": cmd})
		a, _ := BashTool{}.Describe(env, in)
		return a
	}
	if a := describe("terraform init > " + f.Name() + " && tail -5 " + f.Name()); len(a.Outside) > 0 {
		t.Errorf("a scratch log in /tmp is outside: %v", a.Outside)
	}
	if a := describe("grep -r acme /tmp"); len(a.Outside) == 0 {
		t.Error("searching /tmp is not outside")
	}
	if a := describe("cat " + nested); len(a.Outside) == 0 {
		t.Error("a file deeper in /tmp is not outside")
	}
}

// A recursive search prints lines from protected files: they are hidden,
// in the shell and in the grep tool.
func TestSearchesHideProtectedFiles(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("shell commands")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "terraform.tfstate"), []byte(`{"password": "hunter2-secret"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte("# the secret lives in a vault\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	protected := func(p string) bool { return strings.HasSuffix(p, ".tfstate") }
	env := &Env{Root: root, WorkDir: root, Files: NewFileTracker(), Protected: protected}

	in, _ := json.Marshal(map[string]string{"command": "grep -rn secret ."})
	r := BashTool{}.Run(context.Background(), env, in)
	if strings.Contains(r.Content, "hunter2") || !strings.Contains(r.Content, "main.tf") || !strings.Contains(r.Content, "protected files") {
		t.Errorf("shell grep: %q", r.Content)
	}

	gin, _ := json.Marshal(map[string]any{"pattern": "secret", "path": "."})
	g := GrepTool{}.Run(context.Background(), env, gin)
	if strings.Contains(g.Content, "hunter2") || !strings.Contains(g.Content, "main.tf") {
		t.Errorf("grep tool: %q", g.Content)
	}
}

// A symlink inside the project is checked by its target.
func TestReadFollowsSymlinkForChecks(t *testing.T) {
	root := t.TempDir()
	other := t.TempDir()
	target := filepath.Join(other, "credentials")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "notes.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	env := &Env{Root: root, WorkDir: root}
	in, _ := json.Marshal(map[string]string{"path": "notes.txt"})
	a, err := ReadTool{}.Describe(env, in)
	if err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(target)
	found := false
	for _, p := range a.Paths {
		if p == real {
			found = true
		}
	}
	if !found || len(a.Outside) == 0 {
		t.Errorf("symlink target not checked: paths %v outside %v", a.Paths, a.Outside)
	}
}

// TestTopLevelDirsAsOperands: a top-level directory that a command
// searches or lists is outside the project; on Linux grep -r AKIA /home
// ran without asking. As text (tr '/' '_', a grep pattern) it is not.
func TestTopLevelDirsAsOperands(t *testing.T) {
	root := t.TempDir()
	env := &Env{Root: root, WorkDir: root}
	describe := func(cmd string) Action {
		in, _ := json.Marshal(map[string]string{"command": cmd})
		a, _ := BashTool{}.Describe(env, in)
		return a
	}
	for _, cmd := range []string{"grep -r AKIA /usr", "grep -rn -e AKIA /usr", "find / -name '*.pem'", "ls /", "du -sh /usr", "tar -czf x.tgz /usr", "rg AKIA /usr"} {
		if a := describe(cmd); len(a.Outside) == 0 {
			t.Errorf("%s: not outside", cmd)
		}
	}
	for _, cmd := range []string{"tr '/' '_' < notes.txt", "grep '/usr' main.tf", "grep -n /usr main.tf", "test -d /usr", "cut -d/ -f2 main.tf", "sed 's|/usr|/opt|' main.tf"} {
		if a := describe(cmd); len(a.Outside) > 0 {
			t.Errorf("%s: outside %v", cmd, a.Outside)
		}
	}
}
