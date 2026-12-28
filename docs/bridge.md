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
| `run` | Runs in the terminal window instead of as a service |

**macOS** can block the program the first time because it is not signed: allow it under **System Settings > Privacy & Security**. It can also ask if `centauri-bambu` may find devices on the local network. Say yes; without it the printer looks offline.

## Print

Slice, then choose **Print** and pick one:

- **Upload** sends the file. Start it on the printer's screen.
- **Print** sends the file and starts it.

**On a Mac with Bambu Studio 02.09.02:** press **⌘J** once after you open Bambu Studio, before you print. Otherwise printing stops with "Unknown C++ exception". This is a bug in Bambu Studio (its upload window is created in the wrong thread). It was seen in 02.09.02.62; the source of 02.09.02.65 has the same code and 02.09.01.70 does not. If you got the error, restart Bambu Studio.

The **Device** tab shows a simple status page:

![Status page in the Device tab](img/device-tab-bridge.png)

If something is wrong, Bambu Studio shows why:

![Error in Bambu Studio when the printer is busy](img/bambu-busy-error.png)

### CANVAS

**One filament:** the bridge uses the slot with the same material and colour as in Bambu Studio. If no colour matches it uses the only slot with that material. If there is no such slot, or several, nothing is sent and the error says what to do.

**Several filaments:** "Print" is not supported yet and nothing is sent. Use "Upload" and start the file on the printer's screen.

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
| `bed_leveling` | `true` | Level the bed before each print |
| `timelapse` | `false` | Let the printer record a time-lapse |

## What it does with a job

1. Receives the file and removes `M639` and `M73 E…` lines, which only Bambu's printers know.
2. Refuses files that are not `.gcode` or not sliced for the Centauri Carbon.
3. Checks that the printer answers and is idle.
4. Uploads in 1 MiB pieces with an MD5 checksum, on port 80 first and 3030 if that does not work.
5. For "Print": starts it and waits for the printer's answer. If no answer comes, it does **not** send the command again; it checks whether the printer is printing.

It keeps one connection to the printer, because the printer only accepts a few. The log has a warning for firmware other than V1.4.49, and the status page shows it too.

**Security:** the bridge only listens on `127.0.0.1`, so other computers cannot reach it, and it refuses calls from web pages. Any program on your computer can use it. The printer's own protocol has no password or encryption.

## What was tested

| Test | Result |
|---|---|
| Upload, start, busy, offline, damaged file (MD5), refused connection, no answer, strange answer, cancelled upload, CANVAS slots | Against the fake printer, in CI on Windows, macOS and Linux |
| Install, print through the service, uninstall | In CI on Windows, macOS and Linux |
| "Print", the busy error and the Device tab in Bambu Studio 02.09.02.62 | On macOS, with the ⌘J step above |
| Bambu Studio on Windows and Linux | **Not tested** |
| Starting again after a restart of the computer | **Not tested**; only that the service is set to do so |
| A real printer | **Not tested** |

Guesses that a real printer must confirm: how it says that there are too many connections (the bridge handles HTTP errors and a connection that is closed at once), which port takes uploads, and whether the slot numbers mean what we think. The full list is in [m0-mapping.md](m0-mapping.md#7-to-check-on-the-real-printer).

## Try it without a printer

```sh
go run ./cmd/fakeprinter              # add -canvas or -status printing
go run . run -config fake.json        # in another terminal
```

with this in `fake.json`:

```json
{"printer": "127.0.0.1", "printer_port": 13030, "upload_ports": [13030]}
```

The tests run with `go test ./...`. `.github/service-test.sh` installs a real service and is only meant for throw-away machines.
