// Package probe asks a real printer the questions in docs/m0-mapping.md, section 7, that can
// be answered without printing. It only reads: the link can only send the commands in
// readOnly, and everything else is an HTTP GET.
package probe

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Stephan2620/centauri-bambu/internal/sdcp"
	"github.com/coder/websocket"
)

// readOnly are the only commands the probe can send. None of them changes anything.
var readOnly = map[int]string{
	sdcp.CmdStatus: "status", sdcp.CmdAttributes: "attributes", sdcp.CmdCanvas: "CANVAS",
	sdcp.CmdFiles: "file list", sdcp.CmdFileDetail: "file details",
	sdcp.CmdHistory: "history", sdcp.CmdTasks: "print details",
}

// Options say where the printer is. Only the host is different for real printers.
type Options struct {
	Host          string
	ControlPort   int
	WebPorts      []int
	CameraPort    int
	DiscoveryPort int
	Broadcast     string // where to ask for all printers
	BridgeRunning bool   // the bridge has a connection already
	Version       string
	Timeout       time.Duration // for each question
	Progress      func(string)
}

// For returns the options for a real printer.
func For(host string) Options {
	return Options{
		Host: host, ControlPort: 3030, WebPorts: []int{80, 3030}, CameraPort: 3031, DiscoveryPort: 3000,
		Broadcast: "255.255.255.255", Timeout: 5 * time.Second, Progress: func(string) {},
	}
}

type prober struct {
	Options
	report
	http *http.Client
	id   string // the mainboard ID, needed to address the printer; never in the report
}

// Run asks everything and returns the report. ok is false if the printer's control port
// does not answer.
func Run(ctx context.Context, o Options) (text string, ok bool) {
	p := &prober{Options: o, report: newReport(), http: &http.Client{
		Timeout:       o.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{DisableKeepAlives: true},
	}}
	p.ports(ctx)
	p.discovery(ctx)
	ok = p.control(ctx)
	p.Progress("web server")
	p.web(ctx)
	return p.render(o, p.id), ok
}

func (p *prober) ports(ctx context.Context) {
	p.Progress("ports")
	for _, port := range compact(append(slices.Clone(p.WebPorts), p.ControlPort, p.CameraPort)) {
		conn, err := (&net.Dialer{Timeout: p.Timeout}).DialContext(ctx, "tcp", p.address(port))
		state := "open"
		switch {
		case err == nil:
			conn.Close()
		case errors.Is(err, syscall.ECONNREFUSED):
			state = "closed"
		default:
			state = "no answer"
		}
		p.answer(fmt.Sprintf("Port %d", port), state)
	}
}

func (p *prober) discovery(ctx context.Context) {
	p.Progress("discovery")
	direct := p.discover(ctx, p.Host)
	p.answer("Discovery, asked directly", found(direct))
	p.answer("Discovery, asked on the whole network", found(p.discover(ctx, p.Broadcast)))
	if direct != nil {
		p.message("Discovery reply", direct)
	}
}

func found(reply []byte) string {
	if reply == nil {
		return "no reply from this printer"
	}
	return "the printer replied"
}

// discover sends the discovery text and returns this printer's reply. Replies from other
// printers are dropped.
func (p *prober) discover(ctx context.Context, to string) []byte {
	var resolver net.Resolver
	own, err := resolver.LookupHost(ctx, p.Host)
	if err != nil {
		return nil
	}
	target, err := net.ResolveUDPAddr("udp4", net.JoinHostPort(to, strconv.Itoa(p.DiscoveryPort)))
	if err != nil {
		return nil
	}
	conn, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return nil
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(min(p.Timeout, 3*time.Second)))
	if _, err := conn.WriteToUDP([]byte("M99999"), target); err != nil {
		return nil
	}
	buf := make([]byte, 64<<10)
	for {
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			return nil
		}
		if slices.Contains(own, from.IP.String()) {
			var reply struct{ Data struct{ MainboardID string } }
			if json.Unmarshal(buf[:n], &reply) == nil {
				p.id = reply.Data.MainboardID
			}
			return buf[:n]
		}
	}
}

