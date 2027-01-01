package main

// The Mac's screen, seen and controlled from a page (ui/screen.js,
// docs/screen.md): termulaa is a viewer of the Mac's own Screen Sharing, and
// passes its pictures on small enough for a phone.

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/gen2brain/rfb"
	"github.com/gorilla/websocket"
)

// screenAddr is the Mac's own Screen Sharing, and never another machine's.
var screenAddr = "127.0.0.1:5900"

const (
	screenCopied    = 400 * time.Millisecond
	screenLockLook  = 2 * time.Second
	screenPing      = 10 * time.Second
	screenSilence   = 30 * time.Second // then the page is gone, and the Mac is let go
	screenTile      = 64
	screenOnTheWay  = 3 // pictures sent and not yet drawn
	screenFast      = 40
	screenSharp     = 88
	screenStill     = 250 * time.Millisecond
	screenSharpArea = 48 // tiles made sharp at a time
	screenNudges    = 20
	screenNudge     = 40 * time.Millisecond
)

// How a tile of the picture stands at the page.
const (
	tileDone = iota
	tileSoft // drawn, in low quality
	tileOld  // changed since it was drawn
)

type screenViewer struct {
	conn  *websocket.Conn
	outMu sync.Mutex
	mac   *rfb.Conn
	wake  chan struct{}

	mu       sync.Mutex // guards what follows
	w, h     int        // the picture's size
	sized    bool
	gen      byte // which size, so that the page drops older pictures
	scale    float64
	view     image.Rectangle // the part of the picture on the phone
	tiles    []byte
	across   int
	sent     uint32
	onTheWay int
	changed  time.Time
	x, y     int // the pointer
	buttons  byte
	nudges   int // left to do
}

func (v *screenViewer) write(kind int, data []byte) error {
	v.outMu.Lock()
	defer v.outMu.Unlock()
	v.conn.SetWriteDeadline(time.Now().Add(screenSilence))
	return v.conn.WriteMessage(kind, data)
}

func (v *screenViewer) tell(m map[string]any) error {
	data, _ := json.Marshal(m)
	return v.write(websocket.TextMessage, data)
}

type screenInput struct {
	T          string
	Key, Nonce []byte // a sign-in: the page's key, and what it sealed
	Sealed     []byte
	N          uint32
	S          float64
	X, Y, W, H float64
	DX, DY     float64
	Buttons    byte
	Mods       int
	Press      string
	Text       string
}

// signIn lets the page seal the name and password to a key made for this once,
// so that what carries them cannot read them, and opens the screen with them.
func (v *screenViewer) signIn() (*rfb.Conn, error) {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	if err := v.tell(map[string]any{"t": "sign", "key": key.PublicKey().Bytes()}); err != nil {
		return nil, err
	}
	var in screenInput
	if err := v.conn.ReadJSON(&in); err != nil {
		return nil, err
	}
	account, err := openAccount(key, in)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	mac, err := rfb.Dial(ctx, screenAddr, &rfb.Config{
		User:     account.Name,
		Password: func() (string, error) { return account.Password, nil },
	})
	if errors.Is(err, rfb.ErrAuth) {
		_ = v.tell(map[string]any{"t": "refused"})
	} else if err != nil {
		_ = v.tell(map[string]any{"t": "off"})
	}
	return mac, err
}

type screenAccount struct{ Name, Password string }

func openAccount(key *ecdh.PrivateKey, in screenInput) (account screenAccount, err error) {
	page, err := ecdh.P256().NewPublicKey(in.Key)
	if err != nil {
		return account, err
	}
	shared, err := key.ECDH(page)
	if err != nil {
		return account, err
	}
	sum := sha256.Sum256(shared)
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return account, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return account, err
	}
	if len(in.Nonce) != gcm.NonceSize() {
		return account, errors.New("a sign-in that is not sealed")
	}
	plain, err := gcm.Open(nil, in.Nonce, in.Sealed, nil)
	if err != nil {
		return account, err
	}
	return account, json.Unmarshal(plain, &account)
}

