# hangui-go

Go SDK for [hangui](https://github.com/insigmo/hangui): read and drive
desktop GUI applications from `go test` through the accessibility APIs of the
OS. The SDK is a thin client of the local HTTP API of `hangui serve`; it uses
only the Go standard library.

```
go get github.com/insigmo/hangui-go
```

The SDK version equals the hangui version it is made for (`HANGUI_VERSION`).
The contract it follows is `docs/plan/contracts.md` §10 (HTTP API) and §11
(SDK) of the hangui repository at the tag of that version.

## A test

```go
package myapp_test

import (
	"context"
	"testing"

	"github.com/insigmo/hangui-go"
	"github.com/insigmo/hangui-go/hanguitest"
)

func TestScan(t *testing.T) {
	ctx := context.Background()
	c := hanguitest.Start(t)                    // joins a running `hangui serve`, or starts one
	app := hanguitest.Launch(t, c, "kesl-gui")  // closed at the end of the test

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
  default; `hangui.Timeout(d)` per call), so tests need no sleeps.
- When a test fails, `hanguitest.Launch` saves a screenshot and the text tree
  of the application and logs where (`HANGUI_ARTIFACTS_DIR`, or the temp
  directory). `hanguitest.OnFailure` does the same for any application.
- One server per package instead of one per test:
  `func TestMain(m *testing.M) { os.Exit(hanguitest.Main(m)) }`.
- Without a test: `app, err := hangui.Launch(ctx, "kesl-gui")`; `app.Close()`
  also stops the server it started.

## Settings

First found wins (contracts.md §11.1):

| What | Argument (`hangui.Options`) | `go test` flag | Environment | Default |
|---|---|---|---|---|
| address | `URL`, `Port` | `-hangui.url`, `-hangui.port` | `HANGUI_URL`, `HANGUI_PORT` | `http://127.0.0.1:7357` |
| token | `Token` | `-hangui.token` | `HANGUI_TOKEN` | the server's state file |
| binary | `Binary` | `-hangui.bin` | `HANGUI_BIN` | `PATH`, cache, download |
| action timeout | `Timeout` | `-hangui.timeout` | `HANGUI_TIMEOUT_MS` | 5 s |

`Port: hangui.FreePort` (or `HANGUI_PORT=0`) always starts an own server on a
free port, for parallel test processes.

## The hangui binary

When the SDK needs its own server, it looks for hangui in `HANGUI_BIN`, then
on `PATH` (if it speaks the same protocol), then in the cache
(`HANGUI_CACHE_DIR`, or the user cache directory), and otherwise downloads
hangui of its own version from the GitHub release, checks its sha256 against
the table built into this package, and caches it. Every step is written to
stderr:

```
hangui: binary not found (HANGUI_BIN, PATH, cache) — downloading 0.1.0 for linux-x86_64
hangui: https://github.com/insigmo/hangui/releases/download/v0.1.0/hangui-0.1.0-linux-x86_64.gz
hangui:   -> /home/u/.cache/hangui/0.1.0/hangui
hangui: 6.2 MB, sha256 ok, ready in 3.1 s
```

`HANGUI_DOWNLOAD=0` forbids the download; `HANGUI_DOWNLOAD_URL` points it at a
mirror. To fill a CI image ahead of time:
`go run github.com/insigmo/hangui-go/cmd/hangui-fetch@latest`.

## Errors

Every error is a `*hangui.Error` with `Code`, `Message`, `Fix`, `Candidates`
and `Cause`; match codes with `errors.Is(err, hangui.ErrNotFound)`,
`hangui.ErrAmbiguous`, `hangui.ErrTimeout`, `hangui.ErrNotRunning`,
`hangui.ErrProtocolMismatch`, … A code this SDK does not know still arrives
as an `*hangui.Error`.

## Developing

```
HANGUI_BIN=/path/to/hangui HANGUI_CONFORMANCE=/path/to/hangui-conformance-0.1.0 go test ./...
go vet ./... && staticcheck ./...
```

`HANGUI_CONFORMANCE` is the unpacked `hangui-conformance-<version>.tar.gz` of
the hangui release; without it the tests that need a server are skipped.
Before tagging a release, `go generate` writes `checksums_gen.go` from the
`checksums.json` of the hangui release of the same version (or from
`HANGUI_CHECKSUMS=<file>`); commit it — the Go proxy serves sources, not
build steps.

`examples/stand_test.go` is the acceptance test on a real desktop: set
`HANGUI_STAND_APP=kesl-gui`.

## License

MIT