func (p *prober) control(ctx context.Context) bool {
	p.Progress("connection")
	first, err := p.dial(ctx)
	if err != nil {
		p.answer("Control connection", err.Error())
		return false
	}
	defer first.close()
	p.answer("Control connection", "accepted")
	p.answer("`ping`", first.ping(p.Timeout))

	p.Progress("status, attributes and CANVAS")
	known := p.id
	p.id = "" // does the printer answer someone who does not know its ID yet? The bridge relies on it
	data := first.ask(sdcp.CmdStatus, struct{}{})
	if first.pushed["status"] != nil || data != nil {
		p.answer("Request without the mainboard ID", "answered")
	} else {
		p.answer("Request without the mainboard ID", "**not answered**")
	}
	if p.id == "" {
		p.id = known
	}
	if first.pushed["status"] == nil {
		data = first.ask(sdcp.CmdStatus, struct{}{})
	}
	p.message("Answer to the status command (0)", data)
	p.message("Status message", first.pushed["status"])
	p.message("Answer to the attributes command (1)", first.ask(sdcp.CmdAttributes, struct{}{}))
	p.message("Attributes message", first.pushed["attributes"])

	var about struct {
		Attributes sdcp.Attributes
		Data       struct{ Attributes sdcp.Attributes }
	}
	json.Unmarshal(first.pushed["attributes"], &about)
	firmware := about.Attributes.FirmwareVersion
	if firmware == "" {
		firmware = about.Data.Attributes.FirmwareVersion
	}
	p.answer("Firmware", orUnknown(plain(firmware)))
	var state struct {
		Status *sdcp.Status
		Data   struct{ Status *sdcp.Status }
	}
	json.Unmarshal(first.pushed["status"], &state)
	if state.Status == nil {
		state.Status = state.Data.Status
	}
	idle := state.Status != nil && state.Status.Idle()
	if state.Status == nil {
		p.answer("The printer is", "unknown: no status came")
	} else {
		p.answer("The printer is", state.Status.Describe())
	}
	p.canvas(first)
	p.files(ctx, first, idle)
	p.history(ctx, first, idle)

	if !idle {
		p.answer("Second connection", "not tried, because the printer is not idle")
		return true
	}
	p.Progress("second connection")
	second, err := p.dial(ctx)
	if err != nil {
		p.answer("Second connection", err.Error())
	} else {
		p.answer("Second connection", "accepted; its status question was "+answered(second.ask(sdcp.CmdStatus, struct{}{})))
		p.answer("First connection while the second is open", answered(first.ask(sdcp.CmdStatus, struct{}{})))
		second.close()
	}
	p.answer("First connection after that", answered(first.ask(sdcp.CmdStatus, struct{}{})))
	return true
}

func answered(data []byte) string {
	if data == nil {
		return "**not answered**"
	}
	return "answered"
}

func (p *prober) canvas(l *link) {
	data := l.ask(sdcp.CmdCanvas, struct{}{})
	p.message("Answer to the CANVAS command (324)", data)
	var m struct{ Data struct{ Data sdcp.Canvas } }
	if data == nil || json.Unmarshal(data, &m) != nil {
		p.answer("CANVAS", "no usable answer; that is normal without CANVAS")
		return
	}
	connected := false
	for _, unit := range m.Data.Data.List {
		if unit.Connected == 0 {
			continue
		}
		connected = true
		for i, tray := range unit.Trays {
			p.slots = append(p.slots, []string{
				strconv.Itoa(i + 1), strconv.Itoa(unit.CanvasID), strconv.Itoa(tray.TrayID),
				plain(tray.Type), plain(tray.Name), plain(tray.Brand), plain(tray.Color),
			})
		}
	}
	p.answer("CANVAS", map[bool]string{true: "connected", false: "not connected"}[connected])
}

