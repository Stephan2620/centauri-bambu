# centauri-bambu

Use an Elegoo Centauri Carbon from Bambu Studio: printer profiles, Wi-Fi printing and a control page (Windows, macOS, Linux).

**Status: mapping only (milestone M0). There is nothing to install yet.**

How it will work:

```text
Bambu Studio ──OctoPrint API──> bridge on 127.0.0.1 ──SDCP──> Centauri Carbon
     └── Device tab ──────────> control page (camera, status, cancel, light, CANVAS slots)
```

- **Profiles**: Elegoo's Centauri Carbon profiles translated to Bambu Studio's format.
- **Bridge**: one Go program per operating system that receives the print job from Bambu Studio and sends it to the printer.
- **Control page**: served by the bridge and shown in Bambu Studio's Device tab.

What we found, and what still has to be checked on a real printer: [docs/m0-mapping.md](docs/m0-mapping.md).

## Licence

Planned: the bridge code under MIT, and profiles derived from ElegooSlicer/OrcaSlicer in their own folder under those projects' licence, AGPL-3.0. The licence files are added together with the first code and profiles.

Not affiliated with Elegoo or Bambu Lab.
