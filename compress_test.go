package main

import (
	"bytes"
	"compress/gzip"
	"encoding/xml"
	"io"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAcceptEncoding(t *testing.T) {
	for _, tc := range []struct {
		header string
		want   bool
	}{
		{"", false},
		{"gzip", true},
		{"deflate, gzip", true},
		{"GZip", true},
		{"gzip;q=0.5", true},
		{"gzip;q=0", false},
		{"gzip;q=0.000", false},
		{"gzip;q=bogus", false},
		{"br, *;q=0.1", true},
		{"br, *;q=0", false},
		{"gzip;q=0, *", false},
		{"gzip;q=0, gzip;q=1", true},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		if tc.header != "" {
			r.Header.Set("Accept-Encoding", tc.header)
		}
		if got := acceptsGzip(r); got != tc.want {
			t.Errorf("Accept-Encoding %q: got %v, want %v", tc.header, got, tc.want)
		}
	}
}

func gunzip(t *testing.T, body []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(body))
	must(t, err)
	out, err := io.ReadAll(zr)
	must(t, err)
	must(t, zr.Close())
	return out
}

func TestGzipResponses(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	a, err := newApp(s, "https://example.test")
	must(t, err)
	story := &item{content: content{Title: "Compressed story", URL: "https://example.org/"}}
	_, err = s.insert(story, "writer", "", "", now)
	must(t, err)
	comment := &item{Root: story.ID, Parent: story.ID, content: content{Text: "A comment"}}
	_, err = s.insert(comment, "writer", "", "", now)
	must(t, err)

	request := func(method, path string, gzipHeader string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, a.origin+path, nil)
		if gzipHeader != "" {
			r.Header.Set("Accept-Encoding", gzipHeader)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}

	plain := request("GET", story.Permalink(), "")
	if plain.Code != 200 || plain.Header().Get("Content-Encoding") != "" ||
		plain.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatalf("identity response has wrong headers: code=%d headers=%v", plain.Code, plain.Header())
	}

	// A cached guest page still gets a fresh gzip encoding per request.
	compressed := request("GET", story.Permalink(), "gzip")
	if compressed.Code != 200 || compressed.Header().Get("Content-Encoding") != "gzip" ||
		compressed.Header().Get("Content-Length") != "" || compressed.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatal("gzip response has wrong headers")
	}
	if !bytes.Equal(gunzip(t, compressed.Body.Bytes()), plain.Body.Bytes()) {
		t.Fatal("gzip page differs from identity page")
	}
	cached := request("GET", story.Permalink(), "gzip")
	if cached.Header().Get("Content-Encoding") != "gzip" ||
		!bytes.Equal(gunzip(t, cached.Body.Bytes()), plain.Body.Bytes()) {
		t.Fatal("cached gzip page differs")
	}

	for _, path := range []string{story.Link() + "/rss", "/static/site.css", "/static/app.js"} {
		plain := request("GET", path, "")
		zipped := request("GET", path, "gzip")
		if plain.Code != 200 || zipped.Code != 200 || zipped.Header().Get("Content-Encoding") != "gzip" ||
			zipped.Header().Get("Vary") != "Accept-Encoding" {
			t.Fatalf("%s: expected a compressed response", path)
		}
		if !bytes.Equal(gunzip(t, zipped.Body.Bytes()), plain.Body.Bytes()) {
			t.Fatalf("%s: compressed response differs", path)
		}
		if path == story.Link()+"/rss" {
			var feed rssDocument
			if err := xml.Unmarshal(gunzip(t, zipped.Body.Bytes()), &feed); err != nil {
				t.Fatal("compressed RSS is invalid:", err)
			}
		}
	}

	// PNGs stay raw, and explicit q=0 opts out.
	png := request("GET", "/static/apple-touch-icon.png", "gzip")
	if png.Code != 200 || png.Header().Get("Content-Encoding") != "" {
		t.Fatal("PNG was compressed")
	}
	refused := request("GET", story.Permalink(), "gzip;q=0, *")
	if refused.Header().Get("Content-Encoding") != "" || !bytes.Equal(refused.Body.Bytes(), plain.Body.Bytes()) {
		t.Fatal("gzip;q=0 was ignored")
	}
	refused = request("GET", story.Permalink(), "gzip;q=0")
	if refused.Header().Get("Content-Encoding") != "" {
		t.Fatal("gzip;q=0 was ignored")
	}

	// HEAD never claims a gzip body and never writes a compressed stream.
	head := request("HEAD", story.Permalink(), "gzip")
	if head.Code != 200 || head.Header().Get("Content-Encoding") != "" || head.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatal("HEAD was compressed")
	}
	headStatic := request("HEAD", "/static/site.css", "gzip")
	if headStatic.Code != 200 || headStatic.Header().Get("Content-Encoding") != "" {
		t.Fatal("static HEAD was compressed")
	}

	// Error responses are not compressed either, but still vary.
	missing := request("GET", "/item/999999/missing", "gzip")
	if missing.Code != 404 || missing.Header().Get("Content-Encoding") != "" ||
		missing.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatal("404 response has wrong headers")
	}
}

func TestGzipVariants(t *testing.T) {
	for _, tc := range []struct {
		contentType string
		want        bool
	}{
		{"text/html; charset=utf-8", true},
		{"text/css", true},
		{"application/javascript", true},
		{"image/svg+xml", true},
		{"application/rss+xml; charset=utf-8", true},
		{"application/manifest+json", true},
		{"image/png", false},
		{"image/jpeg", false},
		{"", false},
	} {
		if got := compressibleType(tc.contentType); got != tc.want {
			t.Errorf("compressibleType(%q) = %v, want %v", tc.contentType, got, tc.want)
		}
	}

	// A compressed 200 with an empty body must still end as a valid gzip member.
	rec := httptest.NewRecorder()
	gz := newGzipResponseWriter(rec)
	gz.Header().Set("Content-Type", "text/plain")
	gz.WriteHeader(200)
	must(t, gz.Close())
	decoded, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	must(t, err)
	out, err := io.ReadAll(decoded)
	must(t, err)
	must(t, decoded.Close())
	if len(out) != 0 {
		t.Fatalf("empty gzip body decoded to %q", out)
	}

	// Content-Length from a handler must be removed when encoding changes.
	rec = httptest.NewRecorder()
	gz = newGzipResponseWriter(rec)
	gz.Header().Set("Content-Type", "text/plain")
	gz.Header().Set("Content-Length", "5")
	_, err = gz.Write([]byte("hello"))
	must(t, err)
	must(t, gz.Close())
	if rec.Header().Get("Content-Length") != "" || rec.Header().Get("Content-Encoding") != "gzip" ||
		string(gunzip(t, rec.Body.Bytes())) != "hello" {
		t.Fatal("bad gzip response metadata")
	}
}
