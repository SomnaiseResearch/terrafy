package terraform

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
)

// ExecConstruct is configuration that runs programs on the machine running
// Terraform: external data sources run during plan, local-exec
// provisioners during apply. Repositories are untrusted input, so the agent
// asks before running such a configuration.
type ExecConstruct struct {
	Address string // data.external.x, aws_instance.web (provisioner)
	Kind    string // external, local-exec, remote-exec
	Phase   string // plan or apply
	File    string
	Line    int
	Detail  string // the program or command, shortened
}

func (c ExecConstruct) String() string {
	s := fmt.Sprintf("%s (%s, runs at %s) in %s:%d", c.Address, c.Kind, c.Phase, c.File, c.Line)
	if c.Detail != "" {
		s += ": " + c.Detail
	}
	return s
}

var execSchema = &hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{
	{Type: "resource", LabelNames: []string{"type", "name"}},
	{Type: "data", LabelNames: []string{"type", "name"}},
	{Type: "module", LabelNames: []string{"name"}},
	{Type: "check", LabelNames: []string{"name"}},
}}

var provisionerSchema = &hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{
	{Type: "provisioner", LabelNames: []string{"type"}},
}}

var checkDataSchema = &hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{
	{Type: "data", LabelNames: []string{"type", "name"}},
}}

// ExecConstructs lists external data sources and local or remote
// provisioners in a module and in the local modules it calls.
func ExecConstructs(dir string) []ExecConstruct {
	var out []ExecConstruct
	seen := map[string]bool{}
	var walk func(dir, prefix string, depth int)
	walk = func(dir, prefix string, depth int) {
		abs, err := filepath.Abs(dir)
		if err != nil || seen[abs] || depth > 8 {
			return
		}
		seen[abs] = true
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		p := hclparse.NewParser()
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !(strings.HasSuffix(name, ".tf") || strings.HasSuffix(name, ".tf.json")) {
				continue
			}
			path := filepath.Join(dir, name)
			src, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			var f *hcl.File
			if strings.HasSuffix(name, ".json") {
				f, _ = p.ParseJSON(src, path)
			} else {
				f, _ = p.ParseHCL(src, path)
			}
			if f == nil || f.Body == nil {
				continue
			}
			content, _, _ := f.Body.PartialContent(execSchema)
			if content == nil {
				continue
			}
			rel := filepath.Join(prefix, name)
			exprText := func(attrs hcl.Attributes, key string) string {
				a, ok := attrs[key]
				if !ok {
					return ""
				}
				r := a.Expr.Range()
				if r.Start.Byte >= 0 && r.End.Byte <= len(src) && r.Start.Byte < r.End.Byte {
					return shorten(string(src[r.Start.Byte:r.End.Byte]), 160)
				}
				return ""
			}
			externalData := func(b *hcl.Block, addrPrefix string) {
				if len(b.Labels) < 2 || b.Labels[0] != "external" {
					return
				}
				attrs, _ := b.Body.JustAttributes()
				out = append(out, ExecConstruct{Address: addrPrefix + "data.external." + b.Labels[1], Kind: "external", Phase: "plan",
					File: rel, Line: b.DefRange.Start.Line, Detail: exprText(attrs, "program")})
			}
			for _, b := range content.Blocks {
				switch b.Type {
				case "data":
					externalData(b, prefix2addr(prefix))
				case "check":
					inner, _, _ := b.Body.PartialContent(checkDataSchema)
					if inner != nil {
						for _, d := range inner.Blocks {
							externalData(d, prefix2addr(prefix))
						}
					}
				case "resource":
					inner, _, _ := b.Body.PartialContent(provisionerSchema)
					if inner == nil {
						continue
					}
					for _, pb := range inner.Blocks {
						if len(pb.Labels) == 0 || (pb.Labels[0] != "local-exec" && pb.Labels[0] != "remote-exec") {
							continue
						}
						pc, _, _ := pb.Body.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "command"}, {Name: "inline"}, {Name: "script"}, {Name: "scripts"}}})
						detail := ""
						if pc != nil {
							for _, k := range []string{"command", "inline", "script", "scripts"} {
								if d := exprText(pc.Attributes, k); d != "" {
									detail = d
									break
								}
							}
						}
						out = append(out, ExecConstruct{Address: prefix2addr(prefix) + b.Labels[0] + "." + b.Labels[1], Kind: pb.Labels[0], Phase: "apply",
							File: rel, Line: pb.DefRange.Start.Line, Detail: detail})
					}
				case "module":
					attrs, _ := b.Body.JustAttributes()
					src := exprText(attrs, "source")
					src = strings.Trim(src, `"`)
					if strings.HasPrefix(src, "./") || strings.HasPrefix(src, "../") {
						walk(filepath.Join(dir, src), filepath.Join(prefix, src), depth+1)
					}
				}
			}
		}
	}
	walk(dir, "", 0)
	sort.SliceStable(out, func(i, j int) bool { return out[i].File+out[i].Address < out[j].File+out[j].Address })
	return out
}

func prefix2addr(prefix string) string {
	if prefix == "" {
		return ""
	}
	return "(module at " + filepath.ToSlash(prefix) + ") "
}

func shorten(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
