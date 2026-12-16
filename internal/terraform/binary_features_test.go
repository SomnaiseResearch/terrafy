package terraform

import "testing"

func TestFeatures(t *testing.T) {
	avail := func(b *Binary) map[string]bool {
		out := map[string]bool{}
		for _, f := range b.Features() {
			out[f.Name] = f.Available
		}
		return out
	}
	f := avail(&Binary{Name: "terraform", Version: "1.11.4"})
	if !f["virtual plans (terrafy diff, tf_diff, reviews)"] || f["imports by resource identity (terrafy split)"] || !f["removed blocks (terrafy split)"] {
		t.Errorf("1.11: %v", f)
	}
	f = avail(&Binary{Name: "tofu", Version: "1.11.0"})
	if f["virtual plans (terrafy diff, tf_diff, reviews)"] || f["write-only arguments (password_wo)"] {
		t.Errorf("tofu: %v", f)
	}
	f = avail(&Binary{Name: "terraform", Version: "1.6.0"})
	if f["removed blocks (terrafy split)"] {
		t.Errorf("1.6: %v", f)
	}
}