func (v *screenViewer) serve() {
	defer v.conn.Close()
	v.conn.SetReadLimit(wsMaxMessageSize)
	alive := func(string) error { return v.conn.SetReadDeadline(time.Now().Add(screenSilence)) }
	_ = alive("")
	v.conn.SetPongHandler(alive)
	mac, err := v.signIn()
	if err != nil {
		log.Printf("screen: not opened: %v", err)
		return
	}
	defer mac.Close()
	v.mac = mac
	log.Print("screen: opened")
	defer log.Print("screen: closed")
	v.mu.Lock()
	v.scale = 1
	v.resize()
	v.mu.Unlock()
	if v.tell(map[string]any{"t": "in"}) != nil {
		return
	}
	done := make(chan struct{})
	defer close(done)
	go v.paint(done)
	go v.watch()
	go v.watchLock(done)
	for {
		var in screenInput
		if err := v.conn.ReadJSON(&in); err != nil {
			return
		}
		if err := v.handle(in); err != nil {
			return
		}
	}
}

// watch follows the Mac's changes.
func (v *screenViewer) watch() {
	defer v.conn.Close()
	for {
		event, err := v.mac.Receive()
		if err != nil {
			return
		}
		switch e := event.(type) {
		case rfb.CursorEvent:
			if v.tell(cursorFor(e)) != nil {
				return
			}
		case rfb.ResizeEvent:
			v.mu.Lock()
			v.resize()
			v.mu.Unlock()
		case rfb.UpdateEvent:
			v.mu.Lock()
			for _, r := range e.Rects {
				v.spoil(r)
			}
			v.changed = time.Now()
			v.mu.Unlock()
		}
		v.stir()
	}
}

func cursorFor(e rfb.CursorEvent) map[string]any {
	img := image.NewNRGBA(image.Rect(0, 0, e.Width, e.Height))
	for i := 0; i+3 < len(e.Pix) && i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = e.Pix[i+2], e.Pix[i+1], e.Pix[i], e.Pix[i+3]
	}
	var b bytes.Buffer
	if img.Rect.Empty() || png.Encode(&b, img) != nil {
		b.Reset()
	}
	return map[string]any{"t": "cursor", "png": b.Bytes(), "x": e.HotX, "y": e.HotY}
}

func (v *screenViewer) stir() {
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

// resize starts the picture again at a new size.
func (v *screenViewer) resize() {
	w, h := v.mac.Size()
	v.w, v.h = max(1, int(math.Round(float64(w)*v.scale))), max(1, int(math.Round(float64(h)*v.scale)))
	v.across = (v.w + screenTile - 1) / screenTile
	v.tiles = bytes.Repeat([]byte{tileOld}, v.across*((v.h+screenTile-1)/screenTile))
	v.gen++
	v.sized = false
	v.view = image.Rect(0, 0, v.w, v.h)
}

// spoil marks what shows a part of the Mac's screen as old.
func (v *screenViewer) spoil(r image.Rectangle) {
	w, h := v.mac.Size()
	out := image.Rect(r.Min.X*v.w/w, r.Min.Y*v.h/h, (r.Max.X*v.w+w-1)/w, (r.Max.Y*v.h+h-1)/h)
	for y := out.Min.Y / screenTile; y*screenTile < out.Max.Y; y++ {
		for x := out.Min.X / screenTile; x*screenTile < out.Max.X; x++ {
			v.tiles[y*v.across+x] = tileOld
		}
	}
}

// due takes up to limit tiles in view that stand at state, as few rectangles.
func (v *screenViewer) due(state byte, limit int) []image.Rectangle {
	type run struct{ from, to int }
	var out []image.Rectangle
	above := map[run]int{}
	left, after := byte(tileSoft), v.view
	if state == tileSoft {
		left = tileDone
	}
	for y := after.Min.Y / screenTile; y*screenTile < after.Max.Y && limit > 0; y++ {
		here := map[run]int{}
		end := (after.Max.X + screenTile - 1) / screenTile
		for x := after.Min.X / screenTile; x < end; x++ {
			if v.tiles[y*v.across+x] != state {
				continue
			}
			r := run{x, x}
			for ; r.to < end && v.tiles[y*v.across+r.to] == state; r.to++ {
				v.tiles[y*v.across+r.to] = left
			}
			limit -= r.to - r.from
			x = r.to
			if i, ok := above[r]; ok {
				out[i].Max.Y = min((y+1)*screenTile, v.h)
				here[r] = i
				continue
			}
			here[r] = len(out)
			out = append(out, image.Rect(r.from*screenTile, y*screenTile, min(r.to*screenTile, v.w), min((y+1)*screenTile, v.h)))
		}
		above = here
	}
	return out
}

// paint sends the page what it has not got: first what changed, fast, and once
// that stands still, the same again, sharp.
func (v *screenViewer) paint(done chan struct{}) {
	defer v.conn.Close()
	ping := time.NewTicker(screenPing)
	defer ping.Stop()
	still := time.NewTimer(time.Hour)
	for {
		v.mu.Lock()
		var rects []image.Rectangle
		quality, size := screenFast, map[string]any(nil)
		if !v.sized {
			v.sized = true
			w, h := v.mac.Size()
			size = map[string]any{"t": "size", "gen": v.gen, "w": v.w, "h": v.h, "mw": w, "mh": h}
		}
		if v.onTheWay < screenOnTheWay {
			if rects = v.due(tileOld, math.MaxInt); rects == nil {
				if quiet := time.Since(v.changed); quiet < screenStill {
					still.Reset(screenStill - quiet)
				} else if v.onTheWay < 2 {
					quality = screenSharp
					rects = v.due(tileSoft, screenSharpArea)
				}
			}
		}
		var frame []byte
		var parts []*image.RGBA
		if rects != nil {
			v.onTheWay++
			v.sent++
			frame = binary.BigEndian.AppendUint32([]byte{v.gen}, v.sent)
			v.mac.Frame(func(pix []byte, w, h int) {
				for _, r := range rects {
					parts = append(parts, pictureOf(pix, w, h, r, v.w, v.h))
				}
			})
		}
		v.mu.Unlock()
		if size != nil && v.tell(size) != nil {
			return
		}
		if rects != nil {
			for i, r := range rects {
				var b bytes.Buffer
				if jpeg.Encode(&b, parts[i], &jpeg.Options{Quality: quality}) != nil {
					return
				}
				for _, n := range []int{r.Min.X, r.Min.Y} {
					frame = binary.BigEndian.AppendUint16(frame, uint16(n))
				}
				frame = binary.BigEndian.AppendUint32(frame, uint32(b.Len()))
				frame = append(frame, b.Bytes()...)
			}
			if v.write(websocket.BinaryMessage, frame) != nil {
				return
			}
			continue
		}
		select {
		case <-done:
			return
		case <-v.wake:
		case <-still.C:
		case <-ping.C:
			if v.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(screenSilence)) != nil {
				return
			}
		}
	}
}

