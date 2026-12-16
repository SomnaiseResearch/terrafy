package gui

import "testing"

func TestParseStatus(t *testing.T) {
	out := "## main...origin/main [ahead 2]\nM  envs/prod/main.tf\n M modules/logs/main.tf\n?? notes.md\nR  old.tf -> new.tf\n"
	st := parseStatus(out)
	if st.Branch != "main" || st.Ahead != "ahead 2" || len(st.Files) != 4 {
		t.Fatalf("%+v", st)
	}
	if f := st.Files[0]; f.Path != "envs/prod/main.tf" || f.Index != "M" || f.Worktree != "" {
		t.Errorf("staged: %+v", f)
	}
	if f := st.Files[1]; f.Index != "" || f.Worktree != "M" {
		t.Errorf("unstaged: %+v", f)
	}
	if f := st.Files[2]; f.Index != "?" || f.Worktree != "?" {
		t.Errorf("untracked: %+v", f)
	}
	if f := st.Files[3]; f.Path != "new.tf" || f.Index != "R" {
		t.Errorf("renamed: %+v", f)
	}
	if st := parseStatus("## No commits yet on main\n"); st.Branch != "main" {
		t.Errorf("new repo: %+v", st)
	}
}
