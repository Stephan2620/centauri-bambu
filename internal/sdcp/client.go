package sdcp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// Client keeps one connection to the printer and shares it between all callers.
// The printer only accepts a few connections and can hang if they pile up.
type Client struct {
	Host        string
	Port        int   // WebSocket
	UploadPorts []int // tried in order
	Log         *slog.Logger

	httpClient *http.Client
	kick       chan struct{} // ask Run to connect now

	mu         sync.Mutex
	conn       *websocket.Conn
	changed    chan struct{} // closed and replaced when anything below changes
	lastErr    error
	attempts   int
	mainboard  string
	attributes Attributes
	status     Status
	statusSeq  int
	pending    map[string]chan json.RawMessage
	fileErr    error // last sdcp/error about a file
	statusAt   time.Time

	uploadPort atomic.Int32 // the port that worked
}

const (
	dialTimeout    = 5 * time.Second
	requestTimeout = 5 * time.Second
	pingInterval   = 25 * time.Second
	silenceLimit   = 60 * time.Second
	maxRetryDelay  = 30 * time.Second
)

// New returns a client for the printer at host. Call Run to connect.
func New(host string, port int, uploadPorts []int, log *slog.Logger) *Client {
	return &Client{
		Host: host, Port: port, UploadPorts: uploadPorts, Log: log,
		httpClient: &http.Client{CheckRedirect: noRedirect, Transport: &http.Transport{
			DialContext:           (&net.Dialer{Timeout: dialTimeout}).DialContext,
			ResponseHeaderTimeout: 3 * time.Minute,
			IdleConnTimeout:       10 * time.Second,
		}},
		kick:    make(chan struct{}, 1),
		changed: make(chan struct{}),
		pending: map[string]chan json.RawMessage{},
	}
}

// Run connects and reconnects until ctx ends.
func (c *Client) Run(ctx context.Context) {
	delay := time.Second
	logged := ""
	for ctx.Err() == nil {
		started := time.Now()
		err := c.session(ctx)
		if ctx.Err() != nil {
			return
		}
		c.update(func() { c.lastErr = err; c.attempts++ })
		if time.Since(started) > silenceLimit {
			delay, logged = time.Second, ""
		}
		if err.Error() != logged { // the printer can be off for days
			logged = err.Error()
			c.Log.Warn("no connection to the printer, trying again until it answers", "error", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(delay):
			delay = min(2*delay, maxRetryDelay)
		case <-c.kick:
		}
	}
}

func (c *Client) session(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	dialCtx, dialDone := context.WithTimeout(ctx, dialTimeout)
	defer dialDone()
	url := "ws://" + net.JoinHostPort(c.Host, strconv.Itoa(c.Port)) + "/websocket"
	conn, resp, err := websocket.Dial(dialCtx, url, &websocket.DialOptions{HTTPClient: c.httpClient})
	if err != nil {
		if resp != nil {
			return tooManyConnections(fmt.Sprintf("HTTP %d", resp.StatusCode))
		}
		return offline(c.Host)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4 << 20)

	lastMessage := time.Now()
	var lastMu sync.Mutex
	go func() { // keep-alive; ends the session when the printer goes silent
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(pingInterval):
			}
			lastMu.Lock()
			silent := time.Since(lastMessage) > silenceLimit
			lastMu.Unlock()
			if silent || conn.Write(ctx, websocket.MessageText, []byte("ping")) != nil {
				cancel()
				return
			}
		}
	}()

	c.Log.Info("connected to the printer")
	c.update(func() { c.conn = conn })
	defer c.update(func() {
		c.conn = nil
		for id, ch := range c.pending {
			close(ch)
			delete(c.pending, id)
		}
	})
	go func() {
		// The answers arrive as status and attributes messages.
		for _, cmd := range []int{CmdAttributes, CmdStatus} {
			ctx, cancel := context.WithTimeout(ctx, requestTimeout)
			err := c.request(ctx, conn, cmd, struct{}{}, nil)
			cancel()
			if err != nil && ctx.Err() != context.Canceled {
				c.Log.Warn("the printer did not answer", "command", cmd, "error", err)
			}
		}
	}()

	received := false
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			if !received && ctx.Err() == nil {
				return tooManyConnections("closed at once")
			}
			return Error("The connection to the printer was lost.")
		}
		received = true
		lastMu.Lock()
		lastMessage = time.Now()
		lastMu.Unlock()
		c.handle(data)
	}
}

