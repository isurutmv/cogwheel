package redis

import (
	"bufio"
	"bytes"
	"testing"
)

// FuzzReadReply parses arbitrary bytes as RESP replies: malformed or hostile
// input (huge lengths, deep nesting) must give errors, not panics.
func FuzzReadReply(f *testing.F) {
	for _, s := range []string{"+OK\r\n", "-ERR bad\r\n", ":42\r\n", "$5\r\nhello\r\n", "$-1\r\n", "*2\r\n$1\r\na\r\n:1\r\n", "*-1\r\n", "$999999999999\r\n", "*99999999\r\n", ":abc\r\n"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		r := bufio.NewReader(bytes.NewReader(data))
		for range 4 {
			if _, err := readReply(r); err != nil {
				return
			}
		}
	})
}
