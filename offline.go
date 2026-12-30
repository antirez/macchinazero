package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
)

//go:embed web/sw.js
var workerScript string

//go:embed web/offline.css
var offlineCSS string

//go:embed web/logo.svg
var offlineLogo string

//go:embed web/computer.svg
var offlineComputer string

// Bundle a single public document with the worker. The browser updates both
// together and can render it without a network request or a separate cache.
func serviceWorker(pages *template.Template, lang locale) ([]byte, error) {
	const retry = `document.querySelector('button').onclick = () => location.reload();`
	var page, worker bytes.Buffer
	err := pages.ExecuteTemplate(&page, "offline", struct {
		Logo, Computer template.HTML
		Style          template.CSS
		Retry          template.JS
	}{template.HTML(offlineLogo), template.HTML(offlineComputer), template.CSS(offlineCSS), retry})
	if err != nil {
		return nil, err
	}
	policy := "default-src 'none'; script-src " + scriptHash(themeInit) + " " + scriptHash(retry) +
		"; style-src " + scriptHash(offlineCSS) + "; base-uri 'none'; frame-ancestors 'none'"
	fmt.Fprintf(&worker, "const offlineHTML = %q;\nconst offlinePolicy = %q;\nconst offlineLanguage = %q;\n", page.String(), policy, lang.code())
	worker.WriteString(workerScript)
	return worker.Bytes(), nil
}
