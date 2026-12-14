package skills

import "testing"

func TestBuiltinSkillsParse(t *testing.T) {
	list, warnings := Load(t.TempDir(), t.TempDir(), false)
	if len(warnings) > 0 {
		t.Fatalf("warnings: %v", warnings)
	}
	if len(list) < 15 {
		t.Fatalf("only %d built-in skills", len(list))
	}
	for _, s := range list {
		if len(s.Description) > 1024 || len(s.Name) > 64 {
			t.Errorf("%s exceeds Agent Skills limits", s.Name)
		}
		if len(s.Body) < 200 {
			t.Errorf("%s has almost no content", s.Name)
		}
	}
}
