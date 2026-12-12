#!/usr/bin/env python3
"""Strobe and mosaic videos from one finished lab run (model x style matrix).

Reads <run>/img/<flow>__<model>__<style>.png and writes an MP4 (optionally a
GIF next to it) through ffmpeg. Modes:

  single  one window flipping through models (--style) or styles (--model)
  strip   1xN windows, one model, all styles paged N at a time
  grid    RxC grid, rows = models, columns = styles, paged through the matrix
  wall    RxC wall with continuous motion: rows, cols, zigzag, snake-in,
          snake-out, diagonal

Usage examples are in docs/lab.md ("Stroboskop a mozaiky z běhu").
"""
import argparse
import json
import math
import shutil
import subprocess
import sys
from pathlib import Path

from PIL import Image, ImageDraw, ImageFont

ASPECT = 1344 / 768  # height / width of lab outputs


def parse_args():
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("run", type=Path, help="lab run directory, e.g. build/lab/20261209-051237")
    p.add_argument("mode", choices=["single", "strip", "grid", "wall"])
    p.add_argument("-o", "--out", type=Path, help="output .mp4 (default <run>/strobe/<mode>-....mp4)")
    p.add_argument("--flow", help="flow prefix to use when the run has several (repose, img2img, ...)")
    p.add_argument("--models", help="comma list: subset and order of models")
    p.add_argument("--styles", help="comma list: subset and order of styles (baseline = no style)")
    p.add_argument("--no-baseline", action="store_true", help="leave out the unstyled cell")
    p.add_argument("--across", choices=["models", "styles"], help="single: what flips")
    p.add_argument("--model", help="single --across styles / strip: the model")
    p.add_argument("--style", help="single --across models: the style")
    p.add_argument("--with-ref", action="store_true", help="single: start with the reference photo")
    p.add_argument("--rows", type=int, help="grid/wall rows (default grid 5, wall 10)")
    p.add_argument("--cols", type=int, help="strip/grid/wall columns (default strip 5, grid 5, wall 10)")
    p.add_argument("--anim", default="rows",
                   choices=["rows", "cols", "zigzag", "snake-in", "snake-out", "diagonal"],
                   help="wall: motion mode")
    p.add_argument("--hold", type=float, default=0.4, help="seconds one picture/page stays (strobe modes)")
    p.add_argument("--speed", type=float, default=1.0, help="wall: tiles per second the rows/cols travel")
    p.add_argument("--wave", type=float, default=2.0, help="wall: seconds one flip wave takes to cross the wall")
    p.add_argument("--loops", type=int, default=1, help="repeat the whole animation N times")
    p.add_argument("--width", type=int, default=1080, help="output width in px (tiles are fitted to it)")
    p.add_argument("--fps", type=int, default=30)
    p.add_argument("--labels", choices=["auto", "on", "off"], default="auto")
    p.add_argument("--gap", type=int, default=0, help="px between tiles")
    p.add_argument("--gif", action="store_true", help="also write a GIF next to the MP4")
    return p.parse_args()


# ---------- matrix ----------

def load_matrix(a):
    img_dir = a.run / "img"
    if not img_dir.is_dir():
        sys.exit(f"{img_dir} does not exist")
    cells = {}
    flows = set()
    for f in sorted(img_dir.glob("*.png")):
        parts = f.stem.split("__", 2)
        if len(parts) != 3:
            continue
        flow, model, style = parts[0], parts[1], parts[2].lstrip("_")
        flows.add(flow)
        if a.flow and flow != a.flow:
            continue
        cells[(model, style)] = f
    if a.flow is None and len(flows) > 1:
        sys.exit(f"run has several flows {sorted(flows)}, pick one with --flow")
    if not cells:
        sys.exit("no images found")

    spec = {}
    if (a.run / "spec.json").exists():
        spec = json.loads((a.run / "spec.json").read_text())
    have_m = {m for m, _ in cells}
    have_s = {s for _, s in cells}
    models = [m for m in spec.get("models", []) if m in have_m] + sorted(have_m - set(spec.get("models", [])))
    styles = ["baseline"] if "baseline" in have_s else []
    styles += [s for s in spec.get("styles", []) if s in have_s and s != "baseline"]
    styles += sorted(have_s - set(styles))
    if a.models:
        models = [m for m in a.models.split(",") if m in have_m]
    if a.styles:
        styles = [s for s in a.styles.split(",") if s in have_s]
    if a.no_baseline:
        styles = [s for s in styles if s != "baseline"]
    if not models or not styles:
        sys.exit("model/style filter left nothing")
    return cells, models, styles, spec


