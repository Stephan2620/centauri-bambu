package bridge

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Stephan2620/centauri-bambu/internal/sdcp"
)

// holdTimeout is how long a print waits for the user. The file stays on the printer.
const holdTimeout = time.Hour

// maxFilaments is the most the page can choose for a file the bridge has not seen.
const maxFilaments = 4

// hold is a print that is on the printer and waits for the user to choose the slots.
type hold struct {
	ID        string
	Path      string // on the printer
	Filaments []filament
	Known     bool // the bridge has read the file, so Filaments is right
	Thumbnail []byte
	Expires   time.Time
}

// filament is one that the G-code uses.
type filament struct {
	Tool   int    `json:"tool"` // number in the G-code, from 0
	Type   string `json:"type"`
	Colour string `json:"colour"`
	Name   string `json:"name"`
}

func (j *job) filaments() []filament {
	at := func(list []string, i int) string {
		if i < len(list) {
			return list[i]
		}
		return ""
	}
	var used []filament
	for _, t := range j.tools {
		used = append(used, filament{Tool: t, Type: at(j.types, t), Colour: at(j.colours, t), Name: at(j.names, t)})
	}
	return used
}

func (s *Server) setHold(file string, filaments []filament, known bool, thumbnail []byte) string {
	h := &hold{ID: rand.Text(), Path: file, Filaments: filaments, Known: known, Thumbnail: thumbnail, Expires: s.now().Add(holdTimeout)}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hold, s.notice = h, ""
	return h.ID
}

// currentHold returns the waiting print, or nil. It forgets a print that waited too long.
func (s *Server) currentHold() *hold {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hold != nil && s.now().After(s.hold.Expires) {
		s.notice = fmt.Sprintf("%s was not started within an hour. It is still on the printer: find it under Files.", path.Base(s.hold.Path))
		s.log.Info("a print waited too long for a choice of slots", "file", s.hold.Path)
		s.hold = nil
	}
	return s.hold
}

func (s *Server) holdWithID(id string) (*hold, error) {
	if h := s.currentHold(); h != nil && h.ID == id {
		return h, nil
	}
	return nil, sdcp.Error("This print is no longer waiting. Send it again from Bambu Studio, or start it under Files.")
}

func (s *Server) dropHold(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hold != nil && s.hold.ID == id {
		s.hold = nil
	}
}

// choice is what the user picked on the page. Type and Colour are what the page showed.
type choice struct {
	Tool   int    `json:"tool"`
	Canvas int    `json:"canvas"`
	Tray   int    `json:"tray"`
	Type   string `json:"type"`
	Colour string `json:"colour"`
}

type startOptions struct {
	Slots     []choice `json:"slots"`
	Leveling  bool     `json:"leveling"`
	Smooth    bool     `json:"smooth"`
	Timelapse bool     `json:"timelapse"`
}

func (s *Server) startHold(ctx context.Context, id string, options startOptions) error {
	if !s.busy.TryLock() {
		return errBusy
	}
	defer s.busy.Unlock()
	h, err := s.holdWithID(id)
	if err != nil {
		return err
	}
	if err := s.checkIdle(ctx); err != nil {
		return err
	}
	canvas, err := s.printer.Canvas(ctx)
	if err != nil {
		return err
	}
	slots, err := checkChoices(h, canvas, options.Slots)
	if err != nil {
		return err
	}
	if err := s.start(ctx, h.Path, slots, options); err != nil {
		return err
	}
	s.dropHold(id)
	return nil
}

// checkChoices compares the choices with what is in CANVAS now.
func checkChoices(h *hold, canvas *sdcp.Canvas, choices []choice) ([]sdcp.Slot, error) {
	if canvas == nil {
		if len(choices) > 0 || h.Known && len(h.Filaments) > 1 {
			return nil, sdcp.Error("CANVAS is not connected. Nothing was started.")
		}
		return nil, nil
	}
	want := map[int]filament{}
	for _, f := range h.Filaments {
		want[f.Tool] = f
	}
	if !h.Known {
		if len(choices) > maxFilaments {
			return nil, sdcp.Error("Too many filaments.")
		}
		for i := range choices {
			want[i] = filament{Tool: i}
		}
	}
	var slots []sdcp.Slot
	for _, c := range choices {
		f, ok := want[c.Tool]
		if !ok {
			return nil, sdcp.Error("The choice of slots does not fit the file. Reload the page and choose again.")
		}
		delete(want, c.Tool)
		tray := findTray(canvas, c.Canvas, c.Tray)
		label := slotLabel(c.Canvas, c.Tray)
		switch {
		case tray == nil || tray.Type == "":
			return nil, sdcp.Error(fmt.Sprintf("Slot %s is empty. Choose another slot.", label))
		case tray.Type != c.Type || !strings.EqualFold(tray.Color, c.Colour):
			return nil, sdcp.Error(fmt.Sprintf("The filament in slot %s was changed. Check your choice and start again.", label))
		case !sameMaterial(f.Type, tray.Type):
			return nil, sdcp.Error(fmt.Sprintf("Slot %s has %s, but the file needs %s.", label, tray.Type, f.Type))
		}
		slots = append(slots, sdcp.Slot{Tool: c.Tool, CanvasID: c.Canvas, TrayID: c.Tray})
	}
	if len(want) > 0 || len(slots) == 0 {
		return nil, sdcp.Error("Choose a slot for every filament.")
	}
	return slots, nil
}

