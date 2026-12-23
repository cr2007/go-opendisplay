# Fonts

Except `Inter-Bold.ttf`, these files are unmodified copies of `public/fonts/` in
[usetrmnl/trmnl-framework](https://github.com/usetrmnl/trmnl-framework) at tag v3.4.7
(commit 4f6b617). The package `screen` embeds them.

| Files | Copyright | License |
|-------|-----------|---------|
| `TRMNL12-*.ttf`, `TRMNL16-*.ttf`, `TRMNL21-*.ttf` (v1.002) | Copyright © 2026 Heavyweight Digital Type Foundry s.r.o. | SIL Open Font License 1.1 |
| `Inter.ttf` (Inter Variable) | Copyright 2016 The Inter Project Authors (https://github.com/rsms/inter) | SIL Open Font License 1.1 |
| `Inter-Bold.ttf` (Inter Bold, a static instance of `Inter.ttf`) | Copyright 2016 The Inter Project Authors (https://github.com/rsms/inter) | SIL Open Font License 1.1 |

`OFL.txt` is the license text from `public/fonts/bundles/trmnl/OFL.txt` of the same tag.

To make `Inter-Bold.ttf` again, run this in `screen/fonts`:

```sh
uvx --from fonttools fonttools varLib.instancer --update-name-table -o Inter-Bold.ttf Inter.ttf wght=700 opsz=14
```