func (p *prober) files(ctx context.Context, l *link, idle bool) {
	p.Progress("files")
	sample := ""
	for _, folder := range []string{"/local", "/usb"} {
		data := l.ask(sdcp.CmdFiles, map[string]string{"Url": folder})
		p.message("Files in "+folder+" (258)", data)
		var m struct {
			Data struct {
				Data struct{ FileList []sdcp.File }
			}
		}
		json.Unmarshal(data, &m)
		p.answer("Files in "+folder, fmt.Sprintf("%d (question %s)", len(m.Data.Data.FileList), answered(data)))
		for _, f := range m.Data.Data.FileList {
			if sample == "" && folder == "/local" && strings.HasSuffix(strings.ToLower(f.Name), ".gcode") {
				sample = f.Name
			}
		}
	}
	if sample == "" {
		p.answer("File details and download", "not tried: there is no G-code file in /local")
		return
	}
	if !strings.HasPrefix(sample, "/") {
		sample = "/local/" + sample
	}
	p.message("Details of one file (260)", l.ask(sdcp.CmdFileDetail, map[string]string{"Url": sample}))
	if !idle {
		p.answer("Download", "not tried, because the printer is not idle")
		return
	}
	for _, port := range p.WebPorts {
		for _, prefix := range []string{"/downloadFile", ""} {
			p.answer(fmt.Sprintf("Download, port %d, `%s/local/…`", port, prefix), p.get(ctx, port, prefix+sample))
		}
	}
}

func (p *prober) history(ctx context.Context, l *link, idle bool) {
	p.Progress("history")
	data := l.ask(sdcp.CmdHistory, struct{}{})
	p.message("History (320)", data)
	var list struct {
		Data struct {
			Data struct{ HistoryData []string }
		}
	}
	json.Unmarshal(data, &list)
	ids := list.Data.Data.HistoryData
	p.answer("Prints in the history", fmt.Sprintf("%d (question %s)", len(ids), answered(data)))
	if len(ids) == 0 {
		return
	}
	data = l.ask(sdcp.CmdTasks, map[string][]string{"Id": ids[:min(20, len(ids))]})
	p.message("Details of prints (321)", data)
	var tasks struct {
		Data struct {
			Data struct{ HistoryDetailList []sdcp.Task }
		}
	}
	json.Unmarshal(data, &tasks)
	thumbnail, video := "", ""
	for _, t := range tasks.Data.Data.HistoryDetailList {
		if thumbnail == "" {
			thumbnail = t.Thumbnail
		}
		if video == "" && t.TimelapseStatus == 1 {
			video = t.TimelapseURL
		}
	}
	if !idle {
		return
	}
	p.answer("Picture from the history", p.getAddress(ctx, thumbnail))
	p.answer("Time-lapse from the history", p.getAddress(ctx, video))
}

func (p *prober) web(ctx context.Context) {
	for _, port := range p.WebPorts {
		p.answer(fmt.Sprintf("Web page on port %d", port), p.get(ctx, port, "/"))
		p.answer(fmt.Sprintf("Upload address on port %d (only asked, nothing sent)", port), p.get(ctx, port, "/uploadFile/upload"))
	}
	p.answer(fmt.Sprintf("Camera on port %d (not turned on)", p.CameraPort), p.get(ctx, p.CameraPort, "/video"))
}

// getAddress gets an address the printer gave. Its host is ignored, so that this never
// reaches another computer.
func (p *prober) getAddress(ctx context.Context, ref string) string {
	if ref == "" {
		return "not tried: the history has none"
	}
	if !strings.HasPrefix(ref, "/") && !strings.Contains(ref, "://") {
		ref = "http://" + ref
	}
	u, err := url.Parse(ref)
	if err != nil {
		return "not tried: strange address"
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		port = p.WebPorts[0]
	}
	return fmt.Sprintf("`%s`: %s", p.maskPath(ref), p.get(ctx, port, u.Path))
}

// get reads the start of something and describes it.
func (p *prober) get(ctx context.Context, port int, name string) string {
	target := url.URL{Scheme: "http", Host: p.address(port), Path: path.Clean("/" + name)}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return "not tried: strange address"
	}
	req.Header.Set("Range", "bytes=0-63")
	resp, err := p.http.Do(req)
	if err != nil {
		if errors.Is(err, syscall.ECONNREFUSED) {
			return "port closed"
		}
		return "no answer"
	}
	defer resp.Body.Close()
	start := make([]byte, 64)
	n, _ := io.ReadFull(resp.Body, start)
	text := fmt.Sprintf("HTTP %d, type %q, server %q", resp.StatusCode, plain(resp.Header.Get("Content-Type")), plain(resp.Header.Get("Server")))
	if allow := resp.Header.Get("Allow"); allow != "" {
		text += fmt.Sprintf(", allows %q", plain(allow))
	}
	if where := resp.Header.Get("Location"); where != "" {
		text += fmt.Sprintf(", sends on to `%s`", p.maskPath(where))
	}
	if n == 0 {
		text += ", no content"
	}
	return text
}

