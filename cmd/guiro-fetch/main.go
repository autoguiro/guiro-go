// Command guiro-fetch finds or downloads the guiro binary the way the SDK
// does before it starts a server (contracts.md §11.6), and prints its path.
// Use it to fill a CI image or the cache ahead of the tests:
//
//	go run github.com/autoguiro/guiro-go/cmd/guiro-fetch@latest
//
// Progress goes to stderr; the path alone goes to stdout.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/autoguiro/guiro-go"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	path, err := guiro.EnsureBinary(ctx, guiro.Options{})
	if err != nil {
		fmt.Fprintln(os.Stderr, "guiro:", err)
		os.Exit(1)
	}
	fmt.Println(path)
}
