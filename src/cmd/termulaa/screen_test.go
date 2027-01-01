package main

import (
	"bytes"
	"compress/zlib"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// testMac is a Screen Sharing server with one account, a red screen and a blue
// square in it. Everything a viewer sends after signing in goes to got.
type testMac struct {
	net.Listener
	mu  sync.Mutex
	got []byte
}

const (
	testMacW, testMacH = 200, 100
	testAppleSignIn    = 30
)

func (m *testMac) serve(t *testing.T) {
	prime := make([]byte, 128)
	prime[0], prime[127] = 0xc7, 0x43
	p, secret := new(big.Int).SetBytes(prime), big.NewInt(987654321)
	for {
		conn, err := m.Accept()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()
			read := func(n int) []byte {
				b := make([]byte, n)
				if _, err := io.ReadFull(conn, b); err != nil {
					return nil
				}
				return b
			}
			conn.Write([]byte("RFB 003.889\n"))
			read(12)
			conn.Write([]byte{2, 33, testAppleSignIn})
			if b := read(1); b == nil || b[0] != testAppleSignIn {
				return
			}
			conn.Write([]byte{0, 2, 0, 128})
			conn.Write(prime)
			conn.Write(new(big.Int).Exp(big.NewInt(2), secret, p).FillBytes(make([]byte, 128)))
			sealed := read(128 + 128)
			if sealed == nil {
				return
			}
			shared := new(big.Int).Exp(new(big.Int).SetBytes(sealed[128:]), secret, p).FillBytes(make([]byte, 128))
			key := md5.Sum(shared)
			block, _ := aes.NewCipher(key[:])
			plain := make([]byte, 128)
			for i := 0; i < 128; i += 16 {
				block.Decrypt(plain[i:], sealed[i:])
			}
			cut := func(b []byte) string { s, _, _ := strings.Cut(string(b), "\x00"); return s }
			if cut(plain[:64]) != "me" || cut(plain[64:]) != "right" {
				conn.Write([]byte{0, 0, 0, 1, 0, 0, 0, 2, 'n', 'o'})
				return
			}
			conn.Write([]byte{0, 0, 0, 0})
			read(1)
			conn.Write(append([]byte{0, testMacW, 0, testMacH}, make([]byte, 20)...))
			read(20) // the pixels it wants
			read(4*int(read(4)[3]) + 10)
			var z bytes.Buffer
			zw := zlib.NewWriter(&z)
			tell := func(x, y, w, h int, tiles []byte) {
				z.Reset()
				zw.Write(tiles)
				zw.Flush()
				b := []byte{0, 0, 0, 1, 0, byte(x), 0, byte(y), 0, byte(w), 0, byte(h), 0, 0, 0, 16}
				conn.Write(append(binary.BigEndian.AppendUint32(b, uint32(z.Len())), z.Bytes()...))
			}
			tell(0, 0, testMacW, testMacH, bytes.Repeat([]byte{1, 0, 0, 255}, 8))
			read(10)
			// 32 by 32, as two colors, a bit for each pixel: all of the second.
			tell(64, 0, 32, 32, append([]byte{2, 0, 0, 255, 255, 0, 0}, bytes.Repeat([]byte{255}, 4*32)...))
			b := make([]byte, 4096)
			for {
				n, err := conn.Read(b)
				if err != nil {
					return
				}
				m.mu.Lock()
				m.got = append(m.got, b[:n]...)
				m.mu.Unlock()
			}
		}()
	}
}

func startTestMac(t *testing.T) *testMac {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	m := &testMac{Listener: l}
	was := screenAddr
	screenAddr = l.Addr().String()
	t.Cleanup(func() { l.Close(); screenAddr = was })
	go m.serve(t)
	return m
}

func openScreenPage(t *testing.T) *websocket.Conn {
	mux := http.NewServeMux()
	registerScreenRoutes(mux)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws/screen", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	return conn
}

type screenSaid struct {
	T    string
	Key  []byte
	Gen  byte
	W, H int
}

func hearScreen(t *testing.T, conn *websocket.Conn, want string) screenSaid {
	t.Helper()
	for {
		var said screenSaid
		if err := conn.ReadJSON(&said); err != nil {
			t.Fatalf("waiting for %q: %v", want, err)
		}
		if said.T == want {
			return said
		}
		if said.T != "locked" {
			t.Fatalf("said %q, want %q", said.T, want)
		}
	}
}

// signInto does what ui/screen.js does.
func signInto(t *testing.T, conn *websocket.Conn, name, password string) {
	t.Helper()
	to, err := ecdh.P256().NewPublicKey(hearScreen(t, conn, "sign").Key)
	if err != nil {
		t.Fatal(err)
	}
	mine, _ := ecdh.P256().GenerateKey(rand.Reader)
	shared, _ := mine.ECDH(to)
	sum := sha256.Sum256(shared)
	block, _ := aes.NewCipher(sum[:])
	gcm, _ := cipher.NewGCM(block)
	plain, _ := json.Marshal(map[string]string{"name": name, "password": password})
	conn.WriteJSON(map[string]any{"t": "sign", "key": mine.PublicKey().Bytes(), "nonce": make([]byte, 12), "sealed": gcm.Seal(nil, make([]byte, 12), plain, nil)})
}

