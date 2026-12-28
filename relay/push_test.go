package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/debkosh/termulaa/relay/internal/tunnel"
	"github.com/debkosh/termulaa/relay/internal/webpush"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func subscription(endpoint string) string {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	point, _ := k.PublicKey.Bytes()
	b, _ := json.Marshal(map[string]any{"endpoint": endpoint, "expirationTime": nil, "keys": map[string]string{
		"p256dh": base64.RawURLEncoding.EncodeToString(point), "auth": base64.RawURLEncoding.EncodeToString(make([]byte, 16))}})
	return string(b)
}

// browsers is what a machine of userID is told of.
func (s *site) browsers(userID string) (list []struct{ Endpoint, P256dh, Auth string }) {
	s.t.Helper()
	token, _, err := tunnel.MintToken(machineKey, userID, "studio", time.Hour)
	if err != nil {
		s.t.Fatal(err)
	}
	var got struct {
		Phones   []any
		Browsers []struct{ Endpoint, P256dh, Auth string }
	}
	if res := s.call(http.DefaultClient, "GET", "/rc/api/notify", token, "", &got); res.StatusCode != http.StatusOK {
		s.t.Fatalf("a machine asked and got %d", res.StatusCode)
	}
	if len(got.Phones) != 0 {
		s.t.Fatalf("an iPhone is among the phones, which an older machine would fail on: %v", got.Phones)
	}
	return got.Browsers
}

func TestPushReachesTheIPhoneThroughApple(t *testing.T) {
	s := newSite(t)
	ada, user := s.person("ada")
	bob, other := s.person("bob")
	const phone = "https://web.push.apple.com/QGadas"

	var sent *http.Request
	var body []byte
	status := http.StatusCreated
	s.app.push.SetTransport(roundTrip(func(r *http.Request) (*http.Response, error) {
		sent = r
		body, _ = io.ReadAll(r.Body)
		return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: http.Header{"Location": {"http://127.0.0.1/"}}, Body: io.NopCloser(strings.NewReader("why"))}, nil
	}))

	if res := s.call(http.DefaultClient, "POST", "/api/push", "", subscription(phone), nil); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("signed out: %d", res.StatusCode)
	}
	for _, bad := range []string{"http://web.push.apple.com/x", "https://web.push.apple.com.evil.example/x", "https://web.push.apple.com:8443/x", "https://a@web.push.apple.com/x", "https://127.0.0.1/x", ""} {
		if res := s.call(ada, "POST", "/api/push", "", subscription(bad), nil); res.StatusCode != http.StatusBadRequest {
			t.Errorf("subscribed at %q: %d", bad, res.StatusCode)
		}
	}
	var kept, again struct{ ID string }
	s.call(ada, "POST", "/api/push", "", subscription(phone), &kept)
	s.call(ada, "POST", "/api/push", "", subscription(phone), &again)
	list := s.browsers(user.ID)
	if kept.ID == "" || kept != again || len(list) != 1 {
		t.Fatalf("subscribed twice: %v, %v, and a machine sees %v", kept, again, list)
	}
	if strings.Contains(list[0].Endpoint, "apple") || len(s.browsers(other.ID)) != 0 {
		t.Fatal("a machine is given Apple's address, or somebody else's iPhone")
	}
	address := strings.TrimPrefix(list[0].Endpoint, s.url)

	if res := s.call(http.DefaultClient, "POST", address, "", "sealed\x00\xff", nil); res.StatusCode != http.StatusNoContent {
		t.Fatalf("push = %d", res.StatusCode)
	}
	if sent.URL.String() != phone || !bytes.Equal(body, []byte("sealed\x00\xff")) || sent.Header.Get("Content-Encoding") != "aes128gcm" || sent.Header.Get("TTL") == "" {
		t.Fatalf("Apple got %s %q %v", sent.URL, body, sent.Header)
	}
	s.checkSigned(sent.Header.Get("Authorization"))

	for _, st := range []int{http.StatusFound, http.StatusForbidden} {
		status = st
		if res := s.call(http.DefaultClient, "POST", address, "", "m", nil); res.StatusCode != http.StatusBadGateway || sent.URL.String() != phone {
			t.Errorf("Apple said %d, the machine hears %d, and it went to %s", st, res.StatusCode, sent.URL)
		}
	}
	if res := s.call(http.DefaultClient, "POST", address, "", strings.Repeat("x", 4097), nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("too long: %d", res.StatusCode)
	}
	if res := s.call(bob, "PUT", "/api/push/"+kept.ID, "", subscription(phone+"2"), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("bob changed ada's iPhone: %d", res.StatusCode)
	}
	if res := s.call(ada, "PUT", "/api/push/"+kept.ID, "", subscription(phone+"3"), nil); res.StatusCode != http.StatusNoContent {
		t.Errorf("a changed subscription: %d", res.StatusCode)
	}
	status = http.StatusCreated
	if s.call(http.DefaultClient, "POST", address, "", "m", nil); sent.URL.String() != phone+"3" {
		t.Errorf("after the change it went to %s", sent.URL)
	}
	s.call(bob, "DELETE", "/api/push/"+kept.ID, "", "", nil)
	if len(s.browsers(user.ID)) != 1 {
		t.Fatal("bob removed ada's iPhone")
	}
	status = http.StatusGone
	if res := s.call(http.DefaultClient, "POST", address, "", "m", nil); res.StatusCode != http.StatusGone || len(s.browsers(user.ID)) != 0 {
		t.Errorf("an iPhone that is gone: %d, and %v", res.StatusCode, s.browsers(user.ID))
	}
	if res := s.call(http.DefaultClient, "POST", address, "", "m", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("its old address: %d", res.StatusCode)
	}
}

