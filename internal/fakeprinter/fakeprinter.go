// Package fakeprinter is a stand-in for a Centauri Carbon, for tests and for trying the
// bridge without a printer. It answers with the messages in testdata/sdcp and testdata/http.
// How a real printer behaves in the fault cases is partly guessed; see docs/m0-mapping.md.
package fakeprinter

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Faults make the printer misbehave.
type Faults struct {
	RefuseConnections bool         // answer the WebSocket handshake with HTTP 503
	DropConnections   bool         // accept the WebSocket and close it at once
	CorruptUploads    bool         // store something else than what was sent
	NoCamera          bool         // say that too many programs watch the camera
	NoUploads         bool         // answer 404 on the upload address
	NeedsID           bool         // ignore commands without the mainboard ID
	BusyAnswers       int          // answer this many start commands with "busy"
	Silent            map[int]bool // commands that get no answer
	Garbage           map[int]bool // commands that get an answer of the wrong shape
}

// Printer is a running fake printer.
type Printer struct {
	Port int // WebSocket and uploads; discovery on the same number over UDP

	fixtures fs.FS
	server   *http.Server
	listener net.Listener
	udp      net.PacketConn

	mu       sync.Mutex
	faults   Faults
	firmware string
	canvas   bool
	status   string // name of the status fixture
	job      string // file name shown in the status
	clients  map[*websocket.Conn]bool
	maxSeen  int
	posts    int
	started  []json.RawMessage
	commands []Command
	changes  map[string]any // status fields changed by commands
	name     string
	details  map[string]map[string]any // FileInfo by path
	history  []map[string]any
	video    bool
	homed    bool
	cameras  int // streams now
	maxCams  int
	aborted  int
	files    map[string][]byte
	damaged  map[string]bool
	part     map[string]*partial
}

type partial struct {
	data bytes.Buffer
	md5  string
}

// Command is one the printer got.
type Command struct {
	Cmd  int
	Body string
}

// Start listens on 127.0.0.1. Port 0 picks a free port.
func Start(fixtures fs.FS, port int) (*Printer, error) {
	l, udp, err := listen(port)
	if err != nil {
		return nil, err
	}
	p := &Printer{
		Port: l.Addr().(*net.TCPAddr).Port, fixtures: fixtures, listener: l, udp: udp, firmware: "V1.4.49", status: "idle",
		clients: map[*websocket.Conn]bool{}, files: map[string][]byte{}, damaged: map[string]bool{}, part: map[string]*partial{},
		changes: map[string]any{}, details: map[string]map[string]any{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /websocket", p.websocket)
	mux.HandleFunc("POST /uploadFile/upload", p.upload)
	p.webRoutes(mux)
	p.fixture("321-task-detail.response", func(m map[string]any) {
		for _, t := range m["Data"].(map[string]any)["Data"].(map[string]any)["HistoryDetailList"].([]any) {
			task := t.(map[string]any)
			task["Thumbnail"] = p.Address("/thumb.png")
			p.history = append(p.history, task)
		}
	})
	p.server = &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			p.mu.Lock()
			p.posts++
			p.mu.Unlock()
		}
		mux.ServeHTTP(w, r)
	})}
	go p.server.Serve(l)
	go p.discovery()
	return p, nil
}

// listen opens the same port number for TCP and UDP.
func listen(port int) (net.Listener, net.PacketConn, error) {
	for try := 1; ; try++ {
		l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			return nil, nil, err
		}
		udp, err := net.ListenPacket("udp4", l.Addr().String())
		if err == nil {
			return l, udp, nil
		}
		l.Close()
		if port != 0 || try == 20 { // a free TCP port can be taken for UDP
			return nil, nil, err
		}
	}
}

func (p *Printer) discovery() {
	buf := make([]byte, 64)
	for {
		n, from, err := p.udp.ReadFrom(buf)
		if err != nil {
			return
		}
		if string(buf[:n]) == "M99999" {
			p.udp.WriteTo(p.fixture("discovery.reply", func(map[string]any) {}), from)
		}
	}
}

