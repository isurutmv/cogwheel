//go:build !unix

package foundation

import (
	"errors"
	"net"
	"os"
	"time"
)

// Zero-downtime restarts need Unix (SIGHUP and inheriting sockets).

func inheritedListener() (net.Listener, error) { return nil, nil }

func signalReady() {}

func reloadSignals() (<-chan os.Signal, func()) { return nil, func() {} }

func handOver(net.Listener, time.Duration) (int, error) {
	return 0, errors.New("restarts without downtime need Unix")
}
