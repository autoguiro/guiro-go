package guiro

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The tests that need a guiro server read two settings:
//
//	GUIRO_BIN          the guiro binary (or anything EnsureBinary finds)
//	GUIRO_CONFORMANCE  the unpacked guiro-conformance-<version> folder
//
// Without GUIRO_CONFORMANCE they are skipped; the rest of the suite runs.

func conformanceDir(t testing.TB) string {
	t.Helper()
	d := os.Getenv("GUIRO_CONFORMANCE")
	if d == "" {
		t.Skip("GUIRO_CONFORMANCE is not set: no conformance suite to run the server on")
	}
	abs, err := filepath.Abs(d)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

func fixturePath(t testing.TB) string {
	t.Helper()
	return filepath.Join(conformanceDir(t), "fixtures", "sample-app.json")
}

// startFixture starts an own server on a free port with the sample fixture.
func startFixture(t testing.TB) *Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, err := Start(ctx, Options{Port: FreePort, Fixture: fixturePath(t)})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return c
}

func testCtx(t testing.TB) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}
