package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

type smartLink struct {
	Ref   string `json:"ref,omitempty"`
	Title string `json:"title,omitempty"`
	Local string `json:"local,omitempty"`
	Icon  string `json:"icon,omitempty"`
}

// Fragments never leave the site. Links to different sections can share
// metadata while each anchor keeps its original destination.
func linkPage(raw string) string {
	page, _, _ := strings.Cut(raw, "#")
	return page
}

// Match the renderer's bare URLs, including its link budget and exclusions
// for code and hand-written Markdown labels. Keep publication order.
func bareLinks(text string, story bool) []string {
	if !strings.Contains(text, "http") {
		return nil
	}
	var buf bytes.Buffer
	var links []string
	seen := make(map[string]bool)
	f := formatter{out: &buf, links: bodyLinkLimit(story), collectURL: func(page string) {
		if !seen[page] {
			seen[page] = true
			links = append(links, page)
		}
	}}
	f.render(text, story)
	return links
}

// Compare actual text, not stored previews. An unrelated edit must never
// cause a visit to a legacy link or retry a previously unsuccessful lookup.
func linkChanges(original string, it *item) (added []string, removed string) {
	old := bareLinks(original, it.Story())
	current := bareLinks(it.Text, it.Story())
	for _, page := range current {
		if !slices.Contains(old, page) {
			added = append(added, page)
		}
	}
	var drop []string
	for _, page := range old {
		if !slices.Contains(current, page) {
			delete(it.smart, page)
			drop = append(drop, page)
		}
	}
	if len(drop) > 0 {
		b, _ := json.Marshal(drop)
		removed = string(b)
	}
	return added, removed
}

const previewsPerItem = 8

// Keep only references with each post. New publications and the one-time
// migration share exactly the same URL exclusions and per-item budget.
func (a *app) linkReferences(it *item, pages []string) (map[string]smartLink, []previewJob) {
	if len(pages) == 0 {
		return nil, nil
	}
	origin, _ := url.Parse(a.origin)
	local := origin.Hostname()
	slots := previewsPerItem - len(it.smart)
	links := make(map[string]smartLink)
	var jobs []previewJob
	for _, page := range pages {
		prev, exists := it.smart[page]
		if !exists && slots <= 0 {
			continue
		}
		u, err := url.Parse(page)
		if err != nil {
			continue
		}
		if sameSiteHost(u.Hostname(), local) {
			if target := internalTarget(u, origin); target != "" && prev.Local == "" {
				links[page] = smartLink{Local: target}
			}
		} else if previewURL(u, local) {
			ref := previewKey(u, false)
			if prev.Ref == "" {
				links[page] = smartLink{Ref: ref}
			}
			jobs = append(jobs, previewJob{it.ID, page, ref})
		}
		if _, ok := links[page]; ok && !exists {
			slots--
		}
	}
	return links, jobs
}

var savePreview = script("smart_link", "front", "visible", "preview_refs")

func (s *store) saveLinks(it *item, links map[string]smartLink) (string, error) {
	if len(links) == 0 {
		return "skip", nil
	}
	data, _ := json.Marshal(links)
	return s.run(savePreview, it.ID, it.Version, data, previewsPerItem)
}

// Register references before sending the publication receipt. Cached and
// internal links then appear on the first load without spending a fetch slot.
func (q *request) queueLinks(it *item, pages []string) {
	if len(pages) == 0 {
		return
	}
	a, now := q.app, q.Now
	links, jobs := a.linkReferences(it, pages)
	result, err := a.saveLinks(it, links)
	if err == nil && result == "stale" {
		// A second edit can commit between publication and registration.
		// Only register links still present in the new revision.
		current, readErr := a.get(it.ID, "")
		if readErr != nil || current.Status != "live" {
			return
		}
		remaining := bareLinks(current.Text, current.Story())
		pages = slices.DeleteFunc(pages, func(page string) bool { return !slices.Contains(remaining, page) })
		links, jobs = a.linkReferences(current, pages)
		result, err = a.saveLinks(current, links)
	}
	if err != nil || result != "saved" || len(jobs) == 0 {
		return
	}
	due, err := a.duePreviews(jobs, now)
	if err != nil {
		return
	}
	for _, job := range due {
		if !q.allowLink() || !a.linkPool.enqueue(a.watchCtx, func(ctx context.Context) {
			_ = a.refreshPreview(ctx, job, now, false)
		}) {
			return
		}
	}
}

func (s *store) duePreviews(jobs []previewJob, now int64) ([]previewJob, error) {
	refs := make(map[string]bool)
	for _, job := range jobs {
		refs[job.ref] = true
	}
	records, err := s.cachedPreviews(refs)
	if err != nil {
		return nil, err
	}
	due := jobs[:0]
	for _, job := range jobs {
		if refs[job.ref] && records.due(job.ref, now) {
			due = append(due, job)
			delete(refs, job.ref)
		}
	}
	return due, nil
}

// Bound both queued and active jobs. Redis coordinates duplicate lookups
// across processes and accounts, including shared favicon requests.
type previewPool struct {
	requests chan struct{}
	fetches  chan struct{}
	jobs     sync.WaitGroup
}

func newPreviewPool(active, queued int) previewPool {
	return previewPool{
		requests: make(chan struct{}, active+queued),
		fetches:  make(chan struct{}, active),
	}
}

func (p *previewPool) enqueue(ctx context.Context, work func(context.Context)) bool {
	select {
	case p.requests <- struct{}{}:
	default:
		return false
	}
	p.jobs.Go(func() {
		defer func() { <-p.requests }()
		ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		select {
		case p.fetches <- struct{}{}:
			defer func() { <-p.fetches }()
			if ctx.Err() == nil {
				work(ctx)
			}
		case <-ctx.Done():
		}
	})
	return true
}

func (f *formatter) smartAnchor(raw string, link smartLink) {
	u, _ := url.Parse(raw) // Validated by linkKey.
	f.out.WriteString(`<a class="smart-link" rel="ugc nofollow noreferrer" href="`)
	f.literal(raw)
	f.out.WriteString(`">`)
	if link.Icon != "" {
		f.out.WriteString(`<img alt="" width="16" height="16" src="data:image/png;base64,`)
		f.literal(link.Icon)
		f.out.WriteString(`">`)
	}
	f.out.WriteString(`<bdi>`)
	f.literal(link.Title)
	f.out.WriteString(`</bdi> <span dir="ltr">`)
	f.literal(strings.TrimPrefix(strings.ToLower(u.Hostname()), "www."))
	f.out.WriteString(`</span></a>`)
}
