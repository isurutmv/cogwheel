package tracing

import "testing"

// FuzzTraceparent parses arbitrary headers; whatever parses must format back
// to an equivalent header.
func FuzzTraceparent(f *testing.F) {
	f.Add("00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	f.Add("00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-00-extra")
	f.Add("garbage")
	f.Fuzz(func(t *testing.T, h string) {
		sc, ok := ParseTraceparent(h)
		if !ok {
			return
		}
		again, ok := ParseTraceparent(sc.Traceparent())
		if !ok || again.TraceID != sc.TraceID || again.SpanID != sc.SpanID || again.Sampled != sc.Sampled {
			t.Fatalf("%q round-trips to %q", h, sc.Traceparent())
		}
	})
}
