// Package sdcp talks to an Elegoo Centauri Carbon over SDCP 3.0.
// The message shapes and their sources are in docs/m0-mapping.md, section 3.
package sdcp

import (
	"encoding/json"
	"fmt"
	"slices"
)

// Commands.
const (
	CmdStatus         = 0
	CmdAttributes     = 1
	CmdStartPrint     = 128
	CmdAbortTransfer  = 255
	CmdCanvas         = 324
	fromPC            = 1 // "From" value Elegoo Slicer uses
	errorCodeMD5      = 1
	errorCodeFormat   = 2
	StartAckOK        = 0
	StartAckBusy      = 1
	uploadCodeSuccess = "000000"
)

type request struct {
	ID    string      `json:"Id"`
	Topic string      `json:"Topic"`
	Data  requestData `json:"Data"`
}

type requestData struct {
	Cmd         int    `json:"Cmd"`
	Data        any    `json:"Data"`
	RequestID   string `json:"RequestID"`
	MainboardID string `json:"MainboardID"`
	TimeStamp   int64  `json:"TimeStamp"`
	From        int    `json:"From"`
}

// message is anything the printer sends. Status and Attributes are at the top level
// in every known source, but accept them inside Data too.
type message struct {
	Topic       string      `json:"Topic"`
	MainboardID string      `json:"MainboardID"`
	Status      *Status     `json:"Status"`
	Attributes  *Attributes `json:"Attributes"`
	Data        struct {
		RequestID   string          `json:"RequestID"`
		MainboardID string          `json:"MainboardID"`
		Data        json.RawMessage `json:"Data"`
		Status      *Status         `json:"Status"`
		Attributes  *Attributes     `json:"Attributes"`
	} `json:"Data"`
}

// Attributes describe the printer.
type Attributes struct {
	Name            string `json:"Name"`
	MachineName     string `json:"MachineName"`
	FirmwareVersion string `json:"FirmwareVersion"`
	MainboardID     string `json:"MainboardID"`
}

// Status is the printer's state. The bridge only decodes what it uses.
type Status struct {
	CurrentStatus codes `json:"CurrentStatus"`
	// AmsConnectStatus is sent by some firmware versions when CANVAS is connected.
	AmsConnectStatus int       `json:"AmsConnectStatus"`
	PrintInfo        PrintInfo `json:"PrintInfo"`

	Bed          float64 `json:"TempOfHotbed"`
	Nozzle       float64 `json:"TempOfNozzle"`
	Box          float64 `json:"TempOfBox"`
	BedTarget    float64 `json:"TempTargetHotbed"`
	NozzleTarget float64 `json:"TempTargetNozzle"`
	Position     string  `json:"CurrenCoord"` // spelled like this by the printer
	Fans         Fans    `json:"CurrentFanSpeed"`
	Light        Light   `json:"LightStatus"`
}

// PrintInfo describes the current or last print.
type PrintInfo struct {
	Status       int     `json:"Status"`
	CurrentLayer int     `json:"CurrentLayer"`
	TotalLayer   int     `json:"TotalLayer"`
	CurrentTicks float64 `json:"CurrentTicks"` // seconds
	TotalTicks   float64 `json:"TotalTicks"`   // seconds
	Filename     string  `json:"Filename"`
	ErrorNumber  int     `json:"ErrorNumber"`
	TaskID       string  `json:"TaskId"`
	Speed        int     `json:"PrintSpeedPct"`
}

// codes accepts both [1] and 1.
type codes []int

func (c *codes) UnmarshalJSON(data []byte) error {
	var one int
	if json.Unmarshal(data, &one) == nil {
		*c = codes{one}
		return nil
	}
	return json.Unmarshal(data, (*[]int)(c))
}

// PrintInfo.Status values where no print is going on.
const (
	printIdle     = 0
	printStopped  = 8
	printComplete = 9
	printError    = 14
)

var machineStates = map[int]string{
	0: "idle", 1: "printing", 2: "receiving a file", 3: "exposing", 4: "running a self-test",
	5: "levelling the bed", 6: "testing resonance", 7: "busy", 8: "checking a file", 9: "homing",
	10: "feeding filament out", 11: "tuning temperatures", 12: "recovering a print",
}

