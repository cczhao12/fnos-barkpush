"""重建应用图标：红底白铃铛，一次产出包里和界面里要用的所有尺寸。

用法：在仓库根目录执行 python3 tools/make_icon.py
依赖：Pillow（pip install pillow）
"""
from PIL import Image, ImageDraw
import math
from pathlib import Path

S = 1024
SS = 4

img = Image.new("RGBA", (S * SS, S * SS), (0, 0, 0, 0))

# 红色渐变底
top = (255, 98, 86)
bottom = (212, 24, 28)
grad = Image.new("RGB", (1, S * SS))
gd = ImageDraw.Draw(grad)
for y in range(S * SS):
    k = y / (S * SS - 1)
    gd.point((0, y), fill=(
        int(top[0] + (bottom[0] - top[0]) * k),
        int(top[1] + (bottom[1] - top[1]) * k),
        int(top[2] + (bottom[2] - top[2]) * k),
    ))
grad = grad.resize((S * SS, S * SS))

mask = Image.new("L", (S * SS, S * SS), 0)
ImageDraw.Draw(mask).rounded_rectangle(
    [0, 0, S * SS - 1, S * SS - 1], radius=int(S * SS * 0.225), fill=255)
img.paste(grad, (0, 0), mask)

d = ImageDraw.Draw(img)
w = (255, 255, 255, 255)


def sc(v):
    return int(v * SS)


# 铃铛轮廓：上半圆穹 + 两侧外张 + 底部横梁
cx, cy, rx, ry = 512, 466, 148, 152
pts = []
for a in range(180, 361, 2):
    rad = math.radians(a)
    pts.append((cx + rx * math.cos(rad), cy + ry * math.sin(rad)))
pts += [(700, 596), (716, 636), (308, 636), (324, 596)]
d.polygon([(sc(x), sc(y)) for x, y in pts], fill=w)

# 底部横梁（带圆角）
d.rounded_rectangle([sc(292), sc(604), sc(732), sc(678)], radius=sc(32), fill=w)

# 顶部小提环
d.ellipse([sc(484), sc(276), sc(540), sc(332)], fill=w)

# 铃舌
d.ellipse([sc(480), sc(694), sc(544), sc(758)], fill=w)

img = img.resize((S, S), Image.LANCZOS)

out = Path(__file__).resolve().parent.parent / "fpk"
img.save(out / "ICON_256.PNG")
img.resize((256, 256), Image.LANCZOS).save(out / "app/ui/images/icon_256.png")
img.resize((64, 64), Image.LANCZOS).save(out / "ICON.PNG")
img.resize((64, 64), Image.LANCZOS).save(out / "app/ui/images/icon_64.png")
img.resize((256, 256), Image.LANCZOS).save(out / "app/www/icon.png")
(out.parent / "docs").mkdir(exist_ok=True)
img.resize((256, 256), Image.LANCZOS).save(out.parent / "docs/icon-preview.png")
print("icon done")
