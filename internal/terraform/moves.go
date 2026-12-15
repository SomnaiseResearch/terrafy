package terraform

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"

	"github.com/zclconf/go-cty/cty"
)

// Existing describes what exists before a change: instance addresses from
// a state file, or declarations from an earlier version of the module.
type Existing struct {
	// Source names where the picture comes from: "state", "git" or "session".
	Source string
	// Where describes a git source in messages, such as "the last commit".
	Where string
	// Instances are full instance addresses from a state file, such as
	// aws_subnet.private[0] or module.app.aws_s3_bucket.uploads.
	Instances []string
	// Resources maps root-level resource addresses of an earlier version of
	// the configuration to their repetition: "", "count" or "for_each".
	Resources map[string]string
	// Modules are root-level module call names of the earlier version.
	Modules []string
}

// DestroyRisk is an existing object that the configuration no longer
// declares, so Terraform would destroy it.
type DestroyRisk struct {
	Address string
	Message string
}

// config is the part of a module that decides which addresses exist.
type config struct {
	dir       string
	resources map[string]string // type.name -> "", "count" or "for_each"
	modules   map[string]string // call name -> source
	moved     [][2]string       // from, to (relative to this module)
	removed   []removedBlock
}

// removedBlock is a removed block: keep is true only with
// lifecycle { destroy = false }; without it Terraform destroys the object
// (checked with Terraform 1.13: "will be destroyed").
type removedBlock struct {
	from string
	keep bool
}

func readConfig(dir string) (*config, error) {
	c := &config{dir: dir, resources: map[string]string{}, modules: map[string]string{}}
	files, err := filepath.Glob(filepath.Join(dir, "*.tf"))
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		c.add(src, f)
	}
	return c, nil
}

func (c *config) add(src []byte, name string) {
	file, diags := hclsyntax.ParseConfig(src, name, hcl.Pos{Line: 1, Column: 1})
	if diags.HasErrors() || file == nil {
		return
	}
	body, ok := file.Body.(*hclsyntax.Body)
	if !ok {
		return
	}
	text := func(e hclsyntax.Expression) string {
		r := e.Range()
		if r.Start.Byte < 0 || r.End.Byte > len(src) || r.Start.Byte >= r.End.Byte {
			return ""
		}
		return strings.Join(strings.Fields(string(src[r.Start.Byte:r.End.Byte])), "")
	}
	for _, b := range body.Blocks {
		switch {
		case b.Type == "resource" && len(b.Labels) == 2:
			mode := ""
			if _, ok := b.Body.Attributes["count"]; ok {
				mode = "count"
			}
			if _, ok := b.Body.Attributes["for_each"]; ok {
				mode = "for_each"
			}
			c.resources[b.Labels[0]+"."+b.Labels[1]] = mode
		case b.Type == "module" && len(b.Labels) == 1:
			source := ""
			if a, ok := b.Body.Attributes["source"]; ok {
				if v, d := a.Expr.Value(nil); !d.HasErrors() && v.Type().FriendlyName() == "string" {
					source = v.AsString()
				}
			}
			c.modules[b.Labels[0]] = source
		case b.Type == "moved":
			from, fok := b.Body.Attributes["from"]
			to, tok := b.Body.Attributes["to"]
			if fok && tok {
				c.moved = append(c.moved, [2]string{text(from.Expr), text(to.Expr)})
			}
		case b.Type == "removed":
			if from, ok := b.Body.Attributes["from"]; ok {
				keep := false
				for _, lb := range b.Body.Blocks {
					if lb.Type != "lifecycle" {
						continue
					}
					if a, ok := lb.Body.Attributes["destroy"]; ok {
						if v, d := a.Expr.Value(nil); !d.HasErrors() && v.Type() == cty.Bool && v.IsKnown() && v.False() {
							keep = true
						}
					}
				}
				c.removed = append(c.removed, removedBlock{from: text(from.Expr), keep: keep})
			}
		}
	}
}

