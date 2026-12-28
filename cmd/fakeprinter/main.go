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
	demo := flag.Bool("demo", false, "fill files and history with made-up data")
	flag.Parse()
	p, err := fakeprinter.Start(os.DirFS("testdata"), *port)
	if err != nil {
		log.Fatal(err)
	}
	p.SetStatus(*status)
	p.SetCanvas(*canvas)
	if *demo {
		fill(p)
	}
	fmt.Println(p)
	select {}
}

func fill(p *fakeprinter.Printer) {
	gcode := make([]byte, 3_400_000)
	p.AddFile("cube.gcode", gcode[:1_100_000], map[string]any{"TotalLayers": 150, "EstTime": 2195, "EstWeight": 10.8})
	p.AddFile("plant-pot.gcode", gcode, map[string]any{"TotalLayers": 420, "EstTime": 15120, "EstWeight": 86.4})
	p.AddFile("/usb/bracket.gcode", gcode[:700_000], nil)
	p.AddTask(map[string]any{"TaskId": "demo-1", "TaskName": "plant-pot.gcode", "BeginTime": 1798300000, "EndTime": 1798315300, "TaskStatus": 1, "AlreadyPrintLayer": 420, "TimeLapseVideoStatus": 1, "TimeLapseVideoUrl": p.Address("/plant-pot.mp4")})
	p.AddTask(map[string]any{"TaskId": "demo-2", "TaskName": "bracket.gcode", "BeginTime": 1798200000, "EndTime": 1798201500, "TaskStatus": 2, "AlreadyPrintLayer": 31, "ErrorStatusReason": 3})
	p.AddTask(map[string]any{"TaskId": "demo-3", "TaskName": "cube.gcode", "BeginTime": 1798100000, "EndTime": 1798100900, "TaskStatus": 3, "AlreadyPrintLayer": 60})
}
