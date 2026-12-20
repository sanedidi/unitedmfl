"use client";
import { useEffect, useRef, useState, type RefObject } from "react";
import { animate } from "framer-motion";

const DWELL = 3.8; // seconds on a scene
const MOVE = 1.8; // seconds between scenes
const WISHES = 7; // slow pass through the pinned wishes
const IDLE = 5; // after a touch/wheel the show waits this long, then goes on

type Stop = { y: number; move: number; dwell: number };

/** Measured before every step: the address bar, rotation and images change heights. */
function stops(root: HTMLElement): Stop[] {
  const vh = window.innerHeight;
  const max = document.documentElement.scrollHeight - vh;
  const out: Stop[] = [];
  root.querySelectorAll<HTMLElement>(":scope > section").forEach((s, i, all) => {
    const r = s.getBoundingClientRect();
    const top = r.top + window.scrollY;
    const add = (y: number, move = MOVE, dwell = DWELL) => out.push({ y: Math.round(Math.min(max, Math.max(0, y))), move, dwell });
    if (i === 0) add(0);
    else if (i === all.length - 1) add(max, 2.6);
    else if (r.height > vh * 1.6) {
      add(top, MOVE, 0.6);
      add(top + r.height - vh, WISHES, 1.8);
    } else add(top + (r.height - vh) / 2);
  });
  return out;
}

/** Plays the story by itself: scrolls from scene to scene, with a pause button. */
export function AutoPlay({ root }: { root: RefObject<HTMLDivElement | null> }) {
  const [on, setOn] = useState(false);
  const [ended, setEnded] = useState(false);
  const btn = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    if (!matchMedia("(prefers-reduced-motion: reduce)").matches) setOn(true);
  }, []);

  useEffect(() => {
    if (!on) return;
    let timer = 0;
    let run: { stop: () => void } | null = null;

    const wait = (sec: number) => {
      clearTimeout(timer);
      timer = window.setTimeout(next, sec * 1000);
    };
    const next = () => {
      const el = root.current;
      if (!el) return;
      const from = window.scrollY;
      const to = stops(el).find((s) => s.y > from + 8);
      if (!to) {
        setEnded(true);
        setOn(false);
        return;
      }
      run = animate(from, to.y, {
        duration: to.move,
        ease: to.move === WISHES ? "linear" : [0.65, 0, 0.35, 1],
        onUpdate: (y) => window.scrollTo({ top: y, behavior: "instant" }),
        onComplete: () => wait(to.dwell),
      });
    };
    // The viewer takes over at once; the show goes on when they stop.
    const yieldToUser = (e: Event) => {
      if (e.type !== "wheel" && btn.current?.contains(e.target as Node)) return;
      run?.stop();
      wait(IDLE);
    };
    const evs = ["wheel", "touchstart", "touchmove", "pointerdown", "keydown"] as const;
    evs.forEach((e) => window.addEventListener(e, yieldToUser, { passive: true }));
    wait(window.scrollY < 8 ? DWELL : 0.3);
    return () => {
      clearTimeout(timer);
      run?.stop();
      evs.forEach((e) => window.removeEventListener(e, yieldToUser));
    };
  }, [on, root]);

  // Scrolled back up after the end: the button means "play" again, not "replay".
  useEffect(() => {
    if (!ended) return;
    const onScroll = () => {
      if (window.scrollY < document.documentElement.scrollHeight - window.innerHeight - 80) setEnded(false);
    };
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => window.removeEventListener("scroll", onScroll);
  }, [ended]);

  const label = on ? "Остановить показ" : ended ? "Смотреть сначала" : "Продолжить показ";
  return (
    <button
      ref={btn}
      type="button"
      className="wd-play"
      aria-label={label}
      title={label}
      onClick={() => {
        if (!on && ended) {
          window.scrollTo({ top: 0, behavior: "instant" });
          setEnded(false);
        }
        setOn(!on);
      }}
    >
      <svg viewBox="0 0 24 24" width="22" height="22" fill="currentColor" aria-hidden="true">
        {on ? <path d="M7 5h3.5v14H7zM13.5 5H17v14h-3.5z" /> : ended ? <path d="M12 5V1.5L6.5 6 12 10.500V7a5.500 5.500 0 1 1-5.500 5.500h-2A7.500 7.500 0 1 0 12 5z" /> : <path d="M8 5v14l11-7z" />}
      </svg>
    </button>
  );
}
