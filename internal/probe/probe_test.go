package probe

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Stephan2620/centauri-bambu/internal/fakeprinter"
)

const (
	printerID = "FAKE000000000001"
	owner     = "Secret Owner"
)

func start(t *testing.T, faults fakeprinter.Faults) (*fakeprinter.Printer, Options) {
	t.Helper()
	p, err := fakeprinter.Start(os.DirFS("../../testdata"), 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	p.SetFaults(faults)
	p.SetCanvas(true)
	p.AddFile(owner+" 192.0.2.77.gcode", []byte("; made up\n"), map[string]any{"TotalLayers": 3, "Serial": owner, "Wifi": owner})
	p.AddFile("/usb/"+owner+"/x.gcode", []byte("; made up\n"), nil)
	p.AddTask(map[string]any{
		"TaskId": "0123456789abcdef0123456789abcdef", "TaskName": owner + ".gcode", "BeginTime": 1798300000, "TaskStatus": 1,
		"TimeLapseVideoStatus": 1, "TimeLapseVideoUrl": p.Address("/local/aic_tlp/" + owner + ".mp4"),
	})
	return p, Options{
		Host: "127.0.0.1", ControlPort: p.Port, WebPorts: []int{p.Port}, CameraPort: p.Port, DiscoveryPort: p.Port,
		Broadcast: "127.0.0.1", Timeout: 2 * time.Second, Progress: func(string) {},
	}
}

func want(t *testing.T, report string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(report, part) {
			t.Errorf("the report does not contain %q", part)
		}
	}
	if t.Failed() {
		t.Log(report)
	}
}

// changedNothing is the promise of the probe: only commands that read, and only GET.
func changedNothing(t *testing.T, p *fakeprinter.Printer) {
	t.Helper()
	allowed := map[int]bool{0: true, 1: true, 258: true, 260: true, 320: true, 321: true, 324: true}
	for cmd := range 1000 {
		if got := p.Commands(cmd); len(got) > 0 && !allowed[cmd] {
			t.Errorf("the probe sent command %d: %s", cmd, got)
		}
	}
	if p.Posts() != 0 || p.Aborted() != 0 || len(p.Started()) != 0 {
		t.Error("the probe sent something that can change the printer")
	}
	if _, _, on := p.Cameras(); on {
		t.Error("the probe turned the camera on")
	}
	if len(readOnly) != len(allowed) {
		t.Error("readOnly has a new command: check that it only reads, then add it here")
	}
}

func TestReport(t *testing.T) {
	t.Parallel()
	p, o := start(t, fakeprinter.Faults{})
	report, ok := Run(t.Context(), o)
	if !ok {
		t.Error("not ok")
	}
	want(t, report,
		"| Discovery, asked directly | the printer replied |",
		"| Control connection | accepted |", "answered with `pong`",
		"| Request without the mainboard ID | answered |",
		"| Firmware | V1.4.49 |", "| The printer is | idle |", "| CANVAS | connected |",
		"| 2 | 0 | 1 | PETG | PETG | ELEGOO | #000000 | |",
		"| Files in /local | 1 (question answered) |",
		"/downloadFile/local/…` | HTTP 200", "`/local/…` | HTTP 404",
		"/local/aic_tlp/file-", "| Second connection | accepted; its status question was answered |",
		"| First connection after that | answered |",
		"(only asked, nothing sent) | HTTP 405", `"TotalLayers": 3`,
	)
	if p.MaxConnections() != 2 {
		t.Errorf("%d connections at the same time, want 2", p.MaxConnections())
	}
	for _, secret := range []string{printerID, owner, "Secret", "Test Carbon", "192.0.2", "127.0.0.1", "0123456789abcdef"} {
		if strings.Contains(report, secret) {
			t.Errorf("the report contains %q", secret)
		}
	}
	changedNothing(t, p)
}

