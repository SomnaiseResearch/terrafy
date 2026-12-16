// Terrafy Desktop is Terrafy's graphical interface as an app: a native
// window (the system's web view) around the same agent, tools, quality
// gate and configuration as the terrafy command, which stays as it is.
// Nothing listens on the network: the window calls the session directly
// and receives its events.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/menu/keys"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/SomnaiseResearch/terrafy/internal/app"
	"github.com/SomnaiseResearch/terrafy/internal/buildinfo"
	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/gui"
	"github.com/SomnaiseResearch/terrafy/internal/session"
)

func main() {
	d := &Desktop{home: config.HomeDir()}
	if len(os.Args) > 1 {
		if abs, err := filepath.Abs(os.Args[1]); err == nil {
			d.first = abs
		}
	}
	err := wails.Run(&options.App{
		Title:            "Terrafy",
		Width:            1440,
		Height:           920,
		MinWidth:         960,
		MinHeight:        640,
		BackgroundColour: &options.RGBA{R: 17, G: 17, B: 20, A: 255},
		AssetServer:      &assetserver.Options{Assets: gui.Assets()},
		OnStartup:        d.startup,
		OnShutdown:       d.shutdown,
		Bind:             []interface{}{d},
		Menu:             d.menu(),
		Mac: &mac.Options{
			TitleBar:   mac.TitleBarHidden(),
			Appearance: mac.NSAppearanceNameDarkAqua,
			// The window's own colour shows under the hidden title bar
			// (full screen); the page paints the rest.
			WebviewIsTransparent: true,
			About:                &mac.AboutInfo{Title: "Terrafy", Message: "The Terraform agent, version " + buildinfo.Version},
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "Terrafy:", err)
		os.Exit(1)
	}
}

// Desktop is what the window calls (window.go.main.Desktop).
type Desktop struct {
	ctx   context.Context
	home  string
	first string // a project named on the command line

	mu    sync.Mutex
	sess  *gui.Session
	terms terminals
}

func (d *Desktop) startup(ctx context.Context) { d.ctx = ctx }

func (d *Desktop) shutdown(context.Context) {
	d.closeTerminals()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sess != nil {
		d.sess.Close()
	}
}

func (d *Desktop) menu() *menu.Menu {
	m := menu.NewMenu()
	m.Append(menu.AppMenu())
	file := m.AddSubmenu("File")
	file.AddText("Open Project...", keys.CmdOrCtrl("o"), func(*menu.CallbackData) {
		runtime.EventsEmit(d.ctx, "desktop", `{"kind":"openProject"}`)
	})
	file.AddText("New Conversation", keys.CmdOrCtrl("n"), func(*menu.CallbackData) {
		runtime.EventsEmit(d.ctx, "desktop", `{"kind":"newConversation"}`)
	})
	file.AddText("Search...", keys.CmdOrCtrl("k"), func(*menu.CallbackData) {
		runtime.EventsEmit(d.ctx, "desktop", `{"kind":"search"}`)
	})
	file.AddText("Choose Model...", keys.CmdOrCtrl("m"), func(*menu.CallbackData) {
		runtime.EventsEmit(d.ctx, "desktop", `{"kind":"chooseModel"}`)
	})
	file.AddText("Terminal", keys.CmdOrCtrl("j"), func(*menu.CallbackData) {
		runtime.EventsEmit(d.ctx, "desktop", `{"kind":"terminal"}`)
	})
	file.AddText("Settings...", keys.CmdOrCtrl(","), func(*menu.CallbackData) {
		runtime.EventsEmit(d.ctx, "desktop", `{"kind":"settings"}`)
	})
	m.Append(menu.EditMenu())
	m.Append(menu.WindowMenu())
	return m
}

// Start describes what the window shows first: the project named on the
// command line, else the projects opened before.
type Start struct {
	Project string            `json:"project"`
	Recent  []string          `json:"recent"`
	Version string            `json:"version"`
	Prefs   map[string]string `json:"prefs"`
}

// Start is called when the window loads.
func (d *Desktop) Start() Start {
	s := Start{Recent: d.recent(), Version: buildinfo.Version, Prefs: d.state().Prefs}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sess != nil {
		s.Project = d.sess.Root()
	} else if d.first != "" {
		s.Project = d.first
		d.first = ""
	}
	return s
}

// ChooseProject asks for a folder with the system's dialog.
func (d *Desktop) ChooseProject() (string, error) {
	return runtime.OpenDirectoryDialog(d.ctx, runtime.OpenDialogOptions{Title: "Open a Terraform project", CanCreateDirectories: true})
}

// Opened is the outcome of opening a conversation: open, or what it needs
// first (trust, a model).
type Opened struct {
	Status  string         `json:"status"` // open, trust, model
	Root    string         `json:"root"`
	Session string         `json:"session,omitempty"`
	Title   string         `json:"title,omitempty"`
	Models  []gui.ModelRow `json:"models,omitempty"`
}

// Project is a folder opened before, with its conversations.
type Project struct {
	Root     string         `json:"root"`
	Name     string         `json:"name"`
	Sessions []Conversation `json:"sessions"`
}

// Conversation is one saved session of a project.
type Conversation struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Updated  int64  `json:"updated"`
	Messages int    `json:"messages"`
}

// Projects lists the folders opened before, newest first, each with its
// conversations, newest first.
func (d *Desktop) Projects() []Project {
	var out []Project
	for _, root := range d.recent() {
		p := Project{Root: root, Name: filepath.Base(root), Sessions: []Conversation{}}
		if list, err := session.List(d.home, root); err == nil {
			for _, s := range list {
				if s.Messages == 0 {
					continue
				}
				p.Sessions = append(p.Sessions, Conversation{ID: s.ID, Title: strings.TrimSpace(s.Title), Updated: s.Updated.Unix(), Messages: s.Messages})
			}
		}
		slices.SortFunc(p.Sessions, func(a, b Conversation) int { return int(b.Updated - a.Updated) })
		out = append(out, p)
	}
	return out
}

