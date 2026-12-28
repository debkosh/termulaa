package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
)

// pushBrowser is a browser that takes push messages, such as the web app on an
// iPhone's Home Screen: the server's address for it, and the keys it made.
type pushBrowser struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
}

// pushNote is what relay/web/sw.js shows. The details stay in the app.
type pushNote struct {
	Title   string `json:"title"`
	Body    string `json:"body"`
	Machine string `json:"machine"` // the start of its id
	Agent   string `json:"agent"`
	Asks    bool   `json:"asks"`
	Page    string `json:"page,omitempty"` // where a tap goes when it is not to the agent
}

func (m notifyMessage) pushNote() pushNote {
	machine := strings.TrimSuffix(browserLink(), "/browser")
	machine = machine[strings.LastIndex(machine, "/")+1:]
	if len(machine) > 8 {
		machine = machine[:8]
	}
	n := pushNote{Title: m.From, Body: m.Title, Machine: machine, Agent: m.Key}
	if _, listed := findAgent(m.Key); listed {
		n.Asks = m.Level != "info"
	} else {
		n.Page = m.Link
	}
	return n
}

func (b pushBrowser) send(m notifyMessage) error {
	plain, err := json.Marshal(m.pushNote())
	if err != nil {
		return err
	}
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	salt := make([]byte, 16)
	_, _ = rand.Read(salt) // never fails (crypto/rand)
	sealed, err := b.seal(plain, key, salt)
	if err != nil {
		return err
	}
	return post(b.Endpoint, "application/octet-stream", bytes.NewReader(sealed))
}

// seal encrypts plain to the browser as RFC 8291 says, in one record of the
// aes128gcm coding (RFC 8188). key and salt are for this one message.
func (b pushBrowser) seal(plain []byte, key *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	point, err := base64.RawURLEncoding.DecodeString(b.P256dh)
	if err != nil {
		return nil, fmt.Errorf("the browser's key: %w", err)
	}
	theirs, err := ecdh.P256().NewPublicKey(point)
	if err != nil {
		return nil, fmt.Errorf("the browser's key: %w", err)
	}
	auth, err := base64.RawURLEncoding.DecodeString(b.Auth)
	if err != nil {
		return nil, fmt.Errorf("the browser's secret: %w", err)
	}
	shared, err := key.ECDH(theirs)
	if err != nil {
		return nil, err
	}
	ours := key.PublicKey().Bytes()
	secret, err := hkdf.Key(sha256.New, shared, auth, "WebPush: info\x00"+string(point)+string(ours), 32)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Key(sha256.New, secret, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, secret, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out := binary.BigEndian.AppendUint32(bytes.Clone(salt), 4096)
	out = append(append(out, byte(len(ours))), ours...)
	const last = 2 // marks the last record
	return gcm.Seal(out, nonce, append(bytes.Clone(plain), last), nil), nil
}
