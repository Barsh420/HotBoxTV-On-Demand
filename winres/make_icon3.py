"""HotBoxTV On Demand app icon, modelled on the HotBoxWEB icon: rounded frame (green ring, dark groove), the same
purple background fade, one cannabis leaf in the logo's colours (violet, neon-green edge) and the logo's sniper
crosshair where the leaflets meet."""
import math, sys
from PIL import Image, ImageDraw, ImageFilter, ImageChops
sys.path.insert(0, __import__('os').path.dirname(__import__('os').path.abspath(__file__)))
from make_icons import crosshair_mask, write_ico

RING = (46, 176, 38)
RING_HI = (120, 240, 100)
GROOVE = (28, 8, 48)
LINE = (58, 22, 98)
BG = (55, 21, 95)            # HotBoxWEB background, sampled
BG_SHEEN = (84, 52, 124)
BG_DARK = (24, 7, 44)
BG_GLOW = (66, 58, 88)
NEON = (57, 255, 20)         # logo "TV" green
LEAF_TIP = (176, 112, 255)   # logo leaf violets
LEAF_BASE = (104, 38, 210)
VEIN = (70, 18, 140)
OUTLINE = (18, 3, 30)
RED = (220, 30, 90)


def rr(n, box, r, w=None):
    m = Image.new('L', (n, n), 0)
    d = ImageDraw.Draw(m)
    if w:
        d.rounded_rectangle(box, radius=r, outline=255, width=w)
    else:
        d.rounded_rectangle(box, radius=r, fill=255)
    return m


