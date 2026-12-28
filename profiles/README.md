# Profiles

Everything in this folder is licensed under **AGPL-3.0** ([LICENSE](LICENSE)), not MIT. It comes from Elegoo's profiles in [ElegooSlicer](https://github.com/ELEGOO-3D/ElegooSlicer), which builds on OrcaSlicer, Bambu Studio and PrusaSlicer.

| Folder | Content |
|---|---|
| `elegoo/` | Unchanged copies of the Centauri Carbon presets and their parents from `resources/profiles/Elegoo`, commit [`2d507e3`](https://github.com/ELEGOO-3D/ElegooSlicer/tree/2d507e39a96ab9562b35d06b23ef5df8fe613297/resources/profiles/Elegoo) (version 1.5.3) |
| `extra/` | Three "Standard Support" process presets that change Elegoo's presets |
| `bambu/` | **Generated** for Bambu Studio. Do not edit by hand; run `go run ./cmd/convert-profiles` |

What the converter changes, and how to import the result: [docs/profiles.md](../docs/profiles.md).
