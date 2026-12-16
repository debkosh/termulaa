package tunnel

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"strconv"
	"time"
)

// viewerCtxKey carries which agent to dial through the request context into the
// proxy's Director and DialContext.
type viewerCtxKey struct{}

func withViewer(ctx context.Context, id AgentID) context.Context {
	return context.WithValue(ctx, viewerCtxKey{}, id)
}

func viewerFromContext(ctx context.Context) AgentID {
	id, _ := ctx.Value(viewerCtxKey{}).(AgentID)
	return id
}

// newProxy builds the single reverse proxy that serves every viewer request —
// both plain HTTP and WebSocket upgrades (httputil.ReverseProxy handles 101
// Switching Protocols natively). "Dialing" opens an smux stream to the
// viewer's agent; the agent splices it to the local termulaa.
func newProxy(hub *Hub) *httputil.ReverseProxy {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return hub.DialStream(ctx, viewerFromContext(ctx))
		},
		// Idle streams may be reused, but only for the same agent: the
		// Director gives each agent a unique URL host (the pool key), so a
		// pooled stream can never be handed to a different agent that
		// happens to report the same local port.
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     90 * time.Second,
	}
	return &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			id := viewerFromContext(req.Context())
			info, _ := hub.Lookup(id) // a lost agent fails in DialContext with ErrNoAgent
			target := "localhost:" + strconv.Itoa(info.Port)

			// The whole trick that lets an UNMODIFIED termulaa serve remote
			// browsers: its DNS-rebinding guard only accepts loopback Host and
			// Origin values, so rewrite both to the local address the agent
			// splices to. The real destination is fixed by DialContext; the
			// URL host only keys the connection pool per agent.
			req.URL.Scheme = "http"
			req.URL.Host = "rc-" + string(id)
			req.Host = target
			if req.Header.Get("Origin") != "" {
				req.Header.Set("Origin", "http://"+target)
			}

			// Do not leak the public deployment into the local process. The
			// terminal shares the relay's origin, so every cookie here is the
			// relay's: none go to the machine.
			req.Header.Del("X-Forwarded-Host")
			req.Header.Del("X-Forwarded-Proto")
			req.Header.Del("X-Forwarded-Prefix")
			req.Header.Del("Cookie")
		},
		Transport: transport,
		// A machine gives data. Whatever it sends, a browser must not run it as
		// a page of the relay's, nor keep a cookie of it.
		ModifyResponse: func(res *http.Response) error {
			res.Header.Set("Content-Security-Policy", "default-src 'none'; sandbox")
			res.Header.Set("X-Content-Type-Options", "nosniff")
			res.Header.Del("Set-Cookie")
			return nil
		},
		// Immediate flush: terminal output must never sit in a proxy buffer.
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, ErrNoAgent) {
				serveAgentOffline(w)
				return
			}
			log.Printf("rc: proxy error for agent %s: %v", shortID(viewerFromContext(r.Context())), err)
			serveStatusPage(w, http.StatusBadGateway, "The machine did not answer",
				"Its connection is there, but termulaa on it did not answer. Try again in a moment.")
		},
	}
}
