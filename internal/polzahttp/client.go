// Package polzahttp configures outbound Polza requests on Vercel.
package polzahttp

import (
	"fmt"
	"log"
	"net/http"
	"net/http/httptrace"
	"net/url"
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
	// Only the two fixed Polza endpoints may use the private Node bridge.
	endpoint := ""
	switch r.Method + " " + r.URL.String() {
	case "GET https://polza.ai/api/v1/models?include_providers=true":
		endpoint = "/polza/models"
	case "POST https://polza.ai/api/v1/chat/completions":
		endpoint = "/polza/chat"
	}
	if base := os.Getenv("NEOCHAT_BRIDGE"); endpoint != "" && base != "" {
		target, err := url.Parse(base + endpoint)
		secret := os.Getenv("NEOCHAT_BRIDGE_SECRET")
		if err != nil || target.Scheme != "http" || target.Hostname() != "127.0.0.1" || len(secret) < 32 {
			if r.Body != nil {
				r.Body.Close()
			}
			return nil, fmt.Errorf("invalid local Polza bridge")
		}
		local := r.Clone(r.Context())
		local.URL = target
		local.Host = target.Host
		local.Header.Set("X-NeoChat-Bridge", secret)
		return t.transport.RoundTrip(local)
	}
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
