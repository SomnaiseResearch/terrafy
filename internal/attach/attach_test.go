package attach

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
)

var png1x1 = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R', 0, 0, 0, 1, 0, 0, 0, 1, 8, 2, 0, 0, 0, 0x90, 0x77, 0x53, 0xde,
	0, 0, 0, 12, 'I', 'D', 'A', 'T', 0x08, 0xd7, 0x63, 0xf8, 0xcf, 0xc0, 0, 0, 0x03, 0x01, 0x01, 0x00, 0x18, 0xdd, 0x8d, 0xb0,
	0, 0, 0, 0, 'I', 'E', 'N', 'D', 0xae, 0x42, 0x60, 0x82}

// TestMentions: text files come inline, images as image parts (also above
// the 200 kB text limit), and protected, binary or too large files stay out.
func TestMentions(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.tf", []byte("resource \"null_resource\" \"x\" {}\n"))
	big := append(append([]byte{}, png1x1...), bytes.Repeat([]byte{0}, 300_000)...)
	write("big.png", big)
	write("huge.png", append(append([]byte{}, png1x1...), bytes.Repeat([]byte{0}, llm.MaxImage)...))
	write("tool.bin", []byte{0x7f, 'E', 'L', 'F', 0, 1})
	write("terraform.tfstate", []byte("{}"))
	text, attached, images := Mentions("see @main.tf, @big.png, @huge.png, @tool.bin and @terraform.tfstate", dir,
		func(p string) bool { return strings.HasSuffix(p, ".tfstate") })
	if strings.Join(attached, ",") != "main.tf,big.png" {
		t.Fatalf("attached %v", attached)
	}
	if len(images) != 1 || images[0].MediaType != "image/png" || len(images[0].Data) != len(big) {
		t.Fatalf("images %d", len(images))
	}
	if !strings.Contains(text, `<file path="main.tf">`) || !strings.Contains(text, "[image big.png is attached]") {
		t.Fatalf("text %q", text)
	}
}
