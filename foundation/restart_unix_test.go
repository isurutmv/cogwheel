//go:build unix

package foundation

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

func TestInheritedListener(t *testing.T) {
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	f, err := ln.(*net.TCPListener).File()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// Hand over a descriptor of its own, as a new process gets: the code under
	// test takes ownership and closes it.
	fd, err := syscall.Dup(int(f.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(envListenFD, strconv.Itoa(fd))
	got, err := inheritedListener()
	if err != nil || got == nil {
		t.Fatalf("inherited = %v, %v", got, err)
	}
	defer got.Close()
	if got.Addr().String() != ln.Addr().String() {
		t.Errorf("addr = %s, want %s", got.Addr(), ln.Addr())
	}
	if os.Getenv(envListenFD) != "" {
		t.Error("the variable should be cleared, so a later restart doesn't reuse it")
	}
	if none, err := inheritedListener(); none != nil || err != nil {
		t.Errorf("without a socket = %v, %v", none, err)
	}
}

func TestSystemdNotify(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "notify.sock")
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: sock, Net: "unixgram"})
	if err != nil {
		t.Skip("unixgram sockets unavailable:", err)
	}
	defer conn.Close()
	t.Setenv("NOTIFY_SOCKET", sock)
	signalReady()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 64)
	n, err := conn.Read(buf)
	if err != nil || string(buf[:n]) != "READY=1" {
		t.Fatalf("got %q, %v", buf[:n], err)
	}
}
