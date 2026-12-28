package bridge

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Stephan2620/centauri-bambu/internal/fakeprinter"
)

const cube = "; filament: 1\n; filament_colour = #FF0000\n; filament_type = PLA\n; printer_model = Elegoo Centauri Carbon\nT0\nM639 AAA=\nM73 E3\nM73 P1 R9\nG1 X1\n"

func start(t *testing.T, change func(*Config)) (string, *fakeprinter.Printer) {
	t.Helper()
	p, err := fakeprinter.Start(os.DirFS("../../testdata"), 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	config := DefaultConfig()
	config.Printer, config.PrinterPort, config.UploadPorts = "127.0.0.1", p.Port, []int{p.Port}
	if change != nil {
		change(&config)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := New(config, "test", slog.New(slog.NewTextHandler(io.Discard, nil)))
	go server.serve(t.Context(), l)
	return "http://" + l.Addr().String(), p
}

// post sends a file the way Bambu Studio does.
func post(t *testing.T, url, name, gcode string, print bool) (int, string) {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	form.WriteField("print", map[bool]string{true: "true", false: "false"}[print])
	form.WriteField("path", "")
	part, _ := form.CreateFormFile("file", name)
	io.WriteString(part, gcode)
	form.Close()
	resp, err := http.Post(url+"/api/files/local", form.FormDataContentType(), &body)
	return answer(t, resp, err)
}

func answer(t *testing.T, resp *http.Response, err error) (int, string) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(data)
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	return answer(t, resp, err)
}

func TestUploadAndPrint(t *testing.T) {
	t.Parallel()
	url, p := start(t, nil)
	if code, body := get(t, url+"/api/version"); code != 200 || !strings.Contains(body, `"text":"OctoPrint`) {
		t.Fatalf("version: %d %s", code, body)
	}
	if code, body := post(t, url, "cube.gcode", cube, true); code != 201 {
		t.Fatalf("print: %d %s", code, body)
	}
	want := strings.NewReplacer("M639 AAA=\n", "", "M73 E3\n", "").Replace(cube)
	if got := string(p.File("cube.gcode")); got != want {
		t.Fatalf("file on the printer:\n%s", got)
	}
	if got := p.Started(); len(got) != 1 || !strings.Contains(string(got[0]), `"slot_map":[]`) {
		t.Fatalf("started: %s", got)
	}
	if _, body := get(t, url+"/"); !strings.Contains(body, "Printer: printing") || !strings.Contains(body, "cube.gcode") {
		t.Fatalf("status page:\n%s", body)
	}
	if code, body := post(t, url, "next.gcode", cube, true); code != 409 || !strings.Contains(body, "The printer is busy (printing)") {
		t.Fatalf("second print: %d %s", code, body)
	}
	if p.File("next.gcode") != nil || p.MaxConnections() != 1 {
		t.Fatalf("file sent to a busy printer, or %d connections", p.MaxConnections())
	}
}

func TestUploadOnlyDoesNotStart(t *testing.T) {
	t.Parallel()
	url, p := start(t, nil)
	two := strings.Replace(cube, "T0\n", "T0\nT1\n", 1)
	if code, body := post(t, url, "two.gcode", two, false); code != 201 {
		t.Fatalf("%d %s", code, body)
	}
	if p.File("two.gcode") == nil || len(p.Started()) != 0 {
		t.Fatal("not uploaded, or started")
	}
}

func TestRefusedFiles(t *testing.T) {
	t.Parallel()
	url, p := start(t, nil)
	excerpt, err := os.ReadFile("../../testdata/gcode/bambu-two-colour-excerpt.gcode")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, gcode, want string }{
		{"two.gcode", string(excerpt), "several filaments is not supported yet"},
		{"header.gcode", strings.Replace(cube, "filament: 1", "filament: 1,2", 1), "several filaments is not supported yet"},
		{"x1.gcode", strings.Replace(cube, "Elegoo Centauri Carbon", "Bambu Lab X1", 1), "not made for the Elegoo Centauri Carbon"},
		{"cube.3mf", cube, "only takes .gcode"},
		{".gcode", cube, "only takes .gcode"},
	} {
		if code, body := post(t, url, c.name, c.gcode, true); code/100 != 4 || !strings.Contains(body, c.want) {
			t.Errorf("%s: %d %s", c.name, code, body)
		}
		if p.File(c.name) != nil {
			t.Errorf("%s was sent", c.name)
		}
	}
	if len(p.Started()) != 0 {
		t.Error("something was started")
	}
}

func TestPrinterProblems(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		faults fakeprinter.Faults
		off    bool
		want   string
	}{
		{"offline", fakeprinter.Faults{}, true, "does not answer at"},
		{"connection limit", fakeprinter.Faults{RefuseConnections: true}, false, "only accepts a few connections"},
		{"damaged upload", fakeprinter.Faults{CorruptUploads: true}, false, "MD5 check failed"},
		{"strange answer", fakeprinter.Faults{Garbage: map[int]bool{128: true}}, false, "does not understand"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			url, p := start(t, nil)
			p.SetFaults(c.faults)
			p.Disconnect()
			if c.off {
				p.Close()
			}
			// The bridge may need a moment to see that the old connection is gone.
			code, body := post(t, url, "cube.gcode", cube, true)
			for range 20 {
				if strings.Contains(body, c.want) {
					break
				}
				code, body = post(t, url, "cube.gcode", cube, true)
			}
			if code != 409 || !strings.Contains(body, c.want) || strings.Count(body, "\n") != 1 {
				t.Fatalf("%d %s", code, body)
			}
			if c.faults.Garbage == nil && len(p.Started()) != 0 {
				t.Fatal("started")
			}
		})
	}
}

