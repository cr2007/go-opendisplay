"""Write the deterministic benchmark source image (1600x1200 RGB, photo-like)."""
import numpy as np
from PIL import Image, ImageDraw

W, H = 1600, 1200
rng = np.random.default_rng(20261122)
y, x = np.mgrid[0:H, 0:W].astype(np.float32)
r = 128 + 100 * np.sin(x / 180.0) * np.cos(y / 260.0)
g = 128 + 100 * np.sin((x + y) / 300.0)
b = 255 * (y / H)
img = np.stack([r, g, b], axis=-1) + rng.normal(0, 12, (H, W, 3))
im = Image.fromarray(np.clip(img, 0, 255).astype(np.uint8), "RGB")
d = ImageDraw.Draw(im)
for i in range(24):
    x0, y0 = int(rng.integers(0, W - 200)), int(rng.integers(0, H - 150))
    d.ellipse([x0, y0, x0 + int(rng.integers(40, 200)), y0 + int(rng.integers(40, 150))],
              fill=tuple(int(v) for v in rng.integers(0, 256, 3)))
for row in range(12):
    d.rectangle([60, 60 + row * 30, 60 + int(rng.integers(300, 900)), 72 + row * 30], fill=(0, 0, 0))
im.save("../../testdata/bench/photo.png", optimize=True)
print(im.size)
