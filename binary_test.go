package guiro

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// §11.5: finding and downloading the binary against a fake release on a
// local HTTP server, with an empty PATH and a temporary cache.

// payload is what the fake release serves: the real guiro binary when
// GUIRO_BIN is set (so the download can be run), otherwise a stand-in.
func payload(t testing.TB) (data []byte, real bool) {
	t.Helper()
	if p := os.Getenv("GUIRO_BIN"); p != "" {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return b, true
	}
	return []byte("#!/bin/sh\necho not really guiro\n"), false
}

type fakeRelease struct {
	*httptest.Server
	hits  atomic.Int32
	delay atomic.Int64 // time.Duration; set while the server runs
}

func newFakeRelease(t testing.TB, bin []byte) *fakeRelease {
	var gz bytes.Buffer
	w := gzip.NewWriter(&gz)
	_, _ = w.Write(bin)
	_ = w.Close()
	f := &fakeRelease{}
	want := fmt.Sprintf("/v%s/guiro-%s-%s.gz", Version, Version, Platform())
	f.Server = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path != want {
			http.NotFound(rw, r)
			return
		}
		f.hits.Add(1)
		time.Sleep(time.Duration(f.delay.Load()))
		_, _ = rw.Write(gz.Bytes())
	}))
	t.Cleanup(f.Close)
	return f
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// isolate sets the environment of §11.5 and swaps the checksum table and
// the message writer; it returns the captured messages.
func isolate(t *testing.T, base string, table map[string]string) *syncBuffer {
	t.Helper()
	t.Setenv("GUIRO_BIN", "")
	t.Setenv("PATH", "")
	t.Setenv("GUIRO_CACHE_DIR", t.TempDir())
	t.Setenv("GUIRO_DOWNLOAD_URL", base)
	t.Setenv("GUIRO_DOWNLOAD", "")
	t.Setenv("GUIRO_DOWNLOAD_TIMEOUT_MS", "")
	oldTable, oldMsg := checksums, messages
	buf := &syncBuffer{}
	checksums, messages = table, buf
	announced = sync.Map{}
	t.Cleanup(func() { checksums, messages = oldTable, oldMsg; announced = sync.Map{} })
	return buf
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestDownloadThenCache(t *testing.T) {
	bin, real := payload(t)
	rel := newFakeRelease(t, bin)
	msgs := isolate(t, rel.URL, map[string]string{Platform(): sum(bin)})
	ctx := testCtx(t)

	path, err := EnsureBinary(ctx, Options{})
	if err != nil {
		t.Fatalf("EnsureBinary: %v", err)
	}
	cache, _ := CacheDir()
	if path != filepath.Join(cache, exeName()) || rel.hits.Load() != 1 {
		t.Fatalf("path %s, %d downloads", path, rel.hits.Load())
	}
	got, _ := os.ReadFile(path)
	if !bytes.Equal(got, bin) {
		t.Fatal("the cached binary differs from the released one")
	}
	out := msgs.String()
	for _, want := range []string{
		"guiro: binary not found (GUIRO_BIN, PATH, cache) — downloading " + Version + " for " + Platform() + "\n",
		"guiro: " + rel.URL + "/v" + Version + "/guiro-" + Version + "-" + Platform() + ".gz\n",
		"guiro:   -> " + path + "\n",
		" MB, sha256 ok, ready in ",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stderr lacks %q:\n%s", want, out)
		}
	}
	if entries, _ := os.ReadDir(cache); len(entries) != 1 {
		t.Errorf("the cache holds more than the binary: %v", entries)
	}

	// Second call: from the cache, no network.
	rel.Close()
	path2, err := EnsureBinary(ctx, Options{})
	if err != nil || path2 != path || rel.hits.Load() != 1 {
		t.Fatalf("second call: %s, %v, %d downloads", path2, err, rel.hits.Load())
	}

	if !real {
		t.Log("GUIRO_BIN is not set: the downloaded stand-in is not run")
		return
	}
	cmd := exec.Command(path, "version", "--format", "json")
	if v, err := cmd.Output(); err != nil || !strings.Contains(string(v), `"protocol": 1`) && !strings.Contains(string(v), `"protocol":1`) {
		t.Fatalf("the downloaded binary does not run: %s %v", v, err)
	}
	// And the SDK starts a server with it.
	if dir := os.Getenv("GUIRO_CONFORMANCE"); dir != "" {
		c, err := Start(ctx, Options{Port: FreePort, Fixture: filepath.Join(dir, "fixtures", "sample-app.json")})
		if err != nil {
			t.Fatalf("Start with the downloaded binary: %v", err)
		}
		defer c.Close()
		if c.server.bin != path {
			t.Fatalf("Start used %s, not the cache", c.server.bin)
		}
	}
}

func TestDownloadBadChecksum(t *testing.T) {
	bin, _ := payload(t)
	rel := newFakeRelease(t, bin)
	isolate(t, rel.URL, map[string]string{Platform(): strings.Repeat("0", 64)})
	_, err := EnsureBinary(testCtx(t), Options{})
	var he *Error
	if !errors.As(err, &he) || he.Code != CodeDownloadFailed || he.Cause == nil || he.Cause.Code != "checksum" {
		t.Fatalf("bad checksum: %v", err)
	}
	cache, _ := CacheDir()
	if entries, _ := os.ReadDir(cache); len(entries) != 0 {
		t.Fatalf("the cache is not empty after a failed download: %v", entries)
	}
}

func TestDownloadHTTPError(t *testing.T) {
	rel := newFakeRelease(t, []byte("x"))
	isolate(t, rel.URL+"/elsewhere", map[string]string{Platform(): sum([]byte("x"))})
	_, err := EnsureBinary(testCtx(t), Options{})
	var he *Error
	if !errors.As(err, &he) || he.Code != CodeDownloadFailed || he.Cause == nil || he.Cause.Code != "http" || !strings.Contains(he.Fix, "GUIRO_BIN") {
		t.Fatalf("HTTP 404: %v", err)
	}
}

