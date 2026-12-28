package profiles

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// These tests slice with the real programs. They are skipped unless both paths are set:
//
//	BAMBU_STUDIO=/Applications/BambuStudio.app/Contents/MacOS/BambuStudio \
//	ELEGOO_SLICER=/Applications/ElegooSlicer.app/Contents/MacOS/ElegooSlicer \
//	go test ./internal/profiles -run Slicer -v
//
// Both run with an empty data folder and never open the user's own settings.
// Set KEEP_GCODE to a folder to keep the results.

func slicer(t *testing.T, env string) string {
	t.Helper()
	exe := os.Getenv(env)
	if exe == "" {
		t.Skip(env + " is not set")
	}
	return exe
}

type job struct {
	machine, process, bed string
	filaments, colours    []string
}

func writeBox(t *testing.T, file string, x, y, z float64) {
	t.Helper()
	v := func(i int) string {
		return fmt.Sprintf("vertex %g %g %g\n", x*float64(i&1), y*float64(i>>1&1), z*float64(i>>2&1))
	}
	var b strings.Builder
	b.WriteString("solid box\n")
	for _, f := range [][3]int{
		{0, 2, 1}, {1, 2, 3}, {4, 5, 6}, {5, 7, 6}, {0, 1, 4}, {1, 5, 4},
		{2, 6, 3}, {3, 6, 7}, {0, 4, 2}, {2, 4, 6}, {1, 3, 5}, {3, 7, 5},
	} {
		b.WriteString("facet normal 0 0 0\nouter loop\n" + v(f[0]) + v(f[1]) + v(f[2]) + "endloop\nendfacet\n")
	}
	b.WriteString("endsolid box\n")
	if err := os.WriteFile(file, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// slice returns the G-code for one box per filament.
func slice(t *testing.T, exe, label string, presets map[string]Preset, j job) string {
	t.Helper()
	dir := t.TempDir()
	write := func(name string, p Preset, extra Preset) string {
		c := Preset{}
		for k, v := range p {
			c[k] = v
		}
		for k, v := range extra {
			c[k] = v
		}
		c["from"] = "system" // the command line accepts standalone presets only as "system"
		delete(c, "inherits")
		data, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, name+".json")
		if err := os.WriteFile(file, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return file
	}
	settings := write("machine", presets["machine/"+j.machine], nil) + ";" +
		write("process", presets["process/"+j.process], Preset{"curr_bed_type": j.bed})
	var filaments, ids, models []string
	for i, f := range j.filaments {
		filaments = append(filaments, write(fmt.Sprint("filament", i), presets["filament/"+f], Preset{"filament_colour": []string{j.colours[i]}}))
		ids = append(ids, fmt.Sprint(i+1))
		model := filepath.Join(dir, fmt.Sprintf("box%d.stl", i))
		writeBox(t, model, 30, 30, 10)
		models = append(models, model)
	}
	args := append([]string{
		"--datadir", filepath.Join(dir, "data"), "--debug", "2",
		"--load-settings", settings, "--load-filaments", strings.Join(filaments, ";"),
		"--load-filament-ids", strings.Join(ids, ","),
		"--arrange", "1", "--slice", "0", "--outputdir", dir,
	}, models...)
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	log, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", label, err, log)
	}
	gcode, err := os.ReadFile(filepath.Join(dir, "plate_1.gcode"))
	if err != nil {
		t.Fatal(err)
	}
	if keep := os.Getenv("KEEP_GCODE"); keep != "" {
		name := strings.ReplaceAll(t.Name(), "/", "_") + "_" + label + ".gcode"
		if err := os.WriteFile(filepath.Join(keep, name), gcode, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return string(gcode)
}

func between(gcode, from, to string) []string {
	gcode = regexp.MustCompile(`(?m)^; .*\n`).ReplaceAllString(gcode, "") // settings and statistics
	_, rest, _ := strings.Cut(gcode, from)
	body, _, _ := strings.Cut(rest, to)
	var lines []string
	for line := range strings.Lines(body) {
		line = strings.TrimSpace(line)
		// Progress lines depend on the time estimate, the plate name on the slicer.
		if line != "" && !strings.HasPrefix(line, "M73 ") && !strings.HasPrefix(line, ";curr_bed_type") {
			lines = append(lines, line)
		}
	}
	return lines
}

func grep(gcode, pattern string) []string {
	return regexp.MustCompile("(?m)^"+pattern).FindAllString(gcode, -1)
}

func TestSlicerComparison(t *testing.T) {
	bambu, elegoo := slicer(t, "BAMBU_STUDIO"), slicer(t, "ELEGOO_SLICER")

	source, err := Load(os.DirFS(root+"/elegoo"), os.DirFS(root+"/extra"))
	if err != nil {
		t.Fatal(err)
	}
	index, original := map[string]Preset{}, map[string]Preset{}
	for _, p := range source {
		index[p.Type()+"/"+p.Name()] = p
	}
	for key, p := range index {
		if original[key], err = resolve(index, p, 0); err != nil {
			t.Fatal(err)
		}
	}
	converted := convertAll(t)

	const cc04, std = "Elegoo Centauri Carbon 0.4 nozzle", "0.20mm Standard @Elegoo CC 0.4 nozzle"
	for name, j := range map[string]job{
		"petg":            {machine: cc04, process: std, filaments: []string{"Elegoo PETG @ECC"}, colours: []string{"#FF0000"}},
		"two-colour-petg": {machine: cc04, process: std, filaments: []string{"Elegoo PETG @ECC", "Elegoo PETG @ECC"}, colours: []string{"#FF0000", "#00FF00"}},
		"two-colour-pla":  {machine: cc04, process: std, filaments: []string{"Elegoo PLA @ECC", "Elegoo PLA+ @ECC"}, colours: []string{"#FF0000", "#00FF00"}},
		"pla-matte":       {machine: cc04, process: std, filaments: []string{"Elegoo PLA Matte @ECC"}, colours: []string{"#FF0000"}},
		"supports":        {machine: cc04, process: "0.20mm Standard Support @Elegoo CC 0.4 nozzle", filaments: []string{"Elegoo PLA @ECC"}, colours: []string{"#FF0000"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			j.bed = "High Temp Plate"
			b := slice(t, bambu, "bambu", converted, j)
			j.bed = "Textured PEI Plate"
			e := slice(t, elegoo, "elegoo", original, j)

			for part, marks := range map[string][2]string{
				"start G-code": {";===== CC_START_GCODE", ";LAYER:0"},
				"end G-code":   {";===== CC_END_GCODE", "M84"},
			} {
				got, want := between(b, marks[0], marks[1]), between(e, marks[0], marks[1])
				if len(want) < 10 || !slices.Equal(got, want) {
					t.Errorf("%s differs\nBambu Studio: %q\nElegoo Slicer: %q", part, got, want)
				}
			}
			// Elegoo Slicer adds one change to the filament that is already loaded, with L0.
			changes := grep(b, `M6211 .*`)
			want := slices.DeleteFunc(grep(e, `M6211 .*`), func(s string) bool { return strings.Contains(s, " L0 ") })
			if !slices.Equal(changes, want) {
				t.Errorf("filament changes differ\nBambu Studio: %q\nElegoo Slicer: %q", changes, want)
			}
			if len(changes) < len(j.filaments) {
				t.Errorf("too few filament changes: %q", changes)
			}
			if bad := grep(b, `(M976|M62[0-5]|M1002|M104 .* N0)\b.*`); bad != nil {
				t.Errorf("Bambu-only commands: %q", bad)
			}
			if !strings.Contains(b, "; printable_area = 0x0,256x0,256x256,0x256") {
				t.Error("the bed is not 256 x 256")
			}
			if grep(b, `; thumbnail_size = 144x144`) == nil {
				t.Error("thumbnail size is not 144x144")
			}
		})
	}
}

// Every process and filament preset must slice in Bambu Studio with a matching nozzle.
func TestSlicerAllPresets(t *testing.T) {
	bambu := slicer(t, "BAMBU_STUDIO")
	presets := convertAll(t)
	for key, p := range presets {
		j := job{
			machine: "Elegoo Centauri Carbon 0.4 nozzle", process: "0.20mm Standard @Elegoo CC 0.4 nozzle",
			filaments: []string{"Elegoo PLA @ECC"}, bed: "High Temp Plate", colours: []string{"#FF0000"},
		}
		bed := "60"
		switch p.Type() {
		case "machine":
			continue
		case "process":
			j.process = p.Name()
			j.machine, _ = p["compatible_printers"].([]any)[0].(string)
		case "filament":
			j.filaments = []string{p.Name()}
			bed, _ = p["textured_plate_temp_initial_layer"].([]any)[0].(string)
		}
		t.Run(key, func(t *testing.T) {
			t.Parallel()
			gcode := slice(t, bambu, "bambu", presets, j)
			if got := grep(gcode, `M190 S\d+`); len(got) == 0 || got[0] != "M190 S"+bed {
				t.Errorf("bed temperature %q, want %s", got, bed)
			}
		})
	}
}
