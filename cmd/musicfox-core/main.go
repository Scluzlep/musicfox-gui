package main

import (
	"os"

	"github.com/Scluzlep/musicfox-gui/internal/coresvc"
)

func main() {
	os.Exit(coresvc.RunCoreMain(os.Args[1:]))
}
