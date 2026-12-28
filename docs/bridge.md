# The bridge

A small program that receives print jobs from Bambu Studio and sends them to the Centauri Carbon over Wi-Fi. It pretends to be OctoPrint, which Bambu Studio can already print to.

> **Not tested on a real printer.** Everything was tested against a fake printer built from what Elegoo Slicer does and what is documented online. Stay with the printer for the first prints, and start with a small one-colour print.

## Install

First install the [profiles](profiles.md); they already point to the bridge.

1. Download the bridge for your system: open the latest CI run on GitHub (you must be logged in) and get the artifact below. Unzip it, and on macOS and Linux unpack the `.tar.gz` inside.

   | System | Artifact |
   |---|---|
   | Windows | `centauri-bambu-windows-amd64` |
   | macOS, Apple chip | `centauri-bambu-darwin-arm64` |
   | macOS, Intel | `centauri-bambu-darwin-amd64` |
   | Linux | `centauri-bambu-linux-amd64` or `-arm64` |

2. Find the printer's IP address on its screen, under the network settings. Give it a fixed address in your router if you can.
3. Open a terminal in the folder and run this with your printer's address. On Windows, choose "Run as administrator" for the terminal and write `.\centauri-bambu.exe`.

   ```sh
   ./centauri-bambu install 192.0.2.10
   ```

The bridge now starts by itself: when you log in on macOS and Linux, when the computer starts on Windows. The downloaded file can be deleted.

