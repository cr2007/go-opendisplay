# Oracle pins

The Go port is checked against these upstream revisions.

| Repo | Commit |
|------|--------|
| OpenDisplay/py-opendisplay | 2fd28259887077e97e8ffaeaad1fb2d662e48a4c (8.16.0) |
| OpenDisplay/opendisplay-protocol | 1080d797341402a96f5240d3c436f0a95c8b2f47 (spec 2.2) |
| OpenDisplay/epaper-dithering | 7.1.0 (PyPI) |
| OpenDisplay/Firmware_Unified | f6d3a831e37f9f8467e894408916698319ef3e06 |

Scripts in this directory generate the golden files under `testdata/`.
Run them with `uv run <script>.py` from this directory.