// child returns the configuration of a local module call, or nil when the
// call is unknown or its source is not a local directory.
func (c *config) child(name string, cache map[string]*config) (*config, bool) {
	source, ok := c.modules[name]
	if !ok {
		return nil, false
	}
	if !strings.HasPrefix(source, "./") && !strings.HasPrefix(source, "../") {
		return nil, true // registry or remote module: assume it declares what it should
	}
	dir := filepath.Clean(filepath.Join(c.dir, source))
	if cc, ok := cache[dir]; ok {
		return cc, true
	}
	cc, err := readConfig(dir)
	if err != nil {
		return nil, true
	}
	cache[dir] = cc
	return cc, true
}

var segmentRE = regexp.MustCompile(`^(module\.[A-Za-z0-9_-]+)(\[[^\]]+\])?\.(.*)$`)

// splitInstance splits "aws_subnet.private[0]" into "aws_subnet.private"
// and "[0]".
func splitInstance(addr string) (string, string) {
	if i := strings.Index(addr, "["); i > 0 && strings.HasSuffix(addr, "]") {
		return addr[:i], addr[i:]
	}
	return addr, ""
}

// declared reports whether addr (relative to c) names an object the
// configuration declares, with an instance key its repetition allows.
func (c *config) declared(addr string, cache map[string]*config) bool {
	if m := segmentRE.FindStringSubmatch(addr); m != nil {
		cc, known := c.child(strings.TrimPrefix(m[1], "module."), cache)
		if !known {
			return false
		}
		if cc == nil {
			return true
		}
		return cc.declared(m[3], cache)
	}
	res, key := splitInstance(addr)
	mode, ok := c.resources[res]
	if !ok {
		return false
	}
	switch {
	case key == "":
		// Terraform moves a single instance to [0] by itself when count
		// is added, and back when it is removed.
		return mode != "for_each"
	case strings.HasPrefix(key, "[\""):
		return mode == "for_each"
	default:
		if mode == "count" {
			return true
		}
		return mode == "" && key == "[0]"
	}
}

// resolve follows moved blocks from addr; it returns the final address,
// whether a removed block covers it, and whether that block keeps the
// object (destroy = false).
func (c *config) resolve(addr string, cache map[string]*config) (string, bool, bool) {
	for step := 0; step < 10; step++ {
		if removed, keep := c.isRemoved(addr); removed {
			return addr, true, keep
		}
		next := ""
		for _, mv := range c.allMoved(cache) {
			from, to := mv[0], mv[1]
			switch {
			case addr == from:
				next = to
			case strings.HasPrefix(addr, from+"[") && !strings.Contains(from, "["):
				next = to + addr[len(from):]
			case strings.HasPrefix(addr, from+"."):
				next = to + addr[len(from):]
			}
			if next != "" {
				break
			}
		}
		if next == "" {
			return addr, false, false
		}
		addr = next
	}
	return addr, false, false
}

// allMoved returns the moved blocks of c and of its local children, with
// the children's addresses prefixed by their module path.
func (c *config) allMoved(cache map[string]*config) [][2]string {
	out := append([][2]string{}, c.moved...)
	for name := range c.modules {
		cc, _ := c.child(name, cache)
		if cc == nil || cc == c {
			continue
		}
		for _, mv := range cc.moved {
			out = append(out, [2]string{"module." + name + "." + mv[0], "module." + name + "." + mv[1]})
		}
	}
	return out
}

func (c *config) isRemoved(addr string) (removed, keep bool) {
	res, _ := splitInstance(addr)
	for _, r := range c.removed {
		if r.from == addr || r.from == res || strings.HasPrefix(addr, r.from+".") {
			return true, r.keep
		}
	}
	return false, false
}

