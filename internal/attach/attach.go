// Package attach turns @path mentions in a prompt into attachments: the
// text of small text files, and images the model can see.
package attach

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
	"github.com/SomnaiseResearch/terrafy/internal/textsafe"
)

var mentionRE = regexp.MustCompile(`(?:^|\s)@([^\s]+)`)

// maxImage is the largest image a prompt attaches; providers refuse
// bigger ones (Anthropic at 5 MB).
const maxImage = 5 << 20

// imageTypes are the image formats every provider with image input reads.
var imageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// Mentions appends the content of files mentioned as @path to the
// prompt; images (PNG, JPEG, GIF, WebP up to 5 MB) come back as image
// parts for the model to see, such as an architecture diagram. Protected
// paths (state, credentials) and large or other binary files are skipped.
func Mentions(text, workDir string, protected func(string) bool) (string, []string, []llm.Part) {
	var attached []string
	var images []llm.Part
	var b strings.Builder
	b.WriteString(text)
	for _, m := range mentionRE.FindAllStringSubmatch(text, 10) {
		rel := strings.TrimRight(m[1], ".,;:!?)")
		abs := rel
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(workDir, rel)
		}
		st, err := os.Stat(abs)
		if err != nil || st.IsDir() || st.Size() > maxImage || (protected != nil && protected(abs)) {
			continue
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			continue
		}
		if mt := http.DetectContentType(data); imageTypes[mt] {
			images = append(images, llm.Part{Kind: llm.PartImage, MediaType: mt, Data: data})
			fmt.Fprintf(&b, "\n\n[image %s is attached]", rel)
			attached = append(attached, rel)
			continue
		}
		if st.Size() > 200_000 || bytes.IndexByte(data, 0) >= 0 {
			continue
		}
		content, _ := textsafe.Reveal(string(data))
		fmt.Fprintf(&b, "\n\n<file path=%q>\n%s\n</file>", rel, strings.TrimRight(content, "\n"))
		attached = append(attached, rel)
	}
	return b.String(), attached, images
}
