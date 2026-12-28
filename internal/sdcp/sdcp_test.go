package sdcp_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Stephan2620/centauri-bambu/internal/fakeprinter"
	"github.com/Stephan2620/centauri-bambu/internal/sdcp"
)

func connect(t *testing.T, faults fakeprinter.Faults) (*sdcp.Client, *fakeprinter.Printer) {
	t.Helper()
	p, err := fakeprinter.Start(os.DirFS("../../testdata"), 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	p.SetFaults(faults)
	c := sdcp.New("127.0.0.1", p.Port, []int{p.Port}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	go c.Run(t.Context())
	return c, p
}

func wantError(t *testing.T, err error, part string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), part) {
		t.Fatalf("got error %v, want one with %q", err, part)
	}
}

func TestUploadInPiecesAndStart(t *testing.T) {
	t.Parallel()
	c, p := connect(t, fakeprinter.Faults{})
	file := bytes.Repeat([]byte("G1 X1 Y1\n"), 300_000) // 2.7 MB: three pieces
	if err := c.Upload(t.Context(), "cube ø.gcode", bytes.NewReader(file)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(p.File("cube ø.gcode"), file) {
		t.Fatal("the printer has a different file")
	}
	if err := c.Start(t.Context(), sdcp.StartPrint{Filename: "cube ø.gcode", CalibrationSwitch: 1}); err != nil {
		t.Fatal(err)
	}
	want := `{"Filename":"cube ø.gcode","StartLayer":0,"Calibration_switch":1,"PrintPlatformType":0,"Tlp_Switch":0,"slot_map":[]}`
	if got := p.Started(); len(got) != 1 || string(got[0]) != want {
		t.Fatalf("start command:\n%s\nwant:\n%s", got, want)
	}
	status, err := c.Refresh(t.Context())
	if err != nil || status.Idle() {
		t.Fatalf("status %v, error %v", status.Describe(), err)
	}
}

func TestOneConnectionForEverything(t *testing.T) {
	t.Parallel()
	c, p := connect(t, fakeprinter.Faults{})
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if _, err := c.Refresh(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := p.MaxConnections(); n != 1 {
		t.Fatalf("%d connections, want 1", n)
	}
}

func TestReconnect(t *testing.T) {
	t.Parallel()
	c, p := connect(t, fakeprinter.Faults{})
	if err := c.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.Disconnect()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := c.Refresh(t.Context()); err == nil {
			break
		} else if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if n := p.MaxConnections(); n != 1 {
		t.Fatalf("%d connections, want 1", n)
	}
}

func TestOffline(t *testing.T) {
	t.Parallel()
	c, p := connect(t, fakeprinter.Faults{RefuseConnections: true})
	p.Close()
	// The first attempt may have reached the printer before it was closed.
	for range 2 {
		c.Connect(t.Context())
	}
	wantError(t, c.Connect(t.Context()), "does not answer at 127.0.0.1")
}

func TestConnectionLimit(t *testing.T) {
	t.Parallel()
	for name, faults := range map[string]fakeprinter.Faults{
		"refused":        {RefuseConnections: true},
		"closed at once": {DropConnections: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, _ := connect(t, faults)
			wantError(t, c.Connect(t.Context()), "only accepts a few connections")
		})
	}
}

func TestDamagedUpload(t *testing.T) {
	t.Parallel()
	c, _ := connect(t, fakeprinter.Faults{CorruptUploads: true})
	if err := c.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantError(t, c.Upload(t.Context(), "a.gcode", strings.NewReader("G28\n")), "MD5 check failed")
	wantError(t, c.Start(t.Context(), sdcp.StartPrint{Filename: "a.gcode"}), "MD5 check failed")
}

func TestUploadPorts(t *testing.T) {
	t.Parallel()
	c, p := connect(t, fakeprinter.Faults{})
	closed, _ := fakeprinter.Start(os.DirFS("../../testdata"), 0)
	closed.Close()
	other, _ := fakeprinter.Start(os.DirFS("../../testdata"), 0)
	t.Cleanup(other.Close)
	other.SetFaults(fakeprinter.Faults{NoUploads: true})

	c.UploadPorts = []int{closed.Port, other.Port, p.Port}
	if err := c.Upload(t.Context(), "a.gcode", strings.NewReader("G28\n")); err != nil {
		t.Fatal(err)
	}
	if p.File("a.gcode") == nil {
		t.Fatal("the file did not arrive")
	}

	c, _ = connect(t, fakeprinter.Faults{NoUploads: true})
	wantError(t, c.Upload(t.Context(), "a.gcode", strings.NewReader("G28\n")), "does not accept uploads")
}

func TestCancelledUploadIsAborted(t *testing.T) {
	t.Parallel()
	c, p := connect(t, fakeprinter.Faults{})
	ctx, cancel := context.WithCancel(t.Context())
	file := &cancelAfter{Reader: bytes.NewReader(make([]byte, 3<<20)), cancel: cancel}
	if err := c.Upload(ctx, "a.gcode", file); err == nil {
		t.Fatal("no error")
	}
	if p.Aborted() != 1 || p.File("a.gcode") != nil {
		t.Fatalf("aborted %d times", p.Aborted())
	}
}

// cancelAfter cancels when the second piece is read after the MD5 pass.
type cancelAfter struct {
	*bytes.Reader
	cancel func()
	passes int
}

func (r *cancelAfter) Seek(offset int64, whence int) (int64, error) {
	r.passes++
	return r.Reader.Seek(offset, whence)
}

func (r *cancelAfter) Read(p []byte) (int, error) {
	if r.passes > 0 && r.Reader.Len() < 3<<20 {
		r.cancel()
	}
	return r.Reader.Read(p)
}

// WriteTo hides bytes.Reader's own, which would skip Read.
func (r *cancelAfter) WriteTo(w io.Writer) (int64, error) {
	return io.Copy(w, struct{ io.Reader }{r})
}

func TestStart(t *testing.T) {
	t.Parallel()
	upload := func(t *testing.T, faults fakeprinter.Faults) (*sdcp.Client, *fakeprinter.Printer) {
		c, p := connect(t, faults)
		if err := c.Upload(t.Context(), "a.gcode", strings.NewReader("G28\n")); err != nil {
			t.Fatal(err)
		}
		return c, p
	}
	job := sdcp.StartPrint{Filename: "a.gcode"}

	t.Run("busy for a moment", func(t *testing.T) {
		t.Parallel()
		c, p := upload(t, fakeprinter.Faults{BusyAnswers: 1})
		if err := c.Start(t.Context(), job); err != nil || len(p.Started()) != 1 {
			t.Fatalf("error %v, started %d", err, len(p.Started()))
		}
	})
	t.Run("file missing", func(t *testing.T) {
		t.Parallel()
		c, _ := connect(t, fakeprinter.Faults{})
		wantError(t, c.Start(t.Context(), job), "cannot find the uploaded file")
	})
	t.Run("no answer", func(t *testing.T) {
		t.Parallel()
		c, p := upload(t, fakeprinter.Faults{Silent: map[int]bool{sdcp.CmdStartPrint: true}})
		wantError(t, c.Start(t.Context(), job), "did not confirm the start")
		if len(p.Started()) != 0 {
			t.Fatal("started")
		}
	})
	t.Run("strange answer", func(t *testing.T) {
		t.Parallel()
		c, _ := upload(t, fakeprinter.Faults{Garbage: map[int]bool{sdcp.CmdStartPrint: true}})
		wantError(t, c.Start(t.Context(), job), "does not understand")
	})
}

func TestIdle(t *testing.T) {
	t.Parallel()
	c, p := connect(t, fakeprinter.Faults{})
	for name, idle := range map[string]bool{
		"idle": true, "complete": true, "stopped": true,
		"printing": false, "paused": false, "preheated-milestone": false, "uploading": false,
	} {
		p.SetStatus(name)
		status, err := c.Refresh(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if status.Idle() != idle {
			t.Errorf("%s: idle is %v (%s)", name, status.Idle(), status.Describe())
		}
	}
}
