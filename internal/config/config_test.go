package config

import "testing"

func TestStandardsChecked(t *testing.T) {
	for _, c := range []struct {
		s    Standards
		want bool
	}{
		{Standards{}, false},
		{Standards{Protected: []string{"envs/prod"}}, false},
		{Standards{RequireCMK: true}, true},
		{Standards{AllowedModuleSources: []string{"app.terraform.io/acme/*"}}, true},
		{Standards{RequiredTags: []string{"Owner"}}, true},
	} {
		if got := c.s.Checked(); got != c.want {
			t.Errorf("%+v: %v", c.s, got)
		}
	}
}