var printStates = map[int]string{
	0: "idle", 1: "homing", 5: "pausing", 6: "paused", 7: "stopping", 8: "stopped", 9: "complete",
	10: "checking the file", 11: "checking the printer", 12: "resuming", 13: "printing", 14: "error",
	15: "levelling the bed", 16: "preheating", 17: "testing resonance", 18: "starting", 19: "bed levelled",
	20: "preheated", 21: "homed", 22: "resonance test done", 23: "feeding filament", 24: "unloading filament",
	25: "problem unloading filament", 26: "unloading paused",
}

// Active reports whether a print is going on, also while it is paused.
func (s Status) Active() bool {
	return !slices.Contains([]int{printIdle, printStopped, printComplete, printError}, s.PrintInfo.Status)
}

// Idle reports whether the printer can take a new job.
func (s Status) Idle() bool {
	if s.Active() {
		return false
	}
	for _, c := range s.CurrentStatus {
		// One source says the machine state can stay at 8 after a print was stopped.
		if c != 0 && !(c == 8 && s.PrintInfo.Status == printStopped) {
			return false
		}
	}
	return true
}

// Paused reports whether the print can be resumed.
func (s Status) Paused() bool { return s.PrintInfo.Status == 6 }

// Changing reports whether the printer is on its way to being paused, stopped or resumed.
func (s Status) Changing() bool { return slices.Contains([]int{5, 7, 12}, s.PrintInfo.Status) }

// Describe says in a few words what the printer is doing.
func (s Status) Describe() string {
	if s.Active() {
		return name(printStates, s.PrintInfo.Status)
	}
	for _, c := range s.CurrentStatus {
		if c != 0 {
			return name(machineStates, c)
		}
	}
	if s.PrintInfo.Status == printError {
		return "stopped with an error"
	}
	return "idle"
}

func name(names map[int]string, code int) string {
	if n, ok := names[code]; ok {
		return n
	}
	return fmt.Sprintf("in an unknown state (%d)", code)
}

// Slot connects a filament number in the G-code to a CANVAS slot.
type Slot struct {
	Tool     int `json:"t"`
	CanvasID int `json:"canvas_id"`
	TrayID   int `json:"tray_id"`
}

// StartPrint is the body of the start command, as Elegoo Slicer sends it.
type StartPrint struct {
	Filename          string `json:"Filename"`
	StartLayer        int    `json:"StartLayer"`
	CalibrationSwitch int    `json:"Calibration_switch"` // bed levelling
	PrintPlatformType int    `json:"PrintPlatformType"`  // 0 textured side, 1 smooth side
	TimelapseSwitch   int    `json:"Tlp_Switch"`
	SlotMap           []Slot `json:"slot_map"`
}

// Canvas is the answer to CmdCanvas.
type Canvas struct {
	Ack          int `json:"Ack"`
	ActiveCanvas int `json:"active_canvas_id"`
	ActiveTray   int `json:"active_tray_id"` // -1 if none
	List         []struct {
		CanvasID  int    `json:"canvas_id"`
		Connected int    `json:"connected"`
		Trays     []Tray `json:"tray_list"`
	} `json:"canvas_list"`
}

// Tray is one CANVAS slot.
type Tray struct {
	TrayID int    `json:"tray_id"`
	Type   string `json:"filament_type"`
	Color  string `json:"filament_color"`
	Name   string `json:"filament_name"`
	Brand  string `json:"brand"`
}

var startErrors = map[int]string{
	StartAckBusy: "The printer is busy.",
	2:            "The printer cannot find the uploaded file.",
	3:            "The printer says the file was damaged during the upload (MD5 check failed). Try again.",
	4:            "The printer could not read the uploaded file.",
	5:            "The printer refused the file: wrong resolution.",
	6:            "The printer refused the file: it does not know the file format.",
	7:            "The printer refused the file: it is made for another printer model.",
}

// StartError explains a start command's answer code.
func StartError(ack int) error {
	if text, ok := startErrors[ack]; ok {
		return Error(text)
	}
	return Error(fmt.Sprintf("The printer refused to start the print (code %d).", ack))
}

// Error is a problem described in a sentence that can be shown to the user.
type Error string

func (e Error) Error() string { return string(e) }