// checkSigned checks the VAPID header as Apple does, with the key browsers get.
func (s *site) checkSigned(header string) {
	s.t.Helper()
	m := regexp.MustCompile(`^vapid t=([^.]+\.([^.]+))\.([^,]+), k=(.+)$`).FindStringSubmatch(header)
	var given struct{ Key string }
	s.call(http.DefaultClient, "GET", "/api/push", "", "", &given)
	if m == nil || m[4] != given.Key {
		s.t.Fatalf("Authorization: %s, and browsers subscribe with %s", header, given.Key)
	}
	point, _ := base64.RawURLEncoding.DecodeString(m[4])
	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), point)
	sig, _ := base64.RawURLEncoding.DecodeString(m[3])
	sum := sha256.Sum256([]byte(m[1]))
	if err != nil || len(sig) != 64 || !ecdsa.Verify(key, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		s.t.Fatalf("the signature is wrong: %v", err)
	}
	claims, _ := base64.RawURLEncoding.DecodeString(m[2])
	var c struct {
		Aud, Sub string
		Exp      int64
	}
	if err := json.Unmarshal(claims, &c); err != nil {
		s.t.Fatal(err)
	}
	if left := time.Until(time.Unix(c.Exp, 0)); c.Aud != "https://web.push.apple.com" || c.Sub != s.url || left <= 0 || left > 24*time.Hour {
		s.t.Fatalf("claims %s", claims)
	}
}

func TestPushKeyIsKept(t *testing.T) {
	s := newSite(t)
	again, err := webpush.New(context.Background(), s.db, s.url)
	if err != nil || again.PublicKey() != s.app.push.PublicKey() {
		t.Fatalf("a restart changed the key every iPhone subscribed with: %v", err)
	}
}

func TestIPhoneOnTheSettingsPage(t *testing.T) {
	s := newSite(t)
	ada, _ := s.person("ada")
	bob, _ := s.person("bob")
	var kept struct{ ID string }
	s.call(ada, "POST", "/api/push", "", subscription("https://web.push.apple.com/a"), &kept)
	if page := s.get(ada, "/settings"); !strings.Contains(page, kept.ID) || strings.Contains(page, "No phone yet") || strings.Contains(page, `id="this-iphone"`) {
		t.Fatalf("on a computer:\n%s", page)
	}
	s.post(bob, "/settings/iphones/"+kept.ID+"/remove", nil)
	if !strings.Contains(s.get(ada, "/settings"), kept.ID) {
		t.Fatal("bob removed ada's iPhone")
	}
	if strings.Contains(s.post(ada, "/settings/iphones/"+kept.ID+"/remove", url.Values{}), kept.ID) {
		t.Fatal("it is still there")
	}
	if res := s.call(ada, "PUT", "/api/push/"+kept.ID, "", subscription("https://web.push.apple.com/a"), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("an iPhone that was removed added itself again: %d", res.StatusCode)
	}
	for _, path := range []string{"/", "/settings"} {
		req, _ := http.NewRequest("GET", s.url+path, nil)
		req.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 18_7 like Mac OS X) AppleWebKit/605.1.15")
		res, err := ada.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if !strings.Contains(string(b), `src="/iphone.js"`) || strings.Contains(string(b), `src="/settings.js"`) || strings.Contains(string(b), "releases/latest") {
			t.Errorf("%s on an iPhone:\n%s", path, b)
		}
	}
}
