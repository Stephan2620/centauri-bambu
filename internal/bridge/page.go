package bridge

import (
	"context"
	"embed"
	"encoding/json"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Stephan2620/centauri-bambu/internal/sdcp"
)

//go:embed web
var webFiles embed.FS

// Limits of the Centauri Carbon.
const (
	maxNozzle = 320
	maxBed    = 110
	maxStep   = 50
)

var speeds = []int{50, 100, 130, 160}

func (s *Server) pageRoutes(mux *http.ServeMux) {
	web, err := fs.Sub(webFiles, "web")
	if err != nil {
		panic(err) // the folder is part of the program
	}
	mux.Handle("GET /", http.FileServerFS(web))
	mux.HandleFunc("GET /page/state", s.pageState)
	// Everything below needs a printer.
	need := func(pattern string, h http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if s.printer == nil {
				pageAnswer(w, nil, errNoPrinter)
				return
			}
			h(w, r)
		})
	}
	need("GET /page/camera", s.pageCamera)
	need("GET /page/thumbnail", s.pageThumbnail)
	need("GET /page/download", s.pageDownload)
	need("GET /page/files", s.pageFiles)
	need("GET /page/file", s.pageFile)
	need("GET /page/history", s.pageHistory)
	need("GET /page/task", s.pageTask)
	need("POST /page/hold/start", jsonHandler(func(ctx context.Context, in struct {
		ID string `json:"id"`
		startOptions
	}) (any, error) {
		return nil, s.startHold(ctx, in.ID, in.startOptions)
	}))
	need("POST /page/hold/cancel", jsonHandler(s.cancelHold))
	need("POST /page/prepare", jsonHandler(s.prepare))
	need("POST /page/control", jsonHandler(s.control))
	need("POST /page/files/delete", jsonHandler(func(ctx context.Context, in struct{ Path string }) (any, error) {
		return nil, s.deleteFile(ctx, in.Path)
	}))
	need("POST /page/history/delete", jsonHandler(func(ctx context.Context, in struct{ ID string }) (any, error) {
		return nil, s.printer.Command(ctx, sdcp.CmdDeleteHistory, map[string][]string{"Id": {in.ID}})
	}))
	need("POST /page/timelapse", jsonHandler(func(ctx context.Context, in struct{ URL string }) (any, error) {
		video, err := s.printer.ExportTimelapse(ctx, in.URL)
		return map[string]string{"url": video}, err
	}))
}

// jsonHandler reads JSON, calls f and writes its answer. A web page on another site cannot send
// JSON without asking first, which the bridge never allows.
func jsonHandler[T any](f func(context.Context, T) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); kind != "application/json" {
			http.Error(w, "The bridge expects JSON.", http.StatusUnsupportedMediaType)
			return
		}
		var in T
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
			pageAnswer(w, nil, sdcp.Error("The bridge did not understand the page. Reload it."))
			return
		}
		out, err := f(r.Context(), in)
		pageAnswer(w, out, err)
	}
}

func pageAnswer(w http.ResponseWriter, v any, err error) {
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if v == nil {
		v = struct{}{}
	}
	writeJSON(w, http.StatusOK, v)
}