// pictureOf is a part of a screen of cw by ch, as it is when the whole is w by h.
func pictureOf(pix []byte, cw, ch int, r image.Rectangle, w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	if w == cw && h == ch {
		for y := range r.Dy() {
			in, out := pix[((r.Min.Y+y)*cw+r.Min.X)*4:], img.Pix[y*img.Stride:(y+1)*img.Stride]
			for i := 0; i < len(out); i += 4 {
				out[i], out[i+1], out[i+2], out[i+3] = in[i+2], in[i+1], in[i], 255
			}
		}
		return img
	}
	// Each pixel is the average of those it stands for, in two steps.
	cols, rows := shares(r.Min.X, r.Max.X, w, cw), shares(r.Min.Y, r.Max.Y, h, ch)
	top := rows[0].from
	lines := make([]uint32, (rows[len(rows)-1].from+len(rows[len(rows)-1].weights)-top)*r.Dx()*3)
	for y := 0; y*r.Dx()*3 < len(lines); y++ {
		in, out := pix[(top+y)*cw*4:], lines[y*r.Dx()*3:]
		for x, s := range cols {
			var a, b, d uint32
			for i, n := range s.weights {
				p := in[(s.from+i)*4:]
				a, b, d = a+n*uint32(p[2]), b+n*uint32(p[1]), d+n*uint32(p[0])
			}
			out[x*3], out[x*3+1], out[x*3+2] = a, b, d
		}
	}
	for y, s := range rows {
		out := img.Pix[y*img.Stride : (y+1)*img.Stride]
		for x := range r.Dx() {
			var a, b, d uint32
			at := (s.from-top)*r.Dx()*3 + x*3
			for i, n := range s.weights {
				p := lines[at+i*r.Dx()*3:]
				a, b, d = a+n*(p[0]>>4), b+n*(p[1]>>4), d+n*(p[2]>>4)
			}
			out[x*4], out[x*4+1], out[x*4+2], out[x*4+3] = byte(a>>20), byte(b>>20), byte(d>>20), 255
		}
	}
	return img
}

type share struct {
	from    int
	weights []uint32 // they add up to 4096
}

// shares says, for the pixels from up to to of size, which of the whole's they
// stand for and how much of each.
func shares(from, to, size, whole int) []share {
	out := make([]share, 0, to-from)
	for i := from; i < to; i++ {
		start, end := i*whole, (i+1)*whole // in pixels, times size
		s := share{from: start / size}
		left := uint32(4096)
		for p := s.from; p*size < end; p++ {
			n := uint32((min(end, (p+1)*size) - max(start, p*size)) * 4096 / whole)
			s.weights = append(s.weights, n)
			left -= n
		}
		s.weights[len(s.weights)/2] += left
		out = append(out, s)
	}
	return out
}