func offline(host string) error {
	return Error(fmt.Sprintf("The printer does not answer at %s. Check that it is turned on, on the same network, and that the address in the bridge's settings is right.", host))
}

func tooManyConnections(detail string) error {
	return Error(fmt.Sprintf("The printer refused the connection (%s). It only accepts a few connections at a time: close Elegoo Slicer and the phone app. If that does not help, restart the printer.", detail))
}

func (c *Client) update(change func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	change()
	close(c.changed)
	c.changed = make(chan struct{})
}

func (c *Client) handle(data []byte) {
	if string(data) == "pong" {
		return
	}
	var m message
	if err := json.Unmarshal(data, &m); err != nil {
		c.Log.Warn("unexpected message from the printer", "error", err)
		return
	}
	if m.Status == nil {
		m.Status = m.Data.Status
	}
	if m.Attributes == nil {
		m.Attributes = m.Data.Attributes
	}
	c.update(func() {
		for _, id := range []string{m.MainboardID, m.Data.MainboardID} {
			if id != "" {
				c.mainboard = id
			}
		}
		if m.Attributes != nil {
			c.attributes = *m.Attributes
			if m.Attributes.MainboardID != "" {
				c.mainboard = m.Attributes.MainboardID
			}
		}
		if m.Status != nil {
			c.status = *m.Status
			c.statusSeq++
			c.statusAt = time.Now()
		}
		if ch, ok := c.pending[m.Data.RequestID]; ok {
			delete(c.pending, m.Data.RequestID)
			ch <- m.Data.Data
		}
		var file struct{ ErrorCode int }
		if len(m.Topic) > 11 && m.Topic[:11] == "sdcp/error/" && json.Unmarshal(m.Data.Data, &file) == nil {
			switch file.ErrorCode {
			case errorCodeMD5:
				c.fileErr = StartError(3)
			case errorCodeFormat:
				c.fileErr = StartError(6)
			}
		}
	})
}

