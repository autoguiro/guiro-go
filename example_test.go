package hangui_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/insigmo/hangui-go"
)

// A whole session: start (or join) a server, launch an application, press
// a button, read a field. Every call waits for its element on the server
// side, so there are no sleeps.
func Example() {
	ctx := context.Background()
	c, err := hangui.Start(ctx, hangui.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()

	app, err := c.Launch(ctx, "kesl-gui")
	if err != nil {
		log.Fatal(err)
	}
	defer app.Close()

	if _, err := app.Locator(`button[name="Scan"]`).Invoke(ctx); err != nil {
		log.Fatal(err) // the text carries the fix and the candidates
	}
	status, err := app.Locator(`status_bar >> label`).Text(ctx, hangui.Timeout(10*time.Second))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(status)
}

// A three-line script without a test around it: the App owns its server.
func ExampleLaunch() {
	ctx := context.Background()
	app, err := hangui.Launch(ctx, "gnome-calculator", hangui.Probe("none"))
	if err != nil {
		log.Fatal(err)
	}
	defer app.Close() // closes the calculator and the server Launch started
	_, err = app.Locator(`button[name="7"]`).Invoke(ctx)
	if err != nil {
		log.Fatal(err)
	}
}

// Errors are *hangui.Error; errors.Is matches them by code.
func ExampleError() {
	err := error(&hangui.Error{
		Code:    hangui.CodeAmbiguous,
		Message: "2 elements match button",
		Fix:     "narrow the selector, e.g. with [name=…] or :nth(N)",
		Candidates: []string{
			`window "Main" > button "OK"`,
			`window "Main" > button "Cancel"`,
		},
	})
	fmt.Println(errors.Is(err, hangui.ErrAmbiguous))
	fmt.Println(err)
	// Output:
	// true
	// ambiguous: 2 elements match button
	//   fix: narrow the selector, e.g. with [name=…] or :nth(N)
	//   candidates:
	//     window "Main" > button "OK"
	//     window "Main" > button "Cancel"
}