// Keys by the names a browser gives them, as X11 numbers them.
var screenKeys = map[string]uint32{
	"Backspace": 0xff08, "Tab": 0xff09, "Enter": 0xff0d, "Escape": 0xff1b, "Delete": 0xffff,
	"Home": 0xff50, "ArrowLeft": 0xff51, "ArrowUp": 0xff52, "ArrowRight": 0xff53, "ArrowDown": 0xff54,
	"PageUp": 0xff55, "PageDown": 0xff56, "End": 0xff57,
	"F1": 0xffbe, "F2": 0xffbf, "F3": 0xffc0, "F4": 0xffc1, "F5": 0xffc2, "F6": 0xffc3,
	"F7": 0xffc4, "F8": 0xffc5, "F9": 0xffc6, "F10": 0xffc7, "F11": 0xffc8, "F12": 0xffc9,
}

const (
	modOption = 1 << iota
	modControl
	modCommand
	modShift
)

// The Mac takes Super for Command and Meta for Option.
var screenMods = []struct {
	bit int
	sym uint32
}{{modControl, 0xffe3}, {modOption, 0xffe7}, {modShift, 0xffe1}, {modCommand, 0xffeb}}

func runeKey(r rune) uint32 {
	switch {
	case r == '\n' || r == '\r':
		return screenKeys["Enter"]
	case r == '\t':
		return screenKeys["Tab"]
	case r >= 0x20 && r < 0x7f || r >= 0xa0 && r <= 0xff:
		return uint32(r)
	}
	return 0x1000000 | uint32(r)
}

// An input is keys and pointer events for the Mac, in order.
type input []func(*rfb.Conn) error

func (in input) send(mac *rfb.Conn) error {
	for _, do := range in {
		if err := do(mac); err != nil {
			return err
		}
	}
	return nil
}

func keyTo(sym uint32, down bool) func(*rfb.Conn) error {
	return func(mac *rfb.Conn) error { return mac.Key(sym, down) }
}

func pointTo(x, y int, buttons byte) func(*rfb.Conn) error {
	return func(mac *rfb.Conn) error {
		w, h := mac.Size()
		return mac.Pointer(min(x, w-1), min(y, h-1), buttons)
	}
}

// holding is what a press of something means while keys are held.
func holding(mods int, press input) input {
	var out input
	for _, m := range screenMods {
		if mods&m.bit != 0 {
			out = append(out, keyTo(m.sym, true))
		}
	}
	out = append(out, press...)
	for _, m := range screenMods {
		if mods&m.bit != 0 {
			out = append(out, keyTo(m.sym, false))
		}
	}
	return out
}

func stroke(name string, mods int) input {
	sym, ok := screenKeys[name]
	if !ok {
		r := []rune(name)
		if len(r) != 1 {
			return nil
		}
		if mods&modShift != 0 { // the Mac goes by the letter, not by Shift
			r[0] = unicode.ToUpper(r[0])
		}
		sym = runeKey(r[0])
	}
	return holding(mods, input{keyTo(sym, true), keyTo(sym, false)})
}