func TestDownloadForbidden(t *testing.T) {
	rel := newFakeRelease(t, []byte("x"))
	isolate(t, rel.URL, map[string]string{Platform(): sum([]byte("x"))})
	t.Setenv("GUIRO_DOWNLOAD", "0")
	_, err := EnsureBinary(testCtx(t), Options{})
	if !errors.Is(err, ErrBinaryNotFound) || !strings.Contains(err.Error(), "GUIRO_BIN") || rel.hits.Load() != 0 {
		t.Fatalf("GUIRO_DOWNLOAD=0: %v (%d downloads)", err, rel.hits.Load())
	}
}

func TestNoBuildForPlatform(t *testing.T) {
	rel := newFakeRelease(t, []byte("x"))
	isolate(t, rel.URL, map[string]string{"plan9-mips": strings.Repeat("0", 64)})
	_, err := EnsureBinary(testCtx(t), Options{})
	if !errors.Is(err, ErrBinaryNotFound) || !strings.Contains(err.Error(), "plan9-mips") {
		t.Fatalf("no build for this platform: %v", err)
	}
}

func TestExplicitBinaryIsNotReplaced(t *testing.T) {
	rel := newFakeRelease(t, []byte("x"))
	isolate(t, rel.URL, map[string]string{Platform(): sum([]byte("x"))})
	missing := filepath.Join(t.TempDir(), "no-guiro")
	t.Setenv("GUIRO_BIN", missing)
	_, err := EnsureBinary(testCtx(t), Options{})
	if !errors.Is(err, ErrBinaryNotFound) || rel.hits.Load() != 0 {
		t.Fatalf("missing GUIRO_BIN: %v (%d downloads)", err, rel.hits.Load())
	}
	_, err = EnsureBinary(testCtx(t), Options{Binary: missing})
	if !errors.Is(err, ErrBinaryNotFound) {
		t.Fatalf("missing Options.Binary: %v", err)
	}
}

func TestBinaryOnPath(t *testing.T) {
	bin, real := payload(t)
	if !real {
		t.Skip("GUIRO_BIN is not set: no real binary to put on PATH")
	}
	rel := newFakeRelease(t, bin)
	msgs := isolate(t, rel.URL, map[string]string{Platform(): sum(bin)})
	dir := t.TempDir()
	onPath := filepath.Join(dir, exeName())
	if err := os.WriteFile(onPath, bin, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	got, err := EnsureBinary(testCtx(t), Options{})
	if err != nil || got != onPath || rel.hits.Load() != 0 {
		t.Fatalf("binary on PATH: %s, %v, %d downloads", got, err, rel.hits.Load())
	}
	if want := "guiro: using " + onPath + " (" + Version + ")\n"; msgs.String() != want {
		t.Fatalf("stderr %q, want %q", msgs.String(), want)
	}
	if _, err := EnsureBinary(testCtx(t), Options{}); err != nil || strings.Count(msgs.String(), "using") != 1 {
		t.Fatalf("`using` must be said once per process: %q", msgs.String())
	}
}

// TestDownloadTwoProcesses runs EnsureBinary in two processes at once: one
// downloads, the other waits for the lock and takes the file.
func TestDownloadTwoProcesses(t *testing.T) {
	if os.Getenv("GUIRO_GO_TEST_HELPER") == "ensure" {
		return // the helper's own run of this test (see TestMain)
	}
	bin, _ := payload(t)
	rel := newFakeRelease(t, bin)
	rel.delay.Store(int64(700 * time.Millisecond))
	isolate(t, rel.URL, nil)
	cache := os.Getenv("GUIRO_CACHE_DIR")

	type result struct {
		out, errOut string
		err         error
	}
	results := make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() {
			cmd := exec.Command(os.Args[0], "-test.run=^TestDownloadTwoProcesses$")
			cmd.Env = append(os.Environ(),
				"GUIRO_GO_TEST_HELPER=ensure",
				"GUIRO_GO_TEST_SHA="+sum(bin),
				"GUIRO_CACHE_DIR="+cache,
				"GUIRO_DOWNLOAD_URL="+rel.URL,
				"PATH=")
			var out, errOut bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &errOut
			err := cmd.Run()
			results <- result{out.String(), errOut.String(), err}
		}()
	}
	var paths []string
	for i := 0; i < 2; i++ {
		r := <-results
		if r.err != nil {
			t.Fatalf("helper: %v\nstdout: %s\nstderr: %s", r.err, r.out, r.errOut)
		}
		for _, l := range strings.Split(r.out, "\n") {
			if p, ok := strings.CutPrefix(l, "PATH="); ok {
				paths = append(paths, strings.TrimSpace(p))
			}
		}
		t.Logf("helper stderr:\n%s", r.errOut)
	}
	if len(paths) != 2 || paths[0] != paths[1] {
		t.Fatalf("helpers returned %v", paths)
	}
	if n := rel.hits.Load(); n != 1 {
		t.Fatalf("%d downloads for two processes, want 1", n)
	}
}

// TestMain turns the test binary into the helper of
// TestDownloadTwoProcesses: the checksum table is swapped in Go, not
// through anything the SDK reads.
func TestMain(m *testing.M) {
	if os.Getenv("GUIRO_GO_TEST_HELPER") == "ensure" {
		checksums = map[string]string{Platform(): os.Getenv("GUIRO_GO_TEST_SHA")}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		path, err := EnsureBinary(ctx, Options{})
		cancel()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("PATH=" + path)
		os.Exit(0)
	}
	os.Exit(m.Run())
}
