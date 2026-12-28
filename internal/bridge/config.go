// Package bridge receives print jobs from Bambu Studio as if it were OctoPrint and
// sends them to the printer.
package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

// Config is the settings file.
type Config struct {
	Printer     string `json:"printer"`      // IP address or host name
	Port        int    `json:"port"`         // where the bridge listens on 127.0.0.1
	Plate       string `json:"plate"`        // "textured" or "smooth"
	BedLeveling bool   `json:"bed_leveling"` // level the bed before each print
	Timelapse   bool   `json:"timelapse"`

	// Only for the fake printer; leave them out for a real one.
	PrinterPort int   `json:"printer_port,omitempty"`
	UploadPorts []int `json:"upload_ports,omitempty"`
}

// DefaultConfig is what a new settings file contains.
func DefaultConfig() Config {
	return Config{Port: 17300, Plate: "textured", BedLeveling: true}
}

var hostName = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.:-]*[A-Za-z0-9])?$`)

// LoadConfig reads the settings. If the file does not exist it is created.
func LoadConfig(file string) (Config, error) {
	c := DefaultConfig()
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return c, c.Save(file)
	}
	if err != nil {
		return c, err
	}
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\ufeff"))))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("%s: %w", file, err)
	}
	if err := c.Check(); err != nil {
		return c, fmt.Errorf("%s: %w", file, err)
	}
	return c, nil
}

// Check says what is wrong with the settings.
func (c Config) Check() error {
	if c.Printer != "" && (!hostName.MatchString(c.Printer) || regexp.MustCompile(`^[^:]+:\d+$`).MatchString(c.Printer)) {
		return fmt.Errorf(`"printer" must be only an IP address or a host name, not %q`, c.Printer)
	}
	if c.Port < 1 || c.Port > 65535 {
		return errors.New(`"port" must be between 1 and 65535`)
	}
	if c.Plate != "textured" && c.Plate != "smooth" {
		return errors.New(`"plate" must be "textured" or "smooth"`)
	}
	return nil
}

// Save writes the settings file.
func (c Config) Save(file string) error {
	if err := c.Check(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, append(data, '\n'), 0o644)
}
