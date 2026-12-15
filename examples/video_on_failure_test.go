package examples

import (
	"os"
	"testing"
)

// A failing test leaves its evidence: the video, a screenshot with the mark
// of the click, and the tree.
//
//	GUIRO_EXAMPLE_FAILS=1 GUIRO_VIDEO=retain-on-failure GUIRO_ARTIFACTS_DIR=out \
//	    go test ./examples -run FailsOnPurpose
//
// leaves out/TestScanFailsOnPurpose-*/TestScanFailsOnPurpose.mp4 (H.264),
// .png and .tree.txt. A passing test (TestScanButton) leaves nothing.
// Without GUIRO_EXAMPLE_FAILS the test is skipped, so `go test ./examples`
// stays green. On a desktop, guirotest.Launch(t, c, "gnome-calculator")
// records the application it launches the same way; the recorded sample
// application cannot be launched, so reset() watches it by name.
func TestScanFailsOnPurpose(t *testing.T) {
	if os.Getenv("GUIRO_EXAMPLE_FAILS") == "" {
		t.Skip("fails on purpose: set GUIRO_EXAMPLE_FAILS=1")
	}
	c := reset(t)
	scan := c.Locator(`application[name="sample-app"] >> button[name="Scan"]`)
	if _, err := scan.Invoke(ctx(t)); err != nil {
		t.Fatal(err)
	}
	text, err := scan.Text(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	if text != "Stop" { // the recorded sample application does not change the label
		t.Errorf("Scan button text %q, want %q", text, "Stop")
	}
}