type slotView struct {
	Canvas int    `json:"canvas"`
	Tray   int    `json:"tray"`
	Label  string `json:"label"`
	Type   string `json:"type"`
	Colour string `json:"colour"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

type filamentView struct {
	filament
	Suggested string   `json:"suggested"` // label of a slot, or empty
	Fits      []string `json:"fits"`      // labels of the slots with the right material
}

type holdView struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Path      string         `json:"path"`
	Known     bool           `json:"known"`
	Filaments []filamentView `json:"filaments"`
	Thumbnail bool           `json:"thumbnail"`
	Seconds   int            `json:"seconds"` // until it is forgotten
}

type stateView struct {
	Version  string `json:"version"`
	Error    string `json:"error"` // no connection
	Notice   string `json:"notice"`
	Warning  string `json:"warning"`
	Name     string `json:"name"`
	Model    string `json:"model"`
	Firmware string `json:"firmware"`

	State    string  `json:"state"`
	Idle     bool    `json:"idle"`
	Active   bool    `json:"active"`
	Paused   bool    `json:"paused"`
	Changing bool    `json:"changing"`
	File     string  `json:"file"`
	Task     string  `json:"task"`
	Layer    int     `json:"layer"`
	Layers   int     `json:"layers"`
	Done     float64 `json:"done"`  // seconds
	Total    float64 `json:"total"` // seconds
	Speed    int     `json:"speed"`

	Nozzle       float64   `json:"nozzle"`
	NozzleTarget float64   `json:"nozzleTarget"`
	Bed          float64   `json:"bed"`
	BedTarget    float64   `json:"bedTarget"`
	Box          float64   `json:"box"`
	Fans         sdcp.Fans `json:"fans"`
	Light        bool      `json:"light"`
	Position     string    `json:"position"`

	Canvas  []slotView `json:"canvas"` // null if there is no CANVAS
	Hold    *holdView  `json:"hold"`
	Options struct {
		Leveling  bool `json:"leveling"`
		Smooth    bool `json:"smooth"`
		Timelapse bool `json:"timelapse"`
	} `json:"options"`
}

func (s *Server) pageState(w http.ResponseWriter, _ *http.Request) {
	var v stateView
	v.Version = s.version
	v.Options.Leveling, v.Options.Smooth, v.Options.Timelapse = s.config.BedLeveling, s.config.Plate == "smooth", s.config.Timelapse
	if s.printer == nil {
		v.Error = errNoPrinter.Error()
		writeJSON(w, http.StatusOK, v)
		return
	}
	h := s.currentHold()
	s.mu.Lock()
	s.seen = s.now()
	v.Notice = s.notice
	canvas := s.canvas
	s.mu.Unlock()

	about := s.printer.Attributes()
	v.Name, v.Model, v.Firmware, v.Warning = about.Name, about.MachineName, about.FirmwareVersion, firmwareWarning(about.FirmwareVersion)
	status, err := s.printer.Status()
	if err != nil {
		v.Error = err.Error()
	}
	p := status.PrintInfo
	v.State, v.Idle, v.Active, v.Paused, v.Changing = status.Describe(), err == nil && status.Idle(), status.Active(), status.Paused(), status.Changing()
	v.File, v.Task, v.Layer, v.Layers, v.Done, v.Total, v.Speed = path.Base(p.Filename), p.TaskID, p.CurrentLayer, p.TotalLayer, p.CurrentTicks, p.TotalTicks, p.Speed
	if p.Filename == "" {
		v.File = ""
	}
	v.Nozzle, v.NozzleTarget, v.Bed, v.BedTarget, v.Box = status.Nozzle, status.NozzleTarget, status.Bed, status.BedTarget, status.Box
	v.Fans, v.Light, v.Position = status.Fans, status.Light.Second != 0, status.Position
	if canvas != nil {
		v.Canvas = slotViews(canvas)
	}
	if h != nil {
		v.Hold = s.viewHold(h, canvas, v.Canvas)
	}
	writeJSON(w, http.StatusOK, v)
}

func slotViews(canvas *sdcp.Canvas) []slotView {
	slots := []slotView{}
	for _, u := range canvas.List {
		if u.Connected == 0 {
			continue
		}
		for _, t := range u.Trays {
			slots = append(slots, slotView{
				Canvas: u.CanvasID, Tray: t.TrayID, Label: slotLabel(u.CanvasID, t.TrayID),
				Type: t.Type, Colour: t.Color, Name: strings.TrimSpace(t.Brand + " " + t.Name),
				Active: canvas.ActiveCanvas == u.CanvasID && canvas.ActiveTray == t.TrayID,
			})
		}
	}
	return slots
}

func (s *Server) viewHold(h *hold, canvas *sdcp.Canvas, slots []slotView) *holdView {
	v := &holdView{
		ID: h.ID, Name: path.Base(h.Path), Path: h.Path, Known: h.Known, Thumbnail: h.Thumbnail != nil,
		Seconds: int(h.Expires.Sub(s.now()).Seconds()), Filaments: []filamentView{},
	}
	var suggested map[int]sdcp.Slot
	if canvas != nil {
		suggested = suggest(h.Filaments, canvas)
	}
	for _, f := range h.Filaments {
		fv := filamentView{filament: f, Fits: []string{}}
		if slot, ok := suggested[f.Tool]; ok {
			fv.Suggested = slotLabel(slot.CanvasID, slot.TrayID)
		}
		for _, slot := range slots {
			if slot.Type != "" && sameMaterial(f.Type, slot.Type) {
				fv.Fits = append(fv.Fits, slot.Label)
			}
		}
		v.Filaments = append(v.Filaments, fv)
	}
	return v
}

// watch keeps the page's data fresh while somebody looks at it.
func (s *Server) watch(ctx context.Context) {
	var read time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
		s.mu.Lock()
		watched, canvas := s.now().Sub(s.seen) < 10*time.Second, s.canvas
		s.mu.Unlock()
		if _, err := s.printer.Status(); err != nil || !watched {
			continue
		}
		if s.printer.StatusAge() > 5*time.Second {
			s.printer.Refresh(ctx)
		}
		// Firmware without CANVAS support does not answer, so do not ask it all the time.
		wait := 5 * time.Second
		if canvas == nil {
			wait = 30 * time.Second
		}
		if time.Since(read) > wait {
			s.readCanvas(ctx)
			read = time.Now()
		}
	}
}

func (s *Server) readCanvas(ctx context.Context) (*sdcp.Canvas, error) {
	canvas, err := s.printer.Canvas(ctx)
	if err == nil {
		s.mu.Lock()
		s.canvas = canvas
		s.mu.Unlock()
	}
	return canvas, err
}

func (s *Server) cancelHold(ctx context.Context, in struct {
	ID     string `json:"id"`
	Delete bool   `json:"delete"`
}) (any, error) {
	h, err := s.holdWithID(in.ID)
	if err != nil {
		return nil, err
	}
	if in.Delete {
		if err := s.deleteFile(ctx, h.Path); err != nil {
			return nil, err
		}
	}
	s.dropHold(in.ID)
	return nil, nil
}

// prepare lets a file that is already on the printer wait for a choice of slots.
func (s *Server) prepare(ctx context.Context, in struct{ Path string }) (any, error) {
	file, err := printerPath(in.Path)
	if err != nil {
		return nil, err
	}
	if err := s.checkIdle(ctx); err != nil {
		return nil, err
	}
	if _, err := s.readCanvas(ctx); err != nil {
		return nil, err
	}
	filaments, known := s.recall(file)
	if !known {
		filaments = []filament{{Tool: 0}}
	}
	return map[string]string{"id": s.setHold(file, filaments, known, nil)}, nil
}

func (s *Server) control(ctx context.Context, in struct {
	Do    string
	Value float64
	Name  string
}) (any, error) {
	value := int(in.Value)
	between := func(low, high int) error {
		if value < low || value > high {
			return sdcp.Error("Choose a value from " + strconv.Itoa(low) + " to " + strconv.Itoa(high) + ".")
		}
		return nil
	}
	simple := map[string]int{"pause": sdcp.CmdPause, "resume": sdcp.CmdResume, "stop": sdcp.CmdStop}
	if cmd, ok := simple[in.Do]; ok {
		return nil, s.printer.Command(ctx, cmd, struct{}{})
	}
	switch in.Do {
	case "light":
		return nil, s.printer.SetLight(ctx, value != 0)
	case "nozzle":
		if err := between(0, maxNozzle); err != nil {
			return nil, err
		}
		return nil, s.printer.Command(ctx, sdcp.CmdSet, map[string]int{"TempTargetNozzle": value})
	case "bed":
		if err := between(0, maxBed); err != nil {
			return nil, err
		}
		return nil, s.printer.Command(ctx, sdcp.CmdSet, map[string]int{"TempTargetHotbed": value})
	case "fan":
		if err := between(0, 100); err != nil {
			return nil, err
		}
		return nil, s.printer.SetFan(ctx, in.Name, value)
	case "speed":
		if !slices.Contains(speeds, value) {
			return nil, sdcp.Error("The printer has no such speed.")
		}
		return nil, s.printer.Command(ctx, sdcp.CmdSet, map[string]int{"PrintSpeedPct": value})
	case "move", "home":
		if !slices.Contains([]string{"X", "Y", "Z", "XYZ"}, in.Name) || in.Do == "move" && len(in.Name) != 1 {
			return nil, sdcp.Error("The printer has no such axis.")
		}
		if in.Do == "move" && (in.Value == 0 || in.Value < -maxStep || in.Value > maxStep) {
			return nil, sdcp.Error("The step is too long.")
		}
		if err := s.checkIdle(ctx); err != nil {
			return nil, err
		}
		if in.Do == "home" {
			return nil, s.printer.Command(ctx, sdcp.CmdHome, map[string]string{"Axis": in.Name})
		}
		return nil, s.printer.Command(ctx, sdcp.CmdMove, map[string]any{"Axis": in.Name, "Step": in.Value})
	case "rename":
		name := strings.TrimSpace(in.Name)
		if name == "" || len(name) > 64 {
			return nil, sdcp.Error("Write a name of 1 to 64 characters.")
		}
		if err := s.printer.Command(ctx, sdcp.CmdRename, map[string]string{"Name": name}); err != nil {
			return nil, err
		}
		return nil, s.printer.Command(ctx, sdcp.CmdAttributes, struct{}{})
	case "seen": // the user has read the notice
		s.mu.Lock()
		s.notice = ""
		s.mu.Unlock()
		return nil, nil
	}
	return nil, sdcp.Error("The bridge does not know this action.")
}

// printerPath accepts only paths on the printer's own storage and its USB drive.
func printerPath(name string) (string, error) {
	clean := path.Clean("/" + name)
	if clean == "/local" || clean == "/usb" || strings.HasPrefix(clean, "/local/") || strings.HasPrefix(clean, "/usb/") {
		return clean, nil
	}
	return "", sdcp.Error("There is no such file on the printer.")
}

func (s *Server) deleteFile(ctx context.Context, name string) error {
	file, err := printerPath(name)
	if err != nil {
		return err
	}
	if path.Dir(file) == "/" {
		return sdcp.Error("Choose a file.")
	}
	if status, err := s.printer.Status(); err != nil {
		return err
	} else if status.Active() && path.Base(status.PrintInfo.Filename) == path.Base(file) {
		return sdcp.Error("This file is being printed.")
	}
	return s.printer.DeleteFile(ctx, file)
}

type fileView struct {
	Path   string `json:"path"`
	Name   string `json:"name"`
	Folder bool   `json:"folder"`
	Size   int64  `json:"size"`
	Time   int64  `json:"time"`
}

func (s *Server) pageFiles(w http.ResponseWriter, r *http.Request) {
	folder, err := printerPath(r.URL.Query().Get("folder"))
	if err != nil {
		pageAnswer(w, nil, err)
		return
	}
	files, err := s.printer.Files(r.Context(), folder)
	list := []fileView{}
	for _, f := range files {
		full := f.Name
		if !strings.HasPrefix(full, "/") {
			full = path.Join(folder, full)
		}
		list = append(list, fileView{Path: full, Name: path.Base(full), Folder: f.Type == 0, Size: max(f.UsedSize, f.FileSize), Time: f.CreateTime})
	}
	slices.SortStableFunc(list, func(a, b fileView) int {
		if a.Folder != b.Folder {
			if a.Folder {
				return -1
			}
			return 1
		}
		if a.Time != b.Time {
			return int(b.Time - a.Time)
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	pageAnswer(w, list, err)
}

func (s *Server) pageFile(w http.ResponseWriter, r *http.Request) {
	file, err := printerPath(r.URL.Query().Get("path"))
	if err != nil {
		pageAnswer(w, nil, err)
		return
	}
	d, err := s.printer.FileDetail(r.Context(), file)
	pageAnswer(w, map[string]any{"layers": d.Layers, "time": d.Time, "weight": d.Weight, "thumbnail": d.Thumbnail}, err)
}

type taskView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Thumbnail string `json:"thumbnail"`
	Begin     int64  `json:"begin"`
	End       int64  `json:"end"`
	Status    int    `json:"status"`
	Layers    int    `json:"layers"`
	Reason    string `json:"reason"`
	Timelapse int    `json:"timelapse"`
	Video     string `json:"video"`
}

func viewTasks(tasks []sdcp.Task) []taskView {
	views := []taskView{}
	for _, t := range tasks {
		views = append(views, taskView{t.ID, path.Base(t.Name), t.Thumbnail, t.Begin, t.End, t.Status, t.Layers, t.ReasonText(), t.TimelapseStatus, t.TimelapseURL})
	}
	return views
}

func (s *Server) pageHistory(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.printer.History(r.Context())
	pageAnswer(w, viewTasks(tasks), err)
}

func (s *Server) pageTask(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.printer.Tasks(r.Context(), r.URL.Query().Get("id"))
	pageAnswer(w, viewTasks(tasks), err)
}

func (s *Server) pageCamera(w http.ResponseWriter, r *http.Request) {
	after, _ := strconv.Atoi(r.URL.Query().Get("after"))
	frame, number, err := s.camera.next(r.Context(), s.ctx, after)
	if err != nil {
		pageAnswer(w, nil, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Frame-Number", strconv.Itoa(number))
	w.Write(frame)
}

func (s *Server) pageThumbnail(w http.ResponseWriter, r *http.Request) {
	var data []byte
	if id := r.URL.Query().Get("hold"); id != "" {
		h, err := s.holdWithID(id)
		if err != nil {
			pageAnswer(w, nil, err)
			return
		}
		data = h.Thumbnail
	} else {
		resp, err := s.printer.Get(r.Context(), r.URL.Query().Get("from"))
		if err != nil {
			pageAnswer(w, nil, err)
			return
		}
		defer resp.Body.Close()
		if data, err = io.ReadAll(io.LimitReader(resp.Body, 4<<20)); err != nil {
			pageAnswer(w, nil, err)
			return
		}
	}
	kind := http.DetectContentType(data)
	if !slices.Contains([]string{"image/png", "image/jpeg", "image/bmp", "image/webp"}, kind) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Write(data)
}

// pageDownload passes a G-code file or a time-lapse on to the browser.
func (s *Server) pageDownload(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("video")
	var resp *http.Response
	var err error
	if name != "" {
		resp, err = s.printer.Get(r.Context(), name)
	} else {
		if name, err = printerPath(r.URL.Query().Get("path")); err != nil {
			pageAnswer(w, nil, err)
			return
		}
		escaped := (&url.URL{Path: name}).EscapedPath()
		// Two sources, two addresses; see docs/m0-mapping.md, section 3.1.
		if resp, err = s.printer.Get(r.Context(), "/downloadFile"+escaped); err != nil {
			resp, err = s.printer.Get(r.Context(), ":"+strconv.Itoa(s.printer.Port)+escaped)
		}
	}
	if err != nil {
		pageAnswer(w, nil, err)
		return
	}
	defer resp.Body.Close()
	if u, err := url.Parse(name); err == nil {
		name = u.Path
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(name)}))
	if resp.ContentLength > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	}
	io.Copy(w, resp.Body)
}
