// Package mcpclient connects to Model Context Protocol servers (stdio or
// streamable HTTP) and exposes their tools to the agent as
// mcp__<server>__<tool>. Servers come only from trusted configuration.
package mcpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/app"
	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"github.com/SomnaiseResearch/terrafy/internal/buildinfo"
	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/textsafe"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// Server is one connected MCP server.
type Server struct {
	Name    string
	Config  config.MCPServer
	Session *mcp.ClientSession
	Tools   []*mcp.Tool
	Err     error
}

// Manager owns the sessions of a run.
type Manager struct {
	mu      sync.Mutex
	Servers []*Server
}

type headerTransport struct {
	base    http.RoundTripper
	headers map[string]string
}

func (h headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for k, v := range h.headers {
		r.Header.Set(k, os.ExpandEnv(v))
	}
	return h.base.RoundTrip(r)
}

// Connect starts every configured server in parallel.
func Connect(ctx context.Context, cfg map[string]config.MCPServer) *Manager {
	m := &Manager{}
	names := make([]string, 0, len(cfg))
	for n := range cfg {
		names = append(names, n)
	}
	sort.Strings(names)
	var wg sync.WaitGroup
	for _, name := range names {
		sc := cfg[name]
		if sc.Disabled {
			continue
		}
		srv := &Server{Name: name, Config: sc}
		m.Servers = append(m.Servers, srv)
		wg.Add(1)
		go func() {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			client := mcp.NewClient(&mcp.Implementation{Name: brand.Binary, Version: buildinfo.Version}, nil)
			var transport mcp.Transport
			switch {
			case sc.Command != "":
				cmd := exec.Command(sc.Command, sc.Args...)
				cmd.Env = os.Environ()
				for k, v := range sc.Env {
					cmd.Env = append(cmd.Env, k+"="+os.ExpandEnv(v))
				}
				transport = &mcp.CommandTransport{Command: cmd}
			case sc.URL != "":
				hc := &http.Client{Transport: headerTransport{base: http.DefaultTransport, headers: sc.Headers}}
				transport = &mcp.StreamableClientTransport{Endpoint: sc.URL, HTTPClient: hc}
			default:
				srv.Err = fmt.Errorf("needs command or url")
				return
			}
			sess, err := client.Connect(cctx, transport, nil)
			if err != nil {
				srv.Err = err
				return
			}
			srv.Session = sess
			for t, err := range sess.Tools(cctx, nil) {
				if err != nil {
					srv.Err = err
					break
				}
				srv.Tools = append(srv.Tools, t)
			}
		}()
	}
	wg.Wait()
	return m
}

// Close ends every session.
func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.Servers {
		if s.Session != nil {
			_ = s.Session.Close()
		}
	}
	return nil
}

// ToolName builds the agent-facing name of an MCP tool.
func ToolName(server, tool string) string {
	return "mcp__" + cleanName(server) + "__" + cleanName(tool)
}

func cleanName(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, s)
}

// Tool wraps one MCP tool.
type Tool struct {
	Server *Server
	Def    *mcp.Tool
}

func (t Tool) Name() string { return ToolName(t.Server.Name, t.Def.Name) }
func (t Tool) Description() string {
	// Server text goes to the model: hidden characters are made visible,
	// as for files and web pages.
	d, _ := textsafe.Reveal(strings.TrimSpace(t.Def.Description))
	if len(d) > 1500 {
		d = strings.ToValidUTF8(d[:1500], "") + "..."
	}
	return "[MCP server " + t.Server.Name + "] " + d
}
func (t Tool) Schema() json.RawMessage {
	if t.Def.InputSchema == nil {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	data, err := json.Marshal(t.Def.InputSchema)
	if err != nil || string(data) == "null" {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return data
}

// Kind: a tool the server marks read-only reads; any other may change
// anything, so plan mode refuses it.
func (t Tool) Kind() tools.Kind {
	if a := t.Def.Annotations; a != nil && a.ReadOnlyHint {
		return tools.KindNetwork
	}
	return tools.KindExecute
}

// Describe: MCP annotations are the server's own claims, so even a tool
// marked read-only asks like any other action until a rule allows it.
func (t Tool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	preview := string(input)
	if len(preview) > 600 {
		preview = strings.ToValidUTF8(preview[:600], "") + "..."
	}
	return tools.Action{Tool: t.Name(), Kind: t.Kind(), Risk: tools.RiskNormal, Summary: t.Server.Name + ": " + t.Def.Name,
		Target: t.Server.Name, Preview: preview, RuleHint: "mcp__" + cleanName(t.Server.Name) + "__*"}, nil
}

func (t Tool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var args map[string]any
	if len(input) > 0 {
		if err := json.Unmarshal(input, &args); err != nil {
			return tools.Errorf("invalid input: %v", err)
		}
	}
	timeout := time.Duration(t.Server.Config.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := t.Server.Session.CallTool(cctx, &mcp.CallToolParams{Name: t.Def.Name, Arguments: args})
	if cctx.Err() == context.DeadlineExceeded {
		return tools.Errorf("%s: no answer within %s", t.Name(), timeout)
	}
	if err != nil {
		return tools.Errorf("%s: %v", t.Name(), err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		switch v := c.(type) {
		case *mcp.TextContent:
			b.WriteString(v.Text)
			b.WriteString("\n")
		default:
			fmt.Fprintf(&b, "[%T content omitted]\n", c)
		}
	}
	if b.Len() == 0 && res.StructuredContent != nil {
		data, _ := json.MarshalIndent(res.StructuredContent, "", "  ")
		b.Write(data)
	}
	out, _ := textsafe.Reveal(strings.TrimSpace(b.String()))
	if out == "" {
		out = "(no content)"
	}
	return &tools.Result{Content: env.Limit(out), IsError: res.IsError, Summary: t.Server.Name + " " + t.Def.Name}
}

type extension struct{ m *Manager }

func init() { app.Register(func() app.Extension { return &extension{} }) }

func (x *extension) Name() string { return "mcp" }

// Setup connects configured servers and registers their tools.
func (x *extension) Setup(ctx context.Context, a *app.App, in *agent.PromptInput) error {
	if len(a.Cfg.MCPServers) == 0 {
		return nil
	}
	x.m = Connect(ctx, a.Cfg.MCPServers)
	var failed []string
	for _, s := range x.m.Servers {
		if s.Err != nil {
			failed = append(failed, s.Name+": "+s.Err.Error())
			continue
		}
		for _, def := range s.Tools {
			a.Tools.Add(Tool{Server: s, Def: def})
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("some MCP servers failed: %s", strings.Join(failed, "; "))
	}
	return nil
}

func (x *extension) Close() error {
	if x.m != nil {
		return x.m.Close()
	}
	return nil
}
