package terraform

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DocEntry is one page of a provider's documentation.
type DocEntry struct {
	Category    string `json:"category"`
	Slug        string `json:"slug"`
	Subcategory string `json:"subcategory,omitempty"`
}

// DocIndex lists every page of a category (resources, data-sources,
// ephemeral-resources) of a provider version, with its subcategory.
func (r *Registry) DocIndex(ctx context.Context, source, version, category string) ([]DocEntry, error) {
	ns, name := SplitSource(source)
	pv, err := r.resolveVersion(ctx, ns, name, version)
	if err != nil {
		return nil, err
	}
	var out []DocEntry
	for page := 1; page <= 50; page++ {
		var list struct {
			Data []struct {
				Attributes struct {
					Slug        string `json:"slug"`
					Subcategory string `json:"subcategory"`
				} `json:"attributes"`
			} `json:"data"`
		}
		q := url.Values{}
		q.Set("filter[provider-version]", pv.ID)
		q.Set("filter[category]", category)
		q.Set("filter[language]", "hcl")
		q.Set("page[size]", "100")
		q.Set("page[number]", strconv.Itoa(page))
		if err := r.get(ctx, "/v2/provider-docs?"+q.Encode(), 24*time.Hour, &list); err != nil {
			return nil, err
		}
		for _, d := range list.Data {
			out = append(out, DocEntry{Category: category, Slug: d.Attributes.Slug, Subcategory: d.Attributes.Subcategory})
		}
		if len(list.Data) < 100 {
			break
		}
	}
	return out, nil
}

// SearchHit is a page that answers a search, with why.
type SearchHit struct {
	Type        string `json:"type"` // aws_cloudfront_distribution, data.aws_ami
	Category    string `json:"category"`
	Subcategory string `json:"subcategory,omitempty"`
	Score       int    `json:"score"`
	// Arguments are argument lines of the page that match the query.
	Arguments []string `json:"arguments,omitempty"`
	// Section is the example section that matches best, its heading and
	// the resource types its code uses.
	Section      string   `json:"section,omitempty"`
	SectionTypes []string `json:"section_types,omitempty"`
}

var searchStop = map[string]bool{"a": true, "an": true, "the": true, "for": true, "with": true, "to": true, "in": true, "of": true, "and": true, "or": true,
	"how": true, "do": true, "i": true, "use": true, "using": true, "which": true, "what": true, "resource": true, "resources": true, "terraform": true,
	"on": true, "into": true, "from": true, "by": true, "my": true, "is": true, "aws": true, "azure": true, "google": true, "gcp": true}

// searchTerms splits a query into lower-case stems: "CloudFront logging
// v2" gives cloudfront, log, v2.
func searchTerms(q string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(q), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	}) {
		if searchStop[w] || len(w) < 2 {
			continue
		}
		w = stem(w)
		if !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	return out
}

func stem(w string) string {
	for _, suf := range []string{"ging", "ing", "ies", "es", "s"} {
		if strings.HasSuffix(w, suf) && len(w)-len(suf) >= 3 {
			base := strings.TrimSuffix(w, suf)
			if suf == "ies" {
				base += "y"
			}
			if suf == "ging" {
				base = strings.TrimSuffix(w, "ging")
			}
			return base
		}
	}
	return w
}

// termMatches says how well a term matches a word: 2 for the same stem, 1
// for a long shared start.
func termMatches(term, word string) int {
	w := stem(word)
	if w == term {
		return 2
	}
	// rotate and rotation, replicate and replication share their start.
	cp := 0
	for cp < len(w) && cp < len(term) && w[cp] == term[cp] {
		cp++
	}
	if cp >= 5 || cp >= 4 && (cp == len(w) || cp == len(term)) {
		return 1
	}
	return 0
}

