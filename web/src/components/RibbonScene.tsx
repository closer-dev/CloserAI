"use client";

import { useEffect, useRef, useState } from "react";
import { Pause, Play } from "lucide-react";

// Cross-sections of a trefoil, sorted by depth so its three turns weave together.
const sections = Array.from({ length: 240 }, (_, index) => {
  const t = index / 240 * Math.PI * 2;
  const radius = 1.15 + 0.53 * Math.cos(3 * t);
  return {
    x: radius * Math.cos(2 * t), y: radius * Math.sin(2 * t),
    z: 0.67 * Math.sin(3 * t), twist: t,
  };
});

export default function RibbonScene() {
  const canvas = useRef<HTMLCanvasElement>(null);

  const [paused, setPaused] = useState(false);
  const pause = useRef(false);
  const refreshScene = useRef<() => void>(() => {});

  useEffect(() => {
    const node = canvas.current;
    const ctx = node?.getContext("2d");
    if (!node || !ctx) return;
    const motion = window.matchMedia("(prefers-reduced-motion: reduce)");
    let visible = false;
    let frame = 0;
    let elapsed = 0;
    let previous = 0;

    function draw(time: number) {
      if (!node || !ctx) return;
      const { width, height } = node;
      ctx.clearRect(0, 0, width, height);
      const yaw = 0.38 + Math.sin(time / 6500) * 0.31;
      const tilt = 0.68 + Math.sin(time / 7800) * 0.15;
      const scale = Math.min(width * 0.245, height * 0.265);
      const rings = sections.map(({ x, y, z, twist }) => {
        const a = x * Math.cos(yaw) - z * Math.sin(yaw);
        const b = x * Math.sin(yaw) + z * Math.cos(yaw);
        const depth = y * Math.sin(tilt) + b * Math.cos(tilt);
        return {
          x: width / 2 + scale * a,
          y: height / 2 + scale * (y * Math.cos(tilt) - b * Math.sin(tilt)),
          depth, twist,
        };
      });
      const edges = rings.map((point, index) => {
        const before = rings[(index + rings.length - 1) % rings.length];
        const after = rings[(index + 1) % rings.length];
        const angle = Math.atan2(after.y - before.y, after.x - before.x) + Math.PI / 2;
        const radius = scale * (0.25 + 0.026 * Math.cos(2 * point.twist));
        return { ...point, dx: Math.cos(angle) * radius, dy: Math.sin(angle) * radius };
      });
      const strokes = edges.map((point, index) => {
        const next = edges[(index + 1) % edges.length];
        return { point, next, depth: (point.depth + next.depth) / 2 };
      }).sort((a, b) => a.depth - b.depth);

      for (const { point, next, depth } of strokes) {
        const { dx, dy } = point;
        const shine = (Math.sin(point.twist * 3 + yaw + 0.5) + 1) / 2;
        const light = 29 + depth * 6 + shine * 18;
        const hue = 296 + shine * 65;
        const gradient = ctx.createLinearGradient(point.x - dx, point.y - dy, point.x + dx, point.y + dy);
        gradient.addColorStop(0, `hsl(${hue} 48% ${light - 12}%)`);
        gradient.addColorStop(0.18, `hsl(${hue + 9} 64% ${light + 8}%)`);
        gradient.addColorStop(0.38, `hsl(${hue + 18} 83% ${light + 39}%)`);
        gradient.addColorStop(0.57, `hsl(${hue + 13} 72% ${light + 20}%)`);
        gradient.addColorStop(0.92, `hsl(${hue} 49% ${light - 6}%)`);
        gradient.addColorStop(1, `hsl(${hue} 62% ${light + 13}%)`);
        ctx.fillStyle = gradient;
        ctx.strokeStyle = gradient;
        ctx.lineWidth = 0.9;
        ctx.beginPath();
        ctx.moveTo(point.x - dx, point.y - dy);
        ctx.lineTo(point.x + dx, point.y + dy);
        ctx.lineTo(next.x + next.dx, next.y + next.dy);
        ctx.lineTo(next.x - next.dx, next.y - next.dy);
        ctx.closePath();
        ctx.fill();
        ctx.stroke();
      }
    }

    function tick(now: number) {
      if (now - previous >= 40) {
        if (previous) elapsed += Math.min(now - previous, 80);
        previous = now;
        draw(elapsed);
      }
      frame = requestAnimationFrame(tick);
    }
    function refresh() {
      if (!node) return;
      cancelAnimationFrame(frame);
      previous = 0;
      const pixelRatio = Math.min(window.devicePixelRatio || 1, 1.5);
      node.width = Math.max(1, Math.round(node.clientWidth * pixelRatio));
      node.height = Math.max(1, Math.round(node.clientHeight * pixelRatio));
      draw(motion.matches ? 0 : elapsed);
      if (visible && !document.hidden && !motion.matches && !pause.current) frame = requestAnimationFrame(tick);
    }
    refreshScene.current = refresh;
    const size = new ResizeObserver(refresh);
    const visibility = new IntersectionObserver(([entry]) => { visible = entry.isIntersecting; refresh(); });
    size.observe(node);
    visibility.observe(node);
    motion.addEventListener("change", refresh);
    document.addEventListener("visibilitychange", refresh);
    return () => {
      refreshScene.current = () => {};
      size.disconnect();
      visibility.disconnect();
      cancelAnimationFrame(frame);
      motion.removeEventListener("change", refresh);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, []);

  return (
    <>
      <canvas className="ribbon-scene" ref={canvas} aria-hidden="true" />
      <button type="button" className="motion-toggle" aria-label={paused ? "Включить анимацию" : "Приостановить анимацию"}
        onClick={() => { pause.current = !paused; setPaused(!paused); refreshScene.current(); }}>
        {paused ? <Play size={15} aria-hidden /> : <Pause size={15} aria-hidden />}
      </button>
    </>
  );
}