// Close turns the printer off.
func (p *Printer) Close() {
	p.listener.Close() // the server may not have started to use it yet
	p.server.Close()
	p.udp.Close()
	p.Disconnect()
}

// Disconnect drops all WebSocket connections.
func (p *Printer) Disconnect() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for c := range p.clients {
		c.CloseNow()
	}
}

func (p *Printer) SetFaults(f Faults)      { p.mu.Lock(); p.faults = f; p.mu.Unlock() }
func (p *Printer) SetFirmware(v string)    { p.mu.Lock(); p.firmware = v; p.mu.Unlock() }
func (p *Printer) SetCanvas(on bool)       { p.mu.Lock(); p.canvas = on; p.mu.Unlock() }
func (p *Printer) SetStatus(name string)   { p.mu.Lock(); p.status = name; p.mu.Unlock() }
func (p *Printer) File(name string) []byte { p.mu.Lock(); defer p.mu.Unlock(); return p.files[name] }

// Started returns the bodies of the start commands that were accepted.
func (p *Printer) Started() []json.RawMessage {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]json.RawMessage(nil), p.started...)
}

// MaxConnections is the highest number of WebSocket connections at the same time.
func (p *Printer) MaxConnections() int { p.mu.Lock(); defer p.mu.Unlock(); return p.maxSeen }

// Posts is the number of HTTP requests that could change something.
func (p *Printer) Posts() int { p.mu.Lock(); defer p.mu.Unlock(); return p.posts }

// Aborted is the number of cancelled transfers.
func (p *Printer) Aborted() int { p.mu.Lock(); defer p.mu.Unlock(); return p.aborted }

