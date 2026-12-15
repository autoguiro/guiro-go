package guiro

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"sync"
	"time"
)

// Client talks to one `guiro serve`. It is safe for concurrent use; the
// server runs requests to the GUI one at a time anyway.
type Client struct {
	url     string
	token   string
	timeout time.Duration
	http    *http.Client
	health  Health
	server  *server // non-nil when this client started the server

	mu       sync.Mutex
	launched map[int]bool
	closed   bool
}

func newClient(baseURL, token string, timeout time.Duration) *Client {
	return &Client{
		url:     baseURL,
		token:   token,
		timeout: timeout,
		// The server is local: never send its requests through a proxy.
		http:     &http.Client{Transport: &http.Transport{Proxy: nil, DisableCompression: true}},
		launched: map[int]bool{},
	}
}

// URL is the base URL of the server, e.g. http://127.0.0.1:7357.
func (c *Client) URL() string { return c.url }

// OwnsServer reports whether this client started the server (and Close
// stops it).
func (c *Client) OwnsServer() bool { return c.server != nil }

// ServerInfo is GET /v1/health as read when the client connected.
func (c *Client) ServerInfo() Health { return c.health }

// IsRunning reports whether a guiro server answers GET /v1/health at url
// within one second. An empty url is resolved as in Options (GUIRO_URL,
// GUIRO_PORT, 127.0.0.1:7357). It never fails: anything else is false.
func IsRunning(ctx context.Context, url string) bool {
	if url == "" {
		r, err := (&Options{}).resolve()
		if err != nil || r.freePort {
			return false
		}
		url = r.url
	}
	_, err := probeHealth(ctx, newClient(url, "", 0))
	return err == nil
}

// probeHealth asks /v1/health with a one second limit. A nil error means a
// guiro server answered.
func probeHealth(ctx context.Context, c *Client) (*Health, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var h Health
	if err := c.call(ctx, http.MethodGet, "/v1/health", nil, &h, 0); err != nil {
		return nil, err
	}
	if h.Name != "guiro" {
		return nil, fmt.Errorf("%s/v1/health answered, but not as guiro (name %q)", c.url, h.Name)
	}
	return &h, nil
}

func protocolMismatch(h *Health, url string) *Error {
	return sdkError(CodeProtocolMismatch,
		fmt.Sprintf("the server at %s is guiro %s with protocol %d; this SDK (guiro-go %s) speaks protocol %d",
			url, h.Version, h.Protocol, Version, Protocol),
		fmt.Sprintf("run guiro %s (set GUIRO_BIN, or let guiro.Start download it on another port), "+
			"or use the guiro-go release made for guiro %s", Version, h.Version), nil)
}

// Connect connects to a running server and never starts one. Nothing
// there is ErrNotRunning; another protocol is ErrProtocolMismatch.
func Connect(ctx context.Context, opts Options) (*Client, error) {
	r, err := opts.resolve()
	if err != nil {
		return nil, err
	}
	if r.freePort {
		return nil, sdkError(CodeUsage, "port 0 (FreePort) means a new server; Connect only joins a running one",
			"use guiro.Start, or give the port of the running server", nil)
	}
	return connect(ctx, r)
}

func connect(ctx context.Context, r *resolved) (*Client, error) {
	c := newClient(r.url, r.token, r.timeout)
	h, err := probeHealth(ctx, c)
	if err != nil {
		return nil, sdkError(CodeNotRunning, fmt.Sprintf("no guiro server at %s (%v)", r.url, err),
			"start `guiro serve` or use guiro.Start, which starts one", err)
	}
	if h.Protocol != Protocol {
		return nil, protocolMismatch(h, r.url)
	}
	c.health = *h
	if c.token == "" && isLoopback(r.url) {
		if s, err := readStateFile(stateFilePath(r.port)); err == nil {
			c.token = s.Token
		}
	}
	return c, nil
}

