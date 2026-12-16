// Package iamref checks IAM action names against the AWS service
// authorization reference that AWS publishes for programmatic use
// (https://servicereference.us-east-1.amazonaws.com/). An action that does
// not exist grants nothing: the policy looks right in review and the
// workload fails with AccessDenied at run time. Models invent such actions
// often, usually by naming the API operation ("s3:DeleteBucketOwnershipControls")
// instead of the action that authorizes it ("s3:PutBucketOwnershipControls").
package iamref

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// BaseURL is the service reference endpoint.
var BaseURL = "https://servicereference.us-east-1.amazonaws.com/"

// maxAge is how long a cached service stays fresh. Short, because a new
// action missing from a stale copy would be reported as wrong.
const maxAge = 24 * time.Hour

// Ref loads service data on demand and caches it on disk.
type Ref struct {
	CacheDir string
	Client   *http.Client

	mu        sync.Mutex
	index     map[string]string // service prefix -> URL
	services  map[string]*Service
	refreshed map[string]bool // services fetched again after a miss
	stale     bool            // some data came from an old copy after a failed fetch
}

// Stale reports whether a check used an old copy because the reference
// could not be fetched: its findings may be outdated.
func (r *Ref) Stale() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stale
}

// Service is one service's actions and the actions its operations need.
type Service struct {
	Prefix  string
	actions map[string]string   // lower-case name -> canonical name
	ops     map[string][]string // lower-case operation -> authorized actions
	opNames map[string]string   // lower-case operation -> canonical name
	details map[string]Action   // lower-case name -> details
	arns    map[string][]string // resource type -> ARN formats
}

// Action describes one IAM action.
type Action struct {
	Name          string
	Access        string   // Read, Write, List, Tagging or Permissions management
	Resources     []string // resource types it applies to; none means "*"
	ConditionKeys []string
}

// New returns a Ref that caches under cacheDir.
func New(cacheDir string) *Ref {
	return &Ref{CacheDir: cacheDir, Client: &http.Client{Timeout: 8 * time.Second}}
}

