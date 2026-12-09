package hangui

//go:generate go run ./internal/genchecksums

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// DefaultDownloadURL is where releases of hangui are downloaded from unless
// HANGUI_DOWNLOAD_URL says otherwise.
const DefaultDownloadURL = "https://github.com/insigmo/hangui/releases/download"

// messages is where the SDK reports finding and downloading the binary
// (contracts.md §11.6: always stderr, never a logger).
var messages io.Writer = os.Stderr

var announced sync.Map // path -> struct{}: "using …" is said once per process

func say(format string, args ...any) {
	fmt.Fprintf(messages, "hangui: "+format+"\n", args...)
}

func exeName() string {
	if runtime.GOOS == "windows" {
		return "hangui.exe"
	}
	return "hangui"
}

// Platform is the "<os>-<arch>" of release files for this machine:
// linux|windows|macos and x86_64|arm64.
func Platform() string {
	osName := runtime.GOOS
	if osName == "darwin" {
		osName = "macos"
	}
	arch := runtime.GOARCH
	switch arch {
	case "amd64":
		arch = "x86_64"
	case "arm64":
		arch = "arm64"
	}
	return osName + "-" + arch
}

// CacheDir is where downloaded binaries are kept: HANGUI_CACHE_DIR, or the
// user cache directory ($XDG_CACHE_HOME or ~/.cache, %LOCALAPPDATA%,
// ~/Library/Caches), each with hangui/<version>/ below it.
func CacheDir() (string, error) {
	if d := os.Getenv("HANGUI_CACHE_DIR"); d != "" {
		return filepath.Join(d, "hangui", Version), nil
	}
	d, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "hangui", Version), nil
}

// EnsureBinary finds the hangui binary or downloads it, without starting a
// server (contracts.md §11.6), and returns its path:
//
//  1. Options.Binary or HANGUI_BIN, as is (a missing file is
//     ErrBinaryNotFound, never replaced by a download);
//  2. hangui on PATH, if it speaks this SDK's Protocol;
//  3. the cache, <CacheDir>/hangui[.exe];
//  4. a download of hangui Version for this Platform from
//     HANGUI_DOWNLOAD_URL (default DefaultDownloadURL), checked against the
//     sha256 table built into this package. HANGUI_DOWNLOAD=0 forbids it.
//
// Every step it takes is written to stderr, prefixed "hangui:".
func EnsureBinary(ctx context.Context, opts Options) (string, error) {
	if p := firstNonEmpty(opts.Binary, os.Getenv("HANGUI_BIN")); p != "" {
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			return "", sdkError(CodeBinaryNotFound, fmt.Sprintf("the hangui binary %s does not exist", p),
				"fix the path in Options.Binary / HANGUI_BIN, or unset it to let the SDK find or download hangui", err)
		}
		return p, nil
	}
	var pathNote string
	if p, err := exec.LookPath(exeName()); err == nil {
		v, err := binaryVersion(ctx, p)
		switch {
		case err != nil:
			pathNote = fmt.Sprintf("%s on PATH does not answer `version --format json` (%v)", p, err)
		case v.Protocol != Protocol:
			pathNote = fmt.Sprintf("%s on PATH is hangui %s with protocol %d, this SDK needs protocol %d", p, v.Version, v.Protocol, Protocol)
		default:
			announce(p, v.Version)
			return p, nil
		}
	}
	dir, err := CacheDir()
	if err != nil {
		return "", sdkError(CodeBinaryNotFound, "no cache directory: "+err.Error(),
			"set HANGUI_CACHE_DIR or HANGUI_BIN", err)
	}
	target := filepath.Join(dir, exeName())
	if isFile(target) {
		if pathNote != "" {
			say("%s — using the cache", pathNote)
		}
		announce(target, Version)
		return target, nil
	}
	if pathNote != "" {
		say("%s — getting %s", pathNote, Version)
	}
	return download(ctx, dir, target, pathNote == "")
}

type versionInfo struct {
	Version  string `json:"version"`
	Protocol int    `json:"protocol"`
}