class Tiles:
    """Resized, optionally labelled tiles, cached per (model, style)."""

    def __init__(self, cells, w, labels):
        self.cells, self.w, self.h, self.labels = cells, w, round(w * ASPECT), labels
        self.cache = {}
        size = max(10, w // 11)
        try:
            self.font = ImageFont.load_default(size=size)
        except TypeError:
            self.font = ImageFont.load_default()

    def get(self, model, style, label=None):
        key = (model, style, label)
        if key not in self.cache:
            path = self.cells.get((model, style))
            if path is None:
                im = Image.new("RGB", (self.w, self.h), (40, 40, 40))
            else:
                im = Image.open(path).convert("RGB").resize((self.w, self.h), Image.LANCZOS)
            if self.labels and label:
                self.caption(im, label)
            self.cache[key] = im
        return self.cache[key]

    def image(self, path, label=None):
        im = Image.open(path).convert("RGB")
        im = fit(im, self.w, self.h)
        if self.labels and label:
            self.caption(im, label)
        return im

    def caption(self, im, text):
        d = ImageDraw.Draw(im, "RGBA")
        bbox = d.textbbox((0, 0), text, font=self.font)
        th = bbox[3] - bbox[1]
        pad = max(3, th // 3)
        d.rectangle([0, im.height - th - 2 * pad, im.width, im.height], fill=(0, 0, 0, 150))
        d.text((pad, im.height - th - pad - bbox[1]), text, font=self.font, fill=(255, 255, 255))


def fit(im, w, h):
    """Cover-crop to w x h."""
    s = max(w / im.width, h / im.height)
    im = im.resize((math.ceil(im.width * s), math.ceil(im.height * s)), Image.LANCZOS)
    x, y = (im.width - w) // 2, (im.height - h) // 2
    return im.crop((x, y, x + w, y + h))


def even(n):
    return n - n % 2


def label_name(style):
    return "bez stylu" if style == "baseline" else style


# ---------- video writer ----------

class Writer:
    def __init__(self, out, w, h, fps):
        self.w, self.h = w, h
        self.p = subprocess.Popen(
            ["ffmpeg", "-loglevel", "error", "-y", "-f", "rawvideo", "-pix_fmt", "rgb24",
             "-s", f"{w}x{h}", "-r", str(fps), "-i", "-", "-c:v", "libx264", "-preset", "medium",
             "-crf", "18", "-pix_fmt", "yuv420p", "-movflags", "+faststart", str(out)],
            stdin=subprocess.PIPE)
        self.frames = 0

    def put(self, im, times=1):
        b = im.tobytes()
        for _ in range(times):
            self.p.stdin.write(b)
            self.frames += 1

    def close(self):
        self.p.stdin.close()
        if self.p.wait() != 0:
            sys.exit("ffmpeg failed")


def canvas(rows, cols, tw, th, gap):
    return Image.new("RGB", (even(cols * tw + (cols - 1) * gap), even(rows * th + (rows - 1) * gap)), (0, 0, 0))


def grid_frame(rows, cols, tw, th, gap, tile_at):
    c = canvas(rows, cols, tw, th, gap)
    for i in range(rows):
        for j in range(cols):
            c.paste(tile_at(i, j), (j * (tw + gap), i * (th + gap)))
    return c


# ---------- modes ----------

def run_single(a, cells, models, styles, spec):
    across = a.across or ("styles" if a.model else "models")
    tw = even(min(a.width, 768))
    t = Tiles(cells, tw, a.labels != "off")
    seq = []
    if a.with_ref and spec.get("refFile") and Path(spec["refFile"]).exists():
        seq.append(t.image(spec["refFile"], "originál"))
    if across == "styles":
        m = a.model or models[0]
        seq += [t.get(m, s, f"{m} · {label_name(s)}") for s in styles]
    else:
        s = a.style or ("baseline" if "baseline" in styles else styles[0])
        seq += [t.get(m, s, f"{m} · {label_name(s)}") for m in models]
    hold = max(1, round(a.hold * a.fps))
    return seq[0].size, lambda put: [put(im, hold) for _ in range(a.loops) for im in seq]


def paged(a, cells, models, styles, rows, cols, labels_default):
    gap = a.gap
    tw = even((a.width - (cols - 1) * gap) // cols)
    th = round(tw * ASPECT)
    t = Tiles(cells, tw, a.labels == "on" or (a.labels == "auto" and labels_default))
    s_pages = math.ceil(len(styles) / cols)
    m_pages = math.ceil(len(models) / rows)
    hold = max(1, round(a.hold * a.fps))

    def frames(put):
        for _ in range(a.loops):
            for mp in range(m_pages):
                for sp in range(s_pages):
                    def tile_at(i, j):
                        m = models[(mp * rows + i) % len(models)]
                        s = styles[(sp * cols + j) % len(styles)]
                        return t.get(m, s, f"{m} · {label_name(s)}" if rows > 1 else label_name(s))
                    put(grid_frame(rows, cols, tw, th, gap, tile_at), hold)

    return canvas(rows, cols, tw, th, gap).size, frames


def run_strip(a, cells, models, styles, spec):
    m = a.model or models[0]
    return paged(a, cells, [m], styles, 1, a.cols or 5, True)


def run_grid(a, cells, models, styles, spec):
    return paged(a, cells, models, styles, a.rows or 5, a.cols or 5, True)


def wave_order(rows, cols, anim):
    """Rank of each cell in the order a flip wave reaches it, 0..1."""
    order = []
    if anim == "zigzag":
        for i in range(rows):
            js = range(cols) if i % 2 == 0 else range(cols - 1, -1, -1)
            order += [(i, j) for j in js]
    elif anim == "diagonal":
        order = sorted(((i, j) for i in range(rows) for j in range(cols)), key=lambda c: (c[0] + c[1], c[0]))
    else:  # spiral from the outside in
        top, bottom, left, right = 0, rows - 1, 0, cols - 1
        while top <= bottom and left <= right:
            order += [(top, j) for j in range(left, right + 1)]
            order += [(i, right) for i in range(top + 1, bottom + 1)]
            if top < bottom:
                order += [(bottom, j) for j in range(right - 1, left - 1, -1)]
            if left < right:
                order += [(i, left) for i in range(bottom - 1, top, -1)]
            top, bottom, left, right = top + 1, bottom - 1, left + 1, right - 1
        if anim == "snake-out":
            order.reverse()
    n = max(1, len(order) - 1)
    return {c: k / n for k, c in enumerate(order)}


def run_wall(a, cells, models, styles, spec):
    rows, cols, gap = a.rows or 10, a.cols or 10, a.gap
    tw = even((a.width - (cols - 1) * gap) // cols)
    th = round(tw * ASPECT)
    t = Tiles(cells, tw, a.labels == "on")
    size = canvas(rows, cols, tw, th, gap).size
    fps = a.fps

    if a.anim in ("rows", "cols"):
        horiz = a.anim == "rows"
        lanes = rows if horiz else cols
        # Each lane is one model (rows) or one style (cols); it carries the other axis.
        strips = []
        for k in range(lanes):
            if horiz:
                m = models[k % len(models)]
                items = [t.get(m, s, label_name(s)) for s in styles]
            else:
                s = styles[k % len(styles)]
                items = [t.get(m, s, m) for m in models]
            step = (tw if horiz else th) + gap
            long = len(items) * step
            visible = (cols if horiz else rows) * step
            reps = math.ceil(visible / long) + 1
            strip = Image.new("RGB", (long * reps, th) if horiz else (tw, long * reps), (0, 0, 0))
            for r in range(reps):
                for n, im in enumerate(items):
                    off = r * long + n * step
                    strip.paste(im, (off, 0) if horiz else (0, off))
            strips.append((strip, long))
        # One seamless loop: the slowest-wrapping lane decides; lanes share item count per axis.
        long = strips[0][1]
        px_per_frame = a.speed * ((tw if horiz else th) + gap) / fps
        n_frames = max(1, round(long / px_per_frame))

        def frames(put):
            for _ in range(a.loops):
                for f in range(n_frames):
                    c = Image.new("RGB", size, (0, 0, 0))
                    shift = f * px_per_frame
                    for k, (strip, ln) in enumerate(strips):
                        d = shift % ln if k % 2 == 0 else (ln - shift % ln) % ln
                        d = int(d)
                        if horiz:
                            c.paste(strip.crop((d, 0, d + size[0], th)), (0, k * (th + gap)))
                        else:
                            c.paste(strip.crop((0, d, tw, d + size[1])), (k * (tw + gap), 0))
                    put(c)
        return size, frames

    # Wave modes: generation g shows the next page of styles; the wave flips cells one by one.
    rank = wave_order(rows, cols, a.anim)
    gens = math.ceil(len(styles) / cols)
    wave_f = max(1, round(a.wave * fps))
    hold_f = max(1, round(a.hold * fps))
    gen_f = wave_f + hold_f

    def tile(i, j, g):
        m = models[i % len(models)]
        s = styles[(j + g * cols) % len(styles)]
        return t.get(m, s, f"{m} · {label_name(s)}")

    def frames(put):
        for _ in range(a.loops):
            for g in range(gens):
                for f in range(gen_f):
                    reached = f / wave_f
                    put(grid_frame(rows, cols, tw, th, gap,
                                   lambda i, j: tile(i, j, g + 1 if rank[(i, j)] < reached else g)))
    return size, frames


def main():
    a = parse_args()
    if not shutil.which("ffmpeg"):
        sys.exit("ffmpeg not found (brew install ffmpeg)")
    cells, models, styles, spec = load_matrix(a)
    mode = {"single": run_single, "strip": run_strip, "grid": run_grid, "wall": run_wall}[a.mode]
    size, frames = mode(a, cells, models, styles, spec)
    out = a.out
    if out is None:
        tag = {"single": a.across or ("styles" if a.model else "models"), "wall": a.anim}.get(a.mode, "")
        out = a.run / "strobe" / "-".join(x for x in [a.mode, tag, a.model or a.style] if x)
        out = out.with_suffix(".mp4")
    out.parent.mkdir(parents=True, exist_ok=True)
    w = Writer(out, *size, a.fps)
    frames(w.put)
    w.close()
    print(f"{out}  {size[0]}x{size[1]}  {w.frames / a.fps:.1f}s  ({len(models)} models x {len(styles)} styles)")
    if a.gif:
        gif = out.with_suffix(".gif")
        gw = min(size[0], 720)
        subprocess.run(["ffmpeg", "-loglevel", "error", "-y", "-i", str(out), "-vf",
                        f"fps=15,scale={gw}:-1:flags=lanczos,split[a][b];[a]palettegen[p];[b][p]paletteuse",
                        "-loop", "0", str(gif)], check=True)
        print(gif)


if __name__ == "__main__":
    main()
