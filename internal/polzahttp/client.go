// Package polzahttp configures outbound Polza requests on Vercel.
package polzahttp

import (
	"log"
	"net/http"
	"net/http/httptrace"
	"os"
	"sync/atomic"
	"time"
)

// New preserves the caller's deadline for long reasoning and streamed bodies.
func New(timeout time.Duration) *http.Client {
	c := &http.Client{Timeout: timeout}
	if os.Getenv("VERCEL") != "1" {
		return c
	}
	c.Transport = traced{http.DefaultTransport}
	return c
}

type traced struct{ transport http.RoundTripper }

func (t traced) RoundTrip(r *http.Request) (*http.Response, error) {
	var stage atomic.Value
	stage.Store("connect")
	trace := &httptrace.ClientTrace{
		DNSStart:          func(httptrace.DNSStartInfo) { stage.Store("dns") },
		ConnectStart:      func(string, string) { stage.Store("tcp") },
		TLSHandshakeStart: func() { stage.Store("tls") },
		GotConn:           func(httptrace.GotConnInfo) { stage.Store("sending") },
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				stage.Store("waiting_for_headers")
			}
		},
		GotFirstResponseByte: func() { stage.Store("reading_headers") },
	}
	start := time.Now()
	resp, err := t.transport.RoundTrip(r.WithContext(httptrace.WithClientTrace(r.Context(), trace)))
	if err != nil {
		log.Printf("Polza %s failed at %s after %s", r.Method, stage.Load(), time.Since(start).Round(time.Millisecond))
	}
	return resp, err
}
