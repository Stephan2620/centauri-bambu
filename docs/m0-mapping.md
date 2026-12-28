# M0 mapping

Written 2026-12-28. Target: Elegoo Centauri Carbon ("CC", first version, firmware V1.4.49, with CANVAS) and Bambu Studio 02.09.02.62.

**No real printer was used.** Protocol facts come from source code and documentation. Profile and Bambu Studio facts were also tested with the real programs where it says "tested".

Certainty: **A** = two or more independent sources agree, **B** = one source, **C** = guess.

- [1. Decisions and main findings](#1-decisions-and-main-findings)
- [2. Profiles](#2-profiles)
- [3. Printer protocol (SDCP)](#3-printer-protocol-sdcp)
- [4. Control page functions](#4-control-page-functions)
- [5. Bambu Studio side](#5-bambu-studio-side)
- [6. Go skeleton](#6-go-skeleton)
- [7. To check on the real printer](#7-to-check-on-the-real-printer)
- [8. Sources](#8-sources)

## 1. Decisions and main findings

1. **The Device tab works.** Bambu Studio shows our local page for a non-Bambu printer (tested, [screenshot](#52-device-tab)).
2. **The profiles can be translated.** A CC 0.4 profile with two CANVAS filaments slices in Bambu Studio's command line, and all CC G-code placeholders resolve without changes (tested, [2.3](#23-g-code-placeholders)).
3. **The CC is one extruder** with variant `Direct Drive Standard`, and the four CANVAS slots are four filaments on it. Changed values from X1C/P1S Standard-nozzle projects then carry over ([2.6](#26-switching-a-makerworld-project-to-the-cc)).
4. **`scan_first_layer` must be `0`** in our profile. Elegoo's 0.4 profile has `1`; Elegoo Slicer ignores it for the CC, but Bambu Studio writes `M976` (a Bambu lidar command) into the file.
5. **Bambu Studio writes `M639` when a plate has 2–64 objects**, and no profile setting turns it off. The bridge should remove those lines before upload.
6. **Bambu Studio locks the plate type** to "Smooth PEI / High Temp" for non-Bambu printers. We put the temperatures for the CC's textured side in that field and choose side A/B on the control page.
7. **Upload port: sources disagree.** The SDCP specification says 3030. Elegoo's own code and two other projects use port 80. We use 80 first and 3030 as fallback.
8. **The page must not use `confirm()` or `alert()`.** In the test, `confirm()` stopped all of Bambu Studio from responding. The cancel confirmation must be part of the page.

## 2. Profiles

Source: the CC profiles installed by Elegoo Slicer 1.5.3.5: 4 machine presets (0.2/0.4/0.6/0.8), 21 process presets and 25 filament presets, plus the owner's 3 "Standard Support" presets. The licence is AGPL-3.0 ([ElegooSlicer LICENSE][es-lic]).

The finished profiles and what changed since this mapping are described in [profiles.md](profiles.md). Where the two differ, profiles.md is right.

### 2.1 Fields to change

"Dropped" means Bambu Studio has no such setting ([PrintConfig.cpp][bs-config]).

**Machine**

| Elegoo/Orca | Bambu Studio | Action |
|---|---|---|
| `host_type: elegoolink` | not available | `octoprint` |
| `thumbnails: 144x144`, `thumbnails_format: PNG` | `thumbnail_size` | `["144x144"]` |
| `scan_first_layer: 1` (0.4 only) | same name, different effect | **Set to `0`** |
| `default_bed_type: 4` | read as text, only as a default | Drop, see [2.5](#25-plate-types-and-temperatures) |
| `extruder_clearance_radius` | `extruder_clearance_max_radius` | Already in the profile (68); drop the old name |
| – | `printer_extruder_variant`, `extruder_variant_list`, `printer_extruder_id`, `extruder_type` | `Direct Drive Standard`, `Direct Drive Standard`, `1`, `Direct Drive` |
| `single_extruder_multi_material` | same | `1` |
| `purge_in_prime_tower: 0`, `manual_filament_change: 0`, `enable_filament_ramming`, `cooling_tube_retraction`, `parking_pos_retraction`, `auto_toolchange_command` | dropped | Bambu always purges through the filament-change G-code, which is what the CC wants |
| `fan_speedup_time` | dropped | Lost: fan starts slightly later |
| `disable_m73`, `support_mms`, `support_multi_bed_types`, `bed_texture_area` | dropped | No effect on G-code we rely on |
| `printer_model` | same | Must not equal a Bambu model name, or Bambu Studio treats it as its own printer ([Preset.cpp][bs-preset]) |

**Process**

| Elegoo/Orca | Bambu Studio | Action |
|---|---|---|
| `wipe_tower_wall_type: rib` | `prime_tower_rib_wall` | `1` |
| `only_one_wall_top` | `top_one_wall_type` | Translate |
| `min_width_top_surface` | `top_area_threshold` | Likely match (C); compare results in M1 |
| `role_based_wipe_speed` | `role_base_wipe_speed` | Rename |
| `top_bottom_infill_wall_overlap` | `infill_wall_overlap` only | Dropped |
| `support_style: organic` (owner's presets) | `tree_organic` | **Rename the value**; `organic` is not valid in Bambu Studio |
| `infill_anchor`, `infill_anchor_max`, `wall_infill_order` | `sparse_infill_anchor`, `sparse_infill_anchor_max`, `wall_sequence` | Bambu Studio renames these itself; write the new names |
| `gap_fill_target: everywhere`, `internal_bridge_flow: 0.95`, `overhang_speed_classic: 1`, `support_threshold_overlap` | none | Dropped; small quality differences |
| `extra_perimeters_on_overhangs`, `staggered_inner_seams`, `wipe_on_loops`, `wipe_before_external_loop`, `gcode_label_objects`, `support_ironing` (all `0`) | none | Dropped, no effect |
| `tree_support_angle_slow`, `tree_support_branch_angle_organic`, `tree_support_branch_distance_organic`, `tree_support_branch_diameter_double_wall` | none | Dropped; organic supports can look different |
| `reduce_infill_retraction`, `adaptive_layer_height` | ignored | Drop |
| – | `print_extruder_variant`, `print_extruder_id` | `Direct Drive Standard`, `1` |

**Filament**: add `filament_extruder_variant: Direct Drive Standard`, drop `renamed_from`, and copy plate temperatures ([2.5](#25-plate-types-and-temperatures)).

**Type differences:** several settings that are one value in Orca are lists in Bambu Studio (for example `outer_wall_speed`, `default_acceleration`, `outer_wall_acceleration`, `initial_layer_speed`, `nozzle_volume`). Single values load correctly (tested). The converter should still write lists.

**Command-line detail:** the presets given to `--load-settings` need `"from": "system"` (or a valid `inherits`), otherwise it answers "process not compatible with printer".

### 2.2 Slicing test

We translated CC 0.4 + "0.20mm Standard" by hand and sliced two objects in two colours, with the same presets in both slicers' command lines.

| | Bambu Studio 2.9.2.62 | Elegoo Slicer 1.5.3.5 |
|---|---|---|
| Start and end G-code | same commands | same, only the plate name in a comment differs |
| CANVAS change to T0 | `M6211 T0 L145.097 M498 N523 Q220 R240 S210` | identical |
| CANVAS change back to T1 | `M6211 T1 L228.663 M523 N498 Q210 R240 S220` | identical |
| First change after start | none | one extra `M6211 T1 L0 …` |
| Acceleration | `M204 S…` | `SET_VELOCITY_LIMIT ACCEL=…` |
| Bambu-only commands | `M976` (fix in profile), `M639`, `M73 E0`/`M73 E1` | – |
| Print time and filament use | comments at the **top** | comments at the **end** |
| Layer info, object labels | `SET_PRINT_STATS_INFO`, `EXCLUDE_OBJECT_*` | same |
| Thumbnail | 144x144 PNG, inside `THUMBNAIL_BLOCK_START/END` | not compared |

PLA + PETG also slices in Bambu Studio's command line. Elegoo Slicer's command line refuses that mix because of the temperature difference.

**Decision:** the bridge removes `M639` and `M73 E…` lines while it stores the upload, and calculates the MD5 afterwards. Klipper normally only reports unknown commands, but we do not know what Elegoo's version does (C).

### 2.3 G-code placeholders

Every placeholder in the CC start, end, filament-change, layer-change and filament-start G-code exists in Bambu Studio with the **same name**. None is missing. "Tested" = resolved to the expected value in the slicing test.

| Placeholder | Used in | Bambu Studio | Result |
|---|---|---|---|
| `printer_model`, `curr_bed_type` | start | same | tested |
| `initial_extruder`, `initial_no_support_extruder` | start | same | tested |
| `filament_type[…]` | start | same | tested |
| `bed_temperature[…]`, `bed_temperature_initial_layer[…]`, `bed_temperature_initial_layer_single` | start | same | tested |
| `nozzle_temperature_initial_layer` (no index) | start | list; uses the current filament | tested |
| `enable_pressure_advance[…] == "true"`, `pressure_advance` (no index) | start | same | tested with the option on and off |
| `outer_wall_acceleration` | start | list; works inside `min()/max()` | tested |
| `filament_max_volumetric_speed[…]`, `print_bed_max[0]` | start | same | tested |
| `total_layer_count`, `layer_num` | start, layer change | same | tested |
| `max_layer_z`, `printable_height` | end, filament change | same | tested |
| `next_extruder`, `flush_length` | filament change | same | tested, same values as Elegoo Slicer |
| `old_filament_temp`, `new_filament_temp`, `old_filament_e_feedrate`, `new_filament_e_feedrate` | filament change | same | tested, same values |
| `nozzle_temperature_range_high` (no index) | filament change | list; uses the new filament | tested, same value |
| `activate_air_filtration`, `support_air_filtration`, `during_print_exhaust_fan_speed_num`, `current_extruder` | filament start, `M106 P3` | same | exists; same `M106 P3` lines in both slicers |
| `nozzle_diameter[0]`, `input_filename_base`, `filament_name`, `layer_height`, `print_time` | file name | not checked | Check in M1 |

### 2.4 CANVAS

- One physical extruder; filaments are `T0`–`T3`. The filament number in the G-code is **not** the CANVAS slot: `slot_map` in the start command connects them ([3.4](#34-start-print)).
- Filament change: `M6211 T<next> L<purge length> M/N<old/new feed rate> Q/S<old/new temperature> R<max temperature>`, then `T<next>`. The start G-code loads the first filament with `M6211 A1 L200 …`.
- Purging goes out at the back (`purge_in_prime_tower` 0). The prime tower stays on: width 35, ribbed wall.
- Load/unload time 29/28 s, tool-change retraction 2 mm, pause command `M600`.
- Purge amounts use Bambu Studio's own colour matrix; the test gave the same lengths in both slicers.
- `printers/ams_load.gcode` and `ams_unload.gcode` are for Bambu's AMS (`M620`/`M621`). **Do not use them** for CANVAS.

### 2.5 Plate types and temperatures

For non-Bambu printers Bambu Studio forces the plate to "Smooth PEI / High Temp" and turns the selector off ([Plater.cpp][bs-plater], ~line 6203; also seen in the app):

![Prepare tab with the plate locked to High Temp](img/prepare-plate-type.png)

It therefore always uses `hot_plate_temp`. The CC's default side is textured (`textured_plate_temp`). Side A (textured) is SDCP `PrintPlatformType` 0 and side B (smooth) is 1.

**Decision:** the converter copies `textured_plate_temp*` into `hot_plate_temp*`. That changes these filaments; the other 20 have equal values:

| Filament | Smooth (today's `hot_plate_temp`) | Textured (our value) |
|---|---|---|
| PLA Matte, PLA Silk, PLA-CF | 60 | 65 |
| PAHT-CF | 60 | 100 |
| PC | 110 | 100 |

**Consequence:** if the user picks side B on the control page, the temperature in the file is still for side A. The page should show this for the five filaments above. It cannot tell PLA Matte from PLA by type alone, so it must read `filament_settings_id` in the G-code.

### 2.6 Switching a MakerWorld project to the CC

Read in [Tab.cpp][bs-tab] (`remap_variant_cache`, `may_discard_current_dirty_preset`). Not tried in the app.

- Changed values that do not depend on the extruder (layer height, infill, supports, walls …) are always offered for transfer.
- Changed values that depend on the extruder (speeds, accelerations …) transfer only when the **variant name matches**, for example `Direct Drive Standard` to `Direct Drive Standard`. Otherwise they are dropped with a warning.
- This agrees with Bambu's explanation in [#9105][i9105].

| Project made for | Changes kept on the CC |
|---|---|
| X1C, P1S, P2S, A1 with Standard nozzle | Yes |
| Any of these with High Flow nozzle | Only values that do not depend on the extruder |
| H2D/H2C (two extruders) | Values from the matching variant; if they conflict, those from the main extruder |

**Decision:** one extruder, `Direct Drive Standard` in machine, process and filament presets. CANVAS does not change this, because extra filaments are not extra extruders.

**Not solved:** if the designer used another factory preset (for example "0.20mm Strength") without changing it, its values do not count as changes and disappear silently ([#13324][i13324]). We keep Elegoo's preset names ("0.20mm Strength" exists for 0.4 and 0.6), and the guide must tell the user to select the matching one by hand.

## 3. Printer protocol (SDCP)

SDCP 3.0. No password. Example messages are in [`testdata/`](../testdata/README.md). Sources: **S** [specification][sdcp], **E** [elegoo-link][elink] (Elegoo's own SDK, Apache-2.0), **U** the older SDCP client inside Elegoo Slicer's bundled `lan_service_web` page, **H** [elegoo-homeassistant][ha], **O** [obico bridge][obico], **B** [BambuToElegooService][b2e].

### 3.1 Connections

| What | How | Sources | Certainty |
|---|---|---|---|
| Discovery | UDP broadcast `M99999` to port 3000; JSON reply | S E H | A |
| Control | WebSocket `ws://<ip>:3030/websocket` | S E H O B | A |
| Keep-alive | text `ping`, answer `pong` | S O | A |
| Upload | `POST http://<ip>/uploadFile/upload` on **port 80** | E O B | A, but S and H say 3030 |
| Download | `GET http://<ip>/downloadFile/<path>` | E | B |
| Download, other path | `GET http://<ip>:3030/local/<name>`; "device busy" while printing | H (measured) | B |
| Camera | MJPEG `http://<ip>:3031/video`; no still image | O H | A |

The printer accepts few connections (about 4 according to H; the camera uses one) and may need a restart if they leak. **The bridge keeps one WebSocket and one camera stream and shares them.** It turns the camera off when nobody watches. H also reports that a CC that cannot reach its gateway stops answering discovery, so the IP can always be typed by hand.

### 3.2 Message shape

```json
{"Id":"","Topic":"sdcp/request/<MainboardID>",
 "Data":{"Cmd":0,"Data":{},"RequestID":"<32 hex>","MainboardID":"<id>","TimeStamp":1700000000,"From":1}}
```

- Answers come on `sdcp/response/…` with the same `RequestID`. The printer sends `sdcp/status`, `attributes`, `error` and `notice` by itself.
- `From`: 0 PC, 1 web page on PC, 2 web, 3 app, 4 server. We use 1 like E, O and B.
- `TimeStamp` is seconds in S and U and milliseconds in others. Both seem accepted; we send seconds (B).
- `Status` and `Attributes` are at the top level. H is unsure about `Attributes`, so also accept `Data.Attributes`.

### 3.3 Commands

| Cmd | Function | `Data` | Sources | Certainty |
|---|---|---|---|---|
| 0 / 1 | Send status / attributes | `{}` | S E U H O | A |
| 64 | Disconnect | `{}` | U H O | A |
| 128 | Start print | see [3.4](#34-start-print) | S E U H O B | A |
| 129 / 130 / 131 | Pause / stop / resume | `{}` | S E U H O | A |
| 132 / 133 | Stop feeding / skip preheating | `{}` | S U | A for the code, C on the CC |
| 134 / 135 | Power-loss status / action | unknown | O | B; do not use |
| 192 | Rename printer | `{"Name"}` | S U | A |
| 255 | Cancel upload | `{"Uuid","FileName"}` | S U | A |
| 257 | Rename file | unknown | U O | B |
| 258 | List files | `{"Url":"/local"}` (`/usb` for USB) | S U H | A |
| 259 | Delete files | `{"FileList":[],"FolderList":[]}` | S U | A |
| 260 | File details | `{"Url"}` → `FileInfo` | U H | A |
| 320 / 321 | History IDs / details | `{}` / `{"Id":[…]}` | S U H | A |
| 322 | Delete history | `{"Id":[…]}` | U O | B |
| 323 | Export time-lapse | `{"Url"}`, up to 180 s | U O | B |
| 324 | CANVAS status | `{}` | E U H | A |
| 386 | Camera on/off | `{"Enable":1}` → `VideoUrl` **without** `http://` | S U H O | A |
| 387 | Time-lapse on/off | `{"Enable":1}` | S U | A |
| 401 | Move | `{"Axis":"X","Step":-10}`; Ack 3 = home first | U O | B |
| 402 | Home | `{"Axis":"XYZ"}` | U O H | A |
| 403 | Light | `{"LightStatus":{"SecondLight":1,"RgbLight":[0,0,0]}}` | U H O | A |
| 403 | Temperatures | `{"TempTargetNozzle":210}`, `{"TempTargetHotbed":60}` | U H | A |
| 403 | Fans, 0–100 | `{"TargetFanSpeed":{"ModelFan","AuxiliaryFan","BoxFan"}}` | U H | A |
| 403 | Speed | `{"PrintSpeedPct":50\|100\|130\|160}` | U H | A |
| 500–505 | CANVAS edit, load, unload | shapes only seen next to test code | U | **C; do not build before a real test** |

H marks 257, 260, 322 and 323 as Centauri Carbon 2 commands, but O lists them from the CC's own web page.

Limits from H: nozzle 320 °C, bed 110 °C, speed 160 %. The bridge must enforce them. The light field is `SecondLight`; E reads `MainLight`, which nobody else has. H mentions that firmware V1.1.29 blocked light and temperature changes during a print.

### 3.4 Start print

As Elegoo Slicer sends it ([source][elink-msg]):

```json
{"Filename":"two-colour.gcode","StartLayer":0,"Calibration_switch":1,"PrintPlatformType":0,"Tlp_Switch":0,
 "slot_map":[{"t":0,"canvas_id":0,"tray_id":2},{"t":1,"canvas_id":0,"tray_id":0}]}
```

| Field | Meaning |
|---|---|
| `Filename` | Name only in E; `/local/<name>` in O and B. We use the name only. |
| `Calibration_switch` | Bed levelling |
| `PrintPlatformType` | 0 = side A textured, 1 = side B smooth |
| `Tlp_Switch` | Time-lapse |
| `slot_map` | `t` = filament number in the G-code (from 0), `tray_id` = slot 0–3, shown as A1–A4 |

Ack: 0 ok, 1 busy, 2 file not found, 3 MD5 error, 4 read error, 5 wrong resolution, 6 unknown format, 7 wrong printer model. Codes 6 and 7 mean the printer may check the file contents, which matters for files from Bambu Studio.

**Automatic slot suggestion** in Elegoo Slicer ([source][es-mms]): first a mapping remembered for the same type, name and colour; otherwise the first loaded slot with the same standard colour and a matching name or type; otherwise empty. It does not start until every filament has a slot. We build the same rules ourselves, without copying code.

### 3.5 Upload

1 MiB pieces, one after another, as `multipart/form-data` with `Check=1`, `S-File-MD5` (of the whole file), `Offset`, `Uuid` (same for all pieces), `TotalSize` and `File`. Success is `"code":"000000"`. Error `message`: -1 offset, -2 offset does not match, -3 cannot open file, -4 unknown. Sources S E O B (A). The printer refuses uploads while printing (O, B). A bad MD5 is also reported on `sdcp/error` with `ErrorCode` 1.

### 3.6 Status

| Field | Meaning |
|---|---|
| `CurrentStatus[]` | 0 idle, 1 printing, 2 receiving file, 3 exposure, 4 self-test, 5 levelling, 6 resonance, 7 busy/stopping, 8 file check/stopped, 9 homing, 10 feeding out, 11 PID, 12 recovery. With `[2, x]`, use `x`. S for 0–4, the rest E/H |
| `PrintInfo.Status` | 0 idle, 1 homing, 5 pausing, 6 paused, 7 stopping, 8 stopped, 9 complete, 10 file check, 11 printer check, 12 resuming, 13 printing, 14 error, 15 levelling, 16 preheating, 17 resonance, 18 started, 19 levelled, 20 preheated, 21 homed, 22 resonance done, 23 auto feed, 24 unloading, 25 unload error, 26 unload paused |
| `CurrentTicks`, `TotalTicks` | **Seconds** on the CC |
| `CurrenCoord`, `PlatFormType` | Spelled like this |
| `TotalExtrusion`, `CurrentExtrusion` | The key itself can be hex text (`54 6F 74 …`) |
| `AmsConnectStatus` | CANVAS connected (H) |

The printer can stay on a milestone code (18–22) while it is printing, so those count as "active". The reason for a pause or failure is only in task details (321, `ErrorStatusReason`): 1 temperature, 3 and 45 filament ran out, 6 jam, 7 levelling, 12 USB, 13/14/17/23 homing, 18 adhesion, 20 movement, 24 file, 25 camera, 26 network, 33/34 temperature sensor (H; B).

## 4. Control page functions

For the first CC, Elegoo Slicer's Device tab simply opens the web page **inside the printer** (`http://<ip>`). The page bundled in Elegoo Slicer is for the Centauri Carbon 2, but it still contains the client for the CC's commands. We could not open the printer's own page (the printer is away), so this list comes from that client, the notes in O, and Elegoo Slicer's send dialog. **It must be compared with the real page when the printer is back.**

| Function | Command | On our page |
|---|---|---|
| Status, progress, layer, time left, file name | status, 0 | Yes |
| Thumbnail of current print | 321 / 260 | Yes |
| Live camera | 386 + port 3031 | Yes, shared by the bridge |
| Pause, resume | 129, 131 | Yes |
| Cancel print | 130 | Yes, with confirmation in the page |
| Light on/off | 403 | Yes |
| Nozzle and bed temperature | 403 | Yes, with limits |
| Three fans: model, auxiliary, chamber | 403 | Yes |
| Speed: silent, balanced, sport, ludicrous | 403 | Yes |
| Move X/Y/Z, home | 401, 402 | Yes, locked while printing |
| Files on printer and USB: list, details, delete, rename | 258, 260, 259, 257 | Yes; rename after a real test |
| Upload a file, download a file | HTTP | Yes |
| Start or reprint a file | 128 | Yes |
| Start options: levelling, plate side, time-lapse | 128 | Yes |
| CANVAS slots: type, colour, active slot | 324 | Yes |
| Filament-to-slot mapping before start | 324 + 128 | Yes, with suggestion |
| CANVAS edit filament, load, unload | 501, 504, 505 | Only after a real test |
| Print history, delete history | 320, 321, 322 | Yes |
| Time-lapse: list, export, download | 321, 323 | Yes |
| Printer name, firmware, model | 192, 1 | Yes |
| Automatic refill | not implemented for the CC in E | No; show the state only |
| Find, add, change, remove printers | UDP, settings | One printer; find or type the IP |
| Copy CANVAS filaments into the slicer project | – | Not possible through OctoPrint; show slots only |
| Elegoo cloud and remote access | – | No |

## 5. Bambu Studio side

### 5.1 OctoPrint calls

From [OctoPrint.cpp][bs-octo]. "Test" was also tested in the app against a dummy server and answered "Success!". Upload was only read in the source.

| Call | Request | Our answer |
|---|---|---|
| Test | `GET /api/version`, header `X-Api-Key` | 200 with JSON that has `api`; `text` must start with `OctoPrint` |
| Upload | first the same test, then `POST /api/files/local`, multipart `print` = `true`/`false`, `path`, `file` (plain `.gcode`) | Any 2xx is success; the content is ignored |
| Error | – | Any other code: Bambu Studio shows `HTTP <code>: <body>`, so the body is **one plain sentence** |

There is a 10 s connect limit but no total limit, so the bridge can wait for the printer before it answers.

- **"Upload"**: check the printer, upload, answer 201.
- **"Print", one filament**: check that the printer is idle, upload, start, wait for the Ack, answer 201 or the error.
- **"Print", several filaments**: upload, answer 201, and hold the job until the user confirms the slots on the control page. Bambu Studio cannot show that dialog itself. The bridge finds the filaments in the G-code comments `filament`, `filament_colour` and `filament_type`.
- **"Print", one filament with CANVAS connected**: the same (owner's decision, 2026-12-28): the user always confirms, like AMS. See [bridge.md](bridge.md).

**Security:** any web page in the user's browser can send requests to `127.0.0.1`. The bridge checks `Host`, `Origin` and `Sec-Fetch-Site` on every call and listens only on `127.0.0.1`. It does not use an API key: the presets are public, so a key in them would not be a secret.

**Privacy:** Bambu Studio reports to Bambu that a third-party printer was used, with the preset name ([Plater.cpp][bs-plater], `third_party_printer_job`). The guide should mention it and advise against personal preset names.

### 5.2 Device tab

**Confirmed in the real app.** With a non-Bambu printer preset, the Device tab shows `print_host_webui`, and `print_host` if that is empty. If both are empty it shows a "missing connection" page ([MainFrame.cpp][bs-main]).

![Bambu Studio Device tab showing the dummy page](img/device-tab-dummy-page.png)

How it was tested: a second Bambu Studio 02.09.02.62 on macOS with its own empty data folder (`--datadir`), so the owner's settings were never opened. The test preset was based on Bambu Studio's Neptune 4 Pro and pointed at a small local server. The preset was placed as a file; the dialog then showed the values correctly:

![Physical Printer dialog](img/physical-printer-dialog.png)

- JavaScript runs and the WebSocket API exists. MJPEG was **not** tested in the tab (the dummy had no stream). Windows and Linux were not tested.
- The page is loaded when the preset is selected, not each time the tab opens. If the bridge starts later, the tab stays empty until the preset is selected again. The bridge should therefore start at login.
- The settings are stored in the **printer preset**, so each nozzle preset needs its own. The profile package can include `127.0.0.1` and the port.

## 6. Go skeleton

Two libraries; the rest is the standard library.

| Need | Choice | Why |
|---|---|---|
| WebSocket | [`coder/websocket`](https://github.com/coder/websocket) (ISC) | Not in the standard library; client and server; maintained |
| Service on three systems | [`kardianos/service`](https://github.com/kardianos/service) (Zlib) | launchd, systemd and Windows services behind one interface |
| HTTP, MJPEG, UDP, JSON settings, logs, embedded page | standard library | Enough |

```text
main.go                  run, install, uninstall
internal/sdcp/           messages, one shared connection, upload, discovery
internal/bridge/         OctoPrint calls, job waiting for slots, G-code clean-up
internal/bridge/web/     control page (embedded files)
internal/fakeprinter/    fake printer, used by all tests
profiles/                AGPL-3.0, own LICENSE file
testdata/
```

**Fake printer:** a normal Go package that starts on random local ports, with a WebSocket, upload with offset and MD5 checks, an MJPEG stream and discovery replies. It answers from `testdata/sdcp` and moves through a print. Tests can switch on faults: busy, wrong MD5, lost connection, too many streams, no answer. It counts connections, so a test can prove that the bridge uses only one. A small command starts it for manual work.

**CI (GitHub Actions):** `go vet`, `go test -race` and `go build` on `windows-latest`, `macos-latest` and `ubuntu-latest`. One extra job builds windows/amd64, darwin/amd64, darwin/arm64, linux/amd64 and linux/arm64.

## 7. To check on the real printer

Most important first. Until then each has a safe default. [`centauri-bambu probe`](bridge.md#ask-the-printer) answers 7, 11, 12 and most of 9 and 13, and gives a hint for 2, without printing.

| # | Question | Default now |
|---|---|---|
| 1 | Does the printer accept a file from Bambu Studio (Ack 6 or 7)? Does it read time, filament use and thumbnail from the top of the file? | Assume yes; the bridge could move the comments |
| 2 | Upload on port 80 or 3030? | 80, then 3030 |
| 3 | `slot_map`: is `t` the G-code filament number when only some filaments are used? What does an empty list do with CANVAS connected? | As in Elegoo Slicer; always confirm slots |
| 4 | `Filename` with or without `/local/`? | Without |
| 5 | What do `M639` and `M73 E` do? | Removed by the bridge |
| 6 | Do 500–505 (CANVAS edit, load, unload) work on the CC? | Not built |
| 7 | CANVAS slot `status` codes | Use type and colour; do not trust `status` |
| 8 | What is on the printer's own web page? | List in section 4 |
| 9 | How many connections and camera streams are allowed? | One of each |
| 10 | Can light and temperature be changed during a print on V1.4.49? | Try and show the error |
| 12 | Material names in CANVAS (`filament_type`: PLA, PLA+, PLA Matte?) | PLA variants count as the same material |
| 13 | Download path, time-lapse address, answers of 260 and 323 | Two download paths are tried; missing details are shown as missing |
| 11 | Shapes of 257 and `Attributes` | 257 not built; accept both shapes |

## 8. Sources

Code was read at these fixed versions. AGPL code was read for facts only; nothing was copied.

| Source | Version | Licence |
|---|---|---|
| [SDCP 3.0 specification][sdcp] | `f977215` | – |
| [ELEGOO-3D/elegoo-link][elink] | `ec2d226` | Apache-2.0 |
| [ELEGOO-3D/ElegooSlicer](https://github.com/ELEGOO-3D/ElegooSlicer/tree/2d507e39a96ab9562b35d06b23ef5df8fe613297) | `2d507e3` (1.5.3) | AGPL-3.0 |
| [bambulab/BambuStudio](https://github.com/bambulab/BambuStudio/tree/23a33758933e712c6041e1f8f135f7d6b50004aa) | v02.09.02.62 | AGPL-3.0 |
| [danielcherubini/elegoo-homeassistant][ha] | `5db6c8a` | MIT |
| [JohnMO2/BambuToElegooService][b2e] | `91b45fb` | MIT |
| [AbsoluteTheoG/centauri-obico-bridge][obico] | `017004d` | MIT |
| Bambu Studio [#9105][i9105], [#13324][i13324], [PR #9489](https://github.com/bambulab/BambuStudio/pull/9489) (open CC profiles) | read 2026-12-28 | – |

[sdcp]: https://github.com/cbd-tech/SDCP-Smart-Device-Control-Protocol-V3.0.0/tree/f977215761ee2e8c6d02ab06a68dc4d2b710a255
[elink]: https://github.com/ELEGOO-3D/elegoo-link/tree/ec2d2269b588608a1b9ccb4ff9627ddb758ea482/src/lan/adapters/elegoo_fdm_cc
[elink-msg]: https://github.com/ELEGOO-3D/elegoo-link/blob/ec2d2269b588608a1b9ccb4ff9627ddb758ea482/src/lan/adapters/elegoo_fdm_cc/elegoo_fdm_cc_message_adapter.cpp#L118-L150
[es-lic]: https://github.com/ELEGOO-3D/ElegooSlicer/blob/2d507e39a96ab9562b35d06b23ef5df8fe613297/LICENSE.txt
[es-mms]: https://github.com/ELEGOO-3D/ElegooSlicer/blob/2d507e39a96ab9562b35d06b23ef5df8fe613297/src/slic3r/Utils/Elegoo/PrinterMmsManager.cpp
[ha]: https://github.com/danielcherubini/elegoo-homeassistant/tree/5db6c8a2c0f06f33afc750cee1b870a49e95c91a
[b2e]: https://github.com/JohnMO2/BambuToElegooService/tree/91b45fb67f28f0b06d374ce4c95749c6c9e2869e
[obico]: https://github.com/AbsoluteTheoG/centauri-obico-bridge/tree/017004d705305e30dc3a5456c979f4fb4c05fad3
[bs-config]: https://github.com/bambulab/BambuStudio/blob/23a33758933e712c6041e1f8f135f7d6b50004aa/src/libslic3r/PrintConfig.cpp
[bs-preset]: https://github.com/bambulab/BambuStudio/blob/23a33758933e712c6041e1f8f135f7d6b50004aa/src/libslic3r/Preset.cpp#L1008-L1037
[bs-plater]: https://github.com/bambulab/BambuStudio/blob/23a33758933e712c6041e1f8f135f7d6b50004aa/src/slic3r/GUI/Plater.cpp
[bs-tab]: https://github.com/bambulab/BambuStudio/blob/23a33758933e712c6041e1f8f135f7d6b50004aa/src/slic3r/GUI/Tab.cpp#L2779-L2865
[bs-octo]: https://github.com/bambulab/BambuStudio/blob/23a33758933e712c6041e1f8f135f7d6b50004aa/src/slic3r/Utils/OctoPrint.cpp#L106-L260
[bs-main]: https://github.com/bambulab/BambuStudio/blob/23a33758933e712c6041e1f8f135f7d6b50004aa/src/slic3r/GUI/MainFrame.cpp#L4966-L4983
[i9105]: https://github.com/bambulab/BambuStudio/issues/9105
[i13324]: https://github.com/bambulab/BambuStudio/issues/13324
