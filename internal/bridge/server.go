package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/Stephan2620/centauri-bambu/internal/sdcp"
)

const (
	printerModel  = "Elegoo Centauri Carbon" // as in our profiles
	maxUploadSize = 2 << 30
	defaultPort   = 3030
)

// checkedFirmware lists the versions the protocol notes in docs/m0-mapping.md are based on.
var checkedFirmware = []string{"V1.4.49"}

// Server is the bridge.
type Server struct {
	config  Config
	printer *sdcp.Client // nil if no address is set
	log     *slog.Logger
	version string
	busy    sync.Mutex // one job at a time
}

// New returns a bridge. Call Run to start it.
func New(config Config, version string, log *slog.Logger) *Server {
	s := &Server{config: config, log: log, version: version}
	if config.Printer != "" {
		port, uploads := config.PrinterPort, config.UploadPorts
		if port == 0 {
			port = defaultPort
		}
		if len(uploads) == 0 {
			uploads = []int{80, 3030}
		}
		s.printer = sdcp.New(config.Printer, port, uploads, log)
	}
	return s
}

// Run serves Bambu Studio until ctx ends. It only listens on this computer.
func (s *Server) Run(ctx context.Context) error {
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(s.config.Port)))
	if err != nil {
		return fmt.Errorf("cannot listen on port %d, is the bridge already running? %w", s.config.Port, err)
	}
	s.log.Info("the bridge is running", "address", "http://"+l.Addr().String(), "version", s.version)
	return s.serve(ctx, l)
}

func (s *Server) serve(ctx context.Context, l net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if s.printer == nil {
		s.log.Warn("no printer address is set")
	} else {
		go s.printer.Run(ctx)
		go s.checkFirmware(ctx)
	}
	server := &http.Server{Handler: s.guard(s.routes()), BaseContext: func(net.Listener) context.Context { return ctx }}
	go func() {
		<-ctx.Done()
		server.Close()
	}()
	err := server.Serve(l)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET /api/version", s.apiVersion)
	mux.HandleFunc("POST /api/files/local", s.apiUpload)
	return mux
}

// guard keeps web pages in the user's browser away from the printer. Bambu Studio sends no
// Origin header, and a page from another site cannot leave it out or change Host.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		ok := err == nil && (host == "127.0.0.1" || host == "localhost")
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			ok = ok && err == nil && u.Scheme == "http" && u.Host == r.Host
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site == "cross-site" || site == "same-site" {
			ok = false
		}
		if !ok {
			http.Error(w, "Only programs on this computer can use the bridge.", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) checkFirmware(ctx context.Context) {
	if err := s.printer.WaitForAttributes(ctx); err == nil {
		if warning := firmwareWarning(s.printer.Attributes().FirmwareVersion); warning != "" {
			s.log.Warn(warning)
		}
	}
}

func firmwareWarning(version string) string {
	if version == "" || slices.Contains(checkedFirmware, "V"+strings.TrimLeft(version, "vV")) {
		return ""
	}
	return fmt.Sprintf("The printer's firmware %s has not been checked with this bridge (checked: %s). Watch the first print closely.",
		version, strings.Join(checkedFirmware, ", "))
}

// home is a plain page for the Device tab until there is a control page.
func (s *Server) home(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Refresh", "5")
	fmt.Fprintf(w, "centauri-bambu %s\n\n%s\n", s.version, s.describe())
}

func (s *Server) describe() string {
	if s.printer == nil {
		return "Printer: " + errNoPrinter.Error()
	}
	status, err := s.printer.Status()
	if err != nil {
		return "Printer: " + err.Error()
	}
	text := "Printer: " + status.Describe()
	if p := status.PrintInfo; !status.Idle() && p.Filename != "" {
		text += fmt.Sprintf("\nFile: %s\nLayer: %d of %d", path.Base(p.Filename), p.CurrentLayer, p.TotalLayer)
	}
	if version := s.printer.Attributes().FirmwareVersion; version != "" {
		text += "\nFirmware: " + version
		if warning := firmwareWarning(version); warning != "" {
			text += "\n\n" + warning
		}
	}
	return text
}

const errNoPrinter = sdcp.Error("No printer address is set. Run: centauri-bambu install <printer IP address>")

// apiVersion answers Bambu Studio's Test button, and its check before every upload.
func (s *Server) apiVersion(w http.ResponseWriter, r *http.Request) {
	if s.printer == nil {
		s.fail(w, http.StatusServiceUnavailable, errNoPrinter)
		return
	}
	if err := s.printer.Connect(r.Context()); err != nil {
		s.fail(w, http.StatusServiceUnavailable, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"api": "0.1", "server": s.version, "text": "OctoPrint (centauri-bambu)"})
}

func (s *Server) apiUpload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadSize)
	tmp, err := os.CreateTemp("", "centauri-bambu-*.gcode")
	if err != nil {
		s.fail(w, http.StatusInternalServerError, fmt.Errorf("The bridge cannot store the file: %w", err))
		return
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()

	// Read everything first: Bambu Studio only shows an answer that comes after its upload.
	name, start, j, err := receive(r, tmp)
	if err != nil {
		io.Copy(io.Discard, r.Body)
		s.fail(w, http.StatusBadRequest, err)
		return
	}
	if s.printer == nil {
		s.fail(w, http.StatusServiceUnavailable, errNoPrinter)
		return
	}
	if !s.busy.TryLock() {
		s.fail(w, http.StatusConflict, sdcp.Error("The bridge is still sending another file. Wait until it is done."))
		return
	}
	defer s.busy.Unlock()

	s.log.Info("received a file", "name", name, "print", start, "filaments", len(j.tools))
	if err := s.send(r.Context(), name, tmp, start, j); err != nil {
		s.fail(w, http.StatusConflict, err)
		return
	}
	s.log.Info("done", "name", name, "print", start)
	writeJSON(w, http.StatusCreated, map[string]any{
		"done":  true,
		"files": map[string]any{"local": map[string]string{"name": name, "origin": "local"}},
	})
}

