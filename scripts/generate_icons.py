from pathlib import Path
from PIL import Image, ImageDraw
import math

ROOT = Path(__file__).resolve().parents[1]
PWA = ROOT / "apps" / "pwa" / "public" / "icons"
NATIVE = ROOT / "apps" / "mobile" / "assets"
PWA.mkdir(parents=True, exist_ok=True)
NATIVE.mkdir(parents=True, exist_ok=True)


def icon(size: int) -> Image.Image:
    image = Image.new("RGB", (size, size), "#033399")
    draw = ImageDraw.Draw(image)
    center = size / 2
    radius = size * 0.27
    width = max(10, int(size * 0.065))
    box = [center - radius, center - radius, center + radius, center + radius]
    cream, light = "#f4f4f0", "#a8c1ff"
    draw.arc(box, 25, 205, fill=cream, width=width)
    draw.arc(box, 205, 385, fill=light, width=width)
    for angle, color in [(25, cream), (205, light)]:
        radians = math.radians(angle)
        x, y = center + radius * math.cos(radians), center + radius * math.sin(radians)
        tangent = angle + 90
        points = []
        for delta, distance in [(0, size * 0.075), (135, size * 0.055), (-135, size * 0.055)]:
            theta = math.radians(tangent + delta)
            points.append((x + distance * math.cos(theta), y + distance * math.sin(theta)))
        draw.polygon(points, fill=color)
    inner = size * 0.105
    draw.rounded_rectangle(
        [center - inner, center - inner, center + inner, center + inner],
        radius=size * 0.035,
        outline=cream,
        width=max(6, int(size * 0.025)),
    )
    draw.line(
        [center - inner * 0.55, center, center + inner * 0.55, center],
        fill=cream,
        width=max(5, int(size * 0.02)),
    )
    return image


for size, name in [(192, "icon-192.png"), (512, "icon-512.png"), (512, "maskable-512.png")]:
    icon(size).save(PWA / name)
for name in ["icon.png", "adaptive-icon.png", "splash-icon.png"]:
    icon(512).save(NATIVE / name)
print("Generated PWA and native icons")
