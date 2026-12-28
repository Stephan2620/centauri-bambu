package sdcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Commands for the control page. docs/m0-mapping.md, section 3.3, says how sure each one is.
const (
	CmdPause           = 129
	CmdStop            = 130
	CmdResume          = 131
	CmdRename          = 192
	CmdFiles           = 258
	CmdDeleteFiles     = 259
	CmdFileDetail      = 260
	CmdHistory         = 320
	CmdTasks           = 321
	CmdDeleteHistory   = 322
	CmdExportTimelapse = 323
	CmdVideo           = 386
	CmdMove            = 401
	CmdHome            = 402
	CmdSet             = 403
)

const (
	exportTimeout = 180 * time.Second
	headerTimeout = 10 * time.Second
)

// Fans are fan speeds in percent.
type Fans struct {
	Model     int `json:"ModelFan"`
	Auxiliary int `json:"AuxiliaryFan"`
	Box       int `json:"BoxFan"`
}

// Light is the state of the printer's lamps.
type Light struct {
	Second int   `json:"SecondLight"`
	RGB    []int `json:"RgbLight"`
}

// File is an entry in a folder on the printer. The specification and the code that was
// written for a real CC use different names for the size.
type File struct {
	Name       string `json:"name"`
	Type       int    `json:"type"` // 0 folder, 1 file
	UsedSize   int64  `json:"usedSize"`
	FileSize   int64  `json:"FileSize"`
	CreateTime int64  `json:"CreateTime"`
	Layers     int    `json:"TotalLayers"`
}

// FileDetail describes a G-code file on the printer.
type FileDetail struct {
	Layers    int     `json:"TotalLayers"`
	Time      float64 `json:"EstTime"` // seconds
	Weight    float64 `json:"EstWeight"`
	Thumbnail string  `json:"Thumbnail"`
}

// Task is a print in the printer's history.
type Task struct {
	ID              string `json:"TaskId"`
	Name            string `json:"TaskName"`
	Thumbnail       string `json:"Thumbnail"`
	Begin           int64  `json:"BeginTime"`
	End             int64  `json:"EndTime"`
	Status          int    `json:"TaskStatus"` // 1 completed, 2 error, 3 stopped
	Layers          int    `json:"AlreadyPrintLayer"`
	TimelapseStatus int    `json:"TimeLapseVideoStatus"` // 1 ready, 2 deleted, 3 being made, 4 failed
	TimelapseURL    string `json:"TimeLapseVideoUrl"`
	Reason          int    `json:"ErrorStatusReason"`
}

var reasons = map[int]string{
	1: "Temperature error", 3: "Filament ran out", 6: "Filament jam", 7: "Bed levelling failed",
	12: "Problem with the USB drive", 13: "Homing failed", 14: "Homing failed", 17: "Homing failed",
	18: "The print came loose from the plate", 20: "Movement error", 23: "Homing failed",
	24: "Problem with the file", 25: "Camera error", 26: "Network error",
	33: "Temperature sensor error", 34: "Temperature sensor error", 45: "Filament ran out",
}

// ReasonText explains why a print was paused or stopped, if known.
func (t Task) ReasonText() string { return reasons[t.Reason] }

// Command sends a command that is only answered with a code.
func (c *Client) Command(ctx context.Context, cmd int, body any) error {
	return c.command(ctx, requestTimeout, cmd, body, nil)
}

func (c *Client) command(ctx context.Context, timeout time.Duration, cmd int, body, answer any) error {
	var raw json.RawMessage
	err := c.doWithin(ctx, timeout, cmd, body, &raw)
	if errors.Is(err, errNoAnswer) {
		return Error("The printer did not answer. Look at the printer before you try again.")
	}
	if err != nil {
		return err
	}
	var ack struct{ Ack *int }
	if json.Unmarshal(raw, &ack) != nil || ack.Ack == nil {
		return errStrangeAnswer
	}
	switch {
	case *ack.Ack == 0:
	case cmd == CmdMove && *ack.Ack == 3:
		return Error("Home the printer before you move it.")
	case cmd == CmdVideo && *ack.Ack == 1:
		return Error("The printer's camera is already in use by too many programs. Close Elegoo Slicer and the phone app.")
	default:
		return Error(fmt.Sprintf("The printer refused this (code %d).", *ack.Ack))
	}
	if answer != nil && json.Unmarshal(raw, answer) != nil {
		return errStrangeAnswer
	}
	return nil
}

// SetFan changes one fan. The command carries all three, so the others keep their speed.
func (c *Client) SetFan(ctx context.Context, name string, percent int) error {
	status, err := c.Status()
	if err != nil {
		return err
	}
	fans := status.Fans
	switch name {
	case "model":
		fans.Model = percent
	case "auxiliary":
		fans.Auxiliary = percent
	case "box":
		fans.Box = percent
	default:
		return Error("The printer has no such fan.")
	}
	return c.Command(ctx, CmdSet, map[string]Fans{"TargetFanSpeed": fans})
}

