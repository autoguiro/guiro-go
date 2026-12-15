# guiro-go

Go SDK for [guiro](https://github.com/autoguiro/guiro): read and drive
desktop GUI applications from `go test` through the accessibility APIs of the
OS. The SDK is a thin client of the local HTTP API of `guiro serve`; it uses
only the Go standard library.

```
go get github.com/autoguiro/guiro-go
```

The SDK version equals the guiro version it is made for (`GUIRO_VERSION`).
The contract it follows is `docs/plan/contracts.md` §10 (HTTP API) and §11
(SDK) of the guiro repository at the tag of that version.

## A test

```go
package myapp_test

import (
	"context"
	"testing"

	"github.com/autoguiro/guiro-go"
	"github.com/autoguiro/guiro-go/guirotest"
)

func TestScan(t *testing.T) {
	ctx := context.Background()
	c := guirotest.Start(t)                    // joins a running `guiro serve`, or starts one
	app := guirotest.Launch(t, c, "kesl-gui")  // closed at the end of the test

	if _, err := app.Locator(`button[name="Scan"]`).Invoke(ctx); err != nil {
		t.Fatal(err) // the text carries the fix and the candidates
	}
	if _, err := app.Locator(`*[name~="scan started"]`).Wait(ctx); err != nil {
		t.Fatal(err)
	}
}
```

- Elements are addressed by selectors (contracts.md §3). Every action waits
  on the server until exactly one visible, enabled element matches (5 s by
  default; `guiro.Timeout(d)` per call), so tests need no sleeps.
- When a test fails, `guirotest.Launch` saves a screenshot and the text tree
  of the application and logs where (`GUIRO_ARTIFACTS_DIR`, or the temp
  directory). `guirotest.OnFailure` does the same for any application.
- One server per package instead of one per test:
  `func TestMain(m *testing.M) { os.Exit(guirotest.Main(m)) }`.
- Without a test: `app, err := guiro.Launch(ctx, "kesl-gui")`; `app.Close()`
  also stops the server it started.

## Writing a test (with or without an AI)

The guide [Writing a GUI test](https://github.com/autoguiro/guiro/blob/master/docs/testing.md) is the short version of everything
below, for an AI agent that was given only this package: explore the
application with `guiro mcp` (`snapshot`, `selector_for`), then write the
test with **selectors** (never `eN` refs), actions (they wait by themselves)
and a wait for the expected state. No sleeps, no coordinates.

Install with `go get github.com/autoguiro/guiro-go`; `guirotest.Start` joins a running `guiro serve` or starts one, downloading guiro on first use (`GUIRO_BIN`, `GUIRO_DOWNLOAD=0`, see “The guiro binary”).

```go
func TestMultiply(t *testing.T) {
	app := guirotest.Launch(t, guirotest.Start(t), "gnome-calculator")
	for _, key := range []string{"1", "7", "×", "2", "3", "="} {
		if _, err := app.Locator(`button[name="` + key + `"]`).Invoke(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := app.Locator(`edit[value~="391"]`).Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
}
```

| Error | What to change |
|---|---|
| `ErrNotFound` | the selector: compare with `Candidates` in the message |
| `ErrAmbiguous` | add `id`, a parent step or `:nth(N)` |
| `ErrDisabled` | wait for the state that enables the element |
| `ErrTimeout` | the expected state, or `guiro.Timeout(d)` |
| `ErrProtocolMismatch` | install guiro of this module's version |
| `ErrBinaryNotFound` | `GUIRO_BIN`, or allow the download |

`examples/` holds the same two scenarios as every other guiro SDK:
gnome-calculator (`1 7 × 2 3 =` → `391`, accessibility) and kesl-gui
(`View` → `Protection Center`, Qt probe).

## Video and screenshots

Needs guiro 0.3.0 or newer; an older server gives `ErrUnsupported` with `Fix: install guiro >= 0.3.0`, before any request.

```go
rec, err := app.StartRecording(ctx)        // the window of app; c.StartRecording(ctx, "") records the screen
if err != nil { t.Fatal(err) }
defer rec.Close()                          // frees the server's one recording slot if the test ends early
// ... clicks, typing ...
path, err := rec.Stop(ctx, "out/scan.mp4") // or rec.StopBytes(ctx)
png, err := app.Screenshot(ctx, guiro.Marks(true)) // the window with the last action drawn in
```

`Stop` writes an H.264 MP4 on the machine where the test runs and returns its path. Options: `guiro.FPS(n)`,
`guiro.Marks(false)`, `guiro.MaxDuration(d)`. `Marks(true)` also works on `Client.Screenshot`, `ScreenshotApp` and
`Locator.Screenshot`. The first recording downloads Cisco's OpenH264 codec (about 1 MB) once into the guiro cache
(`GUIRO_DOWNLOAD=0` forbids it). *OpenH264 Video Codec provided by Cisco Systems, Inc.*: the library is Cisco's, under
Cisco's licence; guiro does not ship it.

With `guirotest`, set `-guiro.video` (or `GUIRO_VIDEO`) to `off` (the default), `on` or `retain-on-failure`:

```
GUIRO_VIDEO=retain-on-failure go test ./...
```

`guirotest.Launch` (and `guirotest.Watch` for an application you did not launch) records the application from its
start to the end of the test. A failed test leaves `<test>.mp4`, `<test>.png` (the window, with the marks of the last
action) and `<test>.tree.txt` in a new directory under `GUIRO_ARTIFACTS_DIR` (the OS temp directory by default); the
paths are in the test log. A passing test keeps its video only with `on`. A recording that cannot start is logged and
never fails the test. `examples/video_on_failure_test.go` fails on purpose to show the files.

## Settings

First found wins (contracts.md §11.1):

| What | Argument (`guiro.Options`) | `go test` flag | Environment | Default |
|---|---|---|---|---|
| address | `URL`, `Port` | `-guiro.url`, `-guiro.port` | `GUIRO_URL`, `GUIRO_PORT` | `http://127.0.0.1:7357` |
| token | `Token` | `-guiro.token` | `GUIRO_TOKEN` | the server's state file |
| binary | `Binary` | `-guiro.bin` | `GUIRO_BIN` | `PATH`, cache, download |
| action timeout | `Timeout` | `-guiro.timeout` | `GUIRO_TIMEOUT_MS` | 5 s |

`Port: guiro.FreePort` (or `GUIRO_PORT=0`) always starts an own server on a
free port, for parallel test processes.

## The guiro binary

When the SDK needs its own server, it looks for guiro in `GUIRO_BIN`, then
on `PATH` (if it speaks the same protocol), then in the cache
(`GUIRO_CACHE_DIR`, or the user cache directory), and otherwise downloads
guiro of its own version from the GitHub release, checks its sha256 against
the table built into this package, and caches it. Every step is written to
stderr:

```
guiro: binary not found (GUIRO_BIN, PATH, cache) — downloading 0.2.2 for linux-x86_64
guiro: https://github.com/autoguiro/guiro/releases/download/v0.2.2/guiro-0.2.2-linux-x86_64.gz
guiro:   -> /home/u/.cache/guiro/0.2.2/guiro
guiro: 6.2 MB, sha256 ok, ready in 3.1 s
```

`GUIRO_DOWNLOAD=0` forbids the download; `GUIRO_DOWNLOAD_URL` points it at a
mirror. To fill a CI image ahead of time:
`go run github.com/autoguiro/guiro-go/cmd/guiro-fetch@latest`.

## Errors

Every error is a `*guiro.Error` with `Code`, `Message`, `Fix`, `Candidates`
and `Cause`; match codes with `errors.Is(err, guiro.ErrNotFound)`,
`guiro.ErrAmbiguous`, `guiro.ErrTimeout`, `guiro.ErrNotRunning`,
`guiro.ErrProtocolMismatch`, … A code this SDK does not know still arrives
as an `*guiro.Error`.

## Developing

```
GUIRO_BIN=/path/to/guiro GUIRO_CONFORMANCE=/path/to/guiro-conformance-0.2.2 go test ./...
go vet ./... && staticcheck ./...
```

`GUIRO_CONFORMANCE` is the unpacked `guiro-conformance-<version>.tar.gz` of
the guiro release; without it the tests that need a server are skipped.
Before tagging a release, `go generate` writes `checksums_gen.go` from the
`checksums.json` of the guiro release of the same version (or from
`GUIRO_CHECKSUMS=<file>`); commit it — the Go proxy serves sources, not
build steps.

`examples/stand_test.go` is the acceptance test on a real desktop: set
`GUIRO_STAND_APP=kesl-gui`.

## License

MIT
