import { useEffect, useRef, useState } from "react";
import { Pause, Play } from "lucide-react";
import { createGlass } from "./glass-renderer";

// Match the opening pose to the static WebP used before the renderer is ready.
const openingTime = 12;

const finishes = [
  { name: "cobalt", label: "Кобальт" },
  { name: "iris", label: "Ирис" },
  { name: "gold", label: "Янтарь" },
];

export default function GlassScene() {
  const canvas = useRef<HTMLCanvasElement>(null);
  const [finish, setFinish] = useState(finishes[0].name);
  const [paused, setPaused] = useState(true);
  const [available, setAvailable] = useState(false);
  const [renderer, setRenderer] = useState<ReturnType<typeof createGlass>>(null);
  const motion = useRef({ time: openingTime, x: 0, y: 0 });

  useEffect(() => {
    const element = canvas.current!;
    const preference = window.matchMedia("(prefers-reduced-motion: reduce)");
    const followPreference = () => setPaused(preference.matches);
    followPreference();
    preference.addEventListener("change", followPreference);

    let scene: ReturnType<typeof createGlass>;
    function init() {
      scene = createGlass(element);
      setRenderer(scene);
    }
    function lost(event: Event) {
      event.preventDefault();
      setRenderer(null);
      setAvailable(false);
    }
    init();
    element.addEventListener("webglcontextlost", lost);
    element.addEventListener("webglcontextrestored", init);
    return () => {
      preference.removeEventListener("change", followPreference);
      element.removeEventListener("webglcontextlost", lost);
      element.removeEventListener("webglcontextrestored", init);
      scene?.dispose();
    };
  }, []);

  useEffect(() => {
    if (!renderer) return;
    const element = canvas.current!;
    const state = motion.current;
    const resize = new ResizeObserver(() => {
      const scale = Math.max(1.25, Math.min(devicePixelRatio, 2));
      const size = Math.min(1440, Math.ceil(element.clientWidth * scale));
      if (!size) return;
      element.width = element.height = size;
      renderer.draw(state.time, state.x, state.y);
      setAvailable(true);
    });
    resize.observe(element);
    return () => resize.disconnect();
  }, [renderer]);

  useEffect(() => {
    if (!renderer || paused) return;
    const state = motion.current;
    let targetX = 0, targetY = 0;
    let frame = 0, last = 0;
    function move(event: PointerEvent) {
      targetX = (event.clientX / innerWidth - 0.5) * 0.7;
      targetY = (event.clientY / innerHeight - 0.5) * 0.55;
    }
    function reset() {
      targetX = targetY = 0;
    }
    const animate = (now: number) => {
      frame = requestAnimationFrame(animate);
      if (now - last < 1000 / 30 - 1) return;
      const delta = Math.min(0.065, (now - last) / 1000);
      last = now;
      const ease = 1 - Math.exp(-delta * 3.5);
      state.x += (targetX - state.x) * ease;
      state.y += (targetY - state.y) * ease;
      state.time += delta * 0.39;
      renderer.draw(state.time, state.x, state.y);
    };
    function update() {
      cancelAnimationFrame(frame);
      if (!document.hidden) frame = requestAnimationFrame(animate);
    }
    update();
    document.addEventListener("visibilitychange", update);
    window.addEventListener("pointermove", move);
    document.documentElement.addEventListener("pointerleave", reset);
    return () => {
      cancelAnimationFrame(frame);
      document.removeEventListener("visibilitychange", update);
      window.removeEventListener("pointermove", move);
      document.documentElement.removeEventListener("pointerleave", reset);
    };
  }, [renderer, paused]);

  return (
    <>
      <div className="sculpture-frame" aria-hidden="true">
        <div className="sculpture" data-ready={available} data-finish={finish}>
          <canvas ref={canvas} style={{ visibility: available ? "visible" : "hidden" }} />
        </div>
      </div>
      <div className="sculpture-controls" role="group" aria-label="Настройки 3D-модели">
        {finishes.map(({ name, label }) => (
          <button key={name} type="button" className="finish" aria-label={label} title={label}
            aria-pressed={finish === name} onClick={() => setFinish(name)}>
            <span data-finish={name} />
          </button>
        ))}
        {available && (
          <button type="button" className="motion-toggle" onClick={() => setPaused(!paused)}
            aria-label={paused ? "Включить анимацию" : "Остановить анимацию"}>
            {paused ? <Play size={15} fill="currentColor" /> : <Pause size={15} fill="currentColor" />}
          </button>
        )}
      </div>
    </>
  );
}
