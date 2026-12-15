package session

import (
	"os"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
)

// TestOpenAfterTornLine: the first record written after a crash must not
// join the torn last line.
func TestOpenAfterTornLine(t *testing.T) {
	dir := t.TempDir()
	s, err := Create(dir, "/p", "m")
	if err != nil {
		t.Fatal(err)
	}
	_ = s.RecordMessage(llm.UserText("first"))
	s.Close()
	f, _ := os.OpenFile(s.Path, os.O_WRONLY|os.O_APPEND, 0o600)
	f.WriteString(`{"type":"message","message":{"role":"user","par`)
	f.Close()
	s2, _, err := Open(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	_ = s2.RecordMessage(llm.UserText("after the crash"))
	s2.Close()
	h, _, err := Replay(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	if len(h) != 2 || h[1].Text() != "after the crash" {
		t.Fatalf("history after a torn line: %d messages", len(h))
	}
}

// TestArchiveSurvivesResume: content the agent removed from its context
// can be recalled after the session is resumed.
func TestArchiveSurvivesResume(t *testing.T) {
	s, err := Create(t.TempDir(), "/p", "m")
	if err != nil {
		t.Fatal(err)
	}
	_ = s.RecordArchive("call_1", "plan output")
	_ = s.RecordArchive("summary-1", "old messages")
	s.Close()
	got := ReplayArchive(s.Path)
	if got["call_1"] != "plan output" || got["summary-1"] != "old messages" {
		t.Fatalf("archive after replay: %v", got)
	}
}
