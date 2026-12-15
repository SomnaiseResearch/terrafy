// Package guard checks every terraform, tofu and terragrunt that a shell
// command starts, also from scripts, Makefiles and interpreters that the
// static checks of a command line cannot see into.
//
// Shell commands run with a shim directory first in PATH. A shim runs
// "terrafy __guard <tool> <args>", which asks the session over a Unix
// socket whether the call may run and then executes the real binary.
// Without the session (the socket is gone) it refuses what would need
// approval: apply, destroy and the commands that change state.
package guard

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/shellsafe"
)

// Arg is the first argument that makes the binary act as a shim.
const Arg = "__guard"

// Tools are the programs the guard watches.
var Tools = []string{"terraform", "tofu", "terragrunt"}

const (
	envPath   = "TERRAFY_GUARD_PATH"
	envSocket = "TERRAFY_GUARD_SOCKET"
	envShims  = "TERRAFY_GUARD_SHIMS"
)

// Supported reports whether the guard works on this system (Unix sockets
// and exec).
func Supported() bool { return runtime.GOOS != "windows" }

// Request is one call a shim asks about.
type Request struct {
	Tool string   `json:"tool"`
	Args []string `json:"args"`
	Dir  string   `json:"dir"`
}

// Response is the session's answer.
type Response struct {
	Allow  bool   `json:"allow"`
	Reason string `json:"reason,omitempty"`
}

// Decide answers a request; ctx ends when the shim goes away.
type Decide func(ctx context.Context, req Request) Response

// Server answers the shims of one session.
type Server struct {
	dir    string
	sock   string
	ln     net.Listener
	decide Decide
	wg     sync.WaitGroup
}

// Start writes the shims to a new private directory below base and listens
// on a socket next to them; the shims run this program as the guard.
func Start(base string, decide Decide) (*Server, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return StartWith(base, exe, decide)
}

// StartWith is Start with the program the shims run.
func StartWith(base, exe string, decide Decide) (*Server, error) {
	if !Supported() {
		return nil, errors.New("the terraform guard needs a Unix system")
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(base, "guard-")
	if err != nil {
		return nil, err
	}
	if err := writeShims(dir, exe); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	sock := filepath.Join(dir, "s")
	if len(sock) > 100 {
		// Unix socket paths are limited to about 104 bytes on macOS.
		os.RemoveAll(dir)
		if dir, err = os.MkdirTemp("/tmp", "terrafy-guard-"); err != nil {
			return nil, err
		}
		if err := writeShims(dir, exe); err != nil {
			os.RemoveAll(dir)
			return nil, err
		}
		sock = filepath.Join(dir, "s")
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	s := &Server{dir: dir, sock: sock, ln: ln, decide: decide}
	s.wg.Add(1)
	go s.serve()
	return s, nil
}

// writeShims writes one shell script per watched tool that runs exe as
// the guard.
func writeShims(dir, exe string) error {
	for _, t := range Tools {
		shim := "#!/bin/sh\n# Written by Terrafy: checks " + t + " calls of shell commands.\nexec " + shellQuote(exe) + " " + Arg + " " + t + " \"$@\"\n"
		if err := os.WriteFile(filepath.Join(dir, t), []byte(shim), 0o755); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) serve() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *Server) handle(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	line, err := r.ReadBytes('\n')
	if err != nil {
		return
	}
	var req Request
	if json.Unmarshal(line, &req) != nil {
		return
	}
	// The shim waits for the answer; when it goes away (the command was
	// stopped), a pending question to the user is withdrawn.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_, _ = r.ReadByte()
		cancel()
	}()
	resp := s.decide(ctx, req)
	data, _ := json.Marshal(resp)
	_, _ = conn.Write(append(data, '\n'))
}

// Env returns the variables that put the shims in front of the real
// binaries, for the environment of a shell command whose PATH is path.
func (s *Server) Env(path string) []string {
	if s == nil {
		return nil
	}
	return []string{
		"PATH=" + s.dir + string(os.PathListSeparator) + path,
		envPath + "=" + path,
		envSocket + "=" + s.sock,
		envShims + "=" + s.dir,
	}
}

// Close stops answering and removes the shims.
func (s *Server) Close() error {
	if s == nil {
		return nil
	}
	err := s.ln.Close()
	s.wg.Wait()
	os.RemoveAll(s.dir)
	return err
}

// Run is the shim: it asks the session about tool and args, then runs the
// real binary in place of this process. It returns an exit code only when
// it does not run the binary.
func Run(tool string, args []string) int {
	real, err := lookReal(tool)
	if err != nil {
		fmt.Fprintf(os.Stderr, "terrafy guard: %v\n", err)
		return 127
	}
	dir, _ := os.Getwd()
	resp, err := ask(Request{Tool: tool, Args: args, Dir: dir})
	if err != nil {
		resp = offline(tool, args)
	}
	if !resp.Allow {
		fmt.Fprintf(os.Stderr, "terrafy: %s %s was not run: %s\n", tool, strings.Join(args, " "), resp.Reason)
		return 126
	}
	return execReal(real, args)
}

// ask sends a request to the session's socket and waits for the answer.
func ask(req Request) (Response, error) {
	sock := os.Getenv(envSocket)
	if sock == "" {
		return Response{}, errors.New("no session")
	}
	conn, err := net.DialTimeout("unix", sock, 5*time.Second)
	if err != nil {
		return Response{}, err
	}
	defer conn.Close()
	data, _ := json.Marshal(req)
	if _, err := conn.Write(append(data, '\n')); err != nil {
		return Response{}, err
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return Response{}, err
	}
	var resp Response
	if err := json.Unmarshal(line, &resp); err != nil {
		return Response{}, err
	}
	return resp, nil
}

// offline decides without the session: what would need approval is
// refused, because nobody can give it.
func offline(tool string, args []string) Response {
	an := shellsafe.Analyze(CommandLine(tool, args), shellsafe.Options{})
	if an.Risk >= shellsafe.Dangerous {
		return Response{Reason: strings.Join(an.Reasons, "; ") + " (the session that started this command is gone, so nobody can approve it)"}
	}
	return Response{Allow: true}
}

// lookReal finds tool on the PATH the command had before the shims were
// put in front of it.
func lookReal(tool string) (string, error) {
	path := os.Getenv(envPath)
	if path == "" {
		path = os.Getenv("PATH")
	}
	shims := os.Getenv(envShims)
	for _, d := range filepath.SplitList(path) {
		if d == "" || d == shims {
			continue
		}
		p := filepath.Join(d, tool)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			if shims != "" {
				if rd, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
					if rs, err := filepath.EvalSymlinks(shims); err == nil && rd == rs {
						continue
					}
				}
			}
			return p, nil
		}
	}
	return "", &exec.Error{Name: tool, Err: exec.ErrNotFound}
}

// CommandLine renders a call as a shell line for the classifier.
func CommandLine(tool string, args []string) string {
	parts := []string{tool}
	for _, a := range args {
		parts = append(parts, shellQuote(a))
	}
	return strings.Join(parts, " ")
}

func shellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_=./:,@%+") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