func findTray(canvas *sdcp.Canvas, unit, tray int) *sdcp.Tray {
	for _, u := range canvas.List {
		for i := range u.Trays {
			if u.Connected != 0 && u.CanvasID == unit && u.Trays[i].TrayID == tray {
				return &u.Trays[i]
			}
		}
	}
	return nil
}

func slotLabel(unit, tray int) string { return string(rune('A'+unit)) + strconv.Itoa(tray+1) }

var materialName = regexp.MustCompile(`^[A-Z]+`)

// sameMaterial treats variants such as PLA, PLA+ and PLA-CF as the same material: they print
// at similar temperatures, and we do not know which names a real CANVAS uses for them.
func sameMaterial(want, have string) bool {
	want, have = strings.ToUpper(want), strings.ToUpper(have)
	return want == "" || want == have || materialName.FindString(want) != "" && materialName.FindString(want) == materialName.FindString(have)
}

// suggest finds a slot for each filament: same material and the nearest colour. Two filaments
// never get the same slot. A filament without a match is left out.
func suggest(filaments []filament, canvas *sdcp.Canvas) map[int]sdcp.Slot {
	type pair struct {
		slot  sdcp.Slot
		score float64
	}
	var pairs []pair
	for _, f := range filaments {
		for _, u := range canvas.List {
			for _, t := range u.Trays {
				if u.Connected == 0 || t.Type == "" || f.Type == "" || !sameMaterial(f.Type, t.Type) {
					continue
				}
				score := colourDistance(f.Colour, t.Color)
				if !strings.EqualFold(f.Type, t.Type) {
					score += 1000 // only if the exact material is not there
				}
				pairs = append(pairs, pair{sdcp.Slot{Tool: f.Tool, CanvasID: u.CanvasID, TrayID: t.TrayID}, score})
			}
		}
	}
	slices.SortStableFunc(pairs, func(a, b pair) int {
		switch {
		case a.score < b.score:
			return -1
		case a.score > b.score:
			return 1
		}
		return 0
	})
	chosen, taken := map[int]sdcp.Slot{}, map[[2]int]bool{}
	for _, p := range pairs {
		slot := [2]int{p.slot.CanvasID, p.slot.TrayID}
		if _, done := chosen[p.slot.Tool]; !done && !taken[slot] {
			chosen[p.slot.Tool], taken[slot] = p.slot, true
		}
	}
	return chosen
}

// colourDistance is a simple weighted distance that is close to how eyes compare colours.
func colourDistance(a, b string) float64 {
	x, okA := parseColour(a)
	y, okB := parseColour(b)
	if !okA || !okB {
		return 500
	}
	red := (x[0] + y[0]) / 2
	dr, dg, db := x[0]-y[0], x[1]-y[1], x[2]-y[2]
	return math.Sqrt((2+red/256)*dr*dr + 4*dg*dg + (2+(255-red)/256)*db*db)
}

func parseColour(s string) (c [3]float64, ok bool) {
	s = strings.TrimPrefix(s, "#")
	if len(s) < 6 {
		return c, false
	}
	n, err := strconv.ParseUint(s[:6], 16, 32)
	return [3]float64{float64(n >> 16), float64(n >> 8 & 255), float64(n & 255)}, err == nil
}

// The bridge remembers which filaments the files it sent use, so that they can be printed
// again. The printer does not tell.
const maxRemembered = 300

type remembered struct {
	Path      string     `json:"path"`
	Filaments []filament `json:"filaments"`
}

func (s *Server) remember(file string, filaments []filament) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files = slices.DeleteFunc(s.files, func(r remembered) bool { return r.Path == file })
	s.files = append(s.files, remembered{file, filaments})
	s.files = s.files[max(0, len(s.files)-maxRemembered):]
	if s.dir == "" {
		return
	}
	data, err := json.Marshal(s.files)
	if err == nil {
		err = os.WriteFile(filepath.Join(s.dir, "files.json"), data, 0o600)
	}
	if err != nil {
		s.log.Warn("cannot remember the filaments of a file", "error", err)
	}
}

func (s *Server) recall(file string) ([]filament, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.files {
		if r.Path == file {
			return r.Filaments, true
		}
	}
	return nil, false
}

func (s *Server) loadRemembered() {
	if s.dir == "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(s.dir, "files.json"))
	if err != nil {
		return // first run
	}
	if err := json.Unmarshal(data, &s.files); err != nil {
		s.log.Warn("cannot read which filaments the files use", "error", err)
	}
}
