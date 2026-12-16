package gui

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// The Files tab reads the project, never more: a path is resolved with its
// symlinks and must stay inside the project's root.

var skipDirs = map[string]bool{".git": true, ".terraform": true, "node_modules": true, ".terragrunt-cache": true, ".venv": true}

// maxPreview bounds a file the preview shows.
const maxPreview = 1 << 20

// root opens the project for reading: os.Root refuses every path that
// leaves it, with .. or through a symlink.
func (s *Session) root() (*os.Root, error) { return os.OpenRoot(s.app.Root) }

// local makes a path from the window relative and clean; "" is the root.
func local(rel string) (string, error) {
	rel = filepath.Clean(filepath.FromSlash(strings.TrimPrefix(rel, "/")))
	if rel == "." {
		return ".", nil
	}
	if !filepath.IsLocal(rel) {
		return "", errors.New("outside the project")
	}
	return rel, nil
}

type fileEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Dir  bool   `json:"dir"`
	Size int64  `json:"size,omitempty"`
}

func (s *Session) files(w http.ResponseWriter, r *http.Request) {
	rel := r.URL.Query().Get("dir")
	name, err := local(rel)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	root, err := s.root()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer root.Close()
	f, err := root.Open(name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	entries, err := f.ReadDir(-1)
	f.Close()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	out := []fileEntry{}
	for _, e := range entries {
		name := e.Name()
		if skipDirs[name] || name == ".DS_Store" {
			continue
		}
		fe := fileEntry{Name: name, Path: filepath.ToSlash(filepath.Join(rel, name)), Dir: e.IsDir()}
		if info, err := e.Info(); err == nil && !e.IsDir() {
			fe.Size = info.Size()
		}
		// State files hold secrets: the tree does not offer them.
		if strings.Contains(name, ".tfstate") {
			continue
		}
		out = append(out, fe)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	writeJSON(w, out)
}

func (s *Session) file(w http.ResponseWriter, r *http.Request) {
	rel := r.URL.Query().Get("path")
	if strings.Contains(filepath.Base(rel), ".tfstate") || s.app.Perms != nil && s.app.Perms.IsProtected(filepath.Join(s.app.Root, rel)) {
		http.Error(w, "this file is protected: it can hold secrets", http.StatusForbidden)
		return
	}
	name, err := local(rel)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	root, err := s.root()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer root.Close()
	info, err := root.Stat(name)
	if err != nil || info.IsDir() {
		http.Error(w, "not a file", http.StatusBadRequest)
		return
	}
	if info.Size() > maxPreview {
		http.Error(w, "too large to preview", http.StatusRequestEntityTooLarge)
		return
	}
	data, err := root.ReadFile(name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		http.Error(w, "a binary file", http.StatusUnsupportedMediaType)
		return
	}
	writeJSON(w, map[string]any{"path": rel, "content": string(data)})
}
