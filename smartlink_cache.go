package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/gomodule/redigo/redis"
)

const (
	titleFresh = 7 * 86400
	iconFresh  = 30 * 86400
)

// The original page URL stays with the post. Only the fragment-free lookup
// key and validated favicon candidates are needed in the shared cache.
type iconCandidate struct {
	URL string `json:"url"`
	Ref string `json:"ref"`
}

type previewRecord struct {
	Value    string          `json:"value,omitempty"` // title or re-encoded PNG
	Icons    []iconCandidate `json:"icons,omitempty"`
	Next     int64           `json:"next,omitempty"`
	Failures int             `json:"failures,omitempty"`
	Gone     int             `json:"gone,omitempty"`
	Endpoint string          `json:"endpoint,omitempty"`
	ETag     string          `json:"etag,omitempty"`
	Modified string          `json:"modified,omitempty"`
}

func previewKey(u *url.URL, icon bool) string {
	v := *u
	v.Host = strings.ToLower(v.Host)
	v.Fragment, v.RawFragment = "", ""
	if v.Path == "" {
		v.Path = "/"
	}
	if icon {
		return "i" + digest(v.String())
	}
	return "p" + digest(v.String())
}

// Fetch each page and icon at most once per document, even in a long
// discussion. Rendering never schedules requests or extends freshness.
type previewRecords map[string]previewRecord

// Use the same pipelined GETs as the guest cache. The site's Redis user
// does not need a separate MGET grant to render linked stories.
func (s *store) previewBatch(refs []string) ([][]byte, error) {
	c := s.primary.Get()
	defer c.Close()
	for _, ref := range refs {
		if err := c.Send("GET", s.prefix+"preview:"+ref); err != nil {
			return nil, err
		}
	}
	return redis.ByteSlices(c.Do(""))
}

func (s *store) cachedPreviews(refs map[string]bool) (previewRecords, error) {
	out := make(previewRecords)
	// At most two levels: page records, then their favicon records.
	for level := 0; level < 2 && len(refs) != 0; level++ {
		icons := make(map[string]bool)
		for batch := range slices.Chunk(slices.Collect(maps.Keys(refs)), commentBatch) {
			rows, err := s.previewBatch(batch)
			if err != nil {
				return nil, err
			}
			for i, data := range rows {
				var record previewRecord
				if len(data) == 0 || json.Unmarshal(data, &record) != nil {
					continue
				}
				out[batch[i]] = record
				for _, icon := range record.Icons {
					icons[icon.Ref] = true
				}
			}
		}
		refs = icons
	}
	return out, nil
}

func (records previewRecords) due(ref string, now int64) bool {
	page := records[ref]
	if page.Next <= now {
		return true
	}
	for _, icon := range page.Icons {
		entry := records[icon.Ref]
		if entry.Next <= now {
			return true
		}
		if entry.Value != "" {
			break
		}
	}
	return false
}

func (records previewRecords) preview(ref string) smartLink {
	page := records[ref]
	link := smartLink{Ref: ref, Title: page.Value}
	for _, icon := range page.Icons {
		if link.Icon = records[icon.Ref].Value; link.Icon != "" {
			break
		}
	}
	return link
}

// A failed validation preserves the last good value. Only consecutive
// explicit 404/410 responses retire it. Retry on future activity, never
// on a timer for every URL in the archive.
func (old previewRecord) updated(res linkResponse, local string, icon bool, now int64) previewRecord {
	next := now + titleFresh
	if icon {
		next = now + iconFresh
	}
	if res.status == http.StatusNotModified && old.Value != "" {
		old.Next, old.Failures, old.Gone = next, 0, 0
		if tag := res.header.Get("ETag"); tag != "" && len(tag) <= 512 {
			old.ETag = tag
		}
		if modified := res.header.Get("Last-Modified"); modified != "" && len(modified) <= 128 {
			old.Modified = modified
		}
		return old
	}
	if res.status == http.StatusOK {
		fresh := previewRecord{Next: next, Endpoint: digest(res.page.String())}
		if tag := res.header.Get("ETag"); len(tag) <= 512 {
			fresh.ETag = tag
		}
		if modified := res.header.Get("Last-Modified"); len(modified) <= 128 {
			fresh.Modified = modified
		}
		if icon {
			fresh.Value = linkIcon(res.body)
		} else {
			title, href := linkHead(res.body)
			fresh.Value = title
			for _, raw := range []string{href, "/favicon.ico"} {
				if raw == "" {
					continue
				}
				u, err := res.page.Parse(raw)
				if err != nil || res.page.Scheme == "https" && u.Scheme != "https" || !previewURL(u, local) {
					continue
				}
				u.Fragment, u.RawFragment = "", ""
				key := previewKey(u, true)
				if len(fresh.Icons) == 0 || fresh.Icons[0].Ref != key {
					fresh.Icons = append(fresh.Icons, iconCandidate{u.String(), key})
				}
			}
		}
		if fresh.Value != "" {
			return fresh
		}
	}
	if res.status == http.StatusNotFound || res.status == http.StatusGone {
		old.Gone++
		if old.Gone >= 3 {
			old = previewRecord{Failures: old.Failures}
		}
	} else {
		old.Gone = 0
	}
	old.Failures++
	old.Next = now + min(int64(3600)<<min(old.Failures-1, 8), titleFresh)
	return old
}

type previewJob struct {
	id        int64
	page, ref string
}

var previewCache = script("preview_cache", "visible", "preview_refs")
var errPreviewLater = errors.New("preview work deferred")
var errPreviewChanged = errors.New("preview source changed")

// Network I/O is outside Redis. Short leases coalesce lookups across workers.
// A single maintenance slot pays for the page and its optional icon requests.
func (a *app) refreshPreview(ctx context.Context, job previewJob, now int64, background bool) error {
	site := url.URL{Host: a.host}
	local := site.Hostname()
	resource := func(raw, ref string, icon bool) (previewRecord, error) {
		var old previewRecord
		if ctx.Err() != nil {
			return old, ctx.Err()
		}
		u, err := url.Parse(raw)
		if err != nil || !previewURL(u, local) || previewKey(u, icon) != ref {
			return old, nil
		}
		owner := token()
		reply, err := a.run(previewCache, "claim", ref, owner, job.id, job.page, now, job.ref, background)
		if err != nil {
			return old, err
		}
		switch reply {
		case "later", "busy":
			// A maintenance batch cannot advance past a lease whose owner
			// may have stopped. Foreground callers already share the record.
			return old, errPreviewLater
		case "changed":
			return old, errPreviewChanged
		case "skip":
			return old, nil
		}
		if data, ok := strings.CutPrefix(reply, "fresh"); ok {
			err := json.Unmarshal([]byte(data), &old)
			return old, err
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(reply, "fetch")), &old); err != nil {
			return old, err
		}
		background = false
		res := fetchLink(ctx, a.linkHTTP, local, u, icon, old)
		if a.watchCtx.Err() != nil || errors.Is(ctx.Err(), context.Canceled) {
			_, _ = a.run(previewCache, "cancel", ref, owner)
			return old, context.Canceled
		}
		fresh := old.updated(res, local, icon, now)
		data, _ := json.Marshal(fresh)
		saved, err := a.run(previewCache, "finish", ref, owner, data)
		if err != nil || saved != "saved" {
			return old, err
		}
		return fresh, nil
	}
	page, err := resource(job.page, job.ref, false)
	if err != nil {
		return err
	}
	for _, icon := range page.Icons {
		found, err := resource(icon.URL, icon.Ref, true)
		if err != nil || found.Value != "" {
			return err
		}
	}
	return nil
}
