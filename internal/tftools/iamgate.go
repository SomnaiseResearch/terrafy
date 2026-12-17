package tftools

import (
	"fmt"
	"path/filepath"

	"github.com/SomnaiseResearch/terrafy/internal/iamsim"
)

// iamFindings checks the IAM wiring of a module's workloads offline: a
// service that cannot assume the role it is given blocks; a permission a
// workload needs and its role lacks is a note, since a policy outside
// the module may grant it. Only workloads whose files (or whose role's
// files) the turn changed are reported; checked says whether the module
// has workloads at all.
func (g *Gate) iamFindings(dir string, files []string) (found []gateFinding, checked bool) {
	m, err := iamsim.Load(dir, g.E.Root)
	if err != nil {
		return nil, false
	}
	reqs, n := m.Requirements(), m.Workloads()
	if n == 0 {
		return nil, false
	}
	scope := map[string]bool{}
	for _, f := range files {
		scope[filepath.Base(f)] = true
	}
	for _, r := range reqs {
		if len(scope) > 0 {
			hit := false
			for _, f := range r.Files {
				hit = hit || scope[f]
			}
			if !hit {
				continue
			}
		}
		text := "iam: " + r.Text
		if !r.Blocking {
			text += " Check with tf_iam_simulate."
		}
		found = append(found, gateFinding{blocking: r.Blocking, text: text, relay: !r.Blocking})
	}
	return found, true
}

// iamStage is the gate ladder's iam stage for the findings.
func iamStage(found []gateFinding) (string, string) {
	blocking := 0
	for _, f := range found {
		if f.blocking {
			blocking++
		}
	}
	switch {
	case blocking > 0:
		return "fail", fmt.Sprintf("%d role(s) a service cannot assume", blocking)
	case len(found) > 0:
		return "note", fmt.Sprintf("%d missing permission(s)", len(found))
	}
	return "pass", ""
}