// wait blocks until ready returns true. ready runs with the lock held.
func (c *Client) wait(ctx context.Context, ready func() bool) error {
	for {
		c.mu.Lock()
		ok, changed := ready(), c.changed
		c.mu.Unlock()
		if ok {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Connect waits until there is a connection. If there is none it asks for a new attempt
// right away and returns that attempt's error.
func (c *Client) Connect(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout+2*time.Second)
	defer cancel()
	c.mu.Lock()
	attempts, connected := c.attempts, c.conn != nil && c.statusSeq > 0
	c.mu.Unlock()
	if connected {
		return nil
	}
	select {
	case c.kick <- struct{}{}:
	default:
	}
	var failure error
	err := c.wait(ctx, func() bool {
		if c.attempts > attempts {
			failure = c.lastErr
		}
		return failure != nil || c.conn != nil && c.statusSeq > 0
	})
	switch {
	case failure != nil:
		return failure
	case err != nil:
		return Error("The printer is connected but does not send its status. Restart the printer and try again.")
	}
	return nil
}

const errStrangeAnswer = Error("The printer sent an answer the bridge does not understand. The firmware may be too new.")

var errNoAnswer = errors.New("the printer did not answer in time")

func (c *Client) request(ctx context.Context, conn *websocket.Conn, cmd int, body, answer any) error {
	random := make([]byte, 16)
	rand.Read(random)
	id := hex.EncodeToString(random)
	ch := make(chan json.RawMessage, 1)
	c.mu.Lock()
	c.pending[id] = ch
	mainboard := c.mainboard
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()

	data, err := json.Marshal(request{
		Topic: "sdcp/request/" + mainboard,
		Data:  requestData{Cmd: cmd, Data: body, RequestID: id, MainboardID: mainboard, TimeStamp: time.Now().Unix(), From: fromPC},
	})
	if err != nil {
		return err
	}
	if err := conn.Write(ctx, websocket.MessageText, data); err != nil {
		return Error("The connection to the printer was lost.")
	}
	select {
	case raw, ok := <-ch:
		if !ok {
			return errNoAnswer // connection lost after sending: the command may have been carried out
		}
		if answer == nil {
			return nil
		}
		if err := json.Unmarshal(raw, answer); err != nil {
			return errStrangeAnswer
		}
		return nil
	case <-ctx.Done():
		return errNoAnswer
	}
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func (c *Client) do(ctx context.Context, cmd int, body, answer any) error {
	return c.doWithin(ctx, requestTimeout, cmd, body, answer)
}

func (c *Client) doWithin(ctx context.Context, timeout time.Duration, cmd int, body, answer any) error {
	if err := c.Connect(ctx); err != nil {
		return err
	}
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return Error("The connection to the printer was lost.")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return c.request(ctx, conn, cmd, body, answer)
}

// Attributes returns what the printer last said about itself.
func (c *Client) Attributes() Attributes {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.attributes
}

// Status returns the last known status, or the reason why there is no connection.
func (c *Client) Status() (Status, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		if c.lastErr != nil {
			return Status{}, c.lastErr
		}
		return Status{}, Error("Connecting to the printer.")
	}
	return c.status, nil
}

// StatusAge is the time since the printer last sent its status.
func (c *Client) StatusAge() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Since(c.statusAt)
}

// Refresh asks for the status and waits for the answer.
func (c *Client) Refresh(ctx context.Context) (Status, error) {
	if err := c.Connect(ctx); err != nil {
		return Status{}, err
	}
	c.mu.Lock()
	before := c.statusSeq
	c.mu.Unlock()
	if err := c.do(ctx, CmdStatus, struct{}{}, nil); err != nil && !errors.Is(err, errNoAnswer) {
		return Status{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if err := c.wait(ctx, func() bool { return c.statusSeq > before }); err != nil {
		return Status{}, Error("The printer is connected but does not send its status. Restart the printer and try again.")
	}
	return c.Status()
}

// Canvas returns the CANVAS slots, or nil if no CANVAS is connected.
func (c *Client) Canvas(ctx context.Context) (*Canvas, error) {
	var canvas Canvas
	err := c.do(ctx, CmdCanvas, struct{}{}, &canvas)
	if errors.Is(err, errNoAnswer) {
		// Firmware without CANVAS support does not answer this command.
		if status, statusErr := c.Status(); statusErr == nil && status.AmsConnectStatus == 0 {
			return nil, nil
		}
		return nil, Error("The printer did not say what is loaded in CANVAS. Try again.")
	}
	if err != nil {
		return nil, err
	}
	for _, unit := range canvas.List {
		if canvas.Ack == 0 && unit.Connected != 0 {
			return &canvas, nil
		}
	}
	return nil, nil
}

// Start starts a print. Right after an upload the printer can be busy checking the file,
// so a busy answer is repeated for a while.
func (c *Client) Start(ctx context.Context, job StartPrint) error {
	if job.SlotMap == nil {
		job.SlotMap = []Slot{}
	}
	for try := 1; ; try++ {
		if err := c.takeFileError(); err != nil {
			return err
		}
		answer := struct{ Ack *int }{}
		err := c.do(ctx, CmdStartPrint, job, &answer)
		if errors.Is(err, errNoAnswer) {
			// Never send it twice without knowing: look at what the printer is doing.
			if status, statusErr := c.Refresh(ctx); statusErr == nil && !status.Idle() {
				return nil
			}
			return Error("The printer did not confirm the start. Look at the printer's screen before you try again.")
		}
		if err != nil {
			return err
		}
		if answer.Ack == nil {
			return Error("The printer sent an answer the bridge does not understand. Look at the printer's screen before you try again.")
		}
		switch {
		case *answer.Ack == StartAckOK:
			return nil
		case *answer.Ack != StartAckBusy || try == 10:
			return StartError(*answer.Ack)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(startRetryDelay):
		}
	}
}

var startRetryDelay = time.Second

func (c *Client) takeFileError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	err := c.fileErr
	c.fileErr = nil
	return err
}

// WaitForAttributes waits until the printer has told its firmware version.
func (c *Client) WaitForAttributes(ctx context.Context) error {
	return c.wait(ctx, func() bool { return c.attributes.FirmwareVersion != "" })
}
