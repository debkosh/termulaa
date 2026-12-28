// Package webpush passes sealed messages on to browsers: the web app on an
// iPhone's Home Screen, which hears nothing by itself while it is closed.
//
//	POST /push/<token>   a message sealed for that browser (RFC 8291)
//
// A machine seals; this signs the request as the server the browser
// subscribed to (VAPID, RFC 8292) and hands it to Apple. Nothing is kept.
package webpush

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/debkosh/termulaa/relay/internal/store"
)

const (
	// Prefix is where machines post.
	Prefix = "/push"
	// apple is the one push service messages go to, so that nobody can make the
	// server call another address.
	apple = "https://web.push.apple.com"
	// maxMessage is the largest body Apple takes.
	maxMessage = 4096
	// keepFor is how long Apple holds a message for a phone that is off.
	keepFor = "86400"
)

var b64 = base64.RawURLEncoding

// Handler is the /push endpoint.
type Handler struct {
	db     *store.Store
	site   string
	key    *ecdsa.PrivateKey
	public string
	client *http.Client
}

// New makes the endpoint for the server at site, with its key from db.
func New(ctx context.Context, db *store.Store, site string) (*Handler, error) {
	der, err := db.Key(ctx, "webpush", func() ([]byte, error) {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		return x509.MarshalECPrivateKey(k)
	})
	if err != nil {
		return nil, err
	}
	key, err := x509.ParseECPrivateKey(der)
	if err != nil {
		return nil, err
	}
	public, err := key.PublicKey.Bytes()
	if err != nil {
		return nil, err
	}
	return &Handler{db: db, site: site, key: key, public: b64.EncodeToString(public), client: &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// SetTransport is for tests, which are not to reach Apple.
func (h *Handler) SetTransport(t http.RoundTripper) { h.client.Transport = t }

// PublicKey is what a browser subscribes with.
func (h *Handler) PublicKey() string { return h.public }

// Check refuses a subscription that messages could not be sealed for or passed
// on to.
func Check(b store.PushBrowser) error {
	u, err := url.Parse(b.Endpoint)
	if err != nil || u.Scheme+"://"+u.Host != apple || u.User != nil {
		return errors.New("only an iPhone's own push service is known here")
	}
	point, err := b64.DecodeString(b.P256dh)
	if err == nil {
		_, err = ecdsa.ParseUncompressedPublicKey(elliptic.P256(), point)
	}
	if err != nil {
		return errors.New("p256dh is not a public key")
	}
	if secret, err := b64.DecodeString(b.Auth); err != nil || len(secret) != 16 {
		return errors.New("auth is not 16 bytes")
	}
	return nil
}

// Mount registers the endpoint on mux.
func (h *Handler) Mount(mux *http.ServeMux) {
	mux.HandleFunc("POST "+Prefix+"/{token}", h.pass)
}

func (h *Handler) pass(w http.ResponseWriter, r *http.Request) {
	b, err := h.db.PushBrowserByToken(r.Context(), r.PathValue("token"))
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, "no such browser", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("push: look up browser: %v", err)
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxMessage+1))
	if err != nil || len(body) == 0 || len(body) > maxMessage {
		http.Error(w, "a message is 1 to 4096 bytes", http.StatusBadRequest)
		return
	}
	res, err := h.send(r.Context(), b.Endpoint, body)
	if err != nil {
		log.Printf("push: browser id=%s: %v", b.ID, err)
		http.Error(w, "Apple could not be reached", http.StatusBadGateway)
		return
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode/100 == 2:
		w.WriteHeader(http.StatusNoContent)
	case res.StatusCode == http.StatusNotFound, res.StatusCode == http.StatusGone:
		if err := h.db.DeletePushBrowser(r.Context(), b.UserID, b.ID); err != nil {
			log.Printf("push: forget browser id=%s: %v", b.ID, err)
		}
		http.Error(w, "the iPhone has turned notifications off", http.StatusGone)
	default:
		why, _ := io.ReadAll(io.LimitReader(res.Body, 200))
		log.Printf("push: browser id=%s: Apple answered %s: %s", b.ID, res.Status, why)
		http.Error(w, "Apple answered "+res.Status+": "+string(why), http.StatusBadGateway)
	}
}

func (h *Handler) send(ctx context.Context, endpoint string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	token, err := h.sign(time.Now().Add(12 * time.Hour))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", fmt.Sprintf("vapid t=%s, k=%s", token, h.public))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("TTL", keepFor)
	req.Header.Set("Urgency", "high")
	return h.client.Do(req)
}

// sign makes the JWT that says who sends: this server, reached at its address.
func (h *Handler) sign(until time.Time) (string, error) {
	claims, err := json.Marshal(map[string]any{"aud": apple, "exp": until.Unix(), "sub": h.site})
	if err != nil {
		return "", err
	}
	said := strings.Join([]string{b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)), b64.EncodeToString(claims)}, ".")
	sum := sha256.Sum256([]byte(said))
	r, s, err := ecdsa.Sign(rand.Reader, h.key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return said + "." + b64.EncodeToString(sig), nil
}
