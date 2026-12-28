// Package ui is the terminal's pages. termulaa serves them on its own machine,
// and the relay for every machine it reaches, so there is one copy of them.
package ui

import (
	"bytes"
	"embed"
	"html"
	"net/http"
	"strings"
)

//go:embed *.html *.js *.css *.svg lib
var Files embed.FS

// Page names the page at a path, or "" when the path is not a page's.
func Page(path string) string {
	switch {
	case path == "/":
		return "index.html"
	case path == "/settings":
		return "settings.html"
	case strings.HasPrefix(path, "/run/") && !strings.Contains(path[len("/run/"):], "/"):
		return "run.html"
	case path == "/browser":
		return "browser.html"
	case strings.HasPrefix(path, "/tab/") && !strings.Contains(path[len("/tab/"):], "/"):
		return "tab.html"
	}
	return ""
}

// WritePage writes one of the pages. Its links and requests resolve under base,
// which ends in a slash, and header, if any, goes above what it shows.
func WritePage(w http.ResponseWriter, page, base, header string) {
	data, err := Files.ReadFile(page)
	if err != nil {
		http.Error(w, page+" not found", http.StatusInternalServerError)
		return
	}
	data = bytes.Replace(data, []byte(`<base href="/">`), []byte(`<base href="`+html.EscapeString(base)+`">`), 1)
	if header != "" {
		i := bytes.Index(data, []byte("<body"))
		i += bytes.IndexByte(data[i:], '>') + 1
		data = bytes.Join([][]byte{data[:i], data[i:]}, []byte(header))
	}
	// Alpine and Twind, on the two pages that are not the terminal, evaluate code.
	script := "script-src 'self'; "
	if page != "tab.html" && page != "browser.html" && page != "run.html" {
		script = "script-src 'self' 'unsafe-eval' 'unsafe-inline'; "
	}
	w.Header().Set("Content-Security-Policy",
		"default-src 'self'; "+script+
			"style-src 'self' 'unsafe-inline'; "+
			"img-src 'self' data: blob:; "+
			"font-src 'self' data:; "+
			"connect-src 'self' ws:; "+
			"object-src 'none'; "+
			"base-uri 'self'; "+
			"frame-ancestors 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}
