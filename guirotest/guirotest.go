// Package guirotest wires guiro into `go test`: a server per test or per
// package, applications closed at the end of each test, and a screenshot and
// the element tree of a failed test kept for whoever fixes it.
//
// A server per test:
//
//	func TestScan(t *testing.T) {
//		c := guirotest.Start(t)
//		app := guirotest.Launch(t, c, "kesl-gui")
//		if _, err := app.Locator(`button[name="Scan"]`).Invoke(ctx); err != nil {
//			t.Fatal(err)
//		}
//	}
//
// A server per package: call Main from TestMain; Start then returns that
// server's client.
//
//	func TestMain(m *testing.M) { os.Exit(guirotest.Main(m)) }
//
// Settings are the flags -guiro.url, -guiro.port, -guiro.token,
// -guiro.bin, -guiro.fixture and -guiro.timeout, then the environment of
// contracts.md §11.1 (GUIRO_URL, GUIRO_PORT, GUIRO_TOKEN, GUIRO_BIN,
// GUIRO_TIMEOUT_MS). If a guiro server already runs on the port, the tests
// use it and leave it running.
package guirotest

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/autoguiro/guiro-go"
)

var (
	flagURL     = flag.String("guiro.url", "", "URL of the guiro server (GUIRO_URL)")
	flagPort    = flag.Int("guiro.port", 0, "port of the guiro server on 127.0.0.1; -1 = a new server on a free port (GUIRO_PORT)")
	flagToken   = flag.String("guiro.token", "", "token of the guiro server (GUIRO_TOKEN)")
	flagBin     = flag.String("guiro.bin", "", "path of the guiro binary (GUIRO_BIN)")
	flagFixture = flag.String("guiro.fixture", "", "run the started server on a recorded tree (guiro serve --fixture)")
	flagTimeout = flag.Duration("guiro.timeout", 0, "default auto-wait of actions (GUIRO_TIMEOUT_MS)")
)

var (
	shared   *guiro.Client
	sharedMu sync.Mutex
)

// Options returns the Options given by the -guiro.* flags; empty fields
// fall back to the environment inside the SDK.
func Options() guiro.Options {
	if !flag.Parsed() {
		flag.Parse()
	}
	return guiro.Options{
		URL:     *flagURL,
		Port:    *flagPort,
		Token:   *flagToken,
		Binary:  *flagBin,
		Fixture: *flagFixture,
		Timeout: *flagTimeout,
	}
}

func merge(opts []guiro.Options) guiro.Options {
	o := Options()
	for _, x := range opts {
		if x.URL != "" {
			o.URL = x.URL
		}
		if x.Port != 0 {
			o.Port = x.Port
		}
		if x.Token != "" {
			o.Token = x.Token
		}
		if x.Binary != "" {
			o.Binary = x.Binary
		}
		if x.Fixture != "" {
			o.Fixture = x.Fixture
		}
		if len(x.Args) > 0 {
			o.Args = x.Args
		}
		if x.Timeout != 0 {
			o.Timeout = x.Timeout
		}
		if x.StartTimeout != 0 {
			o.StartTimeout = x.StartTimeout
		}
		if x.Log != nil {
			o.Log = x.Log
		}
	}
	return o
}

// Main starts (or joins) one server for the whole package, runs the tests
// and closes it. Use it from TestMain: os.Exit(guirotest.Main(m)).
func Main(m *testing.M, opts ...guiro.Options) int {
	o := merge(opts)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	c, err := guiro.Start(ctx, o)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "guirotest: cannot start guiro:", err)
		return 1
	}
	sharedMu.Lock()
	shared = c
	sharedMu.Unlock()
	code := m.Run()
	sharedMu.Lock()
	shared = nil
	sharedMu.Unlock()
	if err := c.Close(); err != nil {
		fmt.Fprintln(os.Stderr, "guirotest: closing guiro:", err)
	}
	return code
}

// Start returns a client for the test: the package's server if Main
// started one, otherwise a server started (or joined) for this test and
// closed by t.Cleanup. It fails the test if guiro cannot be reached.
func Start(t testing.TB, opts ...guiro.Options) *guiro.Client {
	t.Helper()
	sharedMu.Lock()
	c := shared
	sharedMu.Unlock()
	if c != nil && len(opts) == 0 {
		return c
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	c, err := guiro.Start(ctx, merge(opts))
	if err != nil {
		t.Fatalf("guirotest: cannot start guiro: %v", err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Errorf("guirotest: closing guiro: %v", err)
		}
	})
	return c
}

// Launch launches command through c and closes the application by
// t.Cleanup. If the test has failed by then, a screenshot and the text tree
// of the application are saved first and their paths logged. Options are
// those of Client.Launch (guiro.Args, guiro.Env, ...).
func Launch(t testing.TB, c *guiro.Client, command string, opts ...guiro.Option) *guiro.App {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	app, err := c.Launch(ctx, command, opts...)
	if err != nil {
		t.Fatalf("guirotest: cannot launch %s: %v", command, err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			saveArtifacts(t, c, app.Name, app.Selector())
		}
		if err := app.Close(); err != nil {
			t.Errorf("guirotest: closing %s (pid %d): %v", command, app.PID, err)
		}
	})
	return app
}

// OnFailure registers a t.Cleanup that saves a screenshot and the text tree
// of the application named app (the whole screen and desktop if empty) when
// the test has failed. Use it for applications the test did not launch
// through Launch.
func OnFailure(t testing.TB, c *guiro.Client, app string) {
	t.Helper()
	t.Cleanup(func() {
		if t.Failed() {
			SaveArtifacts(t, c, app)
		}
	})
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// SaveArtifacts writes screenshot.png and tree.txt of the application named
// app (the whole screen and desktop if empty) into a new directory, logs
// its path and returns it. The directory is under GUIRO_ARTIFACTS_DIR if
// set, otherwise under the OS temp directory; it is not removed with the
// test (t.TempDir would be), so the files outlive the run.
func SaveArtifacts(t testing.TB, c *guiro.Client, app string) string {
	t.Helper()
	selector := ""
	if app != "" {
		selector = `application[name="` + app + `"]`
	}
	return saveArtifacts(t, c, app, selector)
}

func saveArtifacts(t testing.TB, c *guiro.Client, app, selector string) string {
	t.Helper()
	base := os.Getenv("GUIRO_ARTIFACTS_DIR")
	if base == "" {
		base = filepath.Join(os.TempDir(), "guiro-artifacts")
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Logf("guirotest: cannot save artifacts: %v", err)
		return ""
	}
	dir, err := os.MkdirTemp(base, unsafeName.ReplaceAllString(t.Name(), "_")+"-")
	if err != nil {
		t.Logf("guirotest: cannot save artifacts: %v", err)
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var png []byte
	if app != "" {
		png, err = c.ScreenshotApp(ctx, app, guiro.Timeout(0))
	} else {
		png, err = c.Screenshot(ctx, "", guiro.Timeout(0))
	}
	if err != nil {
		t.Logf("guirotest: no screenshot of %q: %v", app, err)
	} else if err := os.WriteFile(filepath.Join(dir, "screenshot.png"), png, 0o644); err != nil {
		t.Logf("guirotest: %v", err)
	}
	if text, err := c.TreeText(ctx, selector); err != nil {
		t.Logf("guirotest: no tree of %q: %v", selector, err)
	} else if err := os.WriteFile(filepath.Join(dir, "tree.txt"), []byte(text), 0o644); err != nil {
		t.Logf("guirotest: %v", err)
	}
	t.Logf("guirotest: screenshot and tree saved in %s", dir)
	return dir
}
