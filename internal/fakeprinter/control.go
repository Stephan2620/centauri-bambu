package fakeprinter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"
)

// control handles the commands of the control page. Called with the lock held.
func (p *Printer) control(cmd int, raw json.RawMessage) (name string, body any, after []byte) {
	var in struct {
		Url, Name, Axis string
		FileList, Id    []string
		Enable          int
		Step            float64
	}
	json.Unmarshal(raw, &in)
	ok := map[string]any{"Ack": 0}
	printing := p.status == "printing" || p.status == "paused"
	switch cmd {
	case 129:
		p.status = "paused"
		return "129-pause", nil, p.statusMessage()
	case 130:
		p.status = "stopped"
		return "130-stop", nil, p.statusMessage()
	case 131:
		p.status = "printing"
		return "131-resume", nil, p.statusMessage()
	case 192:
		p.name = in.Name
		return "192-rename-printer", nil, nil
	case 258:
		return "258-files", map[string]any{"Ack": 0, "FileList": p.list(in.Url)}, nil
	case 259:
		for _, f := range in.FileList {
			delete(p.files, strings.TrimPrefix(f, "/local/"))
		}
		return "259-delete-files", nil, nil
	case 260:
		if info := p.details[in.Url]; info != nil {
			return "259-delete-files", map[string]any{"Ack": 0, "FileInfo": info}, nil
		}
		return "259-delete-files", map[string]any{"Ack": 1}, nil
	case 320:
		ids := []any{}
		for _, t := range p.history {
			ids = append(ids, t["TaskId"])
		}
		return "320-history", map[string]any{"Ack": 0, "HistoryData": ids}, nil
	case 321:
		tasks := []any{}
		for _, t := range p.history {
			if slices.Contains(in.Id, t["TaskId"].(string)) {
				tasks = append(tasks, t)
			}
		}
		return "321-task-detail", map[string]any{"Ack": 0, "HistoryDetailList": tasks}, nil
	case 322:
		p.history = slices.DeleteFunc(p.history, func(t map[string]any) bool { return slices.Contains(in.Id, t["TaskId"].(string)) })
		return "322-delete-history", nil, nil
	case 323:
		return "322-delete-history", ok, nil
	case 386:
		if in.Enable == 0 {
			p.video = false
			return "386-video-off", nil, nil
		}
		if p.faults.NoCamera {
			return "386-video-too-many", nil, nil
		}
		p.video = true
		return "386-video-on", map[string]any{"Ack": 0, "VideoUrl": strings.TrimPrefix(p.Address("/video"), "http://")}, nil
	case 401:
		if !p.homed {
			return "401-move-not-homed", nil, nil
		}
		return "401-move", nil, nil
	case 402:
		p.homed = !printing
		return "402-home", nil, nil
	case 403:
		var change map[string]any
		json.Unmarshal(raw, &change)
		for key, value := range change {
			if key == "TargetFanSpeed" {
				key = "CurrentFanSpeed"
			}
			p.changes[key] = value
		}
		return "403-light", nil, p.statusMessage()
	}
	return "", nil, nil
}

func (p *Printer) list(folder string) []any {
	files := []any{}
	names := []string{}
	for name := range p.files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		full := name
		if !strings.HasPrefix(full, "/") {
			full = "/local/" + name
		}
		if path.Dir(full) == path.Clean(folder) {
			files = append(files, map[string]any{"name": full, "type": 1, "usedSize": len(p.files[name]), "totalSize": 8 << 30, "storageType": 0})
		}
	}
	return files
}

// AddFile puts a file on the printer; details may be nil. A path that does not start with
// /usb is in the printer's own storage.
func (p *Printer) AddFile(name string, data []byte, details map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.files[name] = data
	if details != nil {
		details["Thumbnail"] = p.Address("/thumb.png")
		full := name
		if !strings.HasPrefix(full, "/") {
			full = "/local/" + name
		}
		p.details[full] = details
	}
}

// AddTask puts a print in the history.
func (p *Printer) AddTask(task map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	task["Thumbnail"] = p.Address("/thumb.png")
	p.history = append(p.history, task)
}

// Commands returns every command with this number.
func (p *Printer) Commands(cmd int) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var bodies []string
	for _, c := range p.commands {
		if c.Cmd == cmd {
			bodies = append(bodies, c.Body)
		}
	}
	return bodies
}

// Cameras returns the number of streams now, the highest number at the same time and
// whether the camera is on.
func (p *Printer) Cameras() (now, most int, on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cameras, p.maxCams, p.video
}

// Address is the address of something on the printer's web server.
func (p *Printer) Address(name string) string {
	return fmt.Sprintf("http://127.0.0.1:%d%s", p.Port, name)
}

func (p *Printer) webRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /thumb.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(thumbnail())
	})
	mux.HandleFunc("GET /downloadFile/local/{name}", func(w http.ResponseWriter, r *http.Request) {
		data := p.File(r.PathValue("name"))
		if data == nil {
			http.NotFound(w, r)
			return
		}
		w.Write(data)
	})
	mux.HandleFunc("GET /video", p.stream)
}

func (p *Printer) stream(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	on := p.video
	if on {
		p.cameras++
		p.maxCams = max(p.maxCams, p.cameras)
	}
	p.mu.Unlock()
	if !on {
		http.Error(w, "camera is off", http.StatusServiceUnavailable)
		return
	}
	defer func() { p.mu.Lock(); p.cameras--; p.mu.Unlock() }()
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=frame")
	for i := 0; ; i++ {
		frame := chamber(i)
		if _, err := fmt.Fprintf(w, "--frame\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n%s\r\n", len(frame), frame); err != nil {
			return
		}
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func box(img draw.Image, x0, y0, x1, y1 int, c color.RGBA) {
	draw.Draw(img, image.Rect(x0, y0, x1, y1), image.NewUniform(c), image.Point{}, draw.Src)
}

// chamber draws a made-up view into the printer; the head moves from picture to picture.
func chamber(i int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 640, 360))
	for y := range 360 {
		v := uint8(28 + y/12)
		box(img, 0, y, 640, y+1, color.RGBA{v, v, v + 3, 255})
	}
	x := 250 + (i*7)%140
	if (i*7)/140%2 == 1 {
		x = 390 - (i*7)%140
	}
	box(img, 90, 292, 550, 304, color.RGBA{70, 72, 78, 255})
	for l := range 20 {
		c := color.RGBA{0, 150, 70, 255}
		if l > 8 && l < 13 {
			c = color.RGBA{225, 225, 225, 255}
		}
		box(img, 250, 286-l*6, 400, 292-l*6, c)
	}
	box(img, 0, 96, 640, 104, color.RGBA{95, 98, 105, 255})
	box(img, x-32, 76, x+32, 146, color.RGBA{20, 20, 22, 255})
	box(img, x-5, 146, x+5, 168, color.RGBA{180, 150, 90, 255})
	var buf bytes.Buffer
	jpeg.Encode(&buf, img, nil)
	return buf.Bytes()
}

func thumbnail() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 144, 144))
	for l := range 16 {
		c := color.RGBA{0, 150, 70, 255}
		if l > 6 && l < 11 {
			c = color.RGBA{225, 225, 225, 255}
		}
		box(img, 34, 112-l*5, 110, 117-l*5, c)
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}