// fetch returns the document at url, from the cache when it is younger
// than fresh. valid decides whether an answer may be used and cached.
func (r *Ref) fetch(ctx context.Context, url, cacheName string, fresh time.Duration, valid func([]byte) bool) ([]byte, error) {
	path := filepath.Join(r.CacheDir, cacheName)
	if st, err := os.Stat(path); err == nil && time.Since(st.ModTime()) < fresh {
		if data, err := os.ReadFile(path); err == nil && valid(data) {
			return data, nil
		}
	}
	stale := func(cause error) ([]byte, error) {
		// An old copy beats no check at all, but its findings are marked.
		if data, rerr := os.ReadFile(path); rerr == nil && valid(data) {
			r.stale = true
			return data, nil
		}
		return nil, cause
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := r.Client.Do(req)
	if err != nil {
		return stale(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return stale(fmt.Errorf("%s: %s", url, resp.Status))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return stale(err)
	}
	// A proxy or captive portal can answer 200 with something else: never
	// cache or use an answer that does not look like the reference.
	if !valid(data) {
		return stale(fmt.Errorf("%s: unexpected answer", url))
	}
	if err := os.MkdirAll(r.CacheDir, 0o755); err == nil {
		if f, err := os.CreateTemp(r.CacheDir, cacheName+".*.tmp"); err == nil {
			_, werr := f.Write(data)
			cerr := f.Close()
			if werr == nil && cerr == nil {
				_ = os.Rename(f.Name(), path)
			} else {
				_ = os.Remove(f.Name())
			}
		}
	}
	return data, nil
}

// validIndex accepts a service list of realistic size.
func validIndex(data []byte) bool {
	var list []struct {
		Service string `json:"service"`
	}
	return json.Unmarshal(data, &list) == nil && len(list) >= 100
}

// validService accepts a service document with actions.
func validService(data []byte) bool {
	var doc struct {
		Actions []struct {
			Name string `json:"Name"`
		} `json:"Actions"`
	}
	return json.Unmarshal(data, &doc) == nil && len(doc.Actions) > 0 && doc.Actions[0].Name != ""
}

func (r *Ref) loadIndex(ctx context.Context) error {
	return r.loadIndexFresh(ctx, maxAge)
}

func ensure(m map[string]bool) map[string]bool {
	if m == nil {
		return map[string]bool{}
	}
	return m
}

func (r *Ref) loadIndexFresh(ctx context.Context, fresh time.Duration) error {
	if r.index != nil {
		return nil
	}
	data, err := r.fetch(ctx, BaseURL, "index.json", fresh, validIndex)
	if err != nil {
		return err
	}
	var list []struct {
		Service string `json:"service"`
		URL     string `json:"url"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return fmt.Errorf("service reference index: %w", err)
	}
	if len(list) < 100 {
		return fmt.Errorf("service reference index lists only %d services", len(list))
	}
	r.index = map[string]string{}
	for _, s := range list {
		r.index[strings.ToLower(s.Service)] = s.URL
	}
	return nil
}

// service returns the data of one service prefix, nil when AWS has no
// service with that prefix.
func (r *Ref) service(ctx context.Context, prefix string) (*Service, error) {
	return r.serviceFresh(ctx, prefix, maxAge)
}

// missFresh is how old a copy may be before a miss fetches it again: a
// new action or service should not be reported as wrong for a day.
const missFresh = 10 * time.Minute

func (r *Ref) serviceFresh(ctx context.Context, prefix string, fresh time.Duration) (*Service, error) {
	if s, ok := r.services[prefix]; ok {
		return s, nil
	}
	url, ok := r.index[prefix]
	if !ok {
		return nil, nil
	}
	data, err := r.fetch(ctx, url, "service-"+prefix+".json", fresh, validService)
	if err != nil {
		return nil, err
	}
	var raw struct {
		Actions []struct {
			Name                string   `json:"Name"`
			ActionConditionKeys []string `json:"ActionConditionKeys"`
			Annotations         struct {
				Properties struct {
					IsList                 bool `json:"IsList"`
					IsPermissionManagement bool `json:"IsPermissionManagement"`
					IsTaggingOnly          bool `json:"IsTaggingOnly"`
					IsWrite                bool `json:"IsWrite"`
				} `json:"Properties"`
			} `json:"Annotations"`
			Resources []struct {
				Name string `json:"Name"`
			} `json:"Resources"`
		} `json:"Actions"`
		Resources []struct {
			Name       string   `json:"Name"`
			ARNFormats []string `json:"ARNFormats"`
		} `json:"Resources"`
		Operations []struct {
			Name              string `json:"Name"`
			AuthorizedActions []struct {
				Name    string `json:"Name"`
				Service string `json:"Service"`
			} `json:"AuthorizedActions"`
		} `json:"Operations"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("service reference for %s: %w", prefix, err)
	}
	s := &Service{Prefix: prefix, actions: map[string]string{}, ops: map[string][]string{}, opNames: map[string]string{}, details: map[string]Action{}, arns: map[string][]string{}}
	for _, r := range raw.Resources {
		s.arns[r.Name] = r.ARNFormats
	}
	for _, a := range raw.Actions {
		s.actions[strings.ToLower(a.Name)] = a.Name
		p := a.Annotations.Properties
		access := "Read"
		switch {
		case p.IsPermissionManagement:
			access = "Permissions management"
		case p.IsTaggingOnly:
			access = "Tagging"
		case p.IsList:
			access = "List"
		case p.IsWrite:
			access = "Write"
		}
		act := Action{Name: a.Name, Access: access, ConditionKeys: a.ActionConditionKeys}
		for _, r := range a.Resources {
			act.Resources = append(act.Resources, r.Name)
		}
		s.details[strings.ToLower(a.Name)] = act
	}
	for _, o := range raw.Operations {
		s.opNames[strings.ToLower(o.Name)] = o.Name
		for _, a := range o.AuthorizedActions {
			s.ops[strings.ToLower(o.Name)] = append(s.ops[strings.ToLower(o.Name)], a.Service+":"+a.Name)
		}
	}
	if r.services == nil {
		r.services = map[string]*Service{}
	}
	r.services[prefix] = s
	return s, nil
}

// Problem is an action that does not exist.
type Problem struct {
	Action  string
	Message string // what is wrong
	Hint    string // what to use instead, when known
}

var actionRE = regexp.MustCompile(`^([A-Za-z0-9*?-]+):([A-Za-z0-9*?]+)$`)

// Check returns the actions that the service reference does not know.
// When the reference cannot be loaded (offline), it returns an error and
// no problems: an unverifiable action is not reported as wrong.
func (r *Ref) Check(ctx context.Context, actions []string) ([]Problem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.loadIndex(ctx); err != nil {
		return nil, err
	}
	var out []Problem
	seen := map[string]bool{}
	for _, a := range actions {
		if seen[a] || a == "*" {
			continue
		}
		seen[a] = true
		m := actionRE.FindStringSubmatch(a)
		if m == nil {
			if strings.Contains(a, "${") {
				continue // interpolated, not checkable
			}
			out = append(out, Problem{a, fmt.Sprintf("%q is not an IAM action", a), "Actions look like service:Action, for example s3:GetObject."})
			continue
		}
		prefix, name := strings.ToLower(m[1]), m[2]
		if strings.ContainsAny(prefix, "*?") {
			continue // *:* and similar match across services
		}
		svc, err := r.service(ctx, prefix)
		if err != nil {
			return nil, err
		}
		if svc == nil {
			// A service launched since the index was fetched: fetch it once more.
			if !r.refreshed[""] {
				r.refreshed = ensure(r.refreshed)
				r.refreshed[""] = true
				r.index = nil
				if err := r.loadIndexFresh(ctx, missFresh); err != nil {
					return nil, err
				}
				svc, err = r.service(ctx, prefix)
				if err != nil {
					return nil, err
				}
			}
			if svc == nil {
				out = append(out, Problem{a, fmt.Sprintf("AWS has no service with the prefix %q", m[1]), "Check the service prefix in the AWS service authorization reference."})
				continue
			}
		}
		known := func() bool {
			if strings.ContainsAny(name, "*?") {
				return svc.matchesAny(name)
			}
			_, ok := svc.actions[strings.ToLower(name)]
			return ok
		}
		if known() {
			continue
		}
		// An action launched since the copy was fetched: fetch it once more.
		if !r.refreshed[prefix] {
			r.refreshed = ensure(r.refreshed)
			r.refreshed[prefix] = true
			delete(r.services, prefix)
			if fresh, err := r.serviceFresh(ctx, prefix, missFresh); err == nil && fresh != nil {
				svc = fresh
				if known() {
					continue
				}
			}
		}
		if strings.ContainsAny(name, "*?") {
			out = append(out, Problem{a, fmt.Sprintf("%q matches no %s action", a, prefix), ""})
			continue
		}
		p := Problem{Action: a, Message: fmt.Sprintf("%q is not an IAM action, so it grants nothing", a)}
		if auth := svc.ops[strings.ToLower(name)]; len(auth) > 0 {
			p.Hint = fmt.Sprintf("%s is the API operation; it is authorized by %s.", name, strings.Join(unique(auth), " and "))
		} else if near := svc.nearest(name, 3); len(near) > 0 {
			p.Hint = "Did you mean " + strings.Join(near, " or ") + "?"
		}
		out = append(out, p)
	}
	return out, nil
}

// AuthorizedBy returns the IAM actions that authorize an API operation of
// the service with this prefix: the reference's own mapping of operations
// to actions (HeadBucket is authorized by s3:ListBucket), else the action
// of the same name. ok is false when the reference knows neither.
func (r *Ref) AuthorizedBy(ctx context.Context, prefix, operation string) (actions []string, ok bool, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.loadIndex(ctx); err != nil {
		return nil, false, err
	}
	svc, err := r.service(ctx, strings.ToLower(prefix))
	if err != nil || svc == nil {
		return nil, false, err
	}
	if auth := svc.ops[strings.ToLower(operation)]; len(auth) > 0 {
		return unique(auth), true, nil
	}
	if name, ok := svc.actions[strings.ToLower(operation)]; ok {
		return []string{svc.Prefix + ":" + name}, true, nil
	}
	return nil, false, nil
}

func (s *Service) matchesAny(pattern string) bool {
	expr := strings.NewReplacer(`\*`, `.*`, `\?`, `.`).Replace(regexp.QuoteMeta(strings.ToLower(pattern)))
	re, err := regexp.Compile("^" + expr + "$")
	if err != nil {
		return true
	}
	for lower := range s.actions {
		if re.MatchString(lower) {
			return true
		}
	}
	return false
}

// nearest returns up to two of the closest actions within the given edit
// distance.
func (s *Service) nearest(name string, max int) []string {
	type cand struct {
		name string
		d    int
	}
	var cs []cand
	ln := strings.ToLower(name)
	for lower, canon := range s.actions {
		if d := distance(ln, lower); d <= max {
			cs = append(cs, cand{s.Prefix + ":" + canon, d})
		}
	}
	sort.Slice(cs, func(i, j int) bool {
		if cs[i].d != cs[j].d {
			return cs[i].d < cs[j].d
		}
		return cs[i].name < cs[j].name
	})
	var out []string
	for i, c := range cs {
		if i == 2 || c.d > cs[0].d {
			break // only the closest names: a farther one is noise
		}
		out = append(out, c.name)
	}
	return out
}

func distance(a, b string) int {
	if a == b {
		return 0
	}
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

func unique(s []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range s {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

// Lookup describes a service's actions for writing a policy: the actions
// whose names match (a case-insensitive regular expression; empty lists
// all), and the actions that authorize the named API operations.
func (r *Ref) Lookup(ctx context.Context, prefix, match string, operations []string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.loadIndex(ctx); err != nil {
		return "", err
	}
	prefix = strings.ToLower(prefix)
	svc, err := r.service(ctx, prefix)
	if err != nil {
		return "", err
	}
	if svc == nil {
		return "", fmt.Errorf("AWS has no service with the prefix %q", prefix)
	}
	var re *regexp.Regexp
	if match != "" {
		if re, err = regexp.Compile("(?i)" + match); err != nil {
			return "", fmt.Errorf("match: %w", err)
		}
	}
	var b strings.Builder
	var names []string
	for _, a := range svc.details {
		if re == nil || re.MatchString(a.Name) {
			names = append(names, a.Name)
		}
	}
	sort.Strings(names)
	if len(operations) == 0 || match != "" {
		fmt.Fprintf(&b, "%s: %d of %d actions", prefix, len(names), len(svc.details))
		if match != "" {
			fmt.Fprintf(&b, " match %q", match)
		}
		b.WriteString(" (AWS service authorization reference). Action, access level, resource types:\n")
		for i, n := range names {
			if i == 200 {
				fmt.Fprintf(&b, "... and %d more; narrow the match\n", len(names)-200)
				break
			}
			a := svc.details[strings.ToLower(n)]
			res := strings.Join(a.Resources, ", ")
			if res == "" {
				res = "* (no resource-level permissions)"
			}
			fmt.Fprintf(&b, "  %s:%s  %s  %s\n", prefix, a.Name, a.Access, res)
		}
		// The ARN formats of the resource types these actions use, for
		// scoping the Resource element.
		used := map[string]bool{}
		for _, n := range names {
			for _, rt := range svc.details[strings.ToLower(n)].Resources {
				used[rt] = true
			}
		}
		var rts []string
		for rt := range used {
			if len(svc.arns[rt]) > 0 {
				rts = append(rts, rt)
			}
		}
		sort.Strings(rts)
		if len(rts) > 0 && len(rts) <= 20 {
			b.WriteString("Resource types (ARN formats for the Resource element):\n")
			for _, rt := range rts {
				fmt.Fprintf(&b, "  %s  %s\n", rt, strings.Join(svc.arns[rt], " | "))
			}
		}
	}
	if len(operations) > 0 {
		b.WriteString("API operations and the actions that authorize them:\n")
		for _, op := range operations {
			if auth := svc.ops[strings.ToLower(op)]; len(auth) > 0 {
				fmt.Fprintf(&b, "  %s -> %s\n", svc.opNames[strings.ToLower(op)], strings.Join(unique(auth), ", "))
			} else if a, ok := svc.details[strings.ToLower(op)]; ok {
				fmt.Fprintf(&b, "  %s -> %s:%s (an action of the same name)\n", op, prefix, a.Name)
			} else {
				fmt.Fprintf(&b, "  %s -> not an operation of %s\n", op, prefix)
			}
		}
	}
	return b.String(), nil
}

// Expand returns the actions a pattern with wildcards covers, such as
// s3:Get* or s3:*, with their access levels, sorted by name. It covers
// one service; a pattern for every service returns nothing.
func (r *Ref) Expand(ctx context.Context, pattern string) ([]Action, error) {
	prefix, name, ok := strings.Cut(pattern, ":")
	if !ok || strings.ContainsAny(prefix, "*?") {
		return nil, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.loadIndex(ctx); err != nil {
		return nil, err
	}
	svc, err := r.service(ctx, strings.ToLower(prefix))
	if err != nil || svc == nil {
		return nil, err
	}
	expr := strings.NewReplacer(`\*`, `.*`, `\?`, `.`).Replace(regexp.QuoteMeta(strings.ToLower(name)))
	re, err := regexp.Compile("^" + expr + "$")
	if err != nil {
		return nil, err
	}
	var out []Action
	for lower, canonical := range svc.actions {
		if !re.MatchString(lower) {
			continue
		}
		a := svc.details[lower]
		a.Name = svc.Prefix + ":" + canonical
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