// SetLight turns the light in the chamber on or off.
func (c *Client) SetLight(ctx context.Context, on bool) error {
	light := Light{RGB: []int{0, 0, 0}}
	if on {
		light.Second = 1
	}
	return c.Command(ctx, CmdSet, map[string]Light{"LightStatus": light})
}

// Files lists a folder.
func (c *Client) Files(ctx context.Context, folder string) ([]File, error) {
	var answer struct{ FileList []File }
	err := c.command(ctx, requestTimeout, CmdFiles, map[string]string{"Url": folder}, &answer)
	return answer.FileList, err
}

// DeleteFile removes one file.
func (c *Client) DeleteFile(ctx context.Context, name string) error {
	return c.Command(ctx, CmdDeleteFiles, map[string][]string{"FileList": {name}, "FolderList": {}})
}

// FileDetail returns what the printer read in a G-code file.
func (c *Client) FileDetail(ctx context.Context, name string) (FileDetail, error) {
	var answer struct{ FileInfo FileDetail }
	err := c.command(ctx, requestTimeout, CmdFileDetail, map[string]string{"Url": name}, &answer)
	return answer.FileInfo, err
}

// Tasks returns details about prints.
func (c *Client) Tasks(ctx context.Context, ids ...string) ([]Task, error) {
	var answer struct{ HistoryDetailList []Task }
	err := c.command(ctx, requestTimeout, CmdTasks, map[string][]string{"Id": ids}, &answer)
	return answer.HistoryDetailList, err
}

// History returns the prints the printer remembers, newest first.
func (c *Client) History(ctx context.Context) ([]Task, error) {
	var list struct{ HistoryData []string }
	if err := c.command(ctx, requestTimeout, CmdHistory, struct{}{}, &list); err != nil {
		return nil, err
	}
	var all []Task
	for ids := range slices.Chunk(list.HistoryData, 20) {
		tasks, err := c.Tasks(ctx, ids...)
		if err != nil {
			return nil, err
		}
		all = append(all, tasks...)
	}
	slices.SortStableFunc(all, func(a, b Task) int { return int(b.Begin - a.Begin) })
	return all, nil
}

// ExportTimelapse lets the printer make the video and returns where it is.
func (c *Client) ExportTimelapse(ctx context.Context, video string) (string, error) {
	var answer struct{ Url string }
	err := c.command(ctx, exportTimeout, CmdExportTimelapse, map[string]string{"Url": video}, &answer)
	if answer.Url != "" {
		video = answer.Url
	}
	return video, err
}

// Video turns the camera on or off and returns the address of the stream.
func (c *Client) Video(ctx context.Context, on bool) (string, error) {
	enable := 0
	if on {
		enable = 1
	}
	var answer struct{ VideoUrl string }
	err := c.command(ctx, requestTimeout, CmdVideo, map[string]int{"Enable": enable}, &answer)
	return answer.VideoUrl, err
}

// Get reads something from the printer's web server. ref is an address the printer gave us
// or a path. The host in it is ignored, so that this can never reach another computer.
func (c *Client) Get(ctx context.Context, ref string) (*http.Response, error) {
	if !strings.HasPrefix(ref, "/") && !strings.Contains(ref, "://") {
		ref = "http://" + ref
	}
	u, err := url.Parse(ref)
	if err != nil {
		return nil, Error("The printer gave an address the bridge does not understand.")
	}
	port := u.Port()
	if port == "" || port == "80" {
		port = strconv.Itoa(c.webPort())
	}
	target := url.URL{Scheme: "http", Host: net.JoinHostPort(c.Host, port), Path: u.Path, RawPath: u.RawPath, RawQuery: u.RawQuery}
	// The printer may never answer when a file is missing, but a stream can go on for hours.
	ctx, cancel := context.WithCancel(ctx)
	slow := time.AfterFunc(headerTimeout, cancel)
	defer slow.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		cancel()
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		cancel()
		return nil, Error("The printer did not send the file.")
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		cancel()
		return nil, Error(fmt.Sprintf("The printer did not send the file (HTTP %d).", resp.StatusCode))
	}
	resp.Body = body{resp.Body, cancel}
	return resp, nil
}

type body struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b body) Close() error {
	b.cancel()
	return b.ReadCloser.Close()
}

// webPort is the port that worked for uploads, or else the most likely one.
func (c *Client) webPort() int {
	if port := c.uploadPort.Load(); port != 0 {
		return int(port)
	}
	return c.UploadPorts[0]
}