// ScoreDocEntry rates a page's name and subcategory against the terms.
func scoreDocEntry(e DocEntry, terms []string) int {
	words := strings.Split(e.Slug, "_")
	sub := strings.FieldsFunc(strings.ToLower(e.Subcategory), func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') })
	score, matched := 0, 0
	for _, t := range terms {
		best := 0
		for _, w := range words {
			best = max(best, 3*termMatches(t, w))
		}
		for _, w := range sub {
			best = max(best, 2*termMatches(t, w))
		}
		if best > 0 {
			matched++
		}
		score += best
	}
	// Pages that match more of the terms come first.
	return score + 4*matched
}

var (
	sectionRE  = regexp.MustCompile(`^#{2,4}\s+(.+)$`)
	argLineRE  = regexp.MustCompile("^\\s*\\*\\s+`([A-Za-z0-9_]+)`")
	exampleRE  = regexp.MustCompile(`(?m)^\s*(resource|data|ephemeral)\s+"([A-Za-z0-9_]+)"`)
	exampleTag = map[string]string{"data": "data.", "ephemeral": "ephemeral."}
)

// scoreContent rates a page's text: the example section and the argument
// lines that match the terms best. context are words every heading of
// the page stands under (its type and subcategory): "With V2 logging to
// S3" on the CloudFront distribution's page is about CloudFront.
func scoreContent(content string, terms, context []string) (int, string, []string, []string) {
	type section struct {
		heading string
		body    []string
	}
	var sections []section
	cur := section{}
	for _, l := range strings.Split(content, "\n") {
		if m := sectionRE.FindStringSubmatch(l); m != nil {
			sections = append(sections, cur)
			cur = section{heading: strings.TrimSpace(m[1])}
			continue
		}
		cur.body = append(cur.body, l)
	}
	sections = append(sections, cur)
	matchText := func(text string) (int, int) {
		words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') })
		score, hit := 0, 0
		for _, t := range terms {
			best := 0
			for _, w := range words {
				best = max(best, termMatches(t, w))
			}
			if best > 0 {
				hit++
			}
			score += best
		}
		return score, hit
	}
	bestScore, bestHeading := 0, ""
	var bestTypes []string
	for _, s := range sections {
		if s.heading == "" {
			continue
		}
		hs, hhit := matchText(s.heading + " " + strings.Join(context, " "))
		body := strings.Join(s.body, "\n")
		types := exampleTypes(body)
		if len(types) == 0 || hhit == 0 {
			continue
		}
		score := 3*hs + 2*hhit
		if hhit == len(terms) {
			score += 12 // a section about everything asked
		}
		if score > bestScore {
			bestScore, bestHeading, bestTypes = score, s.heading, types
		}
	}
	var args []string
	argScore := 0
	for _, l := range strings.Split(content, "\n") {
		m := argLineRE.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		s, hit := matchText(m[1] + " " + l)
		if hit >= 2 || hit == len(terms) && hit > 0 {
			line := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "*"))
			if len(line) > 220 {
				line = line[:220] + "..."
			}
			args = append(args, line)
			argScore += s
			if len(args) == 3 {
				break
			}
		}
	}
	return bestScore + min(argScore, 8), bestHeading, bestTypes, args
}

// exampleTypes lists the resource, data source and ephemeral types a
// piece of documentation's code uses.
func exampleTypes(text string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range exampleRE.FindAllStringSubmatch(text, -1) {
		t := exampleTag[m[1]] + m[2]
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

// SearchDocs finds the resources, data sources and ephemeral resources of
// a provider version that fit a question: by their names and
// subcategories first, then by the text of the best candidates' pages,
// whose matching example sections name the types they combine (CloudFront
// logging v2 is a distribution plus aws_cloudwatch_log_delivery_*).
func (r *Registry) SearchDocs(ctx context.Context, source, version, query string, limit int) ([]SearchHit, error) {
	terms := searchTerms(query)
	if len(terms) == 0 {
		return nil, fmt.Errorf("the query has no words to search for")
	}
	_, name := SplitSource(source)
	var entries []DocEntry
	for _, cat := range []string{"resources", "data-sources", "ephemeral-resources"} {
		list, err := r.DocIndex(ctx, source, version, cat)
		if err != nil {
			if cat == "ephemeral-resources" {
				continue
			}
			return nil, err
		}
		entries = append(entries, list...)
	}
	type cand struct {
		e     DocEntry
		score int
	}
	var cands []cand
	for _, e := range entries {
		if s := scoreDocEntry(e, terms); s > 4 {
			if e.Category == "data-sources" {
				s -= 2 // a question is about what to build more often than what to read
			}
			cands = append(cands, cand{e, s})
		}
	}
	// Of equal matches, the central page (cloudfront_distribution) comes
	// before the settings around it (cloudfront_cache_policy).
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		wi, wj := strings.Count(cands[i].e.Slug, "_"), strings.Count(cands[j].e.Slug, "_")
		if wi != wj {
			return wi < wj
		}
		return cands[i].e.Slug < cands[j].e.Slug
	})
	if len(cands) > 30 {
		cands = cands[:30]
	}
	// The pages are read in parallel; the registry client caches them.
	docs := make([]*Doc, len(cands))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, c := range cands {
		wg.Add(1)
		go func(i int, e DocEntry) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if doc, err := r.Doc(ctx, source, version, e.Category, e.Slug); err == nil {
				docs[i] = doc
			}
		}(i, c.e)
	}
	wg.Wait()
	var hits []SearchHit
	for i, c := range cands {
		typ := c.e.Slug
		if !strings.HasPrefix(typ, name+"_") {
			typ = name + "_" + typ
		}
		h := SearchHit{Type: typ, Category: c.e.Category, Subcategory: c.e.Subcategory, Score: c.score}
		switch c.e.Category {
		case "data-sources":
			h.Type = "data." + typ
		case "ephemeral-resources":
			h.Type = "ephemeral." + typ
		}
		if doc := docs[i]; doc != nil {
			context := append(strings.Split(c.e.Slug, "_"), strings.Fields(strings.ToLower(c.e.Subcategory))...)
			s, heading, types, args := scoreContent(doc.Content, terms, context)
			for _, t := range types {
				if t != h.Type {
					h.SectionTypes = append(h.SectionTypes, t)
				}
			}
			h.Score += s
			h.Section, h.Arguments = heading, args
		}
		hits = append(hits, h)
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}