def blob(n, draw_fn, blur):
    """Soft shape drawn at quarter size, blurred, scaled up (cheap wide glows)."""
    q = max(8, n // 4)
    m = Image.new('L', (q, q), 0)
    draw_fn(ImageDraw.Draw(m), q)
    return m.filter(ImageFilter.GaussianBlur(blur * q)).resize((n, n), Image.BICUBIC)


def background(S):
    img = Image.new('RGB', (S, S), BG)
    # lighter streak across the upper part (slightly rising to the right), as in HotBoxWEB
    sheen = blob(S, lambda d, q: d.polygon([(0, q * .22), (q, q * .10), (q, q * .26), (0, q * .40)], fill=255), .07)
    img = Image.composite(Image.new('RGB', (S, S), BG_SHEEN), img, sheen.point(lambda v: v * 235 // 255))
    # darker lower half and corners
    low = Image.linear_gradient('L').resize((S, S)).point(lambda v: max(0, v - 120) * 255 // 135)
    img = Image.composite(Image.new('RGB', (S, S), BG_DARK), img, low)
    # soft lavender-grey glow at the bottom centre
    glow = blob(S, lambda d, q: d.ellipse([q * .18, q * .74, q * .82, q * 1.04], fill=255), .07)
    img = Image.composite(Image.new('RGB', (S, S), BG_GLOW), img, glow.point(lambda v: v * 210 // 255))
    # vignette on the sides
    vig = blob(S, lambda d, q: (d.rectangle([0, 0, q * .07, q], fill=255), d.rectangle([q * .93, 0, q, q], fill=255)), .06)
    img = Image.composite(Image.new('RGB', (S, S), BG_DARK), img, vig.point(lambda v: v * 150 // 255))
    return img


def frame(S, small):
    m = round(.0215 * S)
    rad = .155 * S
    img = Image.new('RGBA', (S, S), (0, 0, 0, 0))
    outer = rr(S, [m, m, S - 1 - m, S - 1 - m], rad)
    img.paste(background(S), (0, 0), outer)
    ring_w = max(2, round((.034 if small else .0175) * S))
    ring = rr(S, [m, m, S - 1 - m, S - 1 - m], rad, w=ring_w)
    img.paste(Image.new('RGB', (S, S), RING), (0, 0), ring)
    if not small:
        hi = ImageChops.multiply(ring, Image.linear_gradient('L').rotate(180).resize((S, S)).point(lambda v: max(0, v - 150) * 2))
        img.paste(Image.new('RGB', (S, S), RING_HI), (0, 0), hi)
        lw, gw = max(1, round(.008 * S)), max(1, round(.012 * S))
        i1 = m + ring_w
        img.paste(Image.new('RGB', (S, S), LINE), (0, 0), rr(S, [i1, i1, S - 1 - i1, S - 1 - i1], rad - ring_w, w=lw))
        i2 = i1 + lw
        g = rr(S, [i2, i2, S - 1 - i2, S - 1 - i2], rad - ring_w - lw, w=gw).filter(ImageFilter.GaussianBlur(gw * .35))
        img.paste(Image.new('RGB', (S, S), GROOVE), (0, 0), g)
    inner = rr(S, [m + ring_w, m + ring_w, S - 1 - m - ring_w, S - 1 - m - ring_w], rad - ring_w)
    return img, inner


def leaflet_pts(B, ang, L, W, teeth, grow=0.0):
    """Serrated lance-shaped leaflet from B pointing at angle ang (0 = up), length L, max half-width W."""
    ux, uy = math.sin(ang), -math.cos(ang)
    nx, ny = -uy, ux
    def h(t):
        return W * (math.sin(math.pi * min(1, t) ** .75) ** 1.15)
    def P(t, s):
        return (B[0] + ux * t * L + nx * s, B[1] + uy * t * L + ny * s)
    left, right = [], []
    for side, out in ((1, right), (-1, left)):
        out.append(P(0, side * (W * .05 + grow)))
        for i in range(teeth):
            t0, t1 = .06 + .9 * i / teeth, .06 + .9 * (i + 1) / teeth
            out.append(P(t0 + (t1 - t0) * .15, side * (h(t0) * .86 + grow)))
            out.append(P(t1 + (t1 - t0) * .25, side * (h(t1) * 1.10 + grow)))   # tooth points toward the tip
            out.append(P(t1, side * (h(t1) * .84 + grow)))
    tip = P(1 + grow / L * 1.6, 0)
    return right + [tip] + left[::-1]


def leaf_masks(S, small):
    B = (S * .5, S * .69)                    # where the leaflets meet (the crosshair sits here)
    specs = [(0, .57, .062), (31, .48, .056), (-31, .48, .056), (61, .38, .047), (-61, .38, .047),
             (100, .22, .034), (-100, .22, .034)]
    teeth = 6 if small else 11
    def mask(grow):
        m = Image.new('L', (S, S), 0)
        d = ImageDraw.Draw(m)
        for a, L, W in specs:
            d.polygon(leaflet_pts(B, math.radians(a), L * S, W * S, teeth, grow), fill=255)
        # stem
        w = S * .016 + grow
        d.polygon([(B[0] - w, B[1]), (B[0] + w, B[1]), (B[0] + w * .7, S * .82 + grow), (B[0] - w * .7, S * .82 + grow)], fill=255)
        return m
    veins = Image.new('L', (S, S), 0)
    vd = ImageDraw.Draw(veins)
    for a, L, W in specs:
        ang = math.radians(a)
        vd.line([B, (B[0] + math.sin(ang) * L * S * .93, B[1] - math.cos(ang) * L * S * .93)], fill=255, width=max(1, int(S * .007)))
    return B, specs, mask(0), mask(S * .012), mask(S * .021), veins


def render(size):
    small = size <= 32
    ss = 8 if size <= 64 else (4 if size <= 256 else 2)
    S = size * ss
    img, inner = frame(S, small)
    B, specs, fillm, greenm, outm, veins = leaf_masks(S, small)

    art = Image.new('RGBA', (S, S), (0, 0, 0, 0))
    if not small:  # neon glow round the leaf
        gl = outm.resize((S // 4, S // 4)).filter(ImageFilter.GaussianBlur(S * .012)).resize((S, S), Image.BICUBIC)
        art.paste(Image.new('RGBA', (S, S), NEON + (255,)), (0, 0), gl.point(lambda v: v * 120 // 255))
        sh = outm.resize((S // 4, S // 4)).filter(ImageFilter.GaussianBlur(S * .006)).resize((S, S), Image.BICUBIC)
        shadow = Image.new('L', (S, S), 0)
        shadow.paste(sh, (0, int(S * .016)))
        art.paste(Image.new('RGBA', (S, S), (6, 0, 12, 255)), (0, 0), shadow.point(lambda v: v * 170 // 255))
    art.paste(Image.new('RGB', (S, S), OUTLINE), (0, 0), outm)
    art.paste(Image.new('RGB', (S, S), NEON), (0, 0), greenm)
    # violet fill: light at the tips, deeper toward the middle
    dist = Image.radial_gradient('L').resize((int(S * 1.25), int(S * 1.25)))
    fill = Image.new('L', (S, S), 255)
    fill.paste(dist, (int(B[0] - S * .625), int(B[1] - S * .625)))
    col = Image.composite(Image.new('RGB', (S, S), LEAF_TIP), Image.new('RGB', (S, S), LEAF_BASE), fill.point(lambda v: min(255, int(v * 1.9))))
    art.paste(col, (0, 0), fillm)
    if not small:
        art.paste(Image.new('RGB', (S, S), VEIN), (0, 0), ImageChops.multiply(veins, fillm))
        # the logo's red glow where the leaflets meet
        red = Image.new('L', (S // 4, S // 4), 0)
        ImageDraw.Draw(red).ellipse([B[0] / 4 - S * .06, B[1] / 4 - S * .05, B[0] / 4 + S * .06, B[1] / 4 + S * .03], fill=255)
        red = red.filter(ImageFilter.GaussianBlur(S * .02)).resize((S, S), Image.BICUBIC)
        art.paste(Image.new('RGB', (S, S), RED), (0, 0), ImageChops.multiply(red.point(lambda v: v * 150 // 255), fillm))

    # the sniper crosshair at the heart of the leaf
    cs = int(S * (.74 if small else .68))
    k = dict(R=.29, t=.085 if small else .048, tick_in=.13, tick_out=.48, tw=.085 if small else .048, dot=.05 if small else .042)
    cx, cy = int(B[0] - cs / 2), int(S * (.565 if small else .555) - cs / 2)
    if not small:
        g = crosshair_mask(cs // 4, k, .03).filter(ImageFilter.GaussianBlur(cs * .006)).resize((cs, cs), Image.BICUBIC)
        art.paste(Image.new('RGB', (cs, cs), NEON), (cx, cy), g.point(lambda v: v * 90 // 255))
    art.paste(Image.new('RGB', (cs, cs), OUTLINE), (cx, cy), crosshair_mask(cs, k, .045 if small else .028))
    art.paste(Image.new('RGB', (cs, cs), NEON), (cx, cy), crosshair_mask(cs, k, 0))

    art.putalpha(ImageChops.multiply(art.split()[3], inner))
    img.alpha_composite(art)
    return img.resize((size, size), Image.LANCZOS)


if __name__ == '__main__':
    out = sys.argv[1]
    for s in [16, 20, 24, 32, 40, 48, 51, 64, 72, 96, 128, 144, 192, 256, 512, 1024]:
        render(s).save(f'{out}/v3_{s}.png')
