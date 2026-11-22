# Oracle pins

The Go port is checked against these upstream revisions.

| Repo | Commit |
|------|--------|
| OpenDisplay/py-opendisplay | ba993f41c71646ad6bf968163372223a103b19fc (8.2.0) |
| OpenDisplay/opendisplay-protocol | 1080d797341402a96f5240d3c436f0a95c8b2f47 (spec 2.2) |
| OpenDisplay/epaper-dithering | 7.0.1 (PyPI) |
| OpenDisplay/Firmware_Unified | f6d3a831e37f9f8467e894408916698319ef3e06 |

Scripts in this directory generate the golden files under `testdata/`.
Run them with `uv run <script>.py` from this directory.
