package guiro

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Recording and marks (contracts.md §10.3 record/*, §11.3) against the
// fixture server. The recording tests need guiro 0.3.0 or newer and the
// OpenH264 codec: the codec is downloaded at the first recording unless
// GUIRO_DOWNLOAD is 0 or false, where it must already be in the cache.

func needRecording(t *testing.T, c *Client) {
	t.Helper()
	if !c.Supports("record") {
		t.Skipf("guiro %s lists no `record` in health.features", c.ServerInfo().Version)
	}
	if d := strings.ToLower(os.Getenv("GUIRO_DOWNLOAD")); d == "0" || d == "false" {
		bin := os.Getenv("GUIRO_BIN")
		if bin == "" {
			t.Skip("GUIRO_DOWNLOAD=0 and no GUIRO_BIN to ask whether the codec is cached")
		}
		out, _ := exec.Command(bin, "doctor", "--format", "json").Output()
		if !bytes.Contains(out, []byte(`"video_encoder"`)) || !bytes.Contains(out, []byte(`"status": "ok"`)) {
			t.Skip("no video_encoder in the guiro cache and downloads are off")
		}
	}
}

func isMP4(video []byte) bool { return len(video) > 8 && string(video[4:8]) == "ftyp" }

func TestRecordingStopWritesTheMP4(t *testing.T) {
	c := startFixture(t)
	needRecording(t, c)
	ctx := testCtx(t)
	rec, err := c.StartRecordingApp(ctx, "sample-app", FPS(10))
	if err != nil {
		t.Fatalf("StartRecordingApp: %v", err)
	}
	defer rec.Close()
	if rec.ID == "" || rec.Width != 800 || rec.Height != 600 || rec.FPS != 10 {
		t.Fatalf("recording: %+v", rec)
	}
	if _, err := c.Locator(`button[name="Scan"]`).Invoke(ctx); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "deep", "scan.mp4")
	got, err := rec.Stop(ctx, path)
	if err != nil || got != path {
		t.Fatalf("Stop: %q, %v", got, err)
	}
	video, err := os.ReadFile(path)
	if err != nil || !isMP4(video) {
		t.Fatalf("the file is not an MP4: %v", err)
	}
	if rec.Frames < 1 || rec.Truncated {
		t.Errorf("after Stop: frames %d, truncated %v", rec.Frames, rec.Truncated)
	}
	// Stop and Close after Stop do nothing: both can be deferred.
	if again, err := rec.Stop(ctx, ""); err != nil || again != path {
		t.Errorf("second Stop: %q, %v", again, err)
	}
	if err := rec.Close(); err != nil {
		t.Errorf("Close after Stop: %v", err)
	}
	if _, err := rec.StopBytes(ctx); !errors.Is(err, ErrUsage) {
		t.Errorf("StopBytes after Stop: %v, want usage", err)
	}
}

func TestRecordingOneAtATimeAndClose(t *testing.T) {
	c := startFixture(t)
	needRecording(t, c)
	ctx := testCtx(t)
	first, err := c.StartRecording(ctx, `button[name="Scan"]`, MaxDuration(30*time.Second), Marks(false))
	if err != nil {
		t.Fatal(err)
	}
	if first.Width != 80 || first.Height != 24 {
		t.Errorf("the element's size: %dx%d", first.Width, first.Height)
	}
	if _, err := c.Locator(`button[name="Reports"]`).StartRecording(ctx); !errors.Is(err, ErrUsage) {
		t.Errorf("second recording: %v, want usage", err)
	}
	if err := first.Close(); err != nil { // the slot is free again
		t.Fatal(err)
	}
	app := &App{Name: "sample-app", client: c}
	second, err := app.StartRecording(ctx)
	if err != nil {
		t.Fatal(err)
	}
	video, err := second.StopBytes(ctx)
	if err != nil || !isMP4(video) {
		t.Fatalf("StopBytes: %v", err)
	}
}

func TestRecordingMaxDurationTruncates(t *testing.T) {
	c := startFixture(t)
	needRecording(t, c)
	ctx := testCtx(t)
	rec, err := c.StartRecordingApp(ctx, "sample-app", MaxDuration(300*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(900 * time.Millisecond)
	if _, err := rec.Stop(ctx, filepath.Join(t.TempDir(), "x.mp4")); err != nil {
		t.Fatal(err)
	}
	if !rec.Truncated {
		t.Error("MaxDuration did not end the recording: Truncated is false")
	}
}

func TestScreenshotWithMarks(t *testing.T) {
	c := startFixture(t)
	ctx := testCtx(t)
	if !c.Supports("marks") {
		t.Skipf("guiro %s lists no `marks` in health.features", c.ServerInfo().Version)
	}
	if _, err := c.Locator(`button[name="Scan"]`).Invoke(ctx); err != nil {
		t.Fatal(err)
	}
	plain, err := c.ScreenshotApp(ctx, "sample-app")
	if err != nil {
		t.Fatal(err)
	}
	marked, err := (&App{Name: "sample-app", client: c}).Screenshot(ctx, Marks(true))
	if err != nil || !bytes.HasPrefix(marked, []byte("\x89PNG")) {
		t.Fatalf("Screenshot(Marks): %v", err)
	}
	if bytes.Equal(plain, marked) {
		t.Error("the screenshot with marks is the one without: the mark of the click is missing")
	}
	if _, err := c.Locator(`button[name="Scan"]`).Screenshot(ctx, Marks(true)); err != nil {
		t.Errorf("Locator.Screenshot(Marks): %v", err)
	}
}

// A server older than guiro 0.3.0 lists no features: the call fails with
// the fix in the message before any request, so an address nobody listens
// on proves nothing is sent.
func TestOldServerIsUnsupportedBeforeTheRequest(t *testing.T) {
	c := newClient("http://127.0.0.1:1", "", time.Second)
	c.health = Health{Name: "guiro", Version: "0.2.2", Protocol: Protocol}
	ctx := testCtx(t)
	_, err := c.StartRecording(ctx, "")
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeUnsupported || !errors.Is(err, ErrUnsupported) {
		t.Fatalf("StartRecording: %v, want unsupported", err)
	}
	if !strings.Contains(e.Fix, "install guiro >= 0.3.0") || !strings.Contains(e.Message, "0.2.2") {
		t.Errorf("message %q, fix %q", e.Message, e.Fix)
	}
	if _, err := c.StartRecordingApp(ctx, "x"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("StartRecordingApp: %v", err)
	}
	if _, err := c.Screenshot(ctx, "", Marks(true)); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Screenshot(Marks(true)): %v, want unsupported", err)
	}
}
