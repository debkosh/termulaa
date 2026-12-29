package tunnel

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func testKey(t *testing.T) []byte { return []byte("unit-test-key") }

// craftToken signs arbitrary claims so tests can produce expired or odd
// payloads that MintToken refuses to create.
func craftToken(key []byte, claims Claims) string {
	payload, _ := json.Marshal(claims)
	body := tokenVersion + "." + base64.RawURLEncoding.EncodeToString(payload)
	return body + "." + base64.RawURLEncoding.EncodeToString(sign(key, body))
}

func TestMintAndParseRoundTrip(t *testing.T) {
	key := testKey(t)
	token, expires, err := MintToken(key, "user-1", "laptop", time.Hour)
	if err != nil {
		t.Fatalf("MintToken: %v", err)
	}
	if until := time.Until(expires); until < 55*time.Minute || until > 65*time.Minute {
		t.Errorf("expiry %v not ~1h away", expires)
	}
	claims, err := ParseToken(key, token)
	if err != nil {
		t.Fatalf("ParseToken: %v", err)
	}
	if claims.UserID != "user-1" || claims.Label != "laptop" {
		t.Errorf("claims = %+v", claims)
	}
	if len(claims.Nonce) != 16 {
		t.Errorf("nonce %q: want 16 hex chars", claims.Nonce)
	}
	if !claims.Expiry().Equal(expires.Truncate(time.Second)) {
		t.Errorf("claims expiry %v != minted expiry %v", claims.Expiry(), expires)
	}
}

func TestParseTokenRejections(t *testing.T) {
	key := testKey(t)
	otherKey := []byte("a different key")
	valid, _, err := MintToken(key, "user-1", "laptop", time.Hour)
	if err != nil {
		t.Fatalf("MintToken: %v", err)
	}
	parts := strings.SplitN(valid, ".", 3)

	// flipPayloadChar alters one payload character while keeping base64 valid.
	tamperedPayload := parts[0] + "." + flipChar(parts[1]) + "." + parts[2]
	tamperedSig := parts[0] + "." + parts[1] + "." + flipChar(parts[2])

	expired := craftToken(key, Claims{
		UserID: "user-1", IssuedAt: time.Now().Add(-2 * time.Hour).Unix(),
		ExpiresAt: time.Now().Add(-time.Hour).Unix(), Nonce: "0011223344556677",
	})
	noUser := craftToken(key, Claims{
		ExpiresAt: time.Now().Add(time.Hour).Unix(), Nonce: "0011223344556677",
	})

	cases := []struct {
		name  string
		key   []byte
		token string
	}{
		{"empty", key, ""},
		{"not a token", key, "hello"},
		{"wrong version", key, "v2." + parts[1] + "." + parts[2]},
		{"missing signature", key, parts[0] + "." + parts[1]},
		{"tampered payload", key, tamperedPayload},
		{"tampered signature", key, tamperedSig},
		{"truncated signature", key, parts[0] + "." + parts[1] + "." + parts[2][:10]},
		{"wrong key", otherKey, valid},
		{"expired", key, expired},
		{"expired, signed by another key", otherKey, expired},
		{"missing user id", key, noUser},
		{"invalid base64 payload", key, parts[0] + ".!!!." + parts[2]},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := ErrInvalidToken
			if tc.name == "expired" {
				want = ErrExpiredToken
			}
			if _, err := ParseToken(tc.key, tc.token); err != want {
				t.Errorf("ParseToken of %s token = %v, want %v", tc.name, err, want)
			}
		})
	}
}

// flipChar changes the first character it can to a different base64url char.
func flipChar(s string) string {
	for i, c := range s {
		repl := byte('A')
		if c == 'A' {
			repl = 'B'
		}
		return s[:i] + string(repl) + s[i+1:]
	}
	return s
}

func TestMintTTLBounds(t *testing.T) {
	key := testKey(t)
	cases := []struct {
		name    string
		ttl     time.Duration
		wantTTL time.Duration
	}{
		{"zero selects default", 0, DefaultTokenTTL},
		{"negative selects default", -time.Hour, DefaultTokenTTL},
		{"above max is clamped", 2 * MaxTokenTTL, MaxTokenTTL},
		{"explicit within range", 48 * time.Hour, 48 * time.Hour},
		// A pairing meant to outlive routine expiry: honoured, not clamped
		// down to the old 90-day ceiling.
		{"very long ttl is honoured", 10000 * 24 * time.Hour, 10000 * 24 * time.Hour},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, expires, err := MintToken(key, "user-1", "", tc.ttl)
			if err != nil {
				t.Fatalf("MintToken: %v", err)
			}
			got := time.Until(expires)
			if got > tc.wantTTL+time.Minute || got < tc.wantTTL-time.Minute {
				t.Errorf("ttl %v: expiry %v away, want ~%v", tc.ttl, got.Round(time.Minute), tc.wantTTL)
			}
		})
	}
}

func TestMintRequiresUser(t *testing.T) {
	if _, _, err := MintToken(testKey(t), "", "", 0); err == nil {
		t.Error("MintToken accepted empty user id")
	}
}

// TestTokenFromMemd: the relay took over from memd, whose key and tokens it
// must read as they are, or every paired machine would have to pair again.
func TestTokenFromMemd(t *testing.T) {
	// What memd derived from the session secret "test session secret", and a
	// token it signed.
	key, _ := hex.DecodeString("cb9042f122d5c9741ab1a607d719b0eddfdb3ac5be1d3139fc5e728592d0a0c1")
	claims, err := ParseToken(key, "v1.eyJ1IjoidXNyX2FkYSIsImwiOiJsYXB0b3AiLCJpYXQiOjE3OTczNDYyNDgsImV4cCI6NDk1MDk0NjI0OCwibiI6ImNkYjQ3MzFkMDhiMWU5MTIifQ.F7NzTQa1rGPNOtzGAR5eoQAMsylxu2RmM-oihP_nvqQ")
	if err != nil || claims.UserID != "usr_ada" || claims.Label != "laptop" {
		t.Fatalf("claims = %+v, err = %v", claims, err)
	}
}

func TestTokenAgentID(t *testing.T) {
	key := testKey(t)
	a, _, _ := MintToken(key, "user-1", "same", time.Hour)
	b, _, _ := MintToken(key, "user-1", "same", time.Hour)
	if a == b {
		t.Fatal("two mints produced identical tokens (nonce broken)")
	}
	idA, idB := TokenAgentID(a), TokenAgentID(b)
	if idA == idB {
		t.Error("distinct tokens must be distinct agents")
	}
	if len(idA) != 64 {
		t.Errorf("agent id %q: want 64 hex chars", idA)
	}
	if idA != TokenAgentID(a) {
		t.Error("agent id must be stable for a token")
	}
	if shortID(idA) != string(idA[:8]) {
		t.Errorf("shortID = %q", shortID(idA))
	}
}
