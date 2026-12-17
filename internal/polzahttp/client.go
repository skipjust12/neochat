// Package polzahttp configures outbound Polza requests on Vercel.
package polzahttp

import (
	"log"
	"net"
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
	// A resumed function may still hold sockets whose remote peer has gone.
	// Use a fresh connection, without replaying a potentially billable POST.
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Protocols = new(http.Protocols)
	t.Protocols.SetHTTP1(true)
	t.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 15 * time.Second}).DialContext
	c.Transport = traced{t}
	return c
}

type traced struct{ transport *http.Transport }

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
	transport := t.transport.Clone()
	defer transport.CloseIdleConnections()
	resp, err := transport.RoundTrip(r.WithContext(httptrace.WithClientTrace(r.Context(), trace)))
	if err != nil {
		log.Printf("Polza %s failed at %s after %s", r.Method, stage.Load(), time.Since(start).Round(time.Millisecond))
	}
	return resp, err
}
