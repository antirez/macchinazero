package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/gomodule/redigo/redis"
)

var previewWork = script("preview_work", "visible")

type previewBatch struct {
	root, cursor, after int64
	jobs                []previewJob
}

// The activity queue reads only saved references. The one-time scan needs
// the original content, including the full text of long articles, and
// reuses the publication formatter. Neither path reads hidden bodies.
func (a *app) previewBatch(now int64) (*previewBatch, error) {
	c := a.primary.Get()
	rows, err := redis.Values(previewWork.Do(c, a.prefix, "batch", 32))
	c.Close()
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	var b previewBatch
	rows, err = redis.Scan(rows, &b.root, &b.cursor, &b.after)
	if err != nil {
		return nil, err
	}
	if b.root != 0 {
		for len(rows) != 0 {
			var id int64
			var data []byte
			rows, err = redis.Scan(rows, &id, &data)
			if err != nil {
				return nil, err
			}
			var links map[string]smartLink
			if err = json.Unmarshal(data, &links); err != nil {
				return nil, err
			}
			for page, link := range links {
				if link.Ref != "" {
					b.jobs = append(b.jobs, previewJob{id, page, link.Ref})
				}
			}
		}
	} else {
		ids, err := redis.Int64s(rows, nil)
		if err != nil {
			return nil, err
		}
		items, err := a.items(ids, "")
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			if it.Status != "live" {
				continue
			}
			if err := a.loadArticle(it); err != nil {
				return nil, err
			}
			links, jobs := a.linkReferences(it, bareLinks(it.Text, it.Story()))
			if result, err := a.saveLinks(it, links); err != nil {
				return nil, err
			} else if result == "stale" {
				return nil, errPreviewLater
			}
			b.jobs = append(b.jobs, jobs...)
		}
	}
	b.jobs, err = a.duePreviews(b.jobs, now)
	return &b, err
}

// Maintain a single low-priority worker per process. Other instances may
// claim the same batch, but the per-resource leases, site-wide pacing and
// cursor comparison make replay safe. No network request holds a Redis slot.
func (a *app) previewStep(ctx context.Context, b *previewBatch, now int64) (*previewBatch, error) {
	if len(a.linkPool.requests) != 0 {
		return b, nil
	}
	if b == nil {
		var err error
		b, err = a.previewBatch(now)
		if err != nil || b == nil {
			return nil, err
		}
	}
	if len(b.jobs) > 0 {
		select {
		case a.linkPool.fetches <- struct{}{}:
			defer func() { <-a.linkPool.fetches }()
		default:
			return b, nil
		}
		jobCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		err := a.refreshPreview(jobCtx, b.jobs[0], now, true)
		if errors.Is(err, errPreviewChanged) {
			// Several posts may have shared this job. Rebuild the batch
			// at the same cursor to find a surviving public reference.
			return nil, nil
		}
		if errors.Is(err, errPreviewLater) {
			return b, nil
		}
		if err != nil && !errors.Is(err, context.DeadlineExceeded) {
			return b, err
		}
		b.jobs = b.jobs[1:]
		if len(b.jobs) > 0 {
			return b, nil
		}
	}
	if ctx.Err() != nil {
		return b, ctx.Err()
	}
	_, err := a.run(previewWork, "done", b.root, b.cursor, b.after)
	return nil, err
}

func (a *app) maintainPreviews(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var b *previewBatch
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			var err error
			b, err = a.previewStep(ctx, b, time.Now().Unix())
			if err != nil && ctx.Err() == nil && !errors.Is(err, errPreviewLater) {
				log.Printf("link maintenance interrupted (%T)", err)
			}
		}
	}
}
