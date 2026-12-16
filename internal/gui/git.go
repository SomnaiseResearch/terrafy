package gui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

// The Git tab: status, diffs, staging and commits in the project's
// repository, with the user's Git configuration, identity, signing and
// hooks. Paths are passed after "--"; diffs use no external drivers.

type gitFile struct {
	Path     string `json:"path"`
	Index    string `json:"index"`    // status in the index: M, A, D, R, ?
	Worktree string `json:"worktree"` // status in the working tree
}

type gitStatus struct {
	Repo   bool      `json:"repo"`
	Branch string    `json:"branch"`
	Ahead  string    `json:"ahead,omitempty"`
	Files  []gitFile `json:"files"`
}

func (s *Session) git(ctx context.Context, args ...string) (string, error) {
	return s.gitIn(ctx, "", args...)
}

// gitIn runs git with stdin; the arguments are fixed words and paths
// that git status itself named, never text from the window.
func (s *Session) gitIn(ctx context.Context, stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.quotepath=off", "-c", "color.ui=false"}, args...)...)
	cmd.Dir = s.app.Root
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(msg)
	}
	return string(out), nil
}

// parseStatus reads git status --porcelain=v1 -b.
func parseStatus(out string) gitStatus {
	st := gitStatus{Repo: true, Files: []gitFile{}}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "## ") {
			head := strings.TrimPrefix(line, "## ")
			if i := strings.Index(head, "..."); i >= 0 {
				st.Branch = head[:i]
				if j := strings.Index(head, " ["); j >= 0 {
					st.Ahead = strings.Trim(head[j+1:], "[]")
				}
			} else {
				head = strings.TrimPrefix(head, "No commits yet on ")
				st.Branch = strings.Fields(head + " ")[0]
			}
			continue
		}
		if len(line) < 4 {
			continue
		}
		path := line[3:]
		if i := strings.Index(path, " -> "); i >= 0 {
			path = path[i+4:]
		}
		st.Files = append(st.Files, gitFile{Path: strings.Trim(path, `"`), Index: strings.TrimSpace(line[:1]), Worktree: strings.TrimSpace(line[1:2])})
	}
	return st
}

// known returns the paths of the current git status that the window
// asked for: the window names files, and only those git lists are used.
func (s *Session) known(ctx context.Context, asked ...string) ([]string, error) {
	out, err := s.git(ctx, "status", "--porcelain=v1", "-b", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, a := range asked {
		want[a] = true
	}
	var paths []string
	for _, f := range parseStatus(out).Files {
		if want[f.Path] {
			paths = append(paths, f.Path)
		}
	}
	if len(paths) == 0 {
		return nil, errors.New("git does not list that file as changed")
	}
	return paths, nil
}

func (s *Session) gitStatus(w http.ResponseWriter, r *http.Request) {
	out, err := s.git(r.Context(), "status", "--porcelain=v1", "-b", "--untracked-files=all")
	if err != nil {
		writeJSON(w, gitStatus{Repo: false, Files: []gitFile{}})
		return
	}
	writeJSON(w, parseStatus(out))
}

func (s *Session) gitDiff(w http.ResponseWriter, r *http.Request) {
	paths, err := s.known(r.Context(), r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	path := paths[0]
	args := []string{"diff", "--no-ext-diff", "--no-textconv"}
	if r.URL.Query().Get("staged") == "1" {
		args = append(args, "--cached")
	}
	out, err := s.git(r.Context(), append(args, "--", path)...)
	if err == nil && out == "" {
		// An untracked file: show it whole.
		out, _ = s.git(r.Context(), "diff", "--no-ext-diff", "--no-textconv", "--no-index", "--", "/dev/null", path)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]string{"diff": out})
}

func (s *Session) gitStage(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Paths   []string `json:"paths"`
		Unstage bool     `json:"unstage"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in); err != nil || len(in.Paths) == 0 {
		http.Error(w, "no paths", http.StatusBadRequest)
		return
	}
	paths, err := s.known(r.Context(), in.Paths...)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	args := append([]string{"add", "--"}, paths...)
	if in.Unstage {
		args = append([]string{"restore", "--staged", "--"}, paths...)
	}
	if _, err := s.git(r.Context(), args...); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Session) gitCommit(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Message string `json:"message"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in); err != nil || strings.TrimSpace(in.Message) == "" {
		http.Error(w, "write a commit message", http.StatusBadRequest)
		return
	}
	// The message goes on stdin, not as an argument.
	out, err := s.gitIn(r.Context(), in.Message, "commit", "-F", "-")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]string{"output": strings.TrimSpace(out)})
}
