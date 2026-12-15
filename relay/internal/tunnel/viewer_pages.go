package tunnel

import (
	"fmt"
	"html"
	"net/http"
)

// serveSignInPage answers a browser that is not signed in. The status stays
// 401: the phone app's WebView signs in again when it sees one.
func serveSignInPage(w http.ResponseWriter, login string) {
	serveStatusPage(w, http.StatusUnauthorized, "Sign in to open this terminal",
		`<a href="`+html.EscapeString(login)+`">Sign in</a> and you come back here.`)
}

// These pages are outside the security headers of the relay's own pages, as the
// terminals are, so they carry their own.

func viewerPageHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy",
		"default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
}

// serveAgentOffline is shown when the token is valid but the agent has no
// live tunnel.
func serveAgentOffline(w http.ResponseWriter) {
	serveStatusPage(w, http.StatusServiceUnavailable, "Agent offline",
		"No tunnel from this agent is currently connected. Start "+
			"<code>termulaa -rc</code> on the target machine, then reload.")
}

func serveStatusPage(w http.ResponseWriter, status int, title, body string) {
	viewerPageHeaders(w)
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>%s</title></head>
<body style="font-family: system-ui, sans-serif; max-width: 34em; margin: 4em auto;">
<h1 style="font-size: 1.3em;">%s</h1>
<p>%s</p>
</body></html>
`, title, title, body)
}
