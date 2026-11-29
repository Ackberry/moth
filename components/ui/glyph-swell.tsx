"use client";

import { useEffect, useRef, type ReactNode } from "react";

type Props = {
  /** Background, ink, and crest colors. */
  colors?: [string, string, string];
  /** Glyphs from quiet to loud. */
  ramp?: string;
  /** Cell size in CSS pixels. */
  cell?: number;
  className?: string;
  children?: ReactNode;
};

type Swell = { x: number; y: number; t: number; a: number };

const defaultColors: [string, string, string] = ["#07090a", "#9fe6b0", "#e9fff0"];

/** GlyphSwell draws a grid of glyphs with rings that follow the pointer. */
export function GlyphSwell({
  colors = defaultColors,
  ramp = "·:-+=*#",
  cell = 15,
  className = "",
  children,
}: Props) {
  const hostRef = useRef<HTMLDivElement>(null);
  const [background, ink, crestColor] = colors;

  useEffect(() => {
    const host = hostRef.current;
    if (!host || !ramp || !Number.isFinite(cell) || cell <= 0) return;

    const canvas = document.createElement("canvas");
    const atlas = document.createElement("canvas");
    const ctx = canvas.getContext("2d");
    const atlasCtx = atlas.getContext("2d");
    if (!ctx || !atlasCtx) return;

    canvas.setAttribute("aria-hidden", "true");
    canvas.className = "pointer-events-none absolute inset-0 block size-full";
    host.prepend(canvas);

    const motion = matchMedia("(prefers-reduced-motion: reduce)");
    const coarse = !matchMedia("(hover: hover) and (pointer: fine)").matches;
    const dpr = Math.min(devicePixelRatio, 2);
    const size = Math.max(1, coarse ? Math.round(cell * 0.85) : cell);
    const glyphs = Array.from(ramp);
    const span = Math.ceil(size * dpr);
    atlas.width = span * glyphs.length;
    atlas.height = span * 2;

    // Pre-render every glyph in both colors so frames only copy pixels.
    const paintAtlas = () => {
      atlasCtx.clearRect(0, 0, atlas.width, atlas.height);
      atlasCtx.textAlign = "center";
      atlasCtx.textBaseline = "middle";
      atlasCtx.font = `500 ${Math.round(size * 0.82 * dpr)}px "Geist Mono", "JetBrains Mono", ui-monospace, monospace`;
      [ink, crestColor].forEach((color, row) => {
        atlasCtx.fillStyle = color;
        glyphs.forEach((glyph, column) => {
          atlasCtx.fillText(glyph, (column + 0.5) * span, (row + 0.5) * span + dpr * 0.5);
        });
      });
    };
    paintAtlas();

    let width = 0;
    let height = 0;
    let cols = 0;
    let rows = 0;
    let raf = 0;
    let visible = true;
    let last = 0;
    let lastIdle = 0;
    let lastSpawn = 0;
    let lastCell = -1;
    const swells: Swell[] = [];
    const t0 = performance.now();
    const now = () => (performance.now() - t0) / 1000;

    const resize = () => {
      const w = host.clientWidth;
      const h = host.clientHeight;
      if (w === width && h === height) return;
      width = w;
      height = h;
      canvas.width = Math.round(width * dpr);
      canvas.height = Math.round(height * dpr);
      cols = Math.ceil(width / size) + 1;
      rows = Math.ceil(height / size) + 1;
    };

    const frame = (t: number, rings: Swell[]) => {
      ctx.clearRect(0, 0, canvas.width, canvas.height);
      const ox = ((width - (cols - 1) * size) / 2) * dpr;
      const oy = ((height - (rows - 1) * size) / 2) * dpr;
      const bands = rings.map((s) => {
        const age = t - s.t;
        return { x: s.x, y: s.y, front: age * 17, strength: s.a * Math.exp(-age * 0.55) };
      });
      for (let j = 0; j < rows; j++) {
        for (let i = 0; i < cols; i++) {
          let v =
            0.06 +
            0.05 * Math.sin(i * 0.37 + t * 0.6) * Math.sin(j * 0.29 - t * 0.45);
          for (const s of bands) {
            const dx = i - s.x;
            const dy = j - s.y;
            const distance = Math.sqrt(dx * dx + dy * dy);
            const offset = distance - s.front;
            // Skip the tails where the original Gaussian contributes less than 1%.
            if (Math.abs(offset) > 6.07) continue;
            const band = Math.exp(-(offset * offset) / 8);
            v += (s.strength * band) / (1 + distance * 0.015);
          }
          if (v < 0.035) continue;
          const level = Math.min(glyphs.length - 1, Math.floor(v * glyphs.length * 1.05));
          const crest = v > 0.8 ? 1 : 0;
          ctx.globalAlpha = Math.min(1, 0.2 + v * 1.15);
          ctx.drawImage(
            atlas,
            level * span,
            crest * span,
            span,
            span,
            ox + i * size * dpr - span / 2,
            oy + j * size * dpr - span / 2,
            span,
            span,
          );
        }
      }
      ctx.globalAlpha = 1;
    };

    const still = () => {
      resize();
      frame(1.4, [
        { x: cols * 0.35, y: rows * 0.45, t: 0, a: 1.1 },
        { x: cols * 0.75, y: rows * 0.3, t: 0.6, a: 0.8 },
      ]);
    };

    const spawn = (swell: Swell) => {
      swells.push(swell);
      if (swells.length > 14) swells.shift();
    };

    const loop = (ms: number) => {
      if (!visible || document.hidden || motion.matches) {
        raf = 0;
        return;
      }
      raf = requestAnimationFrame(loop);
      if (ms - last < (coarse ? 33 : 24)) return;
      last = ms;
      resize();
      const t = now();
      while (swells.length && t - swells[0].t > 6) swells.shift();
      if (t - lastIdle > 1.9 && t - lastSpawn > 1.2) {
        lastIdle = t;
        spawn({ x: Math.random() * cols, y: Math.random() * rows, t, a: 0.7 });
      }
      frame(t, swells);
    };
    const wake = () => {
      if (!motion.matches && !raf && visible && !document.hidden) {
        raf = requestAnimationFrame(loop);
      }
    };

    const at = (e: PointerEvent) => {
      const r = host.getBoundingClientRect();
      const x = e.clientX - r.left;
      const y = e.clientY - r.top;
      if (x < 0 || y < 0 || x > r.width || y > r.height) return null;
      return { x: x / size, y: y / size };
    };
    const onMove = (e: PointerEvent) => {
      if (motion.matches) return;
      const c = at(e);
      if (!c) return;
      const id = Math.floor(c.y) * cols + Math.floor(c.x);
      const t = now();
      if (id === lastCell || t - lastSpawn < 0.14) return;
      lastCell = id;
      lastSpawn = t;
      spawn({ ...c, t, a: 0.8 });
    };
    const onDown = (e: PointerEvent) => {
      if (motion.matches) return;
      const c = at(e);
      if (!c) return;
      lastSpawn = now();
      spawn({ ...c, t: lastSpawn, a: 1.6 });
    };

    let alive = true;
    document.fonts?.ready.then(() => {
      if (!alive) return;
      paintAtlas();
      if (motion.matches) still();
    });

    resize();
    if (motion.matches) still();
    else frame(0, swells);
    const io = new IntersectionObserver(([entry]) => {
      visible = entry.isIntersecting;
      wake();
    });
    io.observe(host);
    const ro = new ResizeObserver(() => {
      if (motion.matches) still();
    });
    ro.observe(host);
    const onMotionChange = () => {
      if (motion.matches) still();
      else wake();
    };
    motion.addEventListener("change", onMotionChange);
    document.addEventListener("visibilitychange", wake);
    if (!coarse) window.addEventListener("pointermove", onMove, { passive: true });
    window.addEventListener("pointerdown", onDown, { passive: true });
    wake();

    return () => {
      alive = false;
      cancelAnimationFrame(raf);
      io.disconnect();
      ro.disconnect();
      motion.removeEventListener("change", onMotionChange);
      document.removeEventListener("visibilitychange", wake);
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerdown", onDown);
      canvas.remove();
    };
  }, [cell, crestColor, ink, ramp]);

  return (
    <div
      ref={hostRef}
      className={`relative isolate overflow-hidden ${className}`}
      style={{ background }}
    >
      {children && <div className="relative z-[1] h-full">{children}</div>}
    </div>
  );
}

export default GlyphSwell;
