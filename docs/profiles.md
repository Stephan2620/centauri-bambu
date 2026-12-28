# Centauri Carbon profiles for Bambu Studio

4 printers (0.2, 0.4, 0.6 and 0.8 mm nozzle), 24 process presets and 25 Elegoo filaments. Made for Bambu Studio 02.09.02.62 from the profiles in Elegoo Slicer 1.5.3.

![A cube sliced with the Centauri Carbon 0.4 profile](img/centauri-carbon-sliced.png)

## Install

The steps are the same on Windows, macOS and Linux.

1. Get `centauri-carbon.bbscfg`. Either download the artifact `centauri-carbon-profiles` from the latest CI run on GitHub and unzip it once, or build it with `go run ./cmd/convert-profiles -bundle dist/centauri-carbon.bbscfg`.
2. In Bambu Studio, choose **File > Import > Import Configs…** and select the file.
3. Choose **Elegoo Centauri Carbon 0.4 nozzle** (or your nozzle) under **Printer**. It is listed with the user presets.

They are user presets, so Bambu Studio updates do not remove them. If you are logged in and Bambu Studio syncs user presets, they are also copied to your Bambu account. To update, import the new file and answer yes when Bambu Studio asks to replace presets. To remove them, delete them one by one in Bambu Studio.

To make a copy first, close Bambu Studio and copy its data folder:

| System | Folder |
|---|---|
| Windows | `%APPDATA%\BambuStudio` |
| macOS | `~/Library/Application Support/BambuStudio` |
| Linux | `~/.config/BambuStudio` |

The printer presets already point to the bridge on `127.0.0.1:17300`. Without the bridge you can still slice and save the G-code to a USB stick.

## Good to know

- **Plate:** Bambu Studio always uses "High Temp Plate" for this printer. The temperatures stored there are for the **textured** side. On the smooth side, change the bed temperature by hand for PLA Matte, PLA Silk and PLA-CF (60 instead of 65), PAHT-CF (60 instead of 100) and PC (110 instead of 100).
- **Projects from MakerWorld:** when you switch a project to this printer, choose to keep the changed values. If the project used another standard preset, for example "Strength", choose the matching preset yourself. Bambu Studio does not tell you about it. **Check every filament too:** "Bambu TPU for AMS" becomes Elegoo PLA without a warning. Tested step by step, in Danish: [makerworld.md](makerworld.md).
- **Filament use:** Bambu Studio does not count the filament that CANVAS purges at each change. The real use is higher than shown.

## What the converter changes

The code is in [`internal/profiles`](../internal/profiles/profiles.go).

| Change | Why |
|---|---|
| `scan_first_layer` = 0 | Otherwise Bambu Studio writes `M976`, a command for Bambu's lidar |
| `filament_cooling_before_tower` = 0 | Otherwise it writes `M104 T0 S… N0 W` in the prime tower. CANVAS sets the temperature itself |
| `textured_plate_temp` copied to `hot_plate_temp` | Bambu Studio only uses the High Temp plate here |
| One extruder, `Direct Drive Standard` | Changed values from X1C and P1S projects carry over |
| `bed_temperature_formula`, `internal_solid_infill_pattern`, `seam_gap`, `raft_first_layer_expansion` set to Elegoo Slicer's defaults | Elegoo's files leave them out, and Bambu Studio's defaults are different |
| `initial_layer_travel_acceleration`, `travel_short_distance_acceleration` follow Elegoo's acceleration | Bambu Studio would use 500 and 250 mm/s² |
| `skin_…` and `skeleton_infill_line_width` = infill line width | The default 0.4 mm made three presets with thick layers fail with "Too small line width" |
| `{filament_name}` in the file name = `{filament_type[0]}` | Bambu Studio does not know the first one and then refuses to print or export |
| Renamed settings and values | Same meaning, other name; for example `support_style: organic` is `tree_organic` |
| Settings Bambu Studio does not have are removed | See below |

Removed settings that can change the print a little: `internal_bridge_flow` (0.95), `overhang_speed_classic`, `top_bottom_infill_wall_overlap` (5 %), `gap_fill_target`, `fan_speedup_time` (0.5 s), and for the organic support presets `support_threshold_overlap`, `tree_support_angle_slow` and `tree_support_branch_diameter_double_wall`.

A test fails if a preset contains a setting that Bambu Studio does not know, so nothing is lost silently when Elegoo's profiles are updated.

## Compared with Elegoo Slicer

The same models were sliced with the command lines of both programs (CC 0.4, "0.20mm Standard"): PETG, two-colour PETG, two-colour PLA/PLA+, PLA Matte, and the support preset.

**Identical:** start G-code, end G-code, every CANVAS change command with all its values (except the extra one listed below), bed and nozzle temperatures, chamber fan, layer and object commands.

| Difference | Explanation |
|---|---|
| Plate name in a comment | High Temp against Textured PEI, see above |
| One extra `M6211 … L0` at the first tower visit in Elegoo Slicer | Changes to the filament that is already loaded, with no purge |
| `M204 S…` against `SET_VELOCITY_LIMIT ACCEL=…` | Two Klipper commands for the same limit |
| Elegoo Slicer uses 2500 mm/s² for internal bridges | Bambu Studio has no such setting and uses the normal value |
| `SET_CONDITION A=WIPE_TOWER` only in Elegoo Slicer | According to its source, for the Centauri Carbon 2: lets a printer without CANVAS skip the tower |
| `M104` before each tower visit only in Elegoo Slicer | Part of its own tower code. `M6211` sets the same temperature |
| `M220 S100` at each tower visit only in Bambu Studio | Sets the speed to 100 %. **A speed chosen on the printer is reset at each filament change** |
| `M639 …` only in Bambu Studio, with 2 or more objects | Bambu-only list of objects. No profile setting turns it off, so the bridge removes it |
| `M73 E…` only in Bambu Studio | Bambu-only information about the change. Also removed by the bridge |
| Fan speeds with decimals (`S229.5`) | Rounding |
| Prime tower shape and size, travel paths, number of moves | Each program has its own tower and path planning |
| Time and filament use | Different estimates. Elegoo Slicer also counts purged filament and the time of each change |

**Not compared:** print quality. That needs the real printer.

## What was tested

| Test | Result |
|---|---|
| Golden files, unknown settings, bundle content | In CI on Windows, macOS and Linux |
| All 24 process and all 25 filament presets slice in Bambu Studio's command line, with the right bed temperature | Passed on macOS |
| The comparison above | Passed on macOS |
| Bambu Studio loads the presets from its user folder and slices in the app, with every value unchanged | Passed on macOS for 0.4 + PETG, in a separate instance with an empty data folder |
| Clicking through **Import Configs…** in an installation with other presets | Passed on macOS: 53 presets imported, the existing ones unchanged |
| Switching three MakerWorld projects from P1S and X1C, and slicing all their plates | Passed on macOS, see [makerworld.md](makerworld.md) |
| The app on Windows and Linux | **Not tested** |

Run the slicing tests with your own copies of the programs. They use an empty data folder and do not open your settings:

```sh
BAMBU_STUDIO=/Applications/BambuStudio.app/Contents/MacOS/BambuStudio \
ELEGOO_SLICER=/Applications/ElegooSlicer.app/Contents/MacOS/ElegooSlicer \
go test ./internal/profiles -run Slicer -v
```