func (p *prober) address(port int) string { return net.JoinHostPort(p.Host, strconv.Itoa(port)) }

// link is one control connection.
type link struct {
	p      *prober
	conn   *websocket.Conn
	in     chan []byte // closed with the connection
	stop   context.CancelFunc
	pushed map[string][]byte // last message by kind: status, attributes, …
}

func (p *prober) dial(ctx context.Context) (*link, error) {
	dialCtx, done := context.WithTimeout(ctx, p.Timeout)
	defer done()
	conn, resp, err := websocket.Dial(dialCtx, "ws://"+p.address(p.ControlPort)+"/websocket", &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: &http.Transport{}},
	})
	if err != nil {
		if resp != nil {
			return nil, fmt.Errorf("refused with HTTP %d", resp.StatusCode)
		}
		return nil, errors.New("no answer")
	}
	conn.SetReadLimit(4 << 20)
	ctx, stop := context.WithCancel(ctx)
	l := &link{p: p, conn: conn, in: make(chan []byte), stop: stop, pushed: map[string][]byte{}}
	go func() {
		defer close(l.in)
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			select {
			case l.in <- data:
			case <-ctx.Done():
				return
			}
		}
	}()
	return l, nil
}

// close says goodbye properly, because the printer can hang if connections pile up.
func (l *link) close() {
	go func() { // Close waits for the reader, and the reader waits for someone to take its data
		for range l.in {
		}
	}()
	l.conn.Close(websocket.StatusNormalClosure, "")
	l.stop()
}

// ask sends a command and returns the whole answer, or nil if none came. For status and
// attributes it also waits for the message with the values, which comes separately.
func (l *link) ask(cmd int, body any) []byte {
	if readOnly[cmd] == "" {
		panic(fmt.Sprintf("the probe must not send command %d", cmd))
	}
	wanted := map[int]string{sdcp.CmdStatus: "status", sdcp.CmdAttributes: "attributes"}[cmd]
	delete(l.pushed, wanted)
	random := make([]byte, 16)
	rand.Read(random)
	id := hex.EncodeToString(random)
	question, err := json.Marshal(map[string]any{
		"Id": "", "Topic": "sdcp/request/" + l.p.id,
		"Data": map[string]any{"Cmd": cmd, "Data": body, "RequestID": id, "MainboardID": l.p.id, "TimeStamp": time.Now().Unix(), "From": 1},
	})
	if err != nil || !l.write(question) {
		return nil
	}
	var answer []byte
	timeout := time.After(l.p.Timeout)
	for answer == nil || wanted != "" && l.pushed[wanted] == nil {
		select {
		case data, ok := <-l.in:
			if !ok {
				return answer
			}
			if l.keep(data) == id {
				answer = data
			}
		case <-timeout:
			return answer
		}
	}
	return answer
}

// keep stores messages the printer sends by itself and returns the request ID of answers.
func (l *link) keep(data []byte) string {
	var m struct {
		Topic, MainboardID string
		Data               struct{ RequestID, MainboardID string }
	}
	if json.Unmarshal(data, &m) != nil {
		return ""
	}
	for _, id := range []string{m.MainboardID, m.Data.MainboardID} {
		if id != "" {
			l.p.id = id
		}
	}
	if kind := strings.Split(m.Topic, "/"); len(kind) > 1 && kind[1] != "response" {
		l.pushed[kind[1]] = data
	}
	return m.Data.RequestID
}

func (l *link) ping(timeout time.Duration) string {
	if !l.write([]byte("ping")) {
		return "**the connection was closed at once**"
	}
	after := time.After(timeout)
	for {
		select {
		case data, ok := <-l.in:
			if !ok {
				return "**the connection was closed at once**"
			}
			if string(data) == "pong" {
				return "answered with `pong`"
			}
			l.keep(data)
		case <-after:
			return "**not answered**"
		}
	}
}

func (l *link) write(data []byte) bool {
	ctx, cancel := context.WithTimeout(context.Background(), l.p.Timeout)
	defer cancel()
	return l.conn.Write(ctx, websocket.MessageText, data) == nil
}

func compact(ports []int) []int {
	slices.Sort(ports)
	return slices.Compact(ports)
}
