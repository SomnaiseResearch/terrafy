package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
	"github.com/SomnaiseResearch/terrafy/internal/llm/mock"
	"os"
	"path/filepath"
)

// TestRunSendsImagesAndDropImagesRemovesThem: images given to Run reach
// the model in the user message; DropImages leaves a note in their place,
// so a model that refused them is not sent them again.
func TestRunSendsImagesAndDropImagesRemovesThem(t *testing.T) {
	a, p, _, _ := newTestAgent(t, mock.Turn{Text: "It shows a VPC with two subnets."})
	img := llm.Part{Kind: llm.PartImage, MediaType: "image/png", Data: []byte("png bytes")}
	if err := a.Run(context.Background(), "what does this diagram show?", img); err != nil {
		t.Fatal(err)
	}
	if len(p.Requests) == 0 {
		t.Fatal("no request")
	}
	last := p.Requests[0].Messages[len(p.Requests[0].Messages)-1]
	var kinds []string
	for _, part := range last.Parts {
		kinds = append(kinds, string(part.Kind))
	}
	if strings.Join(kinds, ",") != "text,image" || last.Parts[1].MediaType != "image/png" {
		t.Fatalf("user message parts %v", kinds)
	}
	if n := a.DropImages(); n != 1 {
		t.Fatalf("dropped %d images", n)
	}
	for _, m := range a.History() {
		for _, part := range m.Parts {
			if part.Kind == llm.PartImage {
				t.Fatal("an image stayed in the history")
			}
			if strings.Contains(part.Text, "the model could not read it") {
				return
			}
		}
	}
	t.Fatal("no note where the image was")
}

// TestToolImagesFollowTheResults: an image the read tool returns reaches
// the model in the next request, after the tool result of its call.
func TestToolImagesFollowTheResults(t *testing.T) {
	a, p, dir, _ := newTestAgent(t,
		mock.Turn{Calls: []mock.Call{{Name: "read", Input: map[string]any{"path": "diagram.png"}}}},
		mock.Turn{Text: "It shows a load balancer."})
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R', 0, 0, 0, 1, 0, 0, 0, 1, 8, 2, 0, 0, 0, 0x90, 0x77, 0x53, 0xde}
	if err := os.WriteFile(filepath.Join(dir, "diagram.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.Run(context.Background(), "implement diagram.png"); err != nil {
		t.Fatal(err)
	}
	if len(p.Requests) < 2 {
		t.Fatalf("%d requests", len(p.Requests))
	}
	msgs := p.Requests[1].Messages
	last := msgs[len(msgs)-1]
	var kinds []string
	for _, part := range last.Parts {
		kinds = append(kinds, string(part.Kind))
	}
	// The context meter of self-managed context may follow.
	if !strings.HasPrefix(strings.Join(kinds, ","), "tool_result,text,image") {
		t.Fatalf("parts after the read: %v", kinds)
	}
}
