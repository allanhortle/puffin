# /// script
# dependencies = ["fonttools", "pillow"]
# ///
# Makes PuffinIcons.ttf from the Stream Deck's icons, a character for each:
#
#     uv run internal/glyph/build.py
#
# Which character is whose is in glyphs.txt. Add a line there for a new icon,
# with the next number, and never change one: a font already installed knows
# them by it. A pixel is 100 units of 1400, which at 14 points on a Retina
# screen is two of the screen's, so the edges stay sharp.
import pathlib
from PIL import Image
from fontTools.fontBuilder import FontBuilder
from fontTools.pens.ttGlyphPen import TTGlyphPen
here = pathlib.Path(__file__).parent
src, out = here.parent/"daemon"/"icons", here/"PuffinIcons.ttf"
PX, UPEM, ADV, BOTTOM = 100, 1400, 840, -300
def ink(p):
    im = Image.open(p).convert("RGBA"); w, h = im.size
    px = {(x, y): im.getpixel((x, y)) for x in range(w) for y in range(h)}
    light = {k for k, (r, g, b, a) in px.items() if a > 127 and (299*r+587*g+114*b)//1000 >= 128}
    on = light or {k for k, v in px.items() if v[3] > 127}
    x0, y0 = min(x for x, _ in on), min(y for _, y in on)
    w, h = max(x for x, _ in on)-x0+1, max(y for _, y in on)-y0+1
    return {(x-x0+(16-w)//2, y-y0+(16-h)//2) for x, y in on}
def glyph(on):
    edges = {}
    for x, y in on:  # y down; clockwise on screen
        for (n, a, b) in (((x, y-1), (x, y), (x+1, y)), ((x+1, y), (x+1, y), (x+1, y+1)), ((x, y+1), (x+1, y+1), (x, y+1)), ((x-1, y), (x, y+1), (x, y))):
            if n not in on: edges.setdefault(a, []).append(b)
    pen = TTGlyphPen(None)
    while edges:
        start = next(iter(edges)); path = [start]; cur = start; d = None
        while True:
            opts = edges[cur]
            i = 0
            if len(opts) > 1 and d:  # corners that only touch stay two shapes: turn right
                i = next((i for i, o in enumerate(opts) if (o[0]-cur[0], o[1]-cur[1]) == (-d[1], d[0])), 0)
            nxt = opts.pop(i)
            if not opts: del edges[cur]
            d = (nxt[0]-cur[0], nxt[1]-cur[1]); cur = nxt
            if cur == start: break
            path.append(cur)
        n = len(path)
        path = [p for i, p in enumerate(path) if not ((path[i-1][0] == p[0] == path[(i+1) % n][0]) or (path[i-1][1] == p[1] == path[(i+1) % n][1]))]
        pts = [(x*PX, BOTTOM+(16-y)*PX) for x, y in path]
        pen.moveTo(pts[0]); [pen.lineTo(p) for p in pts[1:]]; pen.closePath()
    return pen.glyph()
table = [line.split() for line in (here/"glyphs.txt").read_text().splitlines()]
glyphs = {".notdef": TTGlyphPen(None).glyph(), "space": TTGlyphPen(None).glyph()}
cmap = {32: "space"}
for code, n in table:
    glyphs[n] = glyph(ink(src/f"{n}.png")); cmap[int(code, 16)] = n
fb = FontBuilder(UPEM, isTTF=True)
fb.setupGlyphOrder(list(glyphs)); fb.setupCharacterMap(cmap); fb.setupGlyf(glyphs)
fb.setupHorizontalMetrics({g: (ADV, getattr(fb.font["glyf"][g], "xMin", 0) or 0) for g in glyphs})
fb.setupHorizontalHeader(ascent=1300, descent=-300)
fb.setupNameTable({"familyName": "Puffin Icons", "styleName": "Regular", "uniqueFontIdentifier": "PuffinIcons", "fullName": "Puffin Icons", "psName": "PuffinIcons-Regular", "version": "Version 1.0"})
fb.setupOS2(sTypoAscender=1300, sTypoDescender=-300, usWinAscent=1300, usWinDescent=300); fb.setupPost(isFixedPitch=1)
fb.save(out)
