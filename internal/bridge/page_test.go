package bridge

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Stephan2620/centauri-bambu/internal/fakeprinter"
	"github.com/Stephan2620/centauri-bambu/internal/sdcp"
)

func send(t *testing.T, url string, body any) (int, string) {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(url, "application/json", bytes.NewReader(data))
	return answer(t, resp, err)
}

func mustSend(t *testing.T, url string, body any) string {
	t.Helper()
	code, text := send(t, url, body)
	if code != 200 {
		t.Fatalf("%s %v: %d %s", url, body, code, text)
	}
	return text
}

func pageOf(t *testing.T, url string) stateView {
	t.Helper()
	code, body := get(t, url+"/page/state")
	var v stateView
	if err := json.Unmarshal([]byte(body), &v); code != 200 || err != nil {
		t.Fatalf("%d %s", code, body)
	}
	return v
}

// The fake CANVAS holds green PLA (A1), black PETG (A2) and red PLA (A3); A4 is empty.
func a(tray int, tool int) choice {
	return []choice{
		{Tray: 0, Type: "PLA", Colour: "#00FF00"}, {Tray: 1, Type: "PETG", Colour: "#000000"},
		{Tray: 2, Type: "PLA", Colour: "#FF0000"}, {Tray: 3},
	}[tray-1].with(tool)
}

func (c choice) with(tool int) choice { c.Tool = tool; return c }

const twoColours = "; filament: 1,2\n; filament_colour = #FE0000;#00F000\n; filament_type = PLA;PLA\n; printer_model = Elegoo Centauri Carbon\nT0\nT1\n"

func holdTwo(t *testing.T) (string, *fakeprinter.Printer, *Server, *holdView) {
	t.Helper()
	url, p, s := startServer(t, nil)
	p.SetCanvas(true)
	if code, body := post(t, url, "two.gcode", twoColours, true); code != 201 {
		t.Fatalf("%d %s", code, body)
	}
	if len(p.Started()) != 0 {
		t.Fatal("started without asking")
	}
	h := pageOf(t, url).Hold
	if h == nil {
		t.Fatal("nothing waits")
	}
	return url, p, s, h
}

func TestPrintWaitsForSlots(t *testing.T) {
	t.Parallel()
	url, p, _, h := holdTwo(t)
	if len(h.Filaments) != 2 || h.Filaments[0].Suggested != "A3" || h.Filaments[1].Suggested != "A1" || !reflect.DeepEqual(h.Filaments[0].Fits, []string{"A1", "A3"}) {
		t.Fatalf("suggestion %+v", h.Filaments)
	}
	if again := pageOf(t, url).Hold; again == nil || again.ID != h.ID {
		t.Fatal("the print is gone after a reload")
	}
	mustSend(t, url+"/page/hold/start", map[string]any{"id": h.ID, "leveling": true, "smooth": true, "slots": []choice{a(3, 0), a(1, 1)}})
	want := `{"Filename":"two.gcode","StartLayer":0,"Calibration_switch":1,"PrintPlatformType":1,"Tlp_Switch":0,"slot_map":[{"t":0,"canvas_id":0,"tray_id":2},{"t":1,"canvas_id":0,"tray_id":0}]}`
	if got := p.Started(); len(got) != 1 || string(got[0]) != want {
		t.Fatalf("started %s", got)
	}
	if pageOf(t, url).Hold != nil {
		t.Fatal("still waiting after the start")
	}
	if code, body := send(t, url+"/page/hold/start", map[string]any{"id": h.ID, "slots": []choice{a(3, 0), a(1, 1)}}); code != 409 || !strings.Contains(body, "no longer waiting") {
		t.Fatalf("second start: %d %s", code, body)
	}
	if len(p.Started()) != 1 {
		t.Fatal("started twice")
	}
}

func TestOneFilamentAlsoWaits(t *testing.T) {
	t.Parallel()
	url, p := start(t, nil)
	p.SetCanvas(true)
	if code, body := post(t, url, "cube.gcode", cube, true); code != 201 {
		t.Fatalf("%d %s", code, body)
	}
	h := pageOf(t, url).Hold
	if h == nil || len(p.Started()) != 0 || h.Filaments[0].Suggested != "A3" {
		t.Fatalf("%+v", h)
	}
}