func (p *Printer) websocket(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	faults := p.faults
	p.mu.Unlock()
	if faults.RefuseConnections {
		http.Error(w, "too many clients", http.StatusServiceUnavailable)
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	if faults.DropConnections {
		return
	}
	p.mu.Lock()
	p.clients[conn] = true
	p.maxSeen = max(p.maxSeen, len(p.clients))
	p.mu.Unlock()
	defer func() { p.mu.Lock(); delete(p.clients, conn); p.mu.Unlock() }()

	for {
		_, data, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		for _, answer := range p.answer(data) {
			if conn.Write(r.Context(), websocket.MessageText, answer) != nil {
				return
			}
		}
	}
}

func (p *Printer) answer(data []byte) [][]byte {
	if string(data) == "ping" {
		return [][]byte{[]byte("pong")}
	}
	var req struct {
		Topic string
		Data  struct {
			Cmd       int
			RequestID string
			Data      json.RawMessage
		}
	}
	if err := json.Unmarshal(data, &req); err != nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	cmd := req.Data.Cmd
	p.commands = append(p.commands, Command{cmd, string(req.Data.Data)})
	if p.faults.Silent[cmd] || p.faults.NeedsID && strings.HasSuffix(req.Topic, "/") {
		return nil
	}
	name := map[int]string{0: "000-status", 1: "001-attributes", 255: "255-abort-transfer", 324: "324-canvas"}[cmd]
	var after []byte
	var body any
	switch cmd {
	case 0:
		after = p.statusMessage()
	case 1:
		after = p.fixture("attributes", func(m map[string]any) {
			about := m["Attributes"].(map[string]any)
			about["FirmwareVersion"] = p.firmware
			if p.name != "" {
				about["Name"] = p.name
			}
		})
	case 128:
		name = "128-start-canvas"
		var start struct{ Filename string }
		json.Unmarshal(req.Data.Data, &start)
		switch {
		case p.faults.BusyAnswers > 0:
			p.faults.BusyAnswers--
			name = "128-start-busy"
		case p.status == "printing" || p.status == "paused":
			name = "128-start-busy"
		case p.damaged[path.Base(start.Filename)]:
			return p.response("128-start-canvas", req.Data.RequestID, map[string]any{"Ack": 3})
		case p.files[strings.TrimPrefix(start.Filename, "/local/")] == nil:
			return p.response("128-start-canvas", req.Data.RequestID, map[string]any{"Ack": 2})
		default:
			p.started = append(p.started, req.Data.Data)
			p.status, p.job = "printing", start.Filename
			after = p.statusMessage()
		}
	case 255:
		p.aborted++
	case 324:
		if !p.canvas {
			return nil // like firmware without CANVAS support
		}
	default:
		name, body, after = p.control(cmd, req.Data.Data)
	}
	if name == "" {
		return nil
	}
	if p.faults.Garbage[cmd] {
		body = "?"
	}
	out := p.response(name, req.Data.RequestID, body)
	if after != nil {
		out = append(out, after)
	}
	return out
}

func (p *Printer) statusMessage() []byte {
	return p.fixture("status."+p.status, func(m map[string]any) {
		status := m["Status"].(map[string]any)
		if p.canvas {
			status["AmsConnectStatus"] = 1
		}
		if p.job != "" {
			status["PrintInfo"].(map[string]any)["Filename"] = p.job
		}
		for key, value := range p.changes {
			if key == "PrintSpeedPct" {
				status["PrintInfo"].(map[string]any)[key] = value
				continue
			}
			status[key] = value
		}
	})
}

func (p *Printer) response(name, requestID string, body any) [][]byte {
	return [][]byte{p.fixture(name+".response", func(m map[string]any) {
		data := m["Data"].(map[string]any)
		data["RequestID"] = requestID
		if body != nil {
			data["Data"] = body
		}
	})}
}

// fixture reads a message and lets change edit it. A missing fixture is a programming error.
func (p *Printer) fixture(name string, change func(map[string]any)) []byte {
	data, err := fs.ReadFile(p.fixtures, "sdcp/"+name+".json")
	if err != nil {
		panic(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		panic(err)
	}
	change(m)
	if data, err = json.Marshal(m); err != nil {
		panic(err)
	}
	return data
}

func (p *Printer) upload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	file, header, err := r.FormFile("File")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	defer file.Close()
	chunk, err := io.ReadAll(file)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	offset, _ := strconv.Atoi(r.FormValue("Offset"))
	total, _ := strconv.Atoi(r.FormValue("TotalSize"))

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.faults.NoUploads {
		http.NotFound(w, r)
		return
	}
	if p.status == "printing" || p.status == "paused" {
		http.Error(w, "device busy", http.StatusInternalServerError)
		return
	}
	id := r.FormValue("Uuid")
	if offset == 0 {
		p.part[id] = &partial{md5: r.FormValue("S-File-MD5")}
	}
	answer := "upload-ok"
	part := p.part[id]
	if part == nil || part.data.Len() != offset || len(chunk) > 1<<20 {
		answer = "upload-offset-mismatch"
	} else {
		part.data.Write(chunk)
		if part.data.Len() == total {
			delete(p.part, id)
			p.store(header.Filename, part)
		}
	}
	data, err := fs.ReadFile(p.fixtures, "http/"+answer+".json")
	if err != nil {
		panic(err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(data)
}

func (p *Printer) store(name string, part *partial) {
	data := part.data.Bytes()
	if p.faults.CorruptUploads {
		data[0]++
	}
	sum := md5.Sum(data)
	if hex.EncodeToString(sum[:]) == part.md5 {
		p.files[name] = data
		delete(p.damaged, name)
		return
	}
	p.damaged[name] = true
	msg := p.fixture("error.md5", func(map[string]any) {})
	for c := range p.clients {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		c.Write(ctx, websocket.MessageText, msg)
		cancel()
	}
}

// String describes where the printer listens.
func (p *Printer) String() string { return fmt.Sprintf("fake printer on 127.0.0.1:%d", p.Port) }
