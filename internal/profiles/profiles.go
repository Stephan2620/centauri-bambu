// Package profiles converts Elegoo Slicer's Centauri Carbon presets to
// Bambu Studio user presets.
package profiles

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"
)

// BridgeAddr is where the bridge listens; it is written into the machine presets.
const BridgeAddr = "127.0.0.1:17300"

// presetVersion must parse as a version whose major number is not newer than Bambu Studio's.
const presetVersion = "2.9.2.62"

const bundleNotice = "Derived from ElegooSlicer (https://github.com/ELEGOO-3D/ElegooSlicer). " +
	"Licence: AGPL-3.0. Source: https://github.com/Stephan2620/centauri-bambu/tree/main/profiles"

// Preset is one preset as Bambu Studio and Elegoo Slicer store it: strings and lists of strings.
type Preset map[string]any

func (p Preset) str(key string) string {
	s, _ := p[key].(string)
	return s
}

// Name is the preset's display name.
func (p Preset) Name() string { return p.str("name") }

// Type is "machine", "process" or "filament".
func (p Preset) Type() string { return p.str("type") }

// Load reads every preset below the given file systems.
func Load(sources ...fs.FS) ([]Preset, error) {
	var all []Preset
	for _, src := range sources {
		err := fs.WalkDir(src, ".", func(name string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || path.Ext(name) != ".json" {
				return err
			}
			data, err := fs.ReadFile(src, name)
			if err != nil {
				return err
			}
			var p Preset
			if err := json.Unmarshal(data, &p); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			all = append(all, p)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return all, nil
}

// Convert resolves inheritance and returns the selectable presets in Bambu Studio's format,
// sorted by type and name.
func Convert(source []Preset) ([]Preset, error) {
	index := map[string]Preset{}
	for _, p := range source {
		key := p.Type() + "/" + p.Name()
		if _, dup := index[key]; dup {
			return nil, fmt.Errorf("preset %q exists twice", key)
		}
		index[key] = p
	}
	var out []Preset
	for _, p := range source {
		if p.str("instantiation") != "true" {
			continue
		}
		full, err := resolve(index, p, 0)
		if err != nil {
			return nil, err
		}
		if err := translate(full); err != nil {
			return nil, fmt.Errorf("%s: %w", p.Name(), err)
		}
		out = append(out, full)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Type() != b.Type() {
			return a.Type() < b.Type()
		}
		return a.Name() < b.Name()
	})
	return out, nil
}

func resolve(index map[string]Preset, p Preset, depth int) (Preset, error) {
	if depth > 20 {
		return nil, fmt.Errorf("%s: inheritance loop", p.Name())
	}
	full := Preset{}
	if parent := p.str("inherits"); parent != "" {
		pp, ok := index[p.Type()+"/"+parent]
		if !ok {
			return nil, fmt.Errorf("%s: parent %q not found", p.Name(), parent)
		}
		var err error
		if full, err = resolve(index, pp, depth+1); err != nil {
			return nil, err
		}
	}
	for k, v := range p {
		full[k] = v
	}
	return full, nil
}

// Settings Bambu Studio does not have. docs/profiles.md explains the ones that matter.
var dropped = map[string][]string{
	"machine": {
		"auto_toolchange_command", "bed_texture_area", "cooling_tube_retraction", "default_bed_type",
		"disable_m73", "enable_filament_ramming", "extruder_clearance_radius", "fan_speedup_time",
		"manual_filament_change", "nozzle_type", "parking_pos_retraction", "purge_in_prime_tower",
		"support_mms", "support_multi_bed_types", "thumbnails_format",
	},
	"process": {
		"adaptive_layer_height", "extra_perimeters_on_overhangs", "gap_fill_target", "gcode_label_objects",
		"internal_bridge_flow", "is_custom_defined", "overhang_speed_classic", "reduce_infill_retraction",
		"staggered_inner_seams", "support_ironing", "support_threshold_overlap",
		"top_bottom_infill_wall_overlap", "tree_support_angle_slow", "tree_support_branch_angle_organic",
		"tree_support_branch_diameter_double_wall", "wipe_before_external_loop", "wipe_on_loops",
	},
	"filament": {"renamed_from"},
}

// Same setting, other name.
var renamed = map[string]map[string]string{
	"machine": {"thumbnails": "thumbnail_size"},
	"process": {
		"infill_anchor":                        "sparse_infill_anchor",
		"infill_anchor_max":                    "sparse_infill_anchor_max",
		"min_width_top_surface":                "top_area_threshold",
		"role_based_wipe_speed":                "role_base_wipe_speed",
		"tree_support_branch_distance_organic": "tree_support_branch_distance",
		"wall_infill_order":                    "wall_sequence",
	},
}

// Same setting, other name for the value.
var renamedValues = map[string]map[string]string{
	"ensure_vertical_shell_thickness": {"ensure_all": "enabled"},
	"support_style":                   {"organic": "tree_organic"},
	"wall_sequence":                   {"inner wall/outer wall/infill": "inner wall/outer wall"},
}

// Settings Elegoo's profiles leave out and where the two slicers have different defaults.
// The values are Elegoo Slicer's.
var defaults = map[string]Preset{
	"machine": {"bed_temperature_formula": "by_highest_temp"},
	"process": {
		"internal_solid_infill_pattern": "monotonic",
		"raft_first_layer_expansion":    "2",
		"seam_gap":                      "10%",
	},
}

func translate(p Preset) error {
	kind := p.Type()
	for _, k := range []string{"setting_id", "instantiation", "inherits"} {
		delete(p, k)
	}
	for _, k := range dropped[kind] {
		delete(p, k)
	}
	for from, to := range renamed[kind] {
		if v, ok := p[from]; ok {
			p[to] = v
			delete(p, from)
		}
	}
	for k, values := range renamedValues {
		if to, ok := values[p.str(k)]; ok {
			p[k] = to
		}
	}
	for k, v := range defaults[kind] {
		if _, ok := p[k]; !ok {
			p[k] = v
		}
	}
	p["from"] = "User"
	p["version"] = presetVersion

	// One extruder with a standard nozzle: changed values from X1C/P1S projects then carry over.
	variant := []string{"Direct Drive Standard"}
	switch kind {
	case "machine":
		p["printer_settings_id"] = p.Name()
		p["printer_extruder_id"] = []string{"1"}
		p["printer_extruder_variant"] = variant
		p["extruder_variant_list"] = variant
		p["extruder_type"] = []string{"Direct Drive"}
		p["default_nozzle_volume_type"] = []string{"Standard"}
		p["single_extruder_multi_material"] = "1"
		// Bambu Studio would write M976, a command for Bambu's lidar.
		p["scan_first_layer"] = "0"
		p["host_type"] = "octoprint"
		p["print_host"] = BridgeAddr
		p["print_host_webui"] = "http://" + BridgeAddr + "/"
	case "process":
		p["print_settings_id"] = p.Name()
		// Bambu Studio cannot print or export with a variable it does not know in the file name.
		p["filename_format"] = strings.ReplaceAll(p.str("filename_format"), "{filament_name}", "{filament_type[0]}")
		p["print_extruder_id"] = []string{"1"}
		p["print_extruder_variant"] = variant
		switch wall := p.str("wipe_tower_wall_type"); wall {
		case "rib":
			p["prime_tower_rib_wall"] = "1"
		default:
			return fmt.Errorf("unknown wipe_tower_wall_type %q", wall)
		}
		delete(p, "wipe_tower_wall_type")
		if p.str("only_one_wall_top") == "1" {
			p["top_one_wall_type"] = "all top"
		} else {
			p["top_one_wall_type"] = "not apply"
		}
		delete(p, "only_one_wall_top")
		// Settings that would otherwise get a Bambu Studio default that Elegoo Slicer does not have:
		// slower first-layer and short travel, and 0.4 mm lines, which are refused for thick layers.
		for to, from := range map[string]string{
			"skeleton_infill_line_width":         "sparse_infill_line_width",
			"skin_infill_line_width":             "sparse_infill_line_width",
			"initial_layer_travel_acceleration":  "travel_acceleration",
			"travel_short_distance_acceleration": "default_acceleration",
		} {
			v, ok := p[from]
			if !ok {
				return fmt.Errorf("%s is missing", from)
			}
			p[to] = v
		}
	case "filament":
		p["filament_settings_id"] = []string{p.Name()}
		p["filament_extruder_variant"] = variant
		// CANVAS sets the temperature during the change. Without this Bambu Studio adds
		// "M104 T0 S… N0 W" in the prime tower, which only Bambu's printers are known to read.
		p["filament_cooling_before_tower"] = []string{"0"}
		// Bambu Studio always uses the "High Temp" plate for printers from other brands,
		// but the Centauri Carbon's default side is the textured one.
		for _, suffix := range []string{"", "_initial_layer"} {
			v, ok := p["textured_plate_temp"+suffix]
			if !ok {
				return fmt.Errorf("textured_plate_temp%s is missing", suffix)
			}
			p["hot_plate_temp"+suffix] = v
		}
	default:
		return fmt.Errorf("unknown preset type %q", kind)
	}
	return nil
}

// Encode returns the preset as a Bambu Studio preset file.
func (p Preset) Encode() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "    ")
	err := enc.Encode(p)
	return buf.Bytes(), err
}

// WriteBundle writes a .bbscfg file for File > Import > Import Configs.
func WriteBundle(w io.Writer, presets []Preset) error {
	names := map[string][]string{}
	type file struct {
		name string
		data []byte
	}
	var files []file
	for _, p := range presets {
		data, err := p.Encode()
		if err != nil {
			return err
		}
		name := p.Type() + "/" + p.Name() + ".json"
		names[p.Type()] = append(names[p.Type()], name)
		files = append(files, file{name, data})
	}
	structure, err := json.MarshalIndent(map[string]any{
		"bundle_id":           "centauri-bambu",
		"bundle_type":         "printer config bundle",
		"printer_preset_name": "Elegoo Centauri Carbon",
		"version":             "",
		"printer_config":      names["machine"],
		"process_config":      names["process"],
		"filament_config":     names["filament"],
	}, "", "    ")
	if err != nil {
		return err
	}
	files = append(files, file{"bundle_structure.json", structure})

	zw := zip.NewWriter(w)
	if err := zw.SetComment(bundleNotice); err != nil {
		return err
	}
	for _, f := range files {
		h := &zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
		fw, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		if _, err := fw.Write(f.data); err != nil {
			return err
		}
	}
	return zw.Close()
}
