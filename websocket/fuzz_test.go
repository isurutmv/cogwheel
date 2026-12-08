package websocket

import (
	"bufio"
	"bytes"
	"net"
	"testing"
	"time"
)

// FuzzReadMessage feeds arbitrary bytes to a server-side connection as if a
// client sent them: malformed frames must close the connection, never panic
// or allocate past the read limit.
func FuzzReadMessage(f *testing.F) {
	// A masked "hello" text frame, a fragmented message, a ping, a close.
	f.Add([]byte{0x81, 0x85, 1, 2, 3, 4, 'h' ^ 1, 'e' ^ 2, 'l' ^ 3, 'l' ^ 4, 'o' ^ 1})
	f.Add([]byte{0x01, 0x81, 0, 0, 0, 0, 'a', 0x80, 0x81, 0, 0, 0, 0, 'b'})
	f.Add([]byte{0x89, 0x80, 0, 0, 0, 0})
	f.Add([]byte{0x88, 0x82, 0, 0, 0, 0, 0x03, 0xe8})
	f.Add([]byte{0x82, 0xff, 0x7f, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff})
	f.Fuzz(func(t *testing.T, data []byte) {
		server, client := net.Pipe()
		defer client.Close()
		go func() {
			// Answer pings and closes so writes don't block forever.
			buf := make([]byte, 512)
			for {
				if _, err := client.Read(buf); err != nil {
					return
				}
			}
		}()
		c := newConn(server, bufio.NewReader(bytes.NewReader(data)), true, 1<<16, "")
		_ = server.SetDeadline(time.Now().Add(time.Second))
		for range 8 {
			if _, _, err := c.ReadMessage(); err != nil {
				break
			}
		}
		_ = c.Close(CloseNormal, "")
	})
}
