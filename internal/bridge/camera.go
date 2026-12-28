package bridge

import (
	"bytes"
	"context"
	"io"
	"sync"
	"time"

	"github.com/Stephan2620/centauri-bambu/internal/sdcp"
)

const (
	cameraIdle  = 5 * time.Second // turn the camera off when nobody has asked for a picture
	cameraStall = 15 * time.Second
	maxFrame    = 8 << 20
)

// camera shares one stream from the printer between all viewers. The page asks for one
// picture at a time, so the bridge can always tell whether somebody is still watching.
type camera struct {
	printer *sdcp.Client

	mu      sync.Mutex
	running bool
	asked   time.Time
	frame   []byte
	number  int
	failed  error
	changed chan struct{}
}

func newCamera(printer *sdcp.Client) *camera {
	return &camera{printer: printer, changed: make(chan struct{})}
}

// next returns the first picture after number "after". ctx must be the caller's; the
// stream itself runs in the server's context.
func (c *camera) next(ctx, server context.Context, after int) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(ctx, cameraStall)
	defer cancel()
	started := false
	for {
		c.mu.Lock()
		c.asked = time.Now()
		if !c.running && !started {
			c.running, c.failed, started = true, nil, true
			go c.run(server)
		}
		frame, number, failed, changed := c.frame, c.number, c.failed, c.changed
		running := c.running
		c.mu.Unlock()
		switch {
		case running && frame != nil && number != after:
			return frame, number, nil
		case failed != nil:
			return nil, 0, failed
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return nil, 0, sdcp.Error("The camera does not send pictures.")
		}
	}
}

func (c *camera) update(change func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	change()
	close(c.changed)
	c.changed = make(chan struct{})
}

func (c *camera) run(ctx context.Context) {
	err := c.stream(ctx)
	off, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	c.printer.Video(off, false)
	cancel()
	c.update(func() { c.running, c.frame, c.failed = false, nil, err })
}

func (c *camera) stream(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	address, err := c.printer.Video(ctx, true)
	if err != nil {
		return err
	}
	received := make(chan struct{}, 1)
	go func() {
		last := time.Now()
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-received:
				last = time.Now()
			case <-tick.C:
				c.mu.Lock()
				idle := time.Since(c.asked) > cameraIdle
				c.mu.Unlock()
				if idle || time.Since(last) > cameraStall {
					cancel()
				}
			}
		}
	}()
	resp, err := c.printer.Get(ctx, address)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	err = readJPEGs(resp.Body, func(frame []byte) {
		select {
		case received <- struct{}{}:
		default:
		}
		c.update(func() { c.frame = frame; c.number++ })
	})
	if err != nil {
		return sdcp.Error("The camera stopped.")
	}
	return nil
}

// readJPEGs finds the pictures by their start and end marks. That works no matter how the
// printer writes the lines between them.
func readJPEGs(r io.Reader, found func([]byte)) error {
	var buf []byte
	piece := make([]byte, 64<<10)
	for {
		n, err := r.Read(piece)
		buf = append(buf, piece[:n]...)
		for {
			start := bytes.Index(buf, []byte{0xff, 0xd8, 0xff})
			if start < 0 {
				buf = buf[max(0, len(buf)-2):]
				break
			}
			buf = buf[start:]
			end := bytes.Index(buf, []byte{0xff, 0xd9})
			if end < 0 {
				break
			}
			found(bytes.Clone(buf[:end+2]))
			buf = buf[end+2:]
		}
		if err != nil {
			return err
		}
		if len(buf) > maxFrame {
			return sdcp.Error("The camera sends pictures that are too big.")
		}
	}
}
