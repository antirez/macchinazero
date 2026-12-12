package main

import (
	"regexp"
	"strings"
	"testing"
)

func TestCommentFormatting(t *testing.T) {
	for _, tc := range []struct{ text, html string }{
		{"*a* **b**", "<em>a</em> <strong>b</strong>"},
		{"(**ciao**), *sì*!", "(<strong>ciao</strong>), <em>sì</em>!"},
		{"**bold *inside* here**", "<strong>bold <em>inside</em> here</strong>"},
		{"*a **b* c**", "<em>a **b</em> c**"},
		{"* before **bold** *", "* before <strong>bold</strong> *"},
		{"*one\nline*", "*one\nline*"},
		{"*unclosed *good*", "*unclosed <em>good</em>"},
		{"a*b*c  2 * 3 * 4  int *p = *q;", "a*b*c  2 * 3 * 4  int *p = *q;"},
		{"* x * **oops* ****", "* x * **oops* ****"},
		{`\*literal\* and \*\*literal\*\*`, "*literal* and **literal**"},
		{"\\> \\` \\\\ C:\\path", "&gt; ` \\ C:\\path"},
		{"> *quote* <b>", "<q><em>quote</em> &lt;b&gt;</q>"},
		{"`**bold** <x>`", "<code>**bold** &lt;x&gt;</code>"},
		{"    line 1\r\n      2 * 2", "<pre><code>line 1\n  2 * 2</code></pre>"},
		{fence + "*literal*" + fence, "<pre><code>*literal*</code></pre>"},
		{fence + "go\n  <x>\n*no* https://example.com\n" + fence, "<pre><code>  &lt;x&gt;\n*no* https://example.com</code></pre>"},
		{fence + "\n</code></pre>", "<pre><code>&lt;/code&gt;&lt;/pre&gt;</code></pre>"},
	} {
		if got := string(body(tc.text)); got != tc.html {
			t.Errorf("%q => %q, want %q", tc.text, got, tc.html)
		}
	}
}

func TestCommentLinks(t *testing.T) {
	const anchor = `<a rel="ugc nofollow noreferrer" href="`
	for _, tc := range []struct{ text, html string }{
		{"[foo](https://example.org).", anchor + `https://example.org">foo</a>.`},
		{"**[Go docs](http://example.org/a_(b)#c)**", "<strong>" + anchor + `http://example.org/a_(b)#c">Go docs</a></strong>`},
		{"> [<b> & *x*](https://example.org/?a=1&b=2)", "<q>" + anchor + `https://example.org/?a=1&amp;b=2">&lt;b&gt; &amp; *x*</a></q>`},
		{"[one](https://a.org)[two](https://b.org/!)", anchor + `https://a.org">one</a>` + anchor + `https://b.org/!">two</a>`},
		{"(https://example.org/).", "(" + anchor + `https://example.org/">https://example.org/</a>).`},
		{"`[foo](https://example.org)`", "<code>[foo](https://example.org)</code>"},
		{"[bad](javascript:alert(1))", "[bad](javascript:alert(1))"},
		{"[bad](https://a.org@b.org)", "[bad](https://a.org@b.org)"},
		{"[ ](https://a.org)", "[ ](https://a.org)"},
	} {
		if got := string(body(tc.text)); got != tc.html {
			t.Errorf("%q => %q, want %q", tc.text, got, tc.html)
		}
	}
	// A labelled link uses the same budget as a plain URL. Beyond the
	// limit preserve the entire source, including the destination.
	last := "[last](https://b.org)"
	got := string(body(strings.Repeat("[a](https://a.org) https://b.org ", 8) + last))
	if strings.Count(got, anchor) != 16 || !strings.HasSuffix(got, last) {
		t.Fatal("link limit or literal fallback failed")
	}
}

func TestCommentCode(t *testing.T) {
	for _, lang := range []string{"C", "c"} {
		src := fence + lang + "\r\nint *p = 12; /* int\nreturn */\n\"https://a.com\" // <script>\n" + fence + "\n**after**"
		html := string(body(src))
		for _, want := range []string{
			`<span class="c-keyword">int</span> *p`,
			`<span class="c-number">12</span>`,
			"<span class=\"c-comment\">/* int\nreturn */</span>",
			`<span class="c-string">&#34;https://a.com&#34;</span>`,
			`<span class="c-comment">// &lt;script&gt;</span>`,
			"</code></pre><strong>after</strong>",
		} {
			if !strings.Contains(html, want) {
				t.Errorf("missing %q in %s", want, html)
			}
		}
	}
	html := string(body(fence + "C\n" + strings.Repeat("int ", 500) + "\n" + fence + "\n" + strings.Repeat("https://a.com/*x* ", 25)))
	if strings.Count(html, "<span") != 128 || strings.Count(html, "<a ") != 16 || strings.Contains(html, "<em>") || strings.Count(html, "int") != 500 {
		t.Fatal("lost literal text or exceeded formatting limits")
	}
}

// An untrusted string must never manufacture a tag or an attribute.
func FuzzCommentMarkup(f *testing.F) {
	for _, s := range []string{"*<script>**", fence + "c\n/*</code>*/\n" + fence,
		`[</a><script>](https://a.org/x_(y))`, `[x](https://a.org/" onmouseover="evil)`,
		"`\\` *x", fence + "\" onclick=\"alert(1)\n<script>", "> https://example.org/a?b=1&c=2"} {
		f.Add(s)
	}
	safe := regexp.MustCompile(`</?(?:q|pre|code|strong|em)>|</(?:a|span)>|<span class="c-(?:keyword|number|comment|string)">|<a rel="ugc nofollow noreferrer" href="https?://[^"<>]+">`)
	f.Fuzz(func(t *testing.T, s string) {
		html := string(body(s))
		if strings.ContainsAny(safe.ReplaceAllString(html, ""), "<>") {
			t.Errorf("unexpected markup in %q", html)
		}
	})
}