// Open starts a conversation in a project: a saved one by its id, else a
// new one. A folder the user has not trusted yet, and a missing model
// (Terrafy has no default), are asked first.
func (d *Desktop) Open(dir, id string) (Opened, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Opened{}, err
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return Opened{}, fmt.Errorf("%s is not a folder", abs)
	}
	loaded, err := config.Load(config.Options{Cwd: abs})
	if err != nil {
		return Opened{}, err
	}
	root := loaded.ProjectRoot
	if !config.IsTrusted(loaded.HomeDir, root) {
		return Opened{Status: "trust", Root: root}, nil
	}
	if loaded.Config.Model == "" {
		ctx, cancel := context.WithTimeout(d.ctx, 25*time.Second)
		defer cancel()
		return Opened{Status: "model", Root: root, Models: gui.ModelList(ctx, loaded.Config, loaded.HomeDir)}, nil
	}
	sess, err := gui.Start(d.ctx, app.Options{Cwd: abs, Trust: true, Mode: loaded.Config.Permissions.Mode, Resume: id}, func(data []byte) {
		runtime.EventsEmit(d.ctx, "terrafy", string(data))
	})
	if err != nil {
		return Opened{}, err
	}
	d.mu.Lock()
	old := d.sess
	d.sess = sess
	d.mu.Unlock()
	if old != nil {
		old.Close()
	}
	d.remember(root)
	runtime.WindowSetTitle(d.ctx, "Terrafy · "+filepath.Base(root))
	return Opened{Status: "open", Root: root, Session: sess.ID(), Title: sess.Title()}, nil
}

// SetPref keeps an interface preference (theme, sidebar).
func (d *Desktop) SetPref(key, value string) error {
	st := d.state()
	if st.Prefs == nil {
		st.Prefs = map[string]string{}
	}
	st.Prefs[key] = value
	return d.save(st)
}

// SetTheme gives the window the page's background colour, which shows
// where the page does not reach (under the title bar in full screen).
func (d *Desktop) SetTheme(dark bool) {
	if dark {
		runtime.WindowSetBackgroundColour(d.ctx, 17, 17, 20, 255)
	} else {
		runtime.WindowSetBackgroundColour(d.ctx, 255, 255, 255, 255)
	}
}

// Reveal shows a folder or file in the system's file manager.
func (d *Desktop) Reveal(path string) error {
	if goruntime.GOOS == "darwin" {
		return exec.Command("open", "-R", path).Start()
	}
	return exec.Command("xdg-open", filepath.Dir(path)).Start()
}

// Attention is called when a turn ends while the window is in the
// background. The window is not raised: that would take the focus from
// what the user does meanwhile; the sidebar marks the conversation.
func (d *Desktop) Attention() error { return nil }

// AttachFiles asks for files to mention in a prompt (diagrams, plans,
// policies) and returns them relative to the project when they are in it.
func (d *Desktop) AttachFiles() ([]string, error) {
	paths, err := runtime.OpenMultipleFilesDialog(d.ctx, runtime.OpenDialogOptions{Title: "Attach files"})
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	root := ""
	if d.sess != nil {
		root = d.sess.Root()
	}
	d.mu.Unlock()
	for i, p := range paths {
		if root != "" {
			if r, err := filepath.Rel(root, p); err == nil && !strings.HasPrefix(r, "..") {
				paths[i] = r
			}
		}
	}
	return paths, nil
}

// Trust records that the user trusts a project folder.
func (d *Desktop) Trust(root string) error { return config.SetTrusted(d.home, root, true) }

// ChooseModel keeps a model as the user's, for every project.
func (d *Desktop) ChooseModel(model string) error {
	model = strings.TrimSpace(model)
	if !strings.Contains(model, "/") {
		return errors.New("name the model as provider/model")
	}
	return config.SetUserValue(d.home, "model", model)
}

// Call runs one request of the window against the session.
func (d *Desktop) Call(method, path, body string) (string, error) {
	d.mu.Lock()
	sess := d.sess
	d.mu.Unlock()
	if sess == nil {
		return "", errors.New("no project is open")
	}
	status, out := sess.Call(method, path, []byte(body))
	if status >= 400 {
		return "", errors.New(string(out))
	}
	return string(out), nil
}

// Backlog returns the session's events so far, for a window that loads.
func (d *Desktop) Backlog() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sess == nil {
		return nil
	}
	return d.sess.Backlog()
}

// desktop.json in Terrafy's home keeps the projects opened before and the
// interface's preferences.
type state struct {
	Recent []string          `json:"recent"`
	Prefs  map[string]string `json:"prefs,omitempty"`
}

func (d *Desktop) stateFile() string { return filepath.Join(d.home, "desktop.json") }

func (d *Desktop) state() state {
	var s state
	if data, err := os.ReadFile(d.stateFile()); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	if s.Prefs == nil {
		s.Prefs = map[string]string{}
	}
	return s
}

func (d *Desktop) save(s state) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(d.home, 0o755); err != nil {
		return err
	}
	return os.WriteFile(d.stateFile(), data, 0o644)
}

func (d *Desktop) recent() []string {
	var out []string
	for _, p := range d.state().Recent {
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			out = append(out, p)
		}
	}
	return out
}

func (d *Desktop) remember(root string) {
	st := d.state()
	list := append([]string{root}, slices.DeleteFunc(d.recent(), func(p string) bool { return p == root })...)
	if len(list) > 12 {
		list = list[:12]
	}
	st.Recent = list
	_ = d.save(st)
}
