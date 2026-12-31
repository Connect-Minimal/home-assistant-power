// Command minimal-home-assistant-power serves the PCL extension over standard input and output.
package main

import (
	"io"
	"log"
	"os"

	"home-assistant-power.connect-minimal.nebhale.com/internal/power"
)

type stdio struct {
	io.ReadCloser
	io.Writer
}

func main() {
	if err := power.Serve(stdio{os.Stdin, os.Stdout}); err != nil {
		log.Fatal(err)
	}
}