func TestWrongChoices(t *testing.T) {
	t.Parallel()
	url, p, _, h := holdTwo(t)
	changed := a(3, 0)
	changed.Colour = "#0000FF"
	for _, c := range []struct {
		slots []choice
		want  string
	}{
		{nil, "slot for every filament"},
		{[]choice{a(3, 0)}, "slot for every filament"},
		{[]choice{a(3, 0), a(2, 1)}, "has PETG, but the file needs PLA"},
		{[]choice{a(3, 0), a(4, 1)}, "Slot A4 is empty"},
		{[]choice{changed, a(1, 1)}, "in slot A3 was changed"},
		{[]choice{a(3, 0), a(1, 0)}, "does not fit the file"},
		{[]choice{a(3, 0), a(1, 7)}, "does not fit the file"},
	} {
		if code, body := send(t, url+"/page/hold/start", map[string]any{"id": h.ID, "slots": c.slots}); code != 409 || !strings.Contains(body, c.want) {
			t.Errorf("%+v: %d %s", c.slots, code, body)
		}
	}
	p.SetStatus("printing")
	if _, body := send(t, url+"/page/hold/start", map[string]any{"id": h.ID, "slots": []choice{a(3, 0), a(1, 1)}}); !strings.Contains(body, "busy") {
		t.Errorf("busy printer: %s", body)
	}
	if len(p.Started()) != 0 || pageOf(t, url).Hold == nil {
		t.Error("started, or the print is gone")
	}
}

func TestCancelHold(t *testing.T) {
	t.Parallel()
	for _, remove := range []bool{false, true} {
		url, p, _, h := holdTwo(t)
		mustSend(t, url+"/page/hold/cancel", map[string]any{"id": h.ID, "delete": remove})
		if pageOf(t, url).Hold != nil || len(p.Started()) != 0 {
			t.Error("still waiting, or started")
		}
		if deleted := p.File("two.gcode") == nil; deleted != remove {
			t.Errorf("deleted is %v, want %v", deleted, remove)
		}
	}
}

func TestHoldTimesOut(t *testing.T) {
	t.Parallel()
	url, p, s, h := holdTwo(t)
	s.mu.Lock()
	s.hold.Expires = time.Now().Add(-time.Second)
	s.mu.Unlock()
	v := pageOf(t, url)
	if v.Hold != nil || !strings.Contains(v.Notice, "two.gcode was not started within an hour") {
		t.Fatalf("%+v", v)
	}
	if code, _ := send(t, url+"/page/hold/start", map[string]any{"id": h.ID, "slots": []choice{a(3, 0), a(1, 1)}}); code != 409 || p.File("two.gcode") == nil {
		t.Fatal("started, or the file is gone")
	}
	mustSend(t, url+"/page/control", map[string]any{"do": "seen"})
	if v := pageOf(t, url); v.Notice != "" {
		t.Fatal(v.Notice)
	}
}

func TestReprint(t *testing.T) {
	t.Parallel()
	url, p := start(t, nil)
	p.SetCanvas(true)
	post(t, url, "two.gcode", twoColours, false)
	p.AddFile("/usb/other.gcode", []byte("G28\n"), nil)

	mustSend(t, url+"/page/prepare", map[string]any{"path": "/local/two.gcode"})
	if h := pageOf(t, url).Hold; h == nil || !h.Known || len(h.Filaments) != 2 {
		t.Fatalf("the bridge forgot the filaments: %+v", h)
	}
	mustSend(t, url+"/page/prepare", map[string]any{"path": "/usb/other.gcode"})
	h := pageOf(t, url).Hold
	if h == nil || h.Known {
		t.Fatalf("%+v", h)
	}
	if code, body := send(t, url+"/page/prepare", map[string]any{"path": "/etc/passwd"}); code != 409 {
		t.Fatalf("%d %s", code, body)
	}
	mustSend(t, url+"/page/hold/cancel", map[string]any{"id": h.ID})
}

func TestReprintWithoutCanvas(t *testing.T) {
	t.Parallel()
	url, p := start(t, nil)
	post(t, url, "cube.gcode", cube, false)
	mustSend(t, url+"/page/prepare", map[string]any{"path": "/local/cube.gcode"})
	mustSend(t, url+"/page/hold/start", map[string]any{"id": pageOf(t, url).Hold.ID, "timelapse": true})
	if got := p.Started(); len(got) != 1 || !strings.Contains(string(got[0]), `"Tlp_Switch":1,"slot_map":[]`) {
		t.Fatalf("%s", got)
	}
}

