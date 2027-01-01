"""Base helpers (crosshair shape, .ico writer) used by make_icon3.py, which draws the app icon.
   Run:  python winres/make_icon3.py <output folder>   (needs Pillow)"""
"""HotBoxTV app icon: the logo's crosshair, close up, in the style of the reference note icon
(rounded square, glowing purple background, neon-green border, lavender symbol with a green outline)."""
import io, math, struct, sys
from PIL import Image, ImageDraw, ImageFilter, ImageChops

GREEN = (57, 255, 20)        # the logo's "TV" green #39FF14
LAV_TOP = (170, 98, 250)     # the logo's leaf violets
LAV_BOT = (140, 66, 238)
BG_CENTER = (66, 38, 108)    # the logo icon's background: purple top, slate, dark green bottom
BG_MID = (38, 26, 64)
BG_EDGE_TOP = (36, 49, 59)
BG_EDGE_BOT = (13, 37, 27)


def lerp(a, b, t):
    return tuple(int(round(a[i] + (b[i] - a[i]) * t)) for i in range(len(a)))


def radial_bg(n):
    """Background gradient at n x n (drawn small, upscaled: it's smooth)."""
    m = 128
    im = Image.new('RGB', (m, m))
    px = im.load()
    for y in range(m):
        for x in range(m):
            dx, dy = (x + .5) / m - .5, (y + .5) / m - .44
            d = min(1.0, math.hypot(dx, dy) / .72)
            edge = lerp(BG_EDGE_TOP, BG_EDGE_BOT, (y + .5) / m)
            if d < .45:
                c = lerp(BG_CENTER, BG_MID, d / .45)
            else:
                c = lerp(BG_MID, edge, min(1, (d - .45) / .55) ** .8)
            px[x, y] = c
    return im.resize((n, n), Image.BICUBIC)


def vgrad(n, top, bot):
    g = Image.linear_gradient('L').resize((n, n))
    return Image.composite(Image.new('RGB', (n, n), bot), Image.new('RGB', (n, n), top), g)


def crosshair_mask(n, k, grow):
    """Union of the crosshair parts at canvas n, k = geometry dict (fractions), grown by `grow` (fraction)."""
    m = Image.new('L', (n, n), 0)
    d = ImageDraw.Draw(m)
    c = n / 2
    R, t, g = k['R'] * n, k['t'] * n, grow * n
    # ring
    ro, ri = R + t / 2 + g, R - t / 2 - g
    d.ellipse([c - ro, c - ro, c + ro, c + ro], fill=255)
    if ri > 0:
        d.ellipse([c - ri, c - ri, c + ri, c + ri], fill=0)
    # four ticks through the ring (gap in the middle), rounded ends
    a, b, w = k['tick_in'] * n - g, k['tick_out'] * n + g, k['tw'] * n / 2 + g
    rad = w
    for (x0, y0, x1, y1) in [(c - w, c - b, c + w, c - a), (c - w, c + a, c + w, c + b),
                             (c - b, c - w, c - a, c + w), (c + a, c - w, c + b, c + w)]:
        d.rounded_rectangle([x0, y0, x1, y1], radius=rad, fill=255)
    # centre dot
    r = k['dot'] * n + g
    d.ellipse([c - r, c - r, c + r, c + r], fill=255)
    return m