func TestNoPrinterAddress(t *testing.T) {
	t.Parallel()
	url, _ := start(t, func(c *Config) { c.Printer = "" })
	for _, path := range []string{"/api/version", "/"} {
		if _, body := get(t, url+path); !strings.Contains(body, "No printer address is set") {
			t.Errorf("%s: %s", path, body)
		}
	}
	if code, body := post(t, url, "cube.gcode", cube, true); code != 503 {
		t.Errorf("%d %s", code, body)
	}
}

// The fake CANVAS holds green PLA, black PETG and red PLA; the fourth slot is empty.
func TestCanvasSlot(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ kind, colour, slot, err string }{
		{"PLA", "#FF0000", `[{"t":0,"canvas_id":0,"tray_id":2}]`, ""},
		{"PETG", "#FFFFFF", `[{"t":0,"canvas_id":0,"tray_id":1}]`, ""}, // the only PETG
		{"PLA", "#FFFFFF", "", "Several CANVAS slots have PLA"},
		{"ABS", "#FF0000", "", "There is no ABS in CANVAS"},
	} {
		t.Run(c.kind+c.colour, func(t *testing.T) {
			t.Parallel()
			url, p := start(t, nil)
			p.SetCanvas(true)
			gcode := strings.NewReplacer("#FF0000", c.colour, "= PLA", "= "+c.kind).Replace(cube)
			code, body := post(t, url, "cube.gcode", gcode, true)
			if c.err != "" {
				if code != 409 || !strings.Contains(body, c.err) || p.File("cube.gcode") != nil {
					t.Fatalf("%d %s", code, body)
				}
				return
			}
			started := p.Started()
			if code != 201 || len(started) != 1 {
				t.Fatalf("%d %s", code, body)
			}
			var job struct {
				Slots json.RawMessage `json:"slot_map"`
			}
			json.Unmarshal(started[0], &job)
			if string(job.Slots) != c.slot {
				t.Fatalf("slots %s, want %s", job.Slots, c.slot)
			}
		})
	}
}

func TestOnlyLocalProgramsGetIn(t *testing.T) {
	t.Parallel()
	url, _ := start(t, nil)
	for _, c := range []struct {
		name, value string
		code        int
	}{
		{"Host", "evil.example:17300", 403},
		{"Origin", "https://evil.example", 403},
		{"Origin", "null", 403},
		{"Origin", url, 200},
		{"Sec-Fetch-Site", "cross-site", 403},
		{"Sec-Fetch-Site", "none", 200},
	} {
		req, _ := http.NewRequest("GET", url+"/", nil)
		req.Header.Set(c.name, c.value)
		if c.name == "Host" {
			req.Host = c.value
		}
		resp, err := http.DefaultClient.Do(req)
		if code, _ := answer(t, resp, err); code != c.code {
			t.Errorf("%s %s: %d, want %d", c.name, c.value, code, c.code)
		}
	}
}

func TestFileName(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		`../../etc/x.gcode`: "x.gcode",
		`C:\Temp\blå.gcode`: "blå.gcode",
		`a:b?.gcode`:        "a_b_.gcode",
		`Plate 1 (2).GCODE`: "Plate 1 (2).GCODE",
	} {
		// Bambu Studio's HTTP library only escapes quotes, not backslashes.
		got, err := fileName(`form-data; name="file"; filename="` + strings.ReplaceAll(in, `\`, `\\`) + `"`)
		if err != nil || got != want {
			t.Errorf("%s: %q %v", in, got, err)
		}
	}
}

func TestConfig(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "dir", "config.json")
	c, err := LoadConfig(file)
	if err != nil || !reflect.DeepEqual(c, DefaultConfig()) {
		t.Fatalf("%+v %v", c, err)
	}
	c.Printer = "192.0.2.10"
	if err := c.Save(file); err != nil {
		t.Fatal(err)
	}
	if again, err := LoadConfig(file); err != nil || !reflect.DeepEqual(again, c) {
		t.Fatalf("%+v %v", again, err)
	}
	for _, bad := range []string{
		`{"printer": "http://192.0.2.10"}`, `{"printer": "192.0.2.10:3030"}`, `{"port": 0}`,
		`{"plate": "glass"}`, `{"prnter": "192.0.2.10"}`, `{`,
	} {
		os.WriteFile(file, []byte(bad), 0o600)
		if _, err := LoadConfig(file); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	os.WriteFile(file, []byte("\ufeff{\"printer\": \"printer.local\"}"), 0o600)
	if c, err := LoadConfig(file); err != nil || c.Printer != "printer.local" || c.Port != 17300 {
		t.Errorf("%+v %v", c, err)
	}
}

func TestFirmwareWarning(t *testing.T) {
	t.Parallel()
	for version, warn := range map[string]bool{"V1.4.49": false, "1.4.49": false, "": false, "V1.5.0": true} {
		if got := firmwareWarning(version) != ""; got != warn {
			t.Errorf("%q: %v", version, got)
		}
	}
}
