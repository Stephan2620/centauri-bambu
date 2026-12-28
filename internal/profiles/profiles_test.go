package profiles

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const root = "../../profiles"

func convertAll(t *testing.T) map[string]Preset {
	t.Helper()
	source, err := Load(os.DirFS(root+"/elegoo"), os.DirFS(root+"/extra"))
	if err != nil {
		t.Fatal(err)
	}
	presets, err := Convert(source)
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]Preset{}
	for _, p := range presets {
		all[p.Type()+"/"+p.Name()] = p
	}
	return all
}

// profiles/bambu is the golden output. Rebuild it with: go run ./cmd/convert-profiles
func TestGolden(t *testing.T) {
	presets := convertAll(t)
	files, err := filepath.Glob(root + "/bambu/*/*.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != len(presets) {
		t.Errorf("%d files in profiles/bambu, converter gives %d", len(files), len(presets))
	}
	for key, p := range presets {
		got, err := p.Encode()
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join(root, "bambu", key+".json"))
		if err != nil {
			t.Error(err)
		} else if !bytes.Equal(got, want) {
			t.Errorf("%s differs from profiles/bambu", key)
		}
	}
}

func TestAllPresetsAreThere(t *testing.T) {
	count := map[string]int{}
	for _, p := range convertAll(t) {
		count[p.Type()]++
	}
	want := map[string]int{"machine": 4, "process": 21 + 3, "filament": 25}
	for kind, n := range want {
		if count[kind] != n {
			t.Errorf("%s: %d presets, want %d", kind, count[kind], n)
		}
	}
}

// Bambu Studio silently ignores settings it does not know, so a new upstream setting must fail here.
func TestOnlyKnownSettings(t *testing.T) {
	data, err := os.ReadFile("testdata/bambu-options.txt")
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for line := range strings.Lines(string(data)) {
		known[strings.TrimSpace(line)] = true
	}
	for _, k := range []string{
		"type", "name", "from", "version", "filament_id", "printer_settings_id", "print_settings_id",
		"filament_settings_id", "default_filament_profile", "extruder_colour", "extruder_offset",
	} {
		for _, kind := range []string{"machine", "process", "filament"} {
			known[kind+" "+k] = true
		}
	}
	for key, p := range convertAll(t) {
		for k := range p {
			if !known[p.Type()+" "+k] {
				t.Errorf("%s: Bambu Studio has no setting %q", key, k)
			}
		}
	}
}

func TestTranslation(t *testing.T) {
	presets := convertAll(t)
	for _, c := range []struct{ preset, key, want string }{
		{"machine/Elegoo Centauri Carbon 0.4 nozzle", "scan_first_layer", "0"},
		{"machine/Elegoo Centauri Carbon 0.4 nozzle", "host_type", "octoprint"},
		{"machine/Elegoo Centauri Carbon 0.4 nozzle", "bed_temperature_formula", "by_highest_temp"},
		{"process/0.20mm Standard @Elegoo CC 0.4 nozzle", "prime_tower_rib_wall", "1"},
		{"process/0.20mm Standard @Elegoo CC 0.4 nozzle", "ensure_vertical_shell_thickness", "enabled"},
		{"process/0.20mm Standard @Elegoo CC 0.4 nozzle", "top_one_wall_type", "all top"},
		{"process/0.20mm Standard @Elegoo CC 0.4 nozzle", "wall_sequence", "inner wall/outer wall"},
		{"process/0.20mm Standard Support @Elegoo CC 0.4 nozzle", "support_style", "tree_organic"},
		{"process/0.20mm Standard Support @Elegoo CC 0.4 nozzle", "enable_support", "1"},
	} {
		if got := presets[c.preset].str(c.key); got != c.want {
			t.Errorf("%s: %s = %q, want %q", c.preset, c.key, got, c.want)
		}
	}
	// The textured side's temperature ends up in the plate Bambu Studio uses.
	for name, want := range map[string]string{"PLA Matte": "65", "PAHT-CF": "100", "PC": "100", "PETG": "70"} {
		p := presets["filament/Elegoo "+name+" @ECC"]
		for _, key := range []string{"hot_plate_temp", "hot_plate_temp_initial_layer"} {
			if v, _ := p[key].([]any); len(v) != 1 || v[0] != want {
				t.Errorf("%s: %s = %v, want %s", name, key, v, want)
			}
		}
	}
}

// The slicers' command lines never build a file name, so a wrong variable only shows in the app.
func TestFileNameVariables(t *testing.T) {
	known := []string{"nozzle_diameter[0]", "input_filename_base", "filament_type[0]", "layer_height", "print_time"}
	for _, p := range convertAll(t) {
		if p.Type() != "process" {
			continue
		}
		for _, m := range regexp.MustCompile(`{(.*?)}`).FindAllStringSubmatch(p.str("filename_format"), -1) {
			if !slices.Contains(known, m[1]) {
				t.Errorf("%s: Bambu Studio does not know %s in a file name", p.Name(), m[1])
			}
		}
	}
}

func TestConvertErrors(t *testing.T) {
	for name, source := range map[string][]Preset{
		"missing parent": {{"type": "machine", "name": "a", "inherits": "b", "instantiation": "true"}},
		"loop":           {{"type": "machine", "name": "a", "inherits": "a", "instantiation": "true"}},
		"duplicate":      {{"type": "machine", "name": "a"}, {"type": "machine", "name": "a"}},
		"unknown tower":  {{"type": "process", "name": "a", "instantiation": "true", "wipe_tower_wall_type": "new"}},
	} {
		if _, err := Convert(source); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestBundle(t *testing.T) {
	source, err := Load(os.DirFS(root+"/elegoo"), os.DirFS(root+"/extra"))
	if err != nil {
		t.Fatal(err)
	}
	presets, err := Convert(source)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := WriteBundle(&buf, presets); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	// Bambu Studio drops the folders when it unpacks, so the file names must be unique.
	seen := map[string]bool{}
	for _, f := range zr.File {
		base := strings.ToLower(filepath.Base(f.Name))
		if seen[base] {
			t.Errorf("file name %q exists twice", base)
		}
		seen[base] = true
	}
	if len(zr.File) != len(presets)+1 {
		t.Errorf("%d files in the bundle, want %d", len(zr.File), len(presets)+1)
	}
}
