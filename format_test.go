package main

import (
	"html/template"
	"regexp"
	"strings"
	"testing"
)

func TestCommentFormatting(t *testing.T) {
	for _, tc := range []struct{ text, html string }{
		{"*a* **b**", "<em>a</em> <strong>b</strong>"},
		{"_città_ ***già!***", "<em>città</em> <em><strong>già!</strong></em>"},
		{"**bold _inside_ here**", "<strong>bold <em>inside</em> here</strong>"},
		{"***a _b*** c_", "<em><strong>a _b</strong></em> c_"},
		{"_a* __init__ foo_bar_baz", "_a* __init__ foo_bar_baz"},
		{"_one\nline_ ***", "_one\nline_ ***"},
		{`\_literal\_ \*\*\*text\*\*\*`, "_literal_ ***text***"},
		{"(**ciao**), *sì*!", "(<strong>ciao</strong>), <em>sì</em>!"},
		{"**bold *inside* here**", "<strong>bold <em>inside</em> here</strong>"},
		{"*a **b* c**", "<em>a **b</em> c**"},
		{"* before **bold** *", "<ul><li>before <strong>bold</strong> *</li></ul>"},
		{"*one\nline*", "*one\nline*"},
		{"*unclosed *good*", "*unclosed <em>good</em>"},
		{"a*b*c  2 * 3 * 4  int *p = *q;", "a*b*c  2 * 3 * 4  int *p = *q;"},
		{"a * x * **oops* ****", "a * x * **oops* ****"},
		{`\*literal\* and \*\*literal\*\*`, "*literal* and **literal**"},
		{"\\> \\` \\\\ C:\\path", "&gt; ` \\ C:\\path"},
		{"> *quote* <b>", "<q><em>quote</em> &lt;b&gt;</q>"},
		{"`**bold** <x>`", "<code>**bold** &lt;x&gt;</code>"},
		{"    line 1\r\n      2 * 2", "<pre><code>line 1\n  2 * 2</code></pre>"},
		{fence + "*literal*" + fence, "<pre><code>*literal*</code></pre>"},
		{fence + "text\n  <x>\n*no* https://example.com\n" + fence, "<pre><code>  &lt;x&gt;\n*no* https://example.com</code></pre>"},
		{fence + "\n</code></pre>", "<pre><code>&lt;/code&gt;&lt;/pre&gt;</code></pre>"},
	} {
		if got := string(body(tc.text)); got != tc.html {
			t.Errorf("%q => %q, want %q", tc.text, got, tc.html)
		}
	}
}

func TestQuoteSpacing(t *testing.T) {
	for _, tc := range []struct{ text, html string }{
		{"> Primo\n\nCome è fatta.\n\n> Secondo\n\nRisposta", "<q>Primo</q>\nCome è fatta.\n\n<q>Secondo</q>\nRisposta"},
		{"Prima\n> Uno\n> Due", "Prima<q>Uno</q><q>Due</q>"},
		{"> Uno\r\n\r\n> Due", "<q>Uno</q>\n<q>Due</q>"},
		{"Prima\n\n\n> Dopo", "Prima\n\n\n<q>Dopo</q>"},
	} {
		if got := string(body(tc.text)); got != tc.html {
			t.Errorf("comment %q => %q, want %q", tc.text, got, tc.html)
		}
		if got := string(storyBody(tc.text)); got != tc.html {
			t.Errorf("story %q => %q, want %q", tc.text, got, tc.html)
		}
	}
}

func TestBulletLists(t *testing.T) {
	for _, tc := range []struct{ text, html string }{
		{"* foo\n * bar\n", "<ul><li>foo<ul><li>bar</li></ul></li></ul>"},
		{"First\r\n- _two_\n+ ***three***\nLast", "First<ul><li><em>two</em></li><li><em><strong>three</strong></em></li></ul>Last"},
		{"- a\n  + b\n   * c\n- d\n + e", "<ul><li>a<ul><li>b</li><li>c</li></ul></li><li>d<ul><li>e</li></ul></li></ul>"},
		{"+ a\n\n* b", "<ul><li>a</li></ul>\n<ul><li>b</li></ul>"},
		{"Before\n\n- one\n\nAfter", "Before\n\n<ul><li>one</li></ul>\nAfter"},
		{"*\n-   \n+\n-1\n++i\n2 * 3", "*\n-   \n+\n-1\n++i\n2 * 3"},
		{"\\* one\n\\- two\n\\+ three", "* one\n- two\n+ three"},
		{"- <script>\n + `_literal_`", "<ul><li>&lt;script&gt;<ul><li><code>_literal_</code></li></ul></li></ul>"},
		{"- one\n    - two\n> * quote", "<ul><li>one</li></ul><pre><code>- two</code></pre><q>* quote</q>"},
		{fence + "\n- ***two***\n" + fence, "<pre><code>- ***two***</code></pre>"},
	} {
		if got := string(body(tc.text)); got != tc.html {
			t.Errorf("%q => %q, want %q", tc.text, got, tc.html)
		}
	}
	if got := excerpt(storyPlain("Before\n- _one_\n + two\n- three\nAfter")); got != "Before one two three After" {
		t.Errorf("list items ran together in story preview: %q", got)
	}
}

