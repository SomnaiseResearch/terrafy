package textsafe

import "testing"

func TestRevealAndUnreveal(t *testing.T) {
	// A zero-width space, a right-to-left override and the tag-encoded text "rm".
	in := "bucket = \"logs\"​ # ok‮\U000E0072\U000E006D"
	out, n := Reveal(in)
	want := "bucket = \"logs\"⟦U+200B⟧ # ok⟦U+202E⟧⟦hidden text: \"rm\"⟧"
	if out != want || n != 4 {
		t.Fatalf("Reveal = %q (%d)\nwant     %q", out, n, want)
	}
	if back := Unreveal("bucket = \"logs\"⟦U+200B⟧ # ok⟦U+202E⟧"); back != "bucket = \"logs\"​ # ok‮" {
		t.Fatalf("Unreveal = %q", back)
	}
	if s, n := Reveal("plain"); s != "plain" || n != 0 {
		t.Fatalf("plain text changed: %q %d", s, n)
	}
}
