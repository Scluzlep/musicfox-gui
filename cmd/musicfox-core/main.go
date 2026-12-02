package main

import (
	"os"

	"github.com/Scluzlep/musicfox-gui/internal/coresvc"
)

func main() {
	os.Exit(coresvc.RunCLI(os.Args[1:]))
}
