// Command packhelper assembles the desktop helper app that the release puts
// inside MonoAgent.app (Contents/Helpers). Run from the repository root.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/monoes/mono-agent/internal/desktopctl/setup"
)

func main() {
	out := flag.String("out", "dist/helper", "folder to assemble in")
	platform := flag.String("platform", "darwin/arm64", "GOOS/GOARCH of the helper")
	flag.Parse()
	res, err := setup.Build(context.Background(), setup.Options{Staging: *out, Source: ".", Platform: *platform})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(res.App)
}