| Command | What it does |
|---|---|
| `install [address]` | Installs, updates to this version, or changes the address |
| `status` | Shows what the bridge and the printer are doing |
| `uninstall` | Removes the program and the service. The settings stay |
| `probe [address]` | Asks the printer what it can do and writes a report. See [below](#ask-the-printer) |
| `run` | Runs in the terminal window instead of as a service |

**macOS** can block the program the first time because it is not signed: allow it under **System Settings > Privacy & Security**. It can also ask if `centauri-bambu` may find devices on the local network. Say yes; without it the printer looks offline.

## Print

Slice, then choose **Print** and pick one:

- **Upload** sends the file. Start it on the printer's screen.
- **Print** sends the file. With CANVAS connected it then waits for you on the **Device** tab. Without CANVAS it starts right away.

**On a Mac with Bambu Studio 02.09.02:** press **⌘J** once after you open Bambu Studio, before you print. Otherwise printing stops with "Unknown C++ exception". This is a bug in Bambu Studio (its upload window is created in the wrong thread). It was seen in 02.09.02.62; the source of 02.09.02.65 has the same code and 02.09.01.70 does not. If you got the error, restart Bambu Studio.

If something is wrong, Bambu Studio shows why:

![Error in Bambu Studio when the printer is busy](img/bambu-busy-error.png)

### Choose CANVAS slots

After "Print", open the **Device** tab. It works like the AMS mapping for a Bambu printer: the project's filament is on top, the CANVAS slot below. Click one to choose another slot, then press **Start print**.

![Choosing a slot in the Device tab](img/page-slots.png)

- The bridge suggests the slot with the same material and the nearest colour. If nothing fits, you must choose.
- Slots with another material are off. PLA, PLA+ and PLA-CF count as the same material, but the page tells you when they differ.
- You can choose the same slot for two filaments. The page warns you.
- The choice is kept if the page is reloaded. If the filament in a slot is changed before you press Start, the bridge refuses and shows the new content.
- The print waits for **one hour**. After that, or if you press **Do not print**, the file is still on the printer. You find it under **Files**. It is only deleted if you tick that box.
- Sending a new print replaces the one that waits. Restarting the bridge also forgets it; the file stays on the printer.

**A file from somewhere else** (Elegoo Slicer, a USB drive): the bridge does not know its filaments. Choose how many it uses, and a slot for each.

A file with several filaments needs CANVAS. Without it, "Print" gives an error and nothing is sent.

## The Device tab

![A print in the Device tab](img/device-tab-bridge.png)

| Page | What you can do |
|---|---|
| Status | Camera, progress, pause, resume, cancel, temperatures, fans, speed, light, CANVAS slots, move and home (only when the printer is idle) |
| Files | Files on the printer and its USB drive: print again, details, upload, download, delete |
| History | Earlier prints, why they failed, time-lapse export |
| Printer | Name, firmware |

- You can also open `http://127.0.0.1:17300` in a web browser. Use that for downloads; Bambu Studio may not save files.
- The bridge has one camera stream, no matter how many pages are open, and turns the camera off a few seconds after the last page is closed or hidden.
- Limits: nozzle 320 °C, bed 110 °C, 50 mm per move.
- Editing, loading and unloading CANVAS filaments is off until it can be tested on a real printer. Renaming files is not there for the same reason.

## Settings

`config.json`; the log `bridge.log` is in the same folder. Run `install` again after a change.

| System | Folder |
|---|---|
| Windows | `C:\ProgramData\centauri-bambu` |
| macOS | `~/Library/Application Support/centauri-bambu` |
| Linux | `~/.config/centauri-bambu` |

| Setting | Default | Meaning |
|---|---|---|
| `printer` | empty | IP address or host name, without `http://` or a port |
| `port` | 17300 | Where Bambu Studio finds the bridge. If you change it, change the address in the printer preset too |
| `plate` | `textured` | Side of the build plate: `textured` or `smooth` |
| `bed_leveling` | `true` | Level the bed before each print. This, `plate` and `timelapse` can be changed for each print on the page |
| `timelapse` | `false` | Let the printer record a time-lapse |

## What it does with a job

1. Receives the file and removes `M639` and `M73 E…` lines, which only Bambu's printers know.
2. Refuses files that are not `.gcode` or not sliced for the Centauri Carbon.
3. Checks that the printer answers and is idle.
4. Uploads in 1 MiB pieces with an MD5 checksum, on port 80 first and 3030 if that does not work.
5. For "Print": waits for your choice of slots if CANVAS is connected, starts it and waits for the printer's answer. If no answer comes, it does **not** send the command again; it checks whether the printer is printing.

It keeps one connection to the printer, because the printer only accepts a few. The log and the Device tab have a warning for firmware other than V1.4.49. It remembers in `files.json` which filaments the last 300 files use, so that you can print them again.

**Security:** the bridge only listens on `127.0.0.1`, so other computers cannot reach it, and it refuses calls from web pages. Any program on your computer can use it. The printer's own protocol has no password or encryption.

## Ask the printer

Many things about the real printer are still guesses. This command answers what can be answered without printing, in about a minute:

```sh
centauri-bambu probe             # uses the address from the settings, or write it after "probe"
```

- It writes `centauri-probe-<date>.md` in the folder you are in. Fill in the last column of the CANVAS table: what is really in each slot.
- It only reads. It never starts, pauses, stops, moves, heats, uploads, deletes or turns anything on or off, also not the light or the camera.
- It opens two connections for a moment to see if the printer accepts that. If the printer is not idle, it uses one and downloads nothing. Close Elegoo Slicer and the phone app first.
- Addresses, IDs, the printer's name and file names are replaced. Text in fields the program does not know is shown only as its length. Look through the report anyway before you share it.

The list of what it cannot answer is in the report.

## What was tested

| Test | Result |
|---|---|
| Upload, start, busy, offline, damaged file (MD5), refused connection, no answer, strange answer, cancelled upload, choice of slots, every control on the page, files, history, one camera stream and one connection with several pages open | Against the fake printer, in CI on Windows, macOS and Linux |
| `probe`: the report, what it hides, and that it only sends commands that read | Against the fake printer, in CI on Windows, macOS and Linux |
| Install, print through the service, uninstall | In CI on Windows, macOS and Linux |
| "Print", the busy error, choosing a slot, starting, the camera and the cancel question in Bambu Studio 02.09.02.62 | On macOS, with the ⌘J step above |
| Bambu Studio on Windows and Linux | **Not tested** |
| Starting again after a restart of the computer | **Not tested**; only that the service is set to do so |
| A real printer | **Not tested** |

Guesses that a real printer must confirm: how it says that there are too many connections (the bridge handles HTTP errors and a connection that is closed at once), which port takes uploads, whether the slot numbers mean what we think, which names CANVAS uses for materials, where downloads and time-lapses are, and what file details contain. The full list is in [m0-mapping.md](m0-mapping.md#7-to-check-on-the-real-printer).

## Try it without a printer

```sh
go run ./cmd/fakeprinter              # add -canvas, -demo or -status printing
go run . run -config fake.json        # in another terminal
```

with this in `fake.json`:

```json
{"printer": "127.0.0.1", "printer_port": 13030, "upload_ports": [13030]}
```

The tests run with `go test ./...`. `.github/service-test.sh` installs a real service and is only meant for throw-away machines.
