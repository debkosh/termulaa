package main

import (
	"net"
	"runtime"
	"syscall"
	"testing"
	"time"
)

// The descriptors of a handoff must outlast a garbage collection: one between
// collecting them and the exec closed the listener, and every shell was lost.
func TestHandoffSurvivesGC(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	t.Setenv("HOME", t.TempDir())
	mgr := NewSessionManager(&Config{Shell: "/bin/sh"})
	if _, err := mgr.CreateTab("x"); err != nil {
		t.Fatal(err)
	}
	defer mgr.Stop()
	handoffListener, handoffMgr = ln, mgr
	defer func() { handoffListener, handoffMgr, handedOver = nil, nil, nil }()
	var fds []int // the files themselves are only handoffFiles' to keep
	for _, f := range handoffFiles() {
		fds = append(fds, int(f.Fd()))
	}
	if len(fds) != 2 {
		t.Fatalf("%d files handed over, not the listener and a shell", len(fds))
	}
	for range 5 {
		runtime.GC()
		time.Sleep(10 * time.Millisecond) // finalizers and cleanups run on their own
	}
	for i, fd := range fds {
		var st syscall.Stat_t
		if err := syscall.Fstat(fd, &st); err != nil {
			t.Errorf("file %d was closed by the garbage collector: %v", i, err)
		}
	}
}