func TestSuggest(t *testing.T) {
	t.Parallel()
	var canvas sdcp.Canvas
	json.Unmarshal([]byte(`{"canvas_list":[{"canvas_id":0,"connected":1,"tray_list":[
		{"tray_id":0,"filament_type":"PLA","filament_color":"#FFFFFF"},{"tray_id":1,"filament_type":"PLA-CF","filament_color":"#101010"},
		{"tray_id":2,"filament_type":"PLA","filament_color":"#C00000"},{"tray_id":3,"filament_type":"PETG","filament_color":"#000000"}]}]}`), &canvas)
	for _, c := range []struct {
		name      string
		filaments []filament
		want      map[int]int // tool -> tray
	}{
		{"nearest colour", []filament{{Tool: 0, Type: "PLA", Colour: "#FF0000"}, {Tool: 2, Type: "PLA", Colour: "#EEEEEE"}}, map[int]int{0: 2, 2: 0}},
		{"never the same slot twice", []filament{{Tool: 0, Type: "PETG", Colour: "#000000"}, {Tool: 1, Type: "PETG", Colour: "#000000"}}, map[int]int{0: 3}},
		{"exact material before colour", []filament{{Tool: 0, Type: "PLA", Colour: "#101010"}}, map[int]int{0: 2}},
		{"no such material", []filament{{Tool: 0, Type: "ABS", Colour: "#000000"}}, map[int]int{}},
		{"unknown filament", []filament{{Tool: 0}}, map[int]int{}},
	} {
		got := map[int]int{}
		for tool, slot := range suggest(c.filaments, &canvas) {
			got[tool] = slot.TrayID
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestControls(t *testing.T) {
	t.Parallel()
	url, p := start(t, nil)
	pageOf(t, url)
	c := url + "/page/control"
	mustSend(t, url+"/page/prepare", map[string]any{"path": "/local/x.gcode"}) // waits for the connection

	if code, body := send(t, c, map[string]any{"do": "move", "name": "X", "value": 10}); code != 409 || !strings.Contains(body, "Home the printer") {
		t.Fatalf("%d %s", code, body)
	}
	for _, x := range []struct {
		do      map[string]any
		cmd     int
		command string
	}{
		{map[string]any{"do": "home", "name": "XYZ"}, 402, `{"Axis":"XYZ"}`},
		{map[string]any{"do": "move", "name": "Z", "value": -0.1}, 401, `{"Axis":"Z","Step":-0.1}`},
		{map[string]any{"do": "light", "value": 0}, 403, `{"LightStatus":{"SecondLight":0,"RgbLight":[0,0,0]}}`},
		{map[string]any{"do": "nozzle", "value": 210}, 403, `{"TempTargetNozzle":210}`},
		{map[string]any{"do": "bed", "value": 60}, 403, `{"TempTargetHotbed":60}`},
		{map[string]any{"do": "fan", "name": "model", "value": 40}, 403, `{"TargetFanSpeed":{"ModelFan":40,"AuxiliaryFan":0,"BoxFan":0}}`},
		{map[string]any{"do": "speed", "value": 130}, 403, `{"PrintSpeedPct":130}`},
		{map[string]any{"do": "rename", "name": " My printer "}, 192, `{"Name":"My printer"}`},
	} {
		mustSend(t, c, x.do)
		if got := p.Commands(x.cmd); got[len(got)-1] != x.command {
			t.Errorf("%v sent %s", x.do, got[len(got)-1])
		}
	}
	before := len(p.Commands(401)) + len(p.Commands(402)) + len(p.Commands(403))
	for _, bad := range []map[string]any{
		{"do": "nozzle", "value": 321}, {"do": "bed", "value": 111}, {"do": "bed", "value": -1}, {"do": "fan", "name": "model", "value": 101},
		{"do": "fan", "name": "x", "value": 1}, {"do": "speed", "value": 300}, {"do": "move", "name": "X", "value": 500},
		{"do": "move", "name": "XYZ", "value": 1}, {"do": "home", "name": "E"}, {"do": "rename", "name": " "}, {"do": "explode"},
	} {
		if code, body := send(t, c, bad); code != 409 {
			t.Errorf("%v: %d %s", bad, code, body)
		}
	}
	p.SetStatus("printing")
	if code, _ := send(t, c, map[string]any{"do": "home", "name": "XYZ"}); code != 409 {
		t.Error("homed while printing")
	}
	if after := len(p.Commands(401)) + len(p.Commands(402)) + len(p.Commands(403)); after != before {
		t.Error("a refused action reached the printer")
	}
	mustSend(t, c, map[string]any{"do": "pause"})
	if v := pageOf(t, url); !v.Paused {
		t.Errorf("%+v", v)
	}
	mustSend(t, c, map[string]any{"do": "resume"})
	mustSend(t, c, map[string]any{"do": "stop"})
	if v := pageOf(t, url); v.Active {
		t.Errorf("%+v", v)
	}
}

func TestFilesAndHistory(t *testing.T) {
	t.Parallel()
	url, p := start(t, nil)
	post(t, url, "cube ø.gcode", cube, false)
	p.AddFile("/usb/part.gcode", []byte("G28\n"), map[string]any{"TotalLayers": 12, "EstTime": 60})
	p.AddTask(map[string]any{"TaskId": "new", "TaskName": "new.gcode", "BeginTime": 1800000000, "TaskStatus": 2, "ErrorStatusReason": 3})

	if _, body := get(t, url+"/page/files?folder=/local"); !strings.Contains(body, `"path":"/local/cube ø.gcode"`) || strings.Contains(body, "part") {
		t.Error(body)
	}
	if _, body := get(t, url+"/page/files?folder=/usb"); !strings.Contains(body, "/usb/part.gcode") {
		t.Error(body)
	}
	if code, _ := get(t, url+"/page/files?folder=/local/../etc"); code != 409 {
		t.Error("another folder can be read")
	}
	if _, body := get(t, url+"/page/file?path=/usb/part.gcode"); !strings.Contains(body, `"layers":12`) {
		t.Error(body)
	}
	if code, body := get(t, url+"/page/download?path=/local/cube%20%C3%B8.gcode"); code != 200 || !strings.HasPrefix(body, "; filament: 1") {
		t.Errorf("%d %s", code, body)
	}
	_, body := get(t, url+"/page/history")
	var tasks []taskView
	json.Unmarshal([]byte(body), &tasks)
	if len(tasks) != 2 || tasks[0].ID != "new" || tasks[0].Reason != "Filament ran out" {
		t.Fatalf("%+v", tasks)
	}
	if code, body := get(t, url+"/page/thumbnail?from="+tasks[0].Thumbnail); code != 200 || !strings.HasPrefix(body, "\x89PNG") {
		t.Errorf("thumbnail: %d", code)
	}
	mustSend(t, url+"/page/timelapse", map[string]any{"url": "/video.mp4"})
	mustSend(t, url+"/page/history/delete", map[string]any{"id": "new"})
	if _, body := get(t, url+"/page/history"); strings.Contains(body, "new.gcode") {
		t.Error(body)
	}
	if code, _ := send(t, url+"/page/files/delete", map[string]any{"path": "/local"}); code != 409 {
		t.Error("the whole storage can be deleted")
	}
	mustSend(t, url+"/page/files/delete", map[string]any{"path": "/local/cube ø.gcode"})
	if p.File("cube ø.gcode") != nil {
		t.Error("the file is still there")
	}
}

// The address in the printer's answer must never lead the bridge to another computer.
func TestOnlyReadsFromThePrinter(t *testing.T) {
	t.Parallel()
	url, _ := start(t, nil)
	if code, _ := get(t, url+"/page/thumbnail?from=http://example.invalid/thumb.png"); code != 200 {
		t.Errorf("the host was not replaced: %d", code)
	}
}

// Many viewers and buttons, but one control connection and one camera stream.
func TestOneConnectionAndOneCamera(t *testing.T) {
	t.Parallel()
	url, p := start(t, nil)
	p.SetCanvas(true)
	var wg sync.WaitGroup
	for range 4 { // more would only wait for each other in the browser too
		wg.Go(func() {
			after := "0"
			for range 5 {
				resp, err := http.Get(url + "/page/camera?after=" + after)
				if err != nil {
					t.Error(err)
					return
				}
				after = resp.Header.Get("X-Frame-Number")
				data, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if resp.StatusCode != 200 || !bytes.HasPrefix(data, []byte{0xff, 0xd8}) || !bytes.HasSuffix(data, []byte{0xff, 0xd9}) {
					t.Errorf("no picture: %d %.80s", resp.StatusCode, data)
				}
				pageOf(t, url)
				get(t, url+"/page/history")
				mustSend(t, url+"/page/control", map[string]any{"do": "light", "value": 1})
			}
		})
	}
	wg.Wait()
	if _, most, on := p.Cameras(); most != 1 || !on {
		t.Errorf("%d camera streams, on: %v", most, on)
	}
	if n := p.MaxConnections(); n != 1 {
		t.Errorf("%d control connections", n)
	}
	deadline := time.Now().Add(cameraIdle + 5*time.Second)
	for {
		now, _, on := p.Cameras()
		if now == 0 && !on {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the camera is still on although nobody watches")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestCameraInUse(t *testing.T) {
	t.Parallel()
	url, p := start(t, nil)
	p.SetFaults(fakeprinter.Faults{NoCamera: true})
	if code, body := get(t, url+"/page/camera"); code != 409 || !strings.Contains(body, "already in use") {
		t.Errorf("%d %s", code, body)
	}
}

func TestPageIsProtected(t *testing.T) {
	t.Parallel()
	url, _ := start(t, nil)
	resp, err := http.Post(url+"/page/control", "text/plain", strings.NewReader(`{"do":"stop"}`))
	if code, _ := answer(t, resp, err); code != 415 {
		t.Errorf("a form from another site gets %d", code)
	}
	resp, err = http.Get(url + "/")
	if code, body := answer(t, resp, err); code != 200 || !strings.Contains(body, "app.js") || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "default-src 'self'") {
		t.Errorf("%d %s", code, body)
	}
	_, script := get(t, url+"/app.js")
	for _, bad := range []string{"window.confirm", "window.alert", "= confirm(", " alert(", "innerHTML"} {
		if strings.Contains(script, bad) {
			t.Errorf("app.js uses %s", bad)
		}
	}
}
