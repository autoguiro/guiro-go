package examples

import (
	"os"
	"testing"
	"time"

	"github.com/autoguiro/guiro-go"
	"github.com/autoguiro/guiro-go/guirotest"
)

// TestStandKeslGUI is the acceptance test on the stand (a Linux desktop
// with kesl-gui): a real application, launched by guiro with its probe,
// driven without an AI. It runs only when GUIRO_STAND_APP names the
// command, e.g. GUIRO_STAND_APP=kesl-gui. Unlike the fixture tests it uses
// the server on the usual port when one is already running (guirotest.Start
// with the settings of the environment), and otherwise starts one.
func TestStandKeslGUI(t *testing.T) {
	command := os.Getenv("GUIRO_STAND_APP")
	if command == "" {
		t.Skip("GUIRO_STAND_APP is not set: no application on a desktop to test")
	}
	c := guirotest.Start(t, guiro.Options{URL: os.Getenv("GUIRO_URL")})
	t.Logf("server %s (own: %v)", c.URL(), c.OwnsServer())
	app := guirotest.Launch(t, c, command, guiro.Timeout(30*time.Second))

	view := app.Locator(`*[name="View"]`)
	if _, err := view.Invoke(ctx(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Locator(`*[name="Protection Center"]`).Invoke(ctx(t), guiro.Timeout(15*time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Locator(`*[name~="Protection Center"]`).Wait(ctx(t), guiro.Timeout(15*time.Second)); err != nil {
		t.Fatal(err)
	}
}