// DestroyRisks compares what exists with the configuration in dir and lists
// the objects Terraform would destroy because the configuration no longer
// declares them and no moved or removed block accounts for them.
func DestroyRisks(dir string, before Existing) ([]DestroyRisk, error) {
	c, err := readConfig(dir)
	if err != nil {
		return nil, err
	}
	cache := map[string]*config{}
	var out []DestroyRisk
	check := func(addr, hint string) {
		target, removed, keep := c.resolve(addr, cache)
		if removed && !keep {
			out = append(out, DestroyRisk{Address: addr, Message: addr + " is covered by a removed block without lifecycle { destroy = false }, so Terraform destroys it. To stop managing it and keep the object, add lifecycle { destroy = false } to the removed block."})
			return
		}
		if removed || c.declared(target, cache) {
			return
		}
		var msg string
		switch before.Source {
		case "state":
			msg = addr + " is in the state, but the configuration no longer declares it, so Terraform would destroy it."
		case "git":
			where := before.Where
			if where == "" {
				where = "the last commit"
			}
			msg = addr + " is declared in " + where + " but no longer: if it is deployed, Terraform would destroy it."
		default:
			msg = addr + " was declared before this change but no longer: if it is deployed, Terraform would destroy it."
		}
		if target != addr {
			msg += " A moved block points it to " + target + ", which is not declared."
		} else if hint != "" {
			msg += " " + hint
		} else {
			msg += " If it was renamed or moved into a module, add moved { from = " + addr + " to = <new address> }; to stop managing it without destroying it, add removed { from = " + addr + " } with lifecycle { destroy = false }."
		}
		out = append(out, DestroyRisk{Address: addr, Message: msg})
	}
	for _, inst := range before.Instances {
		check(inst, "")
	}
	for addr, mode := range before.Resources {
		now, ok := c.resources[addr]
		switch {
		case !ok:
			check(addr, "")
		case mode == "count" && now == "for_each", mode == "for_each" && now == "count":
			if !c.hasInstanceMoves(addr) {
				out = append(out, DestroyRisk{Address: addr, Message: fmt.Sprintf("%s changed from %s to %s, which gives every existing instance a new key: Terraform destroys and recreates all of them unless a moved block maps each old instance to its new key, such as moved { from = %s[0] to = %s[\"<key>\"] }.", addr, mode, now, addr, addr)})
			}
		}
	}
	for _, name := range before.Modules {
		if _, ok := c.modules[name]; !ok {
			check("module."+name, "")
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out, nil
}

func (c *config) hasInstanceMoves(addr string) bool {
	for _, mv := range c.moved {
		if strings.HasPrefix(mv[0], addr+"[") {
			return true
		}
	}
	return false
}

// ExistingFromState reads the managed instances of a state file.
func ExistingFromState(path string) (Existing, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Existing{}, err
	}
	var st struct {
		Resources []struct {
			Module    string `json:"module"`
			Mode      string `json:"mode"`
			Type      string `json:"type"`
			Name      string `json:"name"`
			Instances []struct {
				IndexKey any `json:"index_key"`
			} `json:"instances"`
		} `json:"resources"`
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return Existing{}, err
	}
	ex := Existing{Source: "state"}
	for _, r := range st.Resources {
		if r.Mode != "managed" {
			continue
		}
		base := r.Type + "." + r.Name
		if r.Module != "" {
			base = r.Module + "." + base
		}
		for _, in := range r.Instances {
			switch k := in.IndexKey.(type) {
			case string:
				ex.Instances = append(ex.Instances, base+"["+strconv.Quote(k)+"]")
			case float64:
				ex.Instances = append(ex.Instances, fmt.Sprintf("%s[%d]", base, int(k)))
			default:
				ex.Instances = append(ex.Instances, base)
			}
		}
	}
	return ex, nil
}

// ExistingFromSources reads the root-level declarations of an earlier
// version of a module's files.
func ExistingFromSources(source string, files map[string][]byte) Existing {
	c := &config{resources: map[string]string{}, modules: map[string]string{}}
	for name, src := range files {
		c.add(src, name)
	}
	ex := Existing{Source: source, Resources: c.resources}
	for name := range c.modules {
		ex.Modules = append(ex.Modules, name)
	}
	sort.Strings(ex.Modules)
	return ex
}