func TestTables(t *testing.T) {
	const start = `<div class="table-scroll"><table><thead><tr>`
	const middle = "</tr></thead><tbody>"
	const end = "</tbody></table></div>"
	const two = start + "<th>A</th><th>B</th>" + middle
	const src = "Before\r\n\r\n| **Name** | Type | Cost |\r\n| :--- | :---: | ---: |\r\n" +
		"| [Go](https://go.dev) | `a|b` | 2 |\r\n<c> & d | a\\|b | 3\n\nAfter"
	const want = "Before\n\n" + start +
		`<th><strong>Name</strong></th><th class="center">Type</th><th class="right">Cost</th>` + middle +
		`<tr><td><a rel="ugc nofollow noreferrer" href="https://go.dev">Go</a></td><td class="center"><code>a|b</code></td><td class="right">2</td></tr>` +
		`<tr><td>&lt;c&gt; &amp; d</td><td class="center">a|b</td><td class="right">3</td></tr>` + end + "\nAfter"
	for _, tc := range []struct{ text, html string }{
		{src, want},
		{"A | B\n- | -\na | b", two + "<tr><td>a</td><td>b</td></tr>" + end},
		{"A|B\n---|---\n|a||\n||b|\nAfter", two + "<tr><td>a</td><td></td></tr><tr><td></td><td>b</td></tr>" + end + "After"},
		{"| A |\n| --- |\n| x |", start + "<th>A</th>" + middle + "<tr><td>x</td></tr>" + end},
		{"A|B\n---|---\na|b|c", two + end + "a|b|c"},
		{"A|B\n---|---\n- a|b\n> x|y", two + end + "<ul><li>a|b</li></ul><q>x|y</q>"},
		{"A|B\n---|---\n    a|b", two + end + "<pre><code>a|b</code></pre>"},
		{"A|B\n---|---|---", "A|B\n---|---|---"},
		{"A|B\n---|:x:", "A|B\n---|:x:"},
		{"A\\|B\n---|---", "A\\|B\n---|---"},
		{"    A|B\n    ---|---", "<pre><code>A|B\n---|---</code></pre>"},
		{fence + "\nA|B\n---|---\n" + fence, "<pre><code>A|B\n---|---</code></pre>"},
	} {
		if got := string(body(tc.text)); got != tc.html {
			t.Errorf("comment %q => %q, want %q", tc.text, got, tc.html)
		}
		if got := string(storyBody(tc.text)); got != tc.html {
			t.Errorf("story %q => %q, want %q", tc.text, got, tc.html)
		}
	}
	if got := excerpt(storyPlain(src)); got != "Before Name Type Cost Go a|b 2 <c> & d a|b 3 After" {
		t.Errorf("table excerpt: %q", got)
	}
	if got := storyBody("A|B\n---|---\n## x|y\n---"); string(got) != two+end+"<h2>x|y</h2><hr>" {
		t.Errorf("table swallowed article markup: %q", got)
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
		{"https://example.org/Go_(language)", anchor + `https://example.org/Go_(language)">https://example.org/Go_(language)</a>`},
		{"(https://example.org/a_(b(c))).", "(" + anchor + `https://example.org/a_(b(c))">https://example.org/a_(b(c))</a>).`},
		{"https://example.org/a_(b!),", anchor + `https://example.org/a_(b!)">https://example.org/a_(b!)</a>,`},
		{"https://example.org/a\u00a0e altro", anchor + `https://example.org/a">https://example.org/a</a>` + "\u00a0e altro"},
		{"https://example.org/\u202f!", anchor + `https://example.org/">https://example.org/</a>` + "\u202f!"},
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
	got = string(body(strings.Repeat("https://a.org ", 17) + "<b>\nhttps://c.org **after**"))
	if strings.Count(got, anchor) != 16 || !strings.HasSuffix(got, "https://a.org &lt;b&gt;\nhttps://c.org <strong>after</strong>") {
		t.Fatal("link budget changed escaping or swallowed later markup")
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

func TestCodeLanguages(t *testing.T) {
	for _, tc := range []struct{ lang, token, class string }{
		{"C++", "constexpr", "keyword"},
		{"cpp", "#include", "keyword"},
		{"Go", "`// raw\nfunc`", "string"},
		{"golang", "defer", "keyword"},
		{"javascript", "`let ${x}`", "string"},
		{"ts", "interface", "keyword"},
		{"Java", "synchronized", "keyword"},
		{"PY", "# return", "comment"},
		{"python", "'''def\nreturn'''", "string"},
		{"rust", "match", "keyword"},
		{"bash", "#!/bin/sh", "comment"},
		{"SQL", "SeLeCt", "keyword"},
		{"sql", "-- select 1", "comment"},
		{"json", "null", "keyword"},
	} {
		got := string(body(fence + tc.lang + "\n" + tc.token + "\n" + fence))
		want := `<pre><code><span class="c-` + tc.class + `">` + template.HTMLEscapeString(tc.token) + "</span></code></pre>"
		if got != want {
			t.Errorf("%s: got %q, want %q", tc.lang, got, want)
		}
	}
	// All fences in a comment spend the same markup budget.
	src := fence + "js\n" + strings.Repeat("const ", 125) + "\n" + fence +
		"\n" + fence + "go\n" + strings.Repeat("func ", 5) + "</code>\n" + fence
	got := string(body(src))
	if strings.Count(got, "<span") != 128 || !strings.HasSuffix(got, " func func &lt;/code&gt;</code></pre>") {
		t.Fatal("highlighting limit must keep the remaining code as escaped text")
	}
}

// An untrusted string must never manufacture a tag or an attribute.
func FuzzCommentMarkup(f *testing.F) {
	for _, s := range []string{"*<script>**", "<img>|A|B\n---|:---:|---:\n</td>|**x**|<script>", fence + "c\n/*</code>*/\n" + fence,
		"* _</li>_\n + ***<img>***\n- </ul>",
		`[</a><script>](https://a.org/x_(y))`, `[x](https://a.org/" onmouseover="evil)`,
		"`\\` *x", fence + "\" onclick=\"alert(1)\n<script>", "> https://example.org/a?b=1&c=2"} {
		f.Add(s)
	}
	safe := regexp.MustCompile(`</?(?:q|pre|code|strong|em|ul|li|table|thead|tbody|tr)>|<div class="table-scroll">|</div>|<t[hd](?: class="(?:center|right)")?>|</t[hd]>|</(?:a|span)>|<span class="c-(?:keyword|number|comment|string)">|<a rel="ugc nofollow noreferrer" href="https?://[^"<>]+">`)
	f.Fuzz(func(t *testing.T, s string) {
		html := string(body(s))
		if strings.ContainsAny(safe.ReplaceAllString(html, ""), "<>") {
			t.Errorf("unexpected markup in %q", html)
		}
	})
}

func TestStoryMarkup(t *testing.T) {
	if got := storyBody("Before\r\n\r\n1. one\r\n2. two\r\n\r\nAfter"); got != "Before\n\n<ol><li>one</li><li>two</li></ol>\nAfter" {
		t.Errorf("spacing around a numbered list: %q", got)
	}
	src := "## <News> **today**\n### Topics\n1. **one**\n - sub\n2. two\n---\n" +
		fence + "\n## stays literal\n1. code\n---\n" + fence
	want := "<h2>&lt;News&gt; <strong>today</strong></h2><h3>Topics</h3>" +
		"<ol><li><strong>one</strong><ul><li>sub</li></ul></li><li>two</li></ol><hr>" +
		"<pre><code>## stays literal\n1. code\n---</code></pre>"
	if got := string(storyBody(src)); got != want {
		t.Errorf("rendered %q, want %q", got, want)
	}
	if got := string(body("## heading\n1. point\n---")); got != "## heading\n1. point\n---" {
		t.Fatal("article formatting leaked into comments")
	}
	src = strings.Repeat("https://example.org/ ", 140) + "\n" + fence + "go\n" + strings.Repeat("func ", 2100)
	got := string(storyBody(src))
	if strings.Count(got, "<a ") != 128 || strings.Count(got, "<span ") != 2048 ||
		strings.Count(got, "func") != 2100 || !strings.Contains(got, " https://example.org/ ") {
		t.Fatal("article budget should leave excess tokens as text")
	}
}
