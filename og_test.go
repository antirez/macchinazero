package main

import (
	"strings"
	"testing"
)

func TestOpenGraphValues(t *testing.T) {
	q := &request{app: &app{origin: "https://example.test"}}

	home := &page{request: q, View: "feed", Title: "Top", Path: "/"}
	if home.OGTitle() != "Top · Macchina Zero" || home.OGType() != "website" ||
		home.OGDescription() != "News & discussion from Italy" ||
		home.OGURL() != "https://example.test/" {
		t.Fatalf("home OG values: %q %q %q %q",
			home.OGTitle(), home.OGType(), home.OGDescription(), home.OGURL())
	}

	story := &item{content: content{Title: "Ciao", Text: strings.Repeat("parola ", 40)}}
	thread := &page{request: q, View: "thread", Title: "Ciao", Path: "/item/7/ciao", Story: story}
	if thread.OGType() != "article" || thread.OGURL() != "https://example.test/item/7/ciao" {
		t.Fatalf("thread OG type/url: %q %q", thread.OGType(), thread.OGURL())
	}
	if !strings.HasSuffix(thread.OGDescription(), "…") {
		t.Fatalf("thread OG description should be truncated: %q", thread.OGDescription())
	}

	community := &page{request: q, View: "feed", Title: "/go", Path: "/s/go", Description: "Go in Italia"}
	if community.OGDescription() != "Go in Italia" || community.OGURL() != "https://example.test/s/go" {
		t.Fatalf("community OG values: %q %q", community.OGDescription(), community.OGURL())
	}
}
