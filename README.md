# centauri-bambu

Use an Elegoo Centauri Carbon from Bambu Studio: printer profiles, Wi-Fi printing and a control page (Windows, macOS, Linux).

**Status:** the profiles can be used ([how to install them](docs/profiles.md)). The bridge is not built yet, so save the G-code to a USB stick for now. Nothing has been tested on a real printer.

How it will work:

```text
Bambu Studio ──OctoPrint API──> bridge on 127.0.0.1 ──SDCP──> Centauri Carbon
     └── Device tab ──────────> control page (camera, status, cancel, light, CANVAS slots)
```

- **Profiles**: Elegoo's Centauri Carbon profiles translated to Bambu Studio's format.
- **Bridge** (planned): one Go program per operating system that receives the print job from Bambu Studio and sends it to the printer.
- **Control page** (planned): served by the bridge and shown in Bambu Studio's Device tab.

What we found, and what still has to be checked on a real printer: [docs/m0-mapping.md](docs/m0-mapping.md).

## Licence

The code is under MIT ([LICENSE](LICENSE)). The `profiles/` folder comes from ElegooSlicer and is under AGPL-3.0 ([profiles/LICENSE](profiles/LICENSE)).

Not affiliated with Elegoo or Bambu Lab.
