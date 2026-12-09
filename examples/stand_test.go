package examples

import (
	"os"
	"testing"
	"time"

	"github.com/insigmo/hangui-go"
	"github.com/insigmo/hangui-go/hanguitest"
)

// TestStandKeslGUI is the acceptance test on the stand (a Linux desktop
// with kesl-gui): a real application, launched by hangui with its probe,
// driven without an AI. It runs only when HANGUI_STAND_APP names the
// command, e.g. HANGUI_STAND_APP=kesl-gui. Unlike the fixture tests it uses
// the server on the usual port when one is already running (hanguitest.Start
// with the settings of the environment), and otherwise starts one.
func TestStandKeslGUI(t *testing.T) {
	command := os.Getenv("HANGUI_STAND_APP")
	if command == "" {
		t.Skip("HANGUI_STAND_APP is not set: no application on a desktop to test")
	}
	c := hanguitest.Start(t, hangui.Options{URL: os.Getenv("HANGUI_URL")})
	t.Logf("server %s (own: %v)", c.URL(), c.OwnsServer())
	app := hanguitest.Launch(t, c, command, hangui.Timeout(30*time.Second))

	view := app.Locator(`*[name="View"]`)
	if _, err := view.Invoke(ctx(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Locator(`*[name="Protection Center"]`).Invoke(ctx(t), hangui.Timeout(15*time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Locator(`*[name~="Protection Center"]`).Wait(ctx(t), hangui.Timeout(15*time.Second)); err != nil {
		t.Fatal(err)
	}
}
