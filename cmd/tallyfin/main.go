// Command tallyfin is the Tallyfin server.
package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/vavallee/tallyfin/internal/config"
	"github.com/vavallee/tallyfin/internal/version"
)

func main() {
	if err := run(context.Background(), os.Args[1:], os.LookupEnv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "tallyfin:", err)
		os.Exit(1)
	}
}

func run(_ context.Context, _ []string, _ config.LookupFunc, out io.Writer) error {
	_, err := fmt.Fprintln(out, version.Current())
	return err
}
