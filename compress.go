package main

import (
	"compress/gzip"
	"net/http"
	"strconv"
	"strings"
)

// Compress text responses on the way out. Handlers and the guest cache keep
// uncompressed bytes, so each request negotiates encoding independently.
type gzipResponseWriter struct {
	http.ResponseWriter
	gz          *gzip.Writer
	wroteHeader bool
	compress    bool
}

func acceptsGzip(r *http.Request) bool {
	gzipSeen, gzipOK, starOK := false, false, false
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		enc, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		enc = strings.TrimSpace(enc)
		if enc == "" {
			continue
		}
		q := 1.0
		for _, param := range strings.Split(params, ";") {
			name, value, ok := strings.Cut(strings.TrimSpace(param), "=")
			if ok && strings.EqualFold(strings.TrimSpace(name), "q") {
				if parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err != nil || parsed < 0 {
					q = 0
				} else {
					q = parsed
				}
			}
		}
		switch {
		case strings.EqualFold(enc, "gzip"):
			gzipSeen, gzipOK = true, q > 0
		case enc == "*":
			starOK = q > 0
		}
	}
	if gzipSeen {
		return gzipOK
	}
	return starOK
}

func compressibleType(contentType string) bool {
	if i := strings.IndexByte(contentType, ';'); i >= 0 {
		contentType = contentType[:i]
	}
	switch strings.ToLower(strings.TrimSpace(contentType)) {
	case "text/html", "text/css", "text/plain", "text/xml", "text/javascript",
		"application/javascript", "application/xml", "application/json",
		"application/manifest+json", "application/ld+json",
		"application/rss+xml", "application/atom+xml", "text/x-opml",
		"image/svg+xml":
		return true
	}
	return false
}

func newGzipResponseWriter(w http.ResponseWriter) *gzipResponseWriter {
	return &gzipResponseWriter{ResponseWriter: w}
}

func (g *gzipResponseWriter) WriteHeader(code int) {
	if g.wroteHeader {
		return
	}
	g.wroteHeader = true
	if code == http.StatusOK && compressibleType(g.Header().Get("Content-Type")) {
		g.compress = true
		g.Header().Del("Content-Length")
		g.Header().Set("Content-Encoding", "gzip")
		g.gz = gzip.NewWriter(g.ResponseWriter)
	}
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipResponseWriter) Write(b []byte) (int, error) {
	if !g.wroteHeader {
		g.WriteHeader(http.StatusOK)
	}
	if !g.compress {
		return g.ResponseWriter.Write(b)
	}
	return g.gz.Write(b)
}

func (g *gzipResponseWriter) Close() error {
	if g.gz == nil {
		return nil
	}
	return g.gz.Close()
}
