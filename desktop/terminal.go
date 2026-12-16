package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"

	"github.com/creack/pty"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Terminals are the integrated terminal's shells: the user's own login
// shell in the project, as in a terminal app. Their output goes to the
// window only, never to the model.
type terminals struct {
	mu   sync.Mutex
	next int
	open map[string]*shell
}

type shell struct {
	cmd *exec.Cmd
	f   *os.File
}

// TermStart starts a shell in the open project (or the home folder) with
// the window's size and streams its output as "term" events.
func (d *Desktop) TermStart(cols, rows int) (string, error) {
	dir, _ := os.UserHomeDir()
	d.mu.Lock()
	if d.sess != nil {
		dir = d.sess.Root()
	}
	d.mu.Unlock()
	sh := os.Getenv("SHELL")
	if sh == "" {
		sh = "/bin/zsh"
	}
	cmd := exec.Command(sh, "-l")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor", "TERM_PROGRAM=Terrafy")
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(max(cols, 20)), Rows: uint16(max(rows, 5))})
	if err != nil {
		return "", err
	}
	d.terms.mu.Lock()
	if d.terms.open == nil {
		d.terms.open = map[string]*shell{}
	}
	d.terms.next++
	id := fmt.Sprintf("t%d", d.terms.next)
	d.terms.open[id] = &shell{cmd: cmd, f: f}
	d.terms.mu.Unlock()
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := f.Read(buf)
			if n > 0 {
				runtime.EventsEmit(d.ctx, "term", map[string]string{"id": id, "data": base64.StdEncoding.EncodeToString(buf[:n])})
			}
			if err != nil {
				_ = cmd.Wait()
				runtime.EventsEmit(d.ctx, "term", map[string]string{"id": id, "exit": "1"})
				d.terms.mu.Lock()
				delete(d.terms.open, id)
				d.terms.mu.Unlock()
				return
			}
		}
	}()
	return id, nil
}

func (d *Desktop) term(id string) (*shell, error) {
	d.terms.mu.Lock()
	defer d.terms.mu.Unlock()
	s, ok := d.terms.open[id]
	if !ok {
		return nil, errors.New("the terminal has ended")
	}
	return s, nil
}

// TermWrite sends what the user typed or pasted.
func (d *Desktop) TermWrite(id, data string) error {
	s, err := d.term(id)
	if err != nil {
		return err
	}
	_, err = s.f.Write([]byte(data))
	return err
}

// TermResize follows the drawer's size.
func (d *Desktop) TermResize(id string, cols, rows int) error {
	s, err := d.term(id)
	if err != nil {
		return err
	}
	return pty.Setsize(s.f, &pty.Winsize{Cols: uint16(max(cols, 20)), Rows: uint16(max(rows, 5))})
}

// TermClose ends a shell.
func (d *Desktop) TermClose(id string) error {
	s, err := d.term(id)
	if err != nil {
		return nil
	}
	_ = s.f.Close()
	if s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	return nil
}

// closeTerminals ends every shell when the app quits.
func (d *Desktop) closeTerminals() {
	d.terms.mu.Lock()
	ids := make([]string, 0, len(d.terms.open))
	for id := range d.terms.open {
		ids = append(ids, id)
	}
	d.terms.mu.Unlock()
	for _, id := range ids {
		_ = d.TermClose(id)
	}
}
