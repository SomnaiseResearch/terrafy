package terraform

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// ContractChange is a change to the interface of a module (its variables,
// outputs and moved blocks) that can break or change the modules calling
// it.
type ContractChange struct {
	// Breaking is true when a caller can fail on it: a removed variable it
	// sets, a new required variable it does not set, a removed output it
	// reads.
	Breaking bool
	Message  string
}

// CompareContract compares the interface of a module before and after a
// change.
func CompareContract(before, after *Module) []ContractChange {
	var out []ContractChange
	was := map[string]Variable{}
	for _, v := range before.Variables {
		was[v.Name] = v
	}
	now := map[string]Variable{}
	for _, v := range after.Variables {
		now[v.Name] = v
	}
	for _, name := range sortedKeys(was) {
		old := was[name]
		v, ok := now[name]
		switch {
		case !ok:
			out = append(out, ContractChange{true, fmt.Sprintf("variable `%s` was removed: callers that set it fail", name)})
		case old.HasDefault && !v.HasDefault:
			out = append(out, ContractChange{true, fmt.Sprintf("variable `%s` lost its default: callers that left it out must set it now", name)})
		default:
			if norm(old.Type) != norm(v.Type) {
				out = append(out, ContractChange{false, fmt.Sprintf("variable `%s` changed its type from `%s` to `%s`: values callers pass may no longer fit", name, orAny(old.Type), orAny(v.Type))})
			}
			if old.HasDefault && v.HasDefault && norm(old.Default) != norm(v.Default) {
				out = append(out, ContractChange{false, fmt.Sprintf("variable `%s` changed its default from `%s` to `%s`: callers that rely on the default get the new value", name, oneLine(old.Default), oneLine(v.Default))})
			}
		}
	}
	for _, name := range sortedKeys(now) {
		if _, ok := was[name]; !ok && !now[name].HasDefault {
			out = append(out, ContractChange{true, fmt.Sprintf("new variable `%s` has no default: every caller must set it", name)})
		}
	}
	outs := map[string]bool{}
	for _, o := range after.Outputs {
		outs[o.Name] = true
	}
	for _, o := range before.Outputs {
		if !outs[o.Name] {
			out = append(out, ContractChange{true, fmt.Sprintf("output `%s` was removed: callers that read it fail", o.Name)})
		}
	}
	if after.Moved < before.Moved {
		out = append(out, ContractChange{false, fmt.Sprintf("%d moved block(s) were removed: a deployment that has not applied the move yet would destroy and recreate those objects (HashiCorp calls this a breaking change)", before.Moved-after.Moved)})
	}
	return out
}

// Caller is a module call in the workspace that uses a local module.
type Caller struct {
	Module *Module
	Call   ModuleCall
}

// CallersOf returns the calls whose local source (./ or ../) is dir.
func (ws *Workspace) CallersOf(dir string) []Caller {
	dir = filepath.Clean(dir)
	var out []Caller
	for _, m := range ws.Modules {
		for _, c := range m.ModuleCalls {
			if !strings.HasPrefix(c.Source, "./") && !strings.HasPrefix(c.Source, "../") {
				continue
			}
			if filepath.Clean(filepath.Join(m.Dir, c.Source)) == dir {
				out = append(out, Caller{Module: m, Call: c})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Module.Dir != out[j].Module.Dir {
			return out[i].Module.Dir < out[j].Module.Dir
		}
		return out[i].Call.Line < out[j].Call.Line
	})
	return out
}

// CallerProblems checks one caller against the module after the change:
// variables it sets that no longer exist, required variables it does not
// set, and removed outputs it reads.
func CallerProblems(c Caller, before, after *Module) []string {
	vars := map[string]Variable{}
	for _, v := range after.Variables {
		vars[v.Name] = v
	}
	set := map[string]bool{}
	var out []string
	where := fmt.Sprintf("%s:%d", filepath.Join(c.Module.Rel, c.Call.File), c.Call.Line)
	for _, a := range c.Call.Args {
		set[a] = true
		if _, ok := vars[a]; !ok {
			out = append(out, fmt.Sprintf("`%s` module `%s` sets `%s`, which the module no longer has", where, c.Call.Name, a))
		}
	}
	for _, name := range sortedKeys(vars) {
		if !vars[name].HasDefault && !set[name] {
			out = append(out, fmt.Sprintf("`%s` module `%s` does not set `%s`, which the module now requires", where, c.Call.Name, name))
		}
	}
	outs := map[string]bool{}
	for _, o := range after.Outputs {
		outs[o.Name] = true
	}
	var removed []string
	for _, o := range before.Outputs {
		if !outs[o.Name] {
			removed = append(removed, o.Name)
		}
	}
	if len(removed) > 0 {
		re := regexp.MustCompile(`module\.` + regexp.QuoteMeta(c.Call.Name) + `\.(` + strings.Join(quoteAll(removed), "|") + `)\b`)
		for _, f := range c.Module.Files {
			src, err := os.ReadFile(filepath.Join(c.Module.Dir, f))
			if err != nil {
				continue
			}
			for i, line := range strings.Split(string(src), "\n") {
				if m := re.FindStringSubmatch(line); m != nil {
					out = append(out, fmt.Sprintf("`%s:%d` reads `module.%s.%s`, an output the module no longer has", filepath.Join(c.Module.Rel, f), i+1, c.Call.Name, m[1]))
				}
			}
		}
	}
	return out
}

func quoteAll(xs []string) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = regexp.QuoteMeta(x)
	}
	return out
}

func sortedKeys(m map[string]Variable) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// norm compares expressions without their layout: whitespace outside
// string literals does not count, so {} and { } are the same default.
func norm(s string) string {
	var b strings.Builder
	quoted, escaped := false, false
	for _, r := range s {
		switch {
		case escaped:
			escaped = false
		case quoted && r == '\\':
			escaped = true
		case r == '"':
			quoted = !quoted
		case !quoted && (r == ' ' || r == '\t' || r == '\n' || r == '\r'):
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 60 {
		return string(r[:59]) + "…"
	}
	return s
}

func orAny(t string) string {
	if strings.TrimSpace(t) == "" {
		return "any"
	}
	return strings.Join(strings.Fields(t), " ")
}

// AffectedRoots returns the root modules that are among dirs or call one
// of them, directly or through other modules of the workspace, sorted.
// Root modules without any resource, module call or data source are left
// out.
func (ws *Workspace) AffectedRoots(dirs []string) []string {
	seen := map[string]bool{}
	var out []string
	var visit func(dir string)
	visit = func(dir string) {
		if seen[dir] {
			return
		}
		seen[dir] = true
		m := ws.Find(dir)
		if m == nil {
			return
		}
		if m.Root && len(m.Resources)+len(m.ModuleCalls)+len(m.DataSources) > 0 {
			out = append(out, dir)
		}
		for _, c := range ws.CallersOf(dir) {
			visit(c.Module.Dir)
		}
	}
	for _, d := range dirs {
		visit(filepath.Clean(d))
	}
	sort.Strings(out)
	return out
}