func receive(r *http.Request, dst io.Writer) (name string, start bool, j job, err error) {
	form, err := r.MultipartReader()
	if err != nil {
		return "", false, j, sdcp.Error("The upload is not in the format OctoPrint uses.")
	}
	for {
		part, err := form.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", false, j, sdcp.Error("The upload from Bambu Studio was interrupted.")
		}
		switch part.FormName() {
		case "print":
			value, err := io.ReadAll(io.LimitReader(part, 16))
			if err != nil {
				return "", false, j, sdcp.Error("The upload from Bambu Studio was interrupted.")
			}
			start = string(value) == "true"
		case "file":
			if name != "" {
				return "", false, j, sdcp.Error("The upload contains more than one file.")
			}
			if name, err = fileName(part.Header.Get("Content-Disposition")); err != nil {
				return "", false, j, err
			}
			if j, err = cleanGCode(dst, part); err != nil {
				return "", false, j, fmt.Errorf("The file could not be received: %w", err)
			}
		}
	}
	if name == "" {
		return "", false, j, sdcp.Error("The upload contains no file.")
	}
	return name, start, j, nil
}

func fileName(disposition string) (string, error) {
	_, params, err := mime.ParseMediaType(disposition)
	if err != nil {
		return "", sdcp.Error("The file has no valid name.")
	}
	name := path.Base(strings.ReplaceAll(params["filename"], `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || strings.ContainsRune(`:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	if !strings.HasSuffix(strings.ToLower(name), ".gcode") || strings.HasPrefix(name, ".") {
		return "", sdcp.Error("The printer only takes .gcode files.")
	}
	return name, nil
}

// send checks everything that can be checked before the file goes to the printer.
func (s *Server) send(ctx context.Context, name string, file io.ReadSeeker, start bool, j job) error {
	if j.printerModel != printerModel {
		return sdcp.Error(fmt.Sprintf("The file is not made for the %s (it says %q). Select the right printer in Bambu Studio and slice again.", printerModel, j.printerModel))
	}
	if start && len(j.tools) > 1 {
		return sdcp.Error("Printing with several filaments is not supported yet. Nothing was sent. Choose Upload instead of Print, then start the file on the printer's screen.")
	}
	status, err := s.printer.Refresh(ctx)
	if err != nil {
		return err
	}
	if !status.Idle() {
		return sdcp.Error(fmt.Sprintf("The printer is busy (%s). Try again when it is done.", status.Describe()))
	}
	var slots []sdcp.Slot
	if start {
		if slots, err = s.slots(ctx, j); err != nil {
			return err
		}
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := s.printer.Upload(ctx, name, file); err != nil {
		return err
	}
	if !start {
		return nil
	}
	job := sdcp.StartPrint{Filename: name, SlotMap: slots}
	if s.config.BedLeveling {
		job.CalibrationSwitch = 1
	}
	if s.config.Plate == "smooth" {
		job.PrintPlatformType = 1
	}
	if s.config.Timelapse {
		job.TimelapseSwitch = 1
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// From here on a cancelled upload in Bambu Studio must not leave the start half done.
	return s.printer.Start(context.WithoutCancel(ctx), job)
}

// slots picks the CANVAS slot for a print with one filament. It never guesses between
// materials: without a clear match the user has to decide.
func (s *Server) slots(ctx context.Context, j job) ([]sdcp.Slot, error) {
	canvas, err := s.printer.Canvas(ctx)
	if err != nil || canvas == nil {
		return nil, err
	}
	const advice = " Load it, or choose Upload instead of Print and start the file on the printer's screen."
	if len(j.tools) != 1 || j.tools[0] >= len(j.types) {
		return nil, sdcp.Error("The bridge cannot see which filament the file uses." + advice)
	}
	tool := j.tools[0]
	colour := ""
	if tool < len(j.colours) {
		colour = j.colours[tool]
	}
	var sameType []sdcp.Slot
	for _, unit := range canvas.List {
		if unit.Connected == 0 {
			continue
		}
		for _, tray := range unit.Trays {
			if !strings.EqualFold(tray.Type, j.types[tool]) {
				continue
			}
			slot := sdcp.Slot{Tool: tool, CanvasID: unit.CanvasID, TrayID: tray.TrayID}
			if strings.EqualFold(tray.Color, colour) {
				return []sdcp.Slot{slot}, nil
			}
			sameType = append(sameType, slot)
		}
	}
	switch len(sameType) {
	case 0:
		return nil, sdcp.Error(fmt.Sprintf("There is no %s in CANVAS.", j.types[tool]) + advice)
	case 1:
		return sameType, nil
	}
	return nil, sdcp.Error(fmt.Sprintf("Several CANVAS slots have %s, and none has the project's colour %s. Give the filament in Bambu Studio the same colour as the slot, or choose Upload and start the file on the printer's screen.", j.types[tool], colour))
}

// fail sends an error as plain text: Bambu Studio shows the body as it is.
func (s *Server) fail(w http.ResponseWriter, code int, err error) {
	s.log.Error("refused", "error", err)
	http.Error(w, err.Error(), code)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
