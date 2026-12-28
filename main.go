// Command centauri-bambu lets Bambu Studio print on an Elegoo Centauri Carbon over Wi-Fi.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Stephan2620/centauri-bambu/internal/bridge"
	"github.com/Stephan2620/centauri-bambu/internal/probe"
	"github.com/kardianos/service"
)

var version = "dev" // set by the release build

const usage = `centauri-bambu lets Bambu Studio print on an Elegoo Centauri Carbon.

  centauri-bambu install [printer IP address]   install or update, and start at login (Windows: at boot)
  centauri-bambu uninstall                      remove it again; the settings file is kept
  centauri-bambu status                         show what the bridge and the printer are doing
  centauri-bambu probe [printer IP address]     ask the printer what it can do and write a report; changes nothing
  centauri-bambu run [-config file]             run in this window
  centauri-bambu version
`

func main() {
	if err := command(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func command(args []string) error {
	if len(args) == 0 {
		fmt.Print(usage)
		return nil
	}
	switch args[0] {
	case "run":
		return run(args[1:])
	case "install":
		if len(args) > 2 {
			return errors.New("install takes one address")
		}
		address := ""
		if len(args) == 2 {
			address = args[1]
		}
		return install(address)
	case "uninstall":
		return uninstall()
	case "status":
		return status()
	case "probe":
		return runProbe(args[1:])
	case "version":
		fmt.Println(version)
		return nil
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	}
	fmt.Fprint(os.Stderr, usage)
	return fmt.Errorf("unknown command %q", args[0])
}

func run(args []string) error {
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	configFile := flags.String("config", "", "settings file")
	logFile := flags.String("log", "", "write the log to this file")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *configFile == "" {
		places, err := findPlaces()
		if err != nil {
			return err
		}
		*configFile = places.config
	}
	var out io.Writer = os.Stderr
	if *logFile != "" {
		f, err := openLog(*logFile)
		if err != nil {
			return err
		}
		defer f.Close()
		out = f
	}
	log := slog.New(slog.NewTextHandler(out, nil))
	config, err := bridge.LoadConfig(*configFile)
	if err != nil {
		log.Error("cannot use the settings", "error", err)
		return err
	}
	server := bridge.New(config, version, filepath.Dir(*configFile), log)
	if service.Interactive() {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return server.Run(ctx)
	}
	svc, err := newService(places{}, &program{server: server, log: log})
	if err != nil {
		return err
	}
	return svc.Run()
}

// openLog starts the log over when it has become big.
func openLog(file string) (*os.File, error) {
	mode := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if info, err := os.Stat(file); err == nil && info.Size() > 5<<20 {
		mode |= os.O_TRUNC
	}
	return os.OpenFile(file, mode, 0o600)
}

func runProbe(args []string) error {
	flags := flag.NewFlagSet("probe", flag.ContinueOnError)
	out := flags.String("out", "centauri-probe-"+time.Now().Format("20060102-150405")+".md", "write the report to this file")
	configFile := flags.String("config", "", "settings file")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 1 {
		return errors.New("probe takes one address, after the options")
	}
	if *configFile == "" {
		places, err := findPlaces()
		if err != nil {
			return err
		}
		*configFile = places.config
	}
	config := bridge.DefaultConfig()
	if _, err := os.Stat(*configFile); err == nil {
		if config, err = bridge.LoadConfig(*configFile); err != nil {
			return err
		}
	}
	if flags.NArg() == 1 {
		config.Printer = flags.Arg(0)
	}
	if err := config.Check(); err != nil {
		return err
	}
	if config.Printer == "" {
		return errors.New("no printer address is set. Run: centauri-bambu probe <printer IP address>")
	}
	options := probe.For(config.Printer)
	if config.PrinterPort != 0 { // the fake printer has everything on one port
		options.ControlPort, options.WebPorts = config.PrinterPort, []int{config.PrinterPort}
		options.CameraPort, options.DiscoveryPort, options.Broadcast = config.PrinterPort, config.PrinterPort, config.Printer
	}
	options.Version = version
	options.Progress = func(what string) { fmt.Println("Asking:", what) }
	client := http.Client{Timeout: 5 * time.Second}
	if resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/status", config.Port)); err == nil {
		resp.Body.Close()
		options.BridgeRunning = true
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	report, ok := probe.Run(ctx, options)
	if ctx.Err() != nil {
		return errors.New("stopped; no report was written")
	}
	if err := os.WriteFile(*out, []byte(report), 0o600); err != nil {
		return err
	}
	fmt.Printf("\nReport: %s\nNothing on the printer was started or changed. Look through the report before you share it.\n", *out)
	if !ok {
		return errors.New("the printer did not accept a control connection. Check the address and that the printer is on")
	}
	return nil
}

func status() error {
	places, err := findPlaces()
	if err != nil {
		return err
	}
	config, err := bridge.LoadConfig(places.config)
	if err != nil {
		return err
	}
	client := http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/status", config.Port))
	if err != nil {
		return fmt.Errorf("the bridge is not running (log: %s)", places.log)
	}
	defer resp.Body.Close()
	_, err = io.Copy(os.Stdout, resp.Body)
	return err
}