// Start connects to the guiro server on the port if one is running (and
// Close then leaves it running), and otherwise starts its own `guiro serve`
// with the binary found or downloaded by EnsureBinary (contracts.md §11.2).
// With Port FreePort it always starts its own server on a free port.
func Start(ctx context.Context, opts Options) (*Client, error) {
	r, err := opts.resolve()
	if err != nil {
		return nil, err
	}
	if !r.freePort {
		c := newClient(r.url, r.token, r.timeout)
		if h, err := probeHealth(ctx, c); err == nil {
			if h.Protocol != Protocol {
				return nil, protocolMismatch(h, r.url)
			}
			return connect(ctx, r)
		}
		u, _ := url.Parse(r.url)
		if !isLoopback(r.url) {
			return nil, sdkError(CodeNotRunning, fmt.Sprintf("no guiro server at %s", r.url),
				"Start runs a server only on this machine: start `guiro serve` there, or use a 127.0.0.1 address", nil)
		}
		if portBusy(u.Host) {
			return nil, sdkError(CodePortInUse,
				fmt.Sprintf("port %d is taken by a program that is not guiro", r.port),
				"free the port, set GUIRO_PORT to another one, or use Options{Port: guiro.FreePort}", nil)
		}
	}
	bin, err := EnsureBinary(ctx, opts)
	if err != nil {
		return nil, err
	}
	srv, err := startServer(ctx, bin, r, &opts)
	if err != nil {
		return nil, err
	}
	c := newClient(srv.url, srv.token, r.timeout)
	c.server = srv
	h, err := probeHealth(ctx, c)
	if err == nil && h.Protocol != Protocol {
		err = protocolMismatch(h, srv.url)
	}
	if err != nil {
		_ = c.Close()
		var he *Error
		if errors.As(err, &he) {
			return nil, he
		}
		return nil, sdkError(CodeServerStartFailed, fmt.Sprintf("%s started but does not answer: %v", bin, err),
			"see the server log: "+srv.logTail(), err)
	}
	c.health = *h
	return c, nil
}

func portBusy(hostport string) bool {
	conn, err := net.DialTimeout("tcp", hostport, 500*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// Close closes the applications this client launched and, if this client
// started the server, stops it (`shutdown`, then kill after 5 s). A server
// someone else started keeps running. Close is safe to call twice.
func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	pids := make([]int, 0, len(c.launched))
	for pid := range c.launched {
		pids = append(pids, pid)
	}
	c.mu.Unlock()
	sort.Ints(pids)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var errs []error
	for _, pid := range pids {
		if _, err := c.closeApp(ctx, pid); err != nil && !errors.Is(err, ErrNotFound) {
			errs = append(errs, err)
		}
	}
	if c.server != nil {
		if err := c.server.stop(ctx, c); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// call sends one request. out may be nil, *[]byte (raw body) or a pointer
// to decode JSON into. wait is the server-side auto-wait of the request, so
// that the HTTP deadline outlasts it.
func (c *Client) call(ctx context.Context, method, path string, body, out any, wait time.Duration) error {
	_, err := c.callHeader(ctx, method, path, body, out, wait)
	return err
}

// callHeader is call that also returns the headers of the answer (the
// recording's X-Guiro-* ones).
func (c *Client) callHeader(ctx context.Context, method, path string, body, out any, wait time.Duration) (http.Header, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, wait+60*time.Second)
		defer cancel()
	}
	var rd io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, sdkError(CodeUsage, "cannot encode the request: "+err.Error(), "", err)
		}
		rd = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.url+path, rd)
	if err != nil {
		return nil, sdkError(CodeUsage, err.Error(), "", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, sdkError(CodeTimeout, fmt.Sprintf("%s %s: %v", method, path, ctx.Err()),
				"the context ended before the server answered", err)
		}
		return nil, sdkError(CodeNotRunning, fmt.Sprintf("%s %s: %v", method, path, err),
			"the guiro server at "+c.url+" does not answer: is it still running?", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, sdkError(CodeInternal, fmt.Sprintf("%s %s: reading the answer: %v", method, path, err), "", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, parseErrorBody(resp.StatusCode, data)
	}
	switch o := out.(type) {
	case nil:
		return resp.Header, nil
	case *[]byte:
		*o = data
		return resp.Header, nil
	default:
		if err := json.Unmarshal(data, out); err != nil {
			return nil, sdkError(CodeInternal, fmt.Sprintf("%s %s: the answer is not the expected JSON: %v", method, path, err), "", err)
		}
		return resp.Header, nil
	}
}

func ms(d time.Duration) int64 { return d.Milliseconds() }

func jsonUnmarshal(data []byte, v any) error {
	if err := json.Unmarshal(data, v); err != nil {
		return sdkError(CodeInternal, "the answer is not the expected JSON: "+err.Error(), "", err)
	}
	return nil
}
