//go:build unix

package foundation

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

// Zero-downtime restarts: on SIGHUP the server starts a new copy of the binary
// (usually a new build in place of the old), handing it the listening socket.
// Once the new process is serving, the old one stops accepting, finishes its
// requests and exits, so no connection is refused. Under systemd it also
// reports readiness and the new main PID (Type=notify).

const (
	envListenFD = "COGWHEEL_LISTEN_FD"
	envReadyFD  = "COGWHEEL_READY_FD"
)

// inheritedListener returns the socket a previous process (or systemd socket
// activation) handed over, if any.
func inheritedListener() (net.Listener, error) {
	if fd := os.Getenv(envListenFD); fd != "" {
		n, err := strconv.Atoi(fd)
		if err != nil {
			return nil, fmt.Errorf("foundation: bad %s", envListenFD)
		}
		_ = os.Unsetenv(envListenFD)
		return fileListener(uintptr(n), "inherited")
	}
	// systemd socket activation: LISTEN_PID=<us>, LISTEN_FDS>=1, sockets from fd 3.
	if pid, _ := strconv.Atoi(os.Getenv("LISTEN_PID")); pid == os.Getpid() {
		if n, _ := strconv.Atoi(os.Getenv("LISTEN_FDS")); n >= 1 {
			_ = os.Unsetenv("LISTEN_PID")
			_ = os.Unsetenv("LISTEN_FDS")
			return fileListener(3, "systemd")
		}
	}
	return nil, nil
}

func fileListener(fd uintptr, name string) (net.Listener, error) {
	f := os.NewFile(fd, name)
	defer func() { _ = f.Close() }() // FileListener dups it
	ln, err := net.FileListener(f)
	if err != nil {
		return nil, fmt.Errorf("foundation: using the %s socket: %w", name, err)
	}
	return ln, nil
}

// signalReady tells whoever started us that we are serving: the previous
// process during a restart, and systemd.
func signalReady() {
	if fd := os.Getenv(envReadyFD); fd != "" {
		_ = os.Unsetenv(envReadyFD)
		if n, err := strconv.Atoi(fd); err == nil {
			f := os.NewFile(uintptr(n), "ready")
			_, _ = f.Write([]byte{1})
			_ = f.Close()
		}
	}
	sdNotify("READY=1")
}

// reloadSignals delivers SIGHUP.
func reloadSignals() (<-chan os.Signal, func()) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGHUP)
	return ch, func() { signal.Stop(ch) }
}

// handOver starts the new process with the listener and waits until it
// serves. It returns the new process's PID.
func handOver(ln net.Listener, timeout time.Duration) (int, error) {
	fl, ok := ln.(interface{ File() (*os.File, error) })
	if !ok {
		return 0, errors.New("the listener can't be handed over")
	}
	lf, err := fl.File()
	if err != nil {
		return 0, err
	}
	defer func() { _ = lf.Close() }()
	r, w, err := os.Pipe()
	if err != nil {
		return 0, err
	}
	defer func() { _ = r.Close() }()

	exe, err := os.Executable()
	if err != nil {
		_ = w.Close()
		return 0, err
	}
	cmd := exec.Command(exe, os.Args[1:]...) //nolint:gosec,noctx // this program again; it must outlive us
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.ExtraFiles = []*os.File{lf, w} // fds 3 and 4
	cmd.Env = append(os.Environ(), envListenFD+"=3", envReadyFD+"=4")
	if err := cmd.Start(); err != nil {
		_ = w.Close()
		return 0, err
	}
	_ = w.Close()

	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	ready := make(chan error, 1)
	go func() {
		b := make([]byte, 1)
		_, err := r.Read(b)
		ready <- err
	}()
	select {
	case err := <-ready:
		if err != nil {
			_ = cmd.Process.Kill()
			return 0, errors.New("the new process exited before serving (see its output)")
		}
		sdNotify("MAINPID=" + strconv.Itoa(cmd.Process.Pid))
		return cmd.Process.Pid, nil
	case err := <-exited:
		return 0, fmt.Errorf("the new process exited: %w", err)
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		return 0, fmt.Errorf("the new process wasn't serving after %s", timeout)
	}
}

// sdNotify sends a state to systemd when it asked for notifications.
func sdNotify(state string) {
	socket := os.Getenv("NOTIFY_SOCKET")
	if socket == "" {
		return
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	_, _ = conn.Write([]byte(state))
}
