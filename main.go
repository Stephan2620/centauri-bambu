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
	"github.com/kardianos/service"
)

var version = "dev" // set by the release build

const usage = `centauri-bambu lets Bambu Studio print on an Elegoo Centauri Carbon.

  centauri-bambu install [printer IP address]   install or update, and start at login (Windows: at boot)
  centauri-bambu uninstall                      remove it again; the settings file is kept
  centauri-bambu status                         show what the bridge and the printer are doing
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