func TestPrinterThatPrintsIsLeftAlone(t *testing.T) {
	t.Parallel()
	p, o := start(t, fakeprinter.Faults{})
	p.SetStatus("printing")
	report, _ := Run(t.Context(), o)
	want(t, report, "| Second connection | not tried", "| Download | not tried")
	if p.MaxConnections() != 1 {
		t.Errorf("%d connections, want 1", p.MaxConnections())
	}
	changedNothing(t, p)
}

func TestStrangePrinters(t *testing.T) {
	t.Parallel()
	all := map[int]bool{0: true, 1: true, 258: true, 260: true, 320: true, 321: true, 324: true}
	for name, c := range map[string]struct {
		faults fakeprinter.Faults
		ok     bool
		want   string
	}{
		"refuses":    {fakeprinter.Faults{RefuseConnections: true}, false, "| Control connection | refused with HTTP 503 |"},
		"closes":     {fakeprinter.Faults{DropConnections: true}, true, "the connection was closed at once"},
		"silent":     {fakeprinter.Faults{Silent: all}, true, "unknown: no status came"},
		"garbage":    {fakeprinter.Faults{Garbage: all}, true, "| CANVAS | no usable answer"},
		"needs ID":   {fakeprinter.Faults{NeedsID: true}, true, "| Request without the mainboard ID | **not answered** |"},
		"no uploads": {fakeprinter.Faults{NoUploads: true}, true, "| Firmware | V1.4.49 |"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, o := start(t, c.faults)
			o.Timeout = 300 * time.Millisecond
			report, ok := Run(t.Context(), o)
			if ok != c.ok {
				t.Errorf("ok = %v", ok)
			}
			want(t, report, c.want)
			if name == "needs ID" {
				want(t, report, "| Firmware | V1.4.49 |")
			}
			changedNothing(t, p)
		})
	}
}

func TestPrinterOff(t *testing.T) {
	t.Parallel()
	p, o := start(t, fakeprinter.Faults{})
	p.Close()
	o.Timeout = 300 * time.Millisecond
	report, ok := Run(t.Context(), o)
	if ok {
		t.Error("ok without a printer")
	}
	want(t, report, "| Control connection | no answer |", "no reply from this printer")
}

func TestOnlyReadCommandsCanBeSent(t *testing.T) {
	t.Parallel()
	defer func() {
		if recover() == nil {
			t.Error("the link accepted a start command")
		}
	}()
	(&link{}).ask(128, nil)
}

func TestMasking(t *testing.T) {
	t.Parallel()
	r := newReport()
	for in, want := range map[string]string{
		"/local/My Child.gcode":                       "/local/file-",
		"192.0.2.5:3030/video":                        "<printer>:3030/file-",
		"http://192.0.2.5/local/aic_tlp/Anna.mp4?k=1": "http://<printer>/local/aic_tlp/file-",
		"/usb/Anna/part.gcode":                        "/usb/<folder>/file-",
		"Anna/part.gcode":                             "<folder>/file-",
	} {
		if got := r.maskPath(in); !strings.HasPrefix(got, want) || strings.Contains(got, "Anna") || strings.Contains(got, "k=1") {
			t.Errorf("%s became %s, want %s…", in, got, want)
		}
	}
	got := r.mask([]byte(`{"NewField":"Anna","Serial":123456789012345,"Mac":"AA:BB:CC:DD:EE:FF","CurrentStatus":[0],"list":[1,2,3,4,5,6,7]}`))
	if strings.Contains(got, "Anna") || strings.Contains(got, "12345678") || strings.Contains(got, "AA:BB") || !strings.Contains(got, "<2 more>") {
		t.Error(got)
	}
	r.answer("q", "192.0.2.5 AA:BB:CC:DD:EE:FF someone@example.com 0123456789abcdef0 my-printer.lan")
	text := r.render(Options{Host: "my-printer.lan"}, "")
	if !strings.Contains(text, "| q | <hidden> <hidden> <hidden> <hidden> <hidden> |") {
		t.Error(text)
	}
}