func rfbKey(sym uint32, down bool) []byte {
	b := []byte{4, 0, 0, 0}
	if down {
		b[1] = 1
	}
	return binary.BigEndian.AppendUint32(b, sym)
}

func TestScreenRefusesAWrongPassword(t *testing.T) {
	mac := startTestMac(t)
	conn := openScreenPage(t)
	signInto(t, conn, "me", "wrong")
	hearScreen(t, conn, "refused")
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Error("still open")
	}
	mac.mu.Lock()
	defer mac.mu.Unlock()
	if len(mac.got) > 0 {
		t.Errorf("sent %d bytes to a Mac that refused", len(mac.got))
	}
}

func TestScreenOffSaysSo(t *testing.T) {
	startTestMac(t).Close()
	conn := openScreenPage(t)
	signInto(t, conn, "me", "right")
	hearScreen(t, conn, "off")
}

// Nothing but a sign-in reaches the Mac before it has let the person in.
func TestScreenTakesNoInputBeforeTheSignIn(t *testing.T) {
	mac := startTestMac(t)
	conn := openScreenPage(t)
	hearScreen(t, conn, "sign")
	conn.WriteJSON(map[string]any{"t": "text", "text": "x"})
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Error("went on without a sign-in")
	}
	mac.mu.Lock()
	defer mac.mu.Unlock()
	if len(mac.got) > 0 {
		t.Error("the Mac got something")
	}
}

func TestScreenShowsAndControls(t *testing.T) {
	mac := startTestMac(t)
	conn := openScreenPage(t)
	signInto(t, conn, "me", "right")
	hearScreen(t, conn, "in")
	conn.WriteJSON(map[string]any{"t": "view", "s": .5, "x": 0, "y": 0, "w": testMacW, "h": testMacH})

	// Drawn as the page does, until the square is there, at half the size.
	page, gen := image.NewRGBA(image.Rect(0, 0, testMacW, testMacH)), byte(0)
	near := func(x, y int, r, b uint8) bool {
		c := page.RGBAAt(x, y)
		return max(c.R, r)-min(c.R, r) < 40 && max(c.B, b)-min(c.B, b) < 40
	}
	for !(near(40, 8, 0, 255) && near(8, 8, 255, 0) && near(90, 45, 255, 0)) {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("the picture did not come: %v; %v %v", err, page.RGBAAt(40, 8), page.RGBAAt(8, 8))
		}
		if kind == websocket.TextMessage {
			if bytes.Contains(data, []byte(`"w":100`)) {
				gen = 2
			}
			continue
		}
		for rest := data[5:]; len(rest) > 0; {
			x, y, n := int(binary.BigEndian.Uint16(rest)), int(binary.BigEndian.Uint16(rest[2:])), binary.BigEndian.Uint32(rest[4:])
			img, err := jpeg.Decode(bytes.NewReader(rest[8 : 8+n]))
			if err != nil {
				t.Fatal(err)
			}
			rest = rest[8+n:]
			for j := range img.Bounds().Dy() {
				for i := range img.Bounds().Dx() {
					if data[0] == gen {
						page.Set(x+i, y+j, color.RGBAModel.Convert(img.At(i, j)))
					}
				}
			}
		}
		conn.WriteJSON(map[string]any{"t": "drawn", "n": binary.BigEndian.Uint32(data[1:])})
	}

	for _, in := range []map[string]any{
		{"t": "tap", "x": 10, "y": 300, "buttons": 4},
		{"t": "text", "text": "é"},
		{"t": "key", "press": "a", "mods": modCommand | modShift},
		{"t": "wheel", "x": 5, "y": 6, "dy": -2},
	} {
		conn.WriteJSON(in)
	}
	want := [][]byte{
		{5, 0, 0, 10, 0, 99, 5, 4, 0, 10, 0, 99, 5, 0, 0, 10, 0, 99}, // kept on the screen
		append(rfbKey(0xe9, true), rfbKey(0xe9, false)...),
		bytes.Join([][]byte{rfbKey(0xffe1, true), rfbKey(0xffeb, true), rfbKey('A', true), rfbKey('A', false), rfbKey(0xffe1, false), rfbKey(0xffeb, false)}, nil),
		{5, 8, 0, 5, 0, 6, 5, 0, 0, 5, 0, 6, 5, 8, 0, 5, 0, 6, 5, 0, 0, 5, 0, 6},
	}
	for i, w := range want {
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			mac.mu.Lock()
			ok := bytes.Contains(mac.got, w)
			mac.mu.Unlock()
			if ok {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("input %d did not reach the Mac", i)
			}
		}
	}
}

func TestScreenSharesAddUp(t *testing.T) {
	for _, tc := range [][2]int{{1152, 1920}, {333, 1080}, {7, 1000}, {999, 1000}} {
		next := 0
		for _, s := range shares(0, tc[0], tc[0], tc[1]) {
			sum := uint32(0)
			for _, n := range s.weights {
				sum += n
			}
			if sum != 4096 || s.from > next || s.from+len(s.weights) > tc[1] {
				t.Fatalf("%v: %+v after %d", tc, s, next)
			}
			next = s.from + len(s.weights)
		}
		if next != tc[1] {
			t.Errorf("%v: ends at %d", tc, next)
		}
	}
}
