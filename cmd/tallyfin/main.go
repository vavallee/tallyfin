// Command tallyfin is the Tallyfin server. Until the service exists it only
// prints which build it is.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/vavallee/tallyfin/internal/version"
)

func main() {
	if err := run(os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "tallyfin:", err)
		os.Exit(1)
	}
}

func run(out io.Writer) error {
	_, err := fmt.Fprintln(out, version.Current())
	return err
}
