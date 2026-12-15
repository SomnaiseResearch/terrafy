// Package session persists conversations as append-only JSONL files so they
// can be resumed.
package session

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
)

// Entry is one line of a session file.
type Entry struct {
	Type    string        `json:"type"` // meta, message, usage, compaction, history
	Time    time.Time     `json:"time"`
	Meta    *Meta         `json:"meta,omitempty"`
	Message *llm.Message  `json:"message,omitempty"`
	Model   string        `json:"model,omitempty"`
	Usage   *llm.Usage    `json:"usage,omitempty"`
	Cost    float64       `json:"cost,omitempty"`
	Summary string        `json:"summary,omitempty"`
	History []llm.Message `json:"history,omitempty"`
	// ArchiveID and Archive hold one piece of content the agent removed
	// from its context, for recall after a resume.
	ArchiveID string `json:"archive_id,omitempty"`
	Archive   string `json:"archive,omitempty"`
}

// Meta describes a session.
type Meta struct {
	ID      string    `json:"id"`
	Root    string    `json:"root"`
	Model   string    `json:"model"`
	Created time.Time `json:"created"`
}

// Info summarizes a stored session for listings.
type Info struct {
	ID       string
	Path     string
	Title    string
	Model    string
	Updated  time.Time
	Messages int
	Cost     float64
}

// Session is an open session file.
type Session struct {
	ID   string
	Path string

	mu sync.Mutex
	f  *os.File
}

// ProjectDir returns the directory holding the sessions of a project root.
func ProjectDir(home, root string) string {
	key := strings.NewReplacer("/", "-", "\\", "-", ":", "").Replace(filepath.Clean(root))
	key = strings.Trim(key, "-")
	if key == "" {
		key = "root"
	}
	return filepath.Join(home, "sessions", key)
}

// NewID returns a sortable unique id.
func NewID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return time.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b[:])
}

// Create starts a new session file.
func Create(home, root, model string) (*Session, error) {
	dir := ProjectDir(home, root)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	id := NewID()
	path := filepath.Join(dir, id+".jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	s := &Session{ID: id, Path: path, f: f}
	err = s.write(Entry{Type: "meta", Meta: &Meta{ID: id, Root: root, Model: model, Created: time.Now().UTC()}})
	return s, err
}

// Open reopens a session for appending and returns its history.
func Open(path string) (*Session, []llm.Message, error) {
	history, _, err := Replay(path)
	if err != nil {
		return nil, nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, nil, err
	}
	// A crash can leave a torn last line without a newline; the next record
	// would join it and be lost on the next replay.
	if !endsWithNewline(path) {
		if _, err := f.WriteString("\n"); err != nil {
			f.Close()
			return nil, nil, err
		}
	}
	id := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	return &Session{ID: id, Path: path, f: f}, history, nil
}

// endsWithNewline reports whether a non-empty file ends with a newline;
// an empty or unreadable file counts as ending with one.
func endsWithNewline(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return true
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() == 0 {
		return true
	}
	b := make([]byte, 1)
	if _, err := f.ReadAt(b, st.Size()-1); err != nil {
		return true
	}
	return b[0] == '\n'
}

// Replay reads a session file and rebuilds the conversation.
func Replay(path string) ([]llm.Message, Info, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, Info{}, err
	}
	defer f.Close()
	info := Info{ID: strings.TrimSuffix(filepath.Base(path), ".jsonl"), Path: path}
	var history []llm.Message
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 256<<20)
	for sc.Scan() {
		var e Entry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			continue // a torn last line after a crash
		}
		if !e.Time.IsZero() {
			info.Updated = e.Time
		}
		switch e.Type {
		case "meta":
			if e.Meta != nil {
				info.Model = e.Meta.Model
			}
		case "message":
			if e.Message != nil {
				history = append(history, *e.Message)
				if info.Title == "" && e.Message.Role == llm.RoleUser {
					info.Title = titleOf(e.Message.Text())
				}
			}
		case "usage":
			info.Cost += e.Cost
			if e.Model != "" {
				info.Model = e.Model
			}
		case "compaction":
			history = []llm.Message{llm.UserText("This session continues from an earlier conversation that was compacted. Summary:\n\n<summary>\n" + e.Summary + "\n</summary>")}
		case "history":
			history = e.History
		}
	}
	info.Messages = len(history)
	return history, info, sc.Err()
}

func titleOf(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 70 {
		s = s[:67] + "..."
	}
	return s
}

// List returns the sessions of a project, newest first.
func List(home, root string) ([]Info, error) {
	dir := ProjectDir(home, root)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Info
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		_, info, err := Replay(filepath.Join(dir, e.Name()))
		if err != nil || info.Messages == 0 {
			continue
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out, nil
}

// Find resolves a session id (or unique prefix) of a project.
func Find(home, root, id string) (Info, error) {
	list, err := List(home, root)
	if err != nil {
		return Info{}, err
	}
	var hits []Info
	for _, s := range list {
		if s.ID == id {
			return s, nil
		}
		if strings.HasPrefix(s.ID, id) {
			hits = append(hits, s)
		}
	}
	switch len(hits) {
	case 0:
		return Info{}, fmt.Errorf("no session %q in this project", id)
	case 1:
		return hits[0], nil
	}
	return Info{}, fmt.Errorf("session id %q is ambiguous", id)
}

func (s *Session) write(e Entry) error {
	if e.Time.IsZero() {
		e.Time = time.Now().UTC()
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return errors.New("session closed")
	}
	_, err = s.f.Write(append(data, '\n'))
	return err
}

// RecordMessage implements agent.Recorder.
func (s *Session) RecordMessage(m llm.Message) error {
	return s.write(Entry{Type: "message", Message: &m})
}

// RecordUsage implements agent.Recorder.
func (s *Session) RecordUsage(model string, u llm.Usage, cost float64) error {
	return s.write(Entry{Type: "usage", Model: model, Usage: &u, Cost: cost})
}

// RecordCompaction implements agent.Recorder.
func (s *Session) RecordCompaction(summary string) error {
	return s.write(Entry{Type: "compaction", Summary: summary})
}

// RecordHistory stores a full history snapshot after the agent edited its context.
func (s *Session) RecordHistory(h []llm.Message) error {
	return s.write(Entry{Type: "history", History: h})
}

// RecordArchive stores content the agent removed from its context, so
// "recall" still works after a resume.
func (s *Session) RecordArchive(id, text string) error {
	return s.write(Entry{Type: "archive", ArchiveID: id, Archive: text})
}

// ReplayArchive reads the archived content of a session file by id.
func ReplayArchive(path string) map[string]string {
	out := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 256<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if !bytes.Contains(line, []byte(`"type":"archive"`)) {
			continue
		}
		var e Entry
		if json.Unmarshal(line, &e) == nil && e.ArchiveID != "" {
			out[e.ArchiveID] = e.Archive
		}
	}
	return out
}

// Close closes the file.
func (s *Session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return nil
	}
	err := s.f.Close()
	s.f = nil
	return err
}
