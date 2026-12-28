// Command fakeprinter runs a stand-in for a Centauri Carbon on this computer.
// Run it from the root of the repository.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/Stephan2620/centauri-bambu/internal/fakeprinter"
)

func main() {
	port := flag.Int("port", 13030, "port on 127.0.0.1")
	status := flag.String("status", "idle", "idle, printing, paused, complete or stopped")
	canvas := flag.Bool("canvas", false, "a CANVAS is connected")
	flag.Parse()
	p, err := fakeprinter.Start(os.DirFS("testdata"), *port)
	if err != nil {
		log.Fatal(err)
	}
	p.SetStatus(*status)
	p.SetCanvas(*canvas)
	fmt.Println(p)
	select {}
}