func binaryVersion(ctx context.Context, path string) (*versionInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "version", "--format", "json").Output()
	if err != nil {
		return nil, err
	}
	var v versionInfo
	if err := json.Unmarshal(out, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

func announce(path, version string) {
	if _, seen := announced.LoadOrStore(path, struct{}{}); !seen {
		say("using %s (%s)", path, version)
	}
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

func downloadURL() string {
	base := strings.TrimRight(firstNonEmpty(os.Getenv("HANGUI_DOWNLOAD_URL"), DefaultDownloadURL), "/")
	return fmt.Sprintf("%s/v%s/hangui-%s-%s.gz", base, Version, Version, Platform())
}

func download(ctx context.Context, dir, target string, notFoundLine bool) (string, error) {
	url := downloadURL()
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("HANGUI_DOWNLOAD"))); v == "0" || v == "false" {
		return "", sdkError(CodeBinaryNotFound,
			"hangui is not on HANGUI_BIN, PATH or in the cache, and HANGUI_DOWNLOAD forbids downloading it",
			fmt.Sprintf("download %s, unpack it (gzip) and set HANGUI_BIN to the file", url), nil)
	}
	want, ok := checksums[Platform()]
	if !ok {
		avail := make([]string, 0, len(checksums))
		for k := range checksums {
			avail = append(avail, k)
		}
		sort.Strings(avail)
		list := strings.Join(avail, ", ")
		if list == "" {
			list = "none: this build of hangui-go has no checksum table (`go generate` before the tag)"
		}
		return "", sdkError(CodeBinaryNotFound,
			fmt.Sprintf("hangui %s has no build for %s; available: %s", Version, Platform(), list),
			"build hangui for this machine and set HANGUI_BIN to it", nil)
	}
	timeout, err := envDuration("HANGUI_DOWNLOAD_TIMEOUT_MS", 120*time.Second)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", downloadFailed(url, "cache", err)
	}
	unlock, err := lockDir(ctx, dir, target, timeout)
	if err != nil {
		return "", err
	}
	defer unlock()
	if isFile(target) { // another process finished while we waited
		announce(target, Version)
		return target, nil
	}

	if notFoundLine {
		say("binary not found (HANGUI_BIN, PATH, cache) — downloading %s for %s", Version, Platform())
	}
	say("%s", url)
	say("  -> %s", target)
	start := time.Now()
	n, err := fetch(ctx, url, dir, target, want, timeout)
	if err != nil {
		return "", err
	}
	say("%.1f MB, sha256 ok, ready in %.1f s", float64(n)/1e6, time.Since(start).Seconds())
	announced.Store(target, struct{}{})
	return target, nil
}

func downloadFailed(url, kind string, err error) *Error {
	return &Error{Code: CodeDownloadFailed, Err: err,
		Message: fmt.Sprintf("cannot download hangui %s from %s", Version, url),
		Cause:   &Error{Code: kind, Message: err.Error()},
		Fix:     fmt.Sprintf("check the network (HTTPS_PROXY, NO_PROXY), or download %s yourself, unpack it (gzip) and set HANGUI_BIN", url)}
}

// fetch downloads url, unpacks it into a temporary file next to target,
// checks the sha256 and renames it into place. It returns the binary size.
func fetch(ctx context.Context, url, dir, target, want string, timeout time.Duration) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, downloadFailed(url, "network", err)
	}
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}}
	resp, err := client.Do(req)
	if err != nil {
		return 0, downloadFailed(url, "network", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, downloadFailed(url, "http", fmt.Errorf("HTTP %s", resp.Status))
	}
	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return 0, downloadFailed(url, "gzip", err)
	}
	tmp, err := os.CreateTemp(dir, ".hangui-*.tmp")
	if err != nil {
		return 0, downloadFailed(url, "cache", err)
	}
	ok := false
	defer func() {
		if !ok {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), gz)
	if err != nil {
		kind := "network"
		if errors.Is(err, gzip.ErrChecksum) || errors.Is(err, gzip.ErrHeader) {
			kind = "gzip"
		}
		return 0, downloadFailed(url, kind, err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, want) {
		return 0, downloadFailed(url, "checksum",
			fmt.Errorf("sha256 of the unpacked binary is %s, the table of hangui-go %s says %s", got, Version, want))
	}
	if err := tmp.Close(); err != nil {
		return 0, downloadFailed(url, "cache", err)
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return 0, downloadFailed(url, "cache", err)
	}
	if err := os.Rename(tmp.Name(), target); err != nil {
		return 0, downloadFailed(url, "cache", err)
	}
	ok = true
	return n, nil
}

// lockDir takes <dir>/.lock, waiting while another process downloads. A
// lock older than the download timeout is taken as left by a dead process.
func lockDir(ctx context.Context, dir, target string, timeout time.Duration) (func(), error) {
	lock := filepath.Join(dir, ".lock")
	waited := false
	deadline := time.Now().Add(timeout + 30*time.Second)
	for {
		f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			fmt.Fprintf(f, "%d\n", os.Getpid())
			_ = f.Close()
			return func() { _ = os.Remove(lock) }, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, &Error{Code: CodeDownloadFailed, Err: err,
				Message: "cannot create the download lock " + lock,
				Cause:   &Error{Code: "cache", Message: err.Error()},
				Fix:     "check that the cache directory is writable, or set HANGUI_CACHE_DIR"}
		}
		if isFile(target) {
			return func() {}, nil
		}
		if st, err := os.Stat(lock); err == nil && time.Since(st.ModTime()) > timeout+30*time.Second {
			_ = os.Remove(lock)
			continue
		}
		if !waited {
			say("another process is downloading hangui %s — waiting for %s", Version, lock)
			waited = true
		}
		if time.Now().After(deadline) {
			return nil, &Error{Code: CodeDownloadFailed, Message: "gave up waiting for " + lock,
				Cause: &Error{Code: "lock", Message: "the lock was held longer than the download timeout"},
				Fix:   "delete " + lock + " if no download is running"}
		}
		select {
		case <-ctx.Done():
			return nil, &Error{Code: CodeDownloadFailed, Message: "waiting for " + lock + ": " + ctx.Err().Error(),
				Cause: &Error{Code: "lock", Message: ctx.Err().Error()}, Err: ctx.Err()}
		case <-time.After(200 * time.Millisecond):
		}
	}
}
