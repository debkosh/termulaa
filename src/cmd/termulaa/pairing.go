package main

import (
	"context"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// pairingEndsHeader is the server's word on when this machine's token stops
	// working (docs/rc-protocol.md §7).
	pairingEndsHeader = "Termulaa-Pairing-Ends"
	pairingWarning    = 7 * 24 * time.Hour
)

// watchPairing warns the owner once in the last week of the pairing. Tunnels
// say when that is as they connect. It also looks at the clock every so often,
// as a tunnel can stay up for months, and a phone can be out of reach at first.
func watchPairing(ctx context.Context, ends <-chan time.Time, every time.Duration, label, server string) {
	var end time.Time
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case t := <-ends:
			if t.Equal(end) {
				continue // another tunnel of the pool
			}
			end = t
		case <-tick.C:
		}
		if err := warnPairingEnds(end, label, server); err != nil {
			log.Printf("rc: this machine's pairing ends on %s, and the phone could not be told: %v", end.Local().Format("2 January"), err)
		}
	}
}

// warnPairingEnds tells the phone that a pairing is in its last week, unless it
// was told before. A file per end date remembers that across restarts, and a
// new pairing has a new date.
func warnPairingEnds(end time.Time, label, server string) error {
	left := time.Until(end)
	if left <= 0 || left > pairingWarning {
		return nil
	}
	told := filepath.Join(termulaaHome(), "notify", fmt.Sprintf("pairing-%d", end.Unix()))
	if _, err := os.Stat(told); err == nil {
		return nil
	}
	in := "in a day"
	if days := int(math.Ceil(left.Hours() / 24)); days > 1 {
		in = fmt.Sprintf("in %d days", days)
	}
	err := sendNotify(notifyMessage{
		V: 1, Level: "decision", From: "termulaa", Key: "pairing-" + label,
		Title: clipRunes(fmt.Sprintf("The pairing of %s ends %s. Pair it again to keep reaching it.", label, in), notifyTitleMax),
		Body:  "On the server's Terminals page, press Add a machine and run the command on that computer.",
		Link:  strings.TrimRight(server, "/") + pairPath,
	})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(told), 0o700); err != nil {
		return err
	}
	return os.WriteFile(told, nil, 0o600)
}
