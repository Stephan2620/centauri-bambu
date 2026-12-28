# centauri-bambu

Use an Elegoo Centauri Carbon from Bambu Studio: printer profiles, Wi-Fi printing and a control page (Windows, macOS, Linux).

**Status:** the [profiles](docs/profiles.md) and the [bridge](docs/bridge.md) are built and tested against a fake printer. **Nothing has been tested on a real printer yet.** Watch the first prints closely.

How it works:

```text
Bambu Studio ──OctoPrint API──> bridge on 127.0.0.1 ──SDCP──> Centauri Carbon
     └── Device tab ──────────> control page (camera, status, cancel, light, CANVAS slots)
```

- **Profiles**: Elegoo's Centauri Carbon profiles translated to Bambu Studio's format.
- **Bridge**: one Go program per operating system that receives the print job from Bambu Studio and sends it to the printer. One filament per print for now; prints with several filaments can be uploaded and started on the printer.
- **Control page** (planned; a simple status page for now): served by the bridge and shown in Bambu Studio's Device tab.

What we found, and what still has to be checked on a real printer: [docs/m0-mapping.md](docs/m0-mapping.md).

## Licence

The code is under MIT ([LICENSE](LICENSE)). The `profiles/` folder comes from ElegooSlicer and is under AGPL-3.0 ([profiles/LICENSE](profiles/LICENSE)).

Not affiliated with Elegoo or Bambu Lab.
