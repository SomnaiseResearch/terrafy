package terraform

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Location is where the code declares an object of the state.
type Location struct {
	// File and Line are the block's position, File relative to the
	// workspace root; empty when a registry or remote module declares it.
	File string `json:"file,omitempty"`
	Line int    `json:"line,omitempty"`
	// Module names the registry or remote module that declares the
	// object, with the call that brings it in.
	Module string `json:"module,omitempty"`
}

func (l Location) String() string {
	if l.File != "" {
		return fmt.Sprintf("%s:%d", l.File, l.Line)
	}
	return l.Module
}

// addressSteps splits a resource instance address into its parts, without
// instance keys: module.net["a.b"].aws_vpc.main[0] gives module, net,
// aws_vpc, main.
func addressSteps(addr string) []string {
	var steps []string
	var cur strings.Builder
	depth, quoted := 0, false
	for i := 0; i < len(addr); i++ {
		c := addr[i]
		switch {
		case quoted:
			if c == '\\' {
				i++
			} else if c == '"' {
				quoted = false
			}
		case c == '"' && depth > 0:
			quoted = true
		case c == '[':
			depth++
		case c == ']':
			depth--
		case depth > 0:
		case c == '.':
			steps = append(steps, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	return append(steps, cur.String())
}

// Locate finds where the code declares the object at addr (an address of
// the state of the root module in rootDir), following local module calls.
func Locate(ws *Workspace, rootDir, addr string) (Location, bool) {
	steps := addressSteps(addr)
	cur := ws.Find(rootDir)
	if cur == nil {
		return Location{}, false
	}
	var via []string
	for len(steps) >= 2 && steps[0] == "module" {
		var call *ModuleCall
		for i := range cur.ModuleCalls {
			if cur.ModuleCalls[i].Name == steps[1] {
				call = &cur.ModuleCalls[i]
			}
		}
		if call == nil {
			return Location{}, false
		}
		via = append(via, call.Name)
		if !strings.HasPrefix(call.Source, "./") && !strings.HasPrefix(call.Source, "../") {
			src := call.Source
			if v := installedModuleVersion(cur.Dir, call.Name); v != "" {
				src += " " + v
			} else if call.Version != "" {
				src += " " + call.Version
			}
			return Location{Module: fmt.Sprintf("module %s (%s), called at %s", strings.Join(via, "."), src, ws.rel(filepath.Join(cur.Dir, call.File), call.Line))}, true
		}
		next := ws.Find(filepath.Join(cur.Dir, call.Source))
		if next == nil {
			return Location{}, false
		}
		cur = next
		steps = steps[2:]
	}
	blocks := cur.Resources
	if len(steps) == 3 && steps[0] == "data" {
		blocks, steps = cur.DataSources, steps[1:]
	}
	if len(steps) != 2 {
		return Location{}, false
	}
	for _, b := range blocks {
		if b.Type == steps[0] && b.Name == steps[1] {
			rel, err := filepath.Rel(ws.Root, filepath.Join(cur.Dir, b.File))
			if err != nil {
				return Location{}, false
			}
			return Location{File: filepath.ToSlash(rel), Line: b.Line}, true
		}
	}
	return Location{}, false
}

// rel renders a file of the workspace with its line.
func (ws *Workspace) rel(path string, line int) string {
	if r, err := filepath.Rel(ws.Root, path); err == nil {
		path = filepath.ToSlash(r)
	}
	return fmt.Sprintf("%s:%d", path, line)
}
