// Package tunnel is the relay's half of the termulaa rc protocol
// (docs/rc-protocol.md).
//
// A termulaa agent dials out to the relay and keeps a small pool of WebSocket
// connections open; each carries one smux session (a "tunnel"). Every browser
// connection to a terminal becomes one stream inside a tunnel, which the agent
// splices to the loopback-only termulaa server. The relay never dials the
// agent's host, and the agent parses no HTTP.
package tunnel

import (
	"time"

	"github.com/xtaci/smux"
)

// muxConfig is the smux configuration fixed by the rc protocol. It MUST be
// byte-identical on both sides of the tunnel — a mismatch causes silent
// stalls, not errors. Do not tune these values independently.
func muxConfig() *smux.Config {
	c := smux.DefaultConfig()
	c.Version = 2
	c.KeepAliveInterval = 10 * time.Second
	c.KeepAliveTimeout = 30 * time.Second
	c.MaxFrameSize = 32 * 1024
	c.MaxReceiveBuffer = 4 * 1024 * 1024
	c.MaxStreamBuffer = 512 * 1024
	return c
}