def render(size):
    small = size <= 32
    ss = 8 if size <= 64 else (4 if size <= 256 else 2)
    n = size * ss
    if small:  # bolder, simpler at tiny sizes so it stays readable
        k = dict(R=.255, t=.105, tick_in=.12, tick_out=.43, tw=.105, dot=.075)
        border, outline, radius = .085, .055, .2
    else:
        k = dict(R=.255, t=.078, tick_in=.11, tick_out=.415, tw=.078, dot=.062)
        border, outline, radius = .042, .036, .18

    # rounded-square badge
    shape = Image.new('L', (n, n), 0)
    ImageDraw.Draw(shape).rounded_rectangle([0, 0, n - 1, n - 1], radius=radius * n, fill=255)
    img = radial_bg(n)

    q = max(16, n // 4)  # glows at quarter size
    if not small:
        # soft green glow inside the border
        ring = Image.new('L', (q, q), 0)
        ImageDraw.Draw(ring).rounded_rectangle([0, 0, q - 1, q - 1], radius=radius * q, outline=255, width=max(1, int(.06 * q)))
        ring = ring.filter(ImageFilter.GaussianBlur(.05 * q)).resize((n, n), Image.BICUBIC)
        img = Image.composite(Image.new('RGB', (n, n), GREEN), img, ring.point(lambda v: int(v * .38)))
        # purple glow behind the symbol
        halo = crosshair_mask(q, k, .03).filter(ImageFilter.GaussianBlur(.06 * q)).resize((n, n), Image.BICUBIC)
        img = Image.composite(Image.new('RGB', (n, n), (150, 76, 246)), img, halo.point(lambda v: int(v * .5)))
        # green glow around the symbol's outline
        gl = crosshair_mask(q, k, outline + .008).filter(ImageFilter.GaussianBlur(.02 * q)).resize((n, n), Image.BICUBIC)
        img = Image.composite(Image.new('RGB', (n, n), GREEN), img, gl.point(lambda v: int(v * .32)))

    # symbol: green outline, lavender fill with a soft darker inner edge
    outer = crosshair_mask(n, k, outline)
    inner = crosshair_mask(n, k, 0)
    img = Image.composite(Image.new('RGB', (n, n), GREEN), img, outer)
    fill = vgrad(n, LAV_TOP, LAV_BOT)
    if not small:
        shade = ImageChops.subtract(inner, inner.resize((q, q)).filter(ImageFilter.GaussianBlur(.012 * q)).resize((n, n), Image.BICUBIC))
        fill = Image.composite(Image.new('RGB', (n, n), (112, 48, 212)), fill, shade.point(lambda v: min(255, v * 2)))
    img = Image.composite(fill, img, inner)

    # neon border with a thin darker line just inside it
    bw = border * n
    bmask = Image.new('L', (n, n), 0)
    bd = ImageDraw.Draw(bmask)
    bd.rounded_rectangle([0, 0, n - 1, n - 1], radius=radius * n, fill=255)
    bd.rounded_rectangle([bw, bw, n - 1 - bw, n - 1 - bw], radius=max(1, radius * n - bw), fill=0)
    img = Image.composite(Image.new('RGB', (n, n), GREEN), img, bmask)
    if not small:
        lw = .008 * n
        line = Image.new('L', (n, n), 0)
        ImageDraw.Draw(line).rounded_rectangle([bw, bw, n - 1 - bw, n - 1 - bw], radius=max(1, radius * n - bw), outline=255, width=max(1, int(lw)))
        img = Image.composite(Image.new('RGB', (n, n), (24, 110, 10)), img, line.point(lambda v: int(v * .6)))

    out = img.convert('RGBA')
    out.putalpha(shape)
    return out.resize((size, size), Image.LANCZOS)


def png_bytes(im):
    b = io.BytesIO()
    im.save(b, 'PNG')
    return b.getvalue()


def write_ico(path, images):
    blobs = [png_bytes(im) for im in images]
    hdr = struct.pack('<HHH', 0, 1, len(images))
    off = 6 + 16 * len(images)
    ents = b''
    for im, bl in zip(images, blobs):
        w = im.width if im.width < 256 else 0
        ents += struct.pack('<BBBBHHII', w, w, 0, 0, 1, 32, len(bl), off)
        off += len(bl)
    with open(path, 'wb') as f:
        f.write(hdr + ents + b''.join(blobs))


if __name__ == '__main__':
    outdir = sys.argv[1]
    sizes = [16, 20, 24, 32, 40, 48, 64, 72, 96, 128, 144, 192, 256, 512, 1024]
    for s in sizes:
        im = render(s)
        im.save(f'{outdir}/icon_{s}.png')
        print('rendered', s, flush=True)