func (v *screenViewer) handle(in screenInput) error {
	switch in.T {
	case "drawn":
		v.mu.Lock()
		v.onTheWay = int(v.sent - min(in.N, v.sent))
		v.mu.Unlock()
		v.stir()
		return nil
	case "view": // the part of the Mac's screen that shows, and how large
		v.mu.Lock()
		if s := min(max(in.S, .05), 1); in.S > 0 && math.Abs(s-v.scale) > .001 {
			v.scale = s
			v.resize()
		}
		w, h := v.mac.Size()
		fx, fy := float64(v.w)/float64(w), float64(v.h)/float64(h)
		v.view = image.Rect(int(in.X*fx), int(in.Y*fy), int(math.Ceil((in.X+in.W)*fx)), int(math.Ceil((in.Y+in.H)*fy))).Intersect(image.Rect(0, 0, v.w, v.h))
		v.mu.Unlock()
		v.stir()
		return nil
	case "mouse":
		v.mu.Lock()
		v.x, v.y, v.buttons = int(in.X), int(in.Y), in.Buttons&7
		to := pointTo(v.x, v.y, v.buttons)
		v.mu.Unlock()
		return to(v.mac)
	case "tap":
		v.mu.Lock()
		v.x, v.y, v.buttons = int(in.X), int(in.Y), 0
		up, down := pointTo(v.x, v.y, 0), pointTo(v.x, v.y, max(in.Buttons&7, 1))
		v.mu.Unlock()
		return v.press(holding(in.Mods, input{up, down, up}))
	case "wheel":
		return v.wheel(int(in.X), int(in.Y), in.DX, in.DY)
	case "key":
		return v.press(stroke(in.Press, in.Mods))
	case "text":
		var out input
		for _, r := range in.Text {
			if r > 0xffff { // an emoji: the Mac drops such keys
				return v.paste(in.Text)
			}
			out = append(out, keyTo(runeKey(r), true), keyTo(runeKey(r), false))
		}
		return v.press(out)
	case "paste":
		return v.paste(in.Text)
	case "copy":
		if err := v.press(stroke("c", modCommand)); err != nil {
			return err
		}
		time.AfterFunc(screenCopied, func() {
			text, err := exec.Command("/usr/bin/pbpaste", "-Prefer", "txt").Output()
			if err == nil {
				_ = v.tell(map[string]any{"t": "copied", "text": string(text)})
			}
		})
	case "lock":
		return v.press(stroke("q", modControl|modCommand))
	}
	return nil
}

// press sends keys or clicks, and has the Mac show at once what they did: it
// looks for changes only every 600 ms or so while the pointer rests (measured).
func (v *screenViewer) press(what input) error {
	v.mu.Lock()
	idle := v.nudges == 0
	v.nudges = screenNudges
	v.mu.Unlock()
	if idle {
		go v.nudge()
	}
	return what.send(v.mac)
}

func (v *screenViewer) nudge() {
	for {
		time.Sleep(screenNudge)
		v.mu.Lock()
		v.nudges--
		left := v.nudges
		to := pointTo(v.x^(left&1), v.y, v.buttons)
		v.mu.Unlock()
		if to(v.mac) != nil || left == 0 {
			return
		}
	}
}

func (v *screenViewer) paste(text string) error {
	if err := clipboard(text); err != nil {
		return v.tell(map[string]any{"t": "note", "text": "The Mac did not take the text"})
	}
	return v.press(stroke("v", modCommand))
}

func (v *screenViewer) wheel(x, y int, dx, dy float64) error {
	v.mu.Lock()
	v.x, v.y = x, y
	v.mu.Unlock()
	still := pointTo(x, y, 0)
	out := input{still}
	turn := func(by float64, less, more byte) {
		if by < 0 {
			by, more = -by, less
		}
		for range min(int(by), 200) {
			out = append(out, pointTo(x, y, more), still)
		}
	}
	turn(dy, 8, 16)
	turn(dx, 32, 64)
	return out.send(v.mac)
}

// watchLock tells the page whether the Mac is locked, at first and at each change.
func (v *screenViewer) watchLock(done chan struct{}) {
	tick := time.NewTicker(screenLockLook)
	defer tick.Stop()
	told, was := false, false
	for {
		out, err := exec.Command("/usr/sbin/ioreg", "-n", "Root", "-d1").Output()
		if on := bytes.Contains(out, []byte(`"CGSSessionScreenIsLocked"=Yes`)); err == nil && (!told || on != was) {
			told, was = true, on
			if v.tell(map[string]any{"t": "locked", "on": on}) != nil {
				return
			}
		}
		select {
		case <-done:
			return
		case <-tick.C:
		}
	}
}

func clipboard(text string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/pbcopy")
	cmd.Env = append(cmd.Environ(), "LC_CTYPE=UTF-8")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

// screenShared says whether this is a Mac with Screen Sharing on.
func screenShared() bool {
	return runtime.GOOS == "darwin" && exec.Command("/bin/launchctl", "print", "system/com.apple.screensharing").Run() == nil
}

func registerScreenRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /screen", serveUIPage)
	mux.HandleFunc("GET /api/screen", func(w http.ResponseWriter, r *http.Request) {
		name, _ := os.Hostname()
		who, _ := user.Current()
		out := map[string]any{"available": screenShared(), "name": strings.TrimSuffix(name, ".local")}
		if who != nil {
			out["user"] = who.Username
		}
		jsonResponse(w, out)
	})
	mux.HandleFunc("GET /ws/screen", func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		(&screenViewer{conn: conn, wake: make(chan struct{}, 1)}).serve()
	})
}
