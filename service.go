package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/Stephan2620/centauri-bambu/internal/bridge"
	"github.com/kardianos/service"
)

const appName = "centauri-bambu"

// The library's own unit is tied to multi-user.target, which does not exist for user
// services, so it would never start at login.
const systemdUnit = `[Unit]
Description={{Description}}

[Service]
ExecStart={{Path | cmdEscape}}{{range Arguments}} {{. | cmd}}{{end}}
Restart=always
RestartSec=5

[Install]
WantedBy=default.target
`

// places says where things are installed.
type places struct {
	binary, config, log string
}

func findPlaces() (places, error) {
	data, err := os.UserConfigDir()
	if err != nil {
		return places{}, err
	}
	binary := filepath.Join(data, appName, appName)
	if runtime.GOOS == "windows" {
		// The service has its own account, so it cannot use the user's folders. The program
		// must be where only administrators can change it.
		data = os.Getenv("ProgramData")
		if data == "" || os.Getenv("ProgramFiles") == "" {
			return places{}, errors.New("Windows did not say where its program folders are")
		}
		binary = filepath.Join(os.Getenv("ProgramFiles"), appName, appName+".exe")
	}
	dir := filepath.Join(data, appName)
	return places{binary: binary, config: filepath.Join(dir, "config.json"), log: filepath.Join(dir, "bridge.log")}, nil
}

func newService(p places, prg service.Interface) (service.Service, error) {
	config := &service.Config{
		Name:        appName,
		DisplayName: "Centauri Carbon bridge for Bambu Studio",
		Description: "Sends print jobs from Bambu Studio to an Elegoo Centauri Carbon",
		Executable:  p.binary,
		Arguments:   []string{"run", "-config", p.config, "-log", p.log},
		Option: service.KeyValue{
			"UserService":            true, // macOS and Linux: no administrator rights
			"RunAtLoad":              true,
			"LogDirectory":           filepath.Dir(p.config),
			"SystemdScript":          systemdUnit,
			"OnFailure":              "restart",
			"OnFailureDelayDuration": "5s",
		},
	}
	if runtime.GOOS == "windows" {
		config.UserName = `NT AUTHORITY\LocalService` // few rights; the default is the most powerful account
	}
	return service.New(prg, config)
}

// program is the bridge as the service manager sees it.
type program struct {
	server *bridge.Server
	log    *slog.Logger
	cancel context.CancelFunc
}

func (p *program) Start(service.Service) error {
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	go func() {
		if err := p.server.Run(ctx); err != nil {
			p.log.Error("the bridge stopped", "error", err)
			os.Exit(1) // the service manager starts it again
		}
	}()
	return nil
}

func (p *program) Stop(service.Service) error {
	p.cancel()
	return nil
}

func install(address string) error {
	places, err := findPlaces()
	if err != nil {
		return err
	}
	if runtime.GOOS == "linux" && service.Platform() != "linux-systemd" {
		return errors.New(`this Linux system does not use systemd; start "centauri-bambu run" in your own way`)
	}
	svc, err := newService(places, &program{})
	if err != nil {
		return err
	}
	_, err = svc.Status()
	installed := !errors.Is(err, service.ErrNotInstalled)
	if installed {
		svc.Stop() // fails if it is not running, which is fine
	}
	if err := copyProgram(places.binary); err != nil {
		return adminHint(err)
	}
	config, err := bridge.LoadConfig(places.config)
	if err != nil {
		return adminHint(err)
	}
	if address != "" {
		config.Printer = address
		if err := config.Save(places.config); err != nil {
			return adminHint(err)
		}
	}
	if !installed {
		if err := svc.Install(); err != nil {
			svc.Uninstall() // a half-finished installation would block the next try
			return adminHint(err)
		}
	}
	if err := svc.Start(); err != nil {
		return adminHint(err)
	}
	fmt.Printf("The bridge is installed and started.\nProgram:  %s\nSettings: %s\nLog:      %s\n", places.binary, places.config, places.log)
	if config.Printer == "" {
		fmt.Println("\nNo printer address is set yet. Run: centauri-bambu install <printer IP address>")
	}
	return nil
}

func uninstall() error {
	places, err := findPlaces()
	if err != nil {
		return err
	}
	svc, err := newService(places, &program{})
	if err != nil {
		return err
	}
	if _, err := svc.Status(); errors.Is(err, service.ErrNotInstalled) {
		return errors.New("the bridge is not installed")
	}
	svc.Stop() // fails if it is not running, which is fine
	if err := svc.Uninstall(); err != nil {
		return adminHint(err)
	}
	err = os.Remove(places.binary)
	for try := 0; try < 20 && err != nil && !errors.Is(err, os.ErrNotExist); try++ {
		time.Sleep(250 * time.Millisecond) // Windows: the program can still be closing
		err = os.Remove(places.binary)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Printf("Delete this file yourself: %s\n", places.binary)
	}
	fmt.Printf("The bridge is removed. The settings are still in %s\n", filepath.Dir(places.config))
	return nil
}

func adminHint(err error) error {
	if runtime.GOOS == "windows" && errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("%w. Open the terminal with \"Run as administrator\" and try again", err)
	}
	return err
}

// copyProgram copies the running program to its fixed place, so the download can be deleted.
func copyProgram(to string) error {
	from, err := os.Executable()
	if err != nil {
		return err
	}
	a, errA := os.Stat(from)
	b, errB := os.Stat(to)
	if errA == nil && errB == nil && os.SameFile(a, b) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer src.Close()
	// A new file and a rename: macOS kills a signed program that is changed in place.
	tmp := to + ".new"
	dst, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if err := errors.Join(err, dst.Close()); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, to)
}
