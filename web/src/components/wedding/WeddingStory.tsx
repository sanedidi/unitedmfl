"use client";
import { useRef } from "react";
import { domAnimation, LazyMotion, m, useScroll, useSpring, useTransform, type MotionValue } from "framer-motion";
import { AutoPlay } from "./AutoPlay";

const EASE = [0.16, 1, 0.3, 1] as const;

const PHOTOS = {
  team: { w: [640, 1024], ratio: 1024 / 1280, alt: "Пара на трибуне улыбается в камеру" },
  cafe: { w: [640, 960], ratio: 960 / 1280, alt: "Пара за столиком в кафе" },
  bridge: { w: [480, 720], ratio: 720 / 1280, alt: "Пара в одинаковых худи на подвесном мосту в горах" },
  words: { w: [640, 1024], ratio: 1024 / 1280, alt: "Пара смотрит друг другу в глаза" },
  wedding: { w: [800, 1600], ratio: 1817 / 2272, alt: "Свадебный портрет пары под цветочной аркой, создан с помощью ИИ" },
} as const;
type PhotoName = keyof typeof PHOTOS;

function Photo({ name, sizes, eager, decorative }: { name: PhotoName; sizes: string; eager?: boolean; decorative?: boolean }) {
  const p = PHOTOS[name];
  return (
    <img
      src={`/wedding/${name}-${p.w[1]}.webp`}
      srcSet={p.w.map((w) => `/wedding/${name}-${w}.webp ${w}w`).join(", ")}
      sizes={sizes}
      width={p.w[1]}
      height={Math.round(p.w[1] / p.ratio)}
      alt={decorative ? "" : p.alt}
      loading={eager ? "eager" : "lazy"}
      decoding="async"
    />
  );
}

/** Heading whose words rise one after another from behind a line. */
function Rise({ text, as: Tag = "h2", delay = 0 }: { text: string; as?: "h1" | "h2"; delay?: number }) {
  return (
    <Tag>
      <m.span className="wd-words" initial="off" whileInView="on" viewport={{ once: true, amount: 0.6 }} transition={{ staggerChildren: 0.07, delayChildren: delay }}>
        {text.split(" ").map((w, i) => (
          <span key={i}>
            <span className="wd-mask">
              <m.span data-m className="wd-word" variants={{ off: { y: "115%" }, on: { y: 0, transition: { duration: 0.95, ease: EASE } } }}>{w}</m.span>
            </span>{" "}
          </span>
        ))}
      </m.span>
    </Tag>
  );
}

function Caption({ children, delay = 0.35 }: { children: React.ReactNode; delay?: number }) {
  return (
    <m.p data-m initial={{ opacity: 0, y: 18 }} whileInView={{ opacity: 1, y: 0 }} viewport={{ once: true, amount: 0.6 }} transition={{ duration: 0.8, delay, ease: EASE }}>
      {children}
    </m.p>
  );
}

const TILES: { name: PhotoName; from: { x: number; y: number; rotate: number }; drift: number }[] = [
  { name: "team", from: { x: -60, y: -80, rotate: -7 }, drift: -50 },
  { name: "cafe", from: { x: 70, y: -60, rotate: 6 }, drift: -120 },
  { name: "bridge", from: { x: -70, y: 80, rotate: 6 }, drift: -90 },
  { name: "words", from: { x: 60, y: 90, rotate: -6 }, drift: -30 },
];

function Tile({ t, i, progress }: { t: (typeof TILES)[number]; i: number; progress: MotionValue<number> }) {
  const y = useTransform(progress, [0, 1], [0, t.drift]);
  return (
    <m.div data-m className={`wd-tile wd-tile-${t.name}`} style={{ y }}>
      <m.div data-m initial={{ opacity: 0, scale: 0.86, ...t.from }} animate={{ opacity: 1, scale: 1, x: 0, y: 0, rotate: 0 }} transition={{ duration: 1.3, delay: 0.25 + i * 0.12, ease: EASE }}>
        <Photo name={t.name} sizes="(max-width: 800px) 48vw, 28vw" eager decorative />
      </m.div>
    </m.div>
  );
}

function Hero() {
  const ref = useRef<HTMLElement>(null);
  const { scrollYProgress } = useScroll({ target: ref, offset: ["start start", "end start"] });
  return (
    <section className="wd-hero wd-wine" ref={ref}>
      <div className="wd-hero-text">
        <Rise as="h1" text={"С\u00a0годовщиной свадьбы!"} delay={0.15} />
        <Caption delay={0.9}>Четыре кадра о вас двоих. И&nbsp;ещё один, в&nbsp;самом конце.</Caption>
      </div>
      <div className="wd-tiles">{TILES.map((t, i) => <Tile key={t.name} t={t} i={i} progress={scrollYProgress} />)}</div>
    </section>
  );
}

/** Photo opens like a curtain, then drifts slowly while the page scrolls. */
function Scene({ name, title, children, flip }: { name: PhotoName; title: string; children: React.ReactNode; flip?: boolean }) {
  const ref = useRef<HTMLElement>(null);
  const { scrollYProgress } = useScroll({ target: ref, offset: ["start end", "end start"] });
  const y = useTransform(scrollYProgress, [0, 1], ["-6%", "6%"]);
  return (
    <section className={`wd-scene wd-scene-${name}${flip ? " is-flip" : ""}`} ref={ref}>
      {/* the trigger is the unclipped wrapper: a fully clipped element never counts as visible */}
      <m.div className="wd-frame" initial="off" whileInView="on" viewport={{ once: true, amount: 0.25 }}>
        <m.div
          data-m
          className="wd-curtain"
          variants={{
            off: { clipPath: flip ? "inset(0% 0% 0% 100%)" : "inset(0% 100% 0% 0%)" },
            on: { clipPath: "inset(0% 0% 0% 0%)", transition: { duration: 1.3, ease: [0.76, 0, 0.24, 1] } },
          }}
        >
          <m.div data-m className="wd-drift" style={{ y, scale: 1.13 }}>
            <Photo name={name} sizes="(max-width: 800px) 100vw, 50vw" />
          </m.div>
        </m.div>
      </m.div>
      <div className="wd-copy">
        <Rise text={title} delay={0.2} />
        <Caption>{children}</Caption>
      </div>
    </section>
  );
}

/** He and she start apart and meet in the middle as you scroll. */
function Meeting() {
  const ref = useRef<HTMLElement>(null);
  const { scrollYProgress } = useScroll({ target: ref, offset: ["start end", "center center"] });
  const p = useSpring(scrollYProgress, { stiffness: 90, damping: 24, restDelta: 0.001 });
  const left = useTransform(p, [0.25, 0.95], ["-32%", "0%"]);
  const right = useTransform(p, [0.25, 0.95], ["32%", "0%"]);
  return (
    <section className="wd-meet wd-wine" ref={ref}>
      <div className="wd-halves">
        <m.div data-m className="wd-half wd-half-l" style={{ x: left }}><Photo name="words" sizes="(max-width: 800px) 100vw, 56vw" /></m.div>
        <m.div data-m className="wd-half wd-half-r" style={{ x: right }} aria-hidden="true"><Photo name="words" sizes="(max-width: 800px) 100vw, 56vw" decorative /></m.div>
      </div>
      <div className="wd-copy">
        <Rise text="Целый разговор без единого слова" delay={0.2} />
        <Caption>О чём он был, знаете только&nbsp;вы.</Caption>
      </div>
    </section>
  );
}

const WISHES = ["мостов, по которым идти вдвоём,", "вечеров за одним столиком,", "разговоров, понятных без слов."];

function Wish({ text, i, progress }: { text: string; i: number; progress: MotionValue<number> }) {
  const at = 0.12 + i * 0.24;
  const opacity = useTransform(progress, [at, at + 0.18], [0.16, 1]);
  const x = useTransform(progress, [at, at + 0.18], [36, 0]);
  return <m.li data-m style={{ opacity, x }}>{text}</m.li>;
}

function Wishes() {
  const ref = useRef<HTMLElement>(null);
  const { scrollYProgress } = useScroll({ target: ref, offset: ["start start", "end end"] });
  return (
    <section className="wd-wishes" ref={ref}>
      <div className="wd-wishes-in">
        <Rise text="Пусть будет больше" />
        <ul>{WISHES.map((w, i) => <Wish key={w} text={w} i={i} progress={scrollYProgress} />)}</ul>
      </div>
    </section>
  );
}

// Fixed numbers (not Math.random) so server and browser render the same petals.
const PETALS = Array.from({ length: 20 }, (_, i) => ({
  left: (i * 37 + 11) % 100,
  size: 12 + ((i * 7) % 12),
  delay: 0.5 + ((i * 13) % 20) / 8,
  time: 5 + ((i * 5) % 7) / 2,
  sway: (i % 2 ? 1 : -1) * (30 + ((i * 11) % 60)),
  turn: 200 + ((i * 53) % 260),
}));

function Finale() {
  const ref = useRef<HTMLElement>(null);
  const { scrollYProgress } = useScroll({ target: ref, offset: ["start end", "end end"] });
  const p = useSpring(scrollYProgress, { stiffness: 90, damping: 26, restDelta: 0.001 });
  const scale = useTransform(p, [0.2, 1], [0.62, 1]);
  const inner = useTransform(p, [0.2, 1], [1.35, 1]);
  return (
    <section className="wd-final wd-wine" ref={ref}>
      <m.div className="wd-petals" aria-hidden="true" initial="off" whileInView="on" viewport={{ once: true, amount: 0.5 }}>
        {PETALS.map((t, i) => (
          <m.i
            key={i}
            style={{ left: `${t.left}%`, width: t.size, height: t.size * 1.3 }}
            variants={{
              off: { y: "-10vh", opacity: 0 },
              on: { y: "115vh", x: [0, t.sway, 0, t.sway], rotate: t.turn, opacity: [0, 0.9, 0.9, 0], transition: { duration: t.time, delay: t.delay, ease: "linear" } },
            }}
          />
        ))}
      </m.div>
      <div className="wd-copy">
        <Rise text="А такими мы представили вас у алтаря" delay={0.2} />
        <Caption>С годовщиной! Любите друг друга так&nbsp;же, как на&nbsp;всех этих кадрах.</Caption>
        <small>Портрет создан с&nbsp;помощью ИИ</small>
      </div>
      <m.div data-m className="wd-arch" style={{ scale }}>
        <m.div data-m className="wd-arch-in" style={{ scale: inner }}><Photo name="wedding" sizes="(max-width: 800px) 90vw, 46vw" /></m.div>
      </m.div>
    </section>
  );
}

export function WeddingStory() {
  const root = useRef<HTMLDivElement>(null);
  return (
    <LazyMotion features={domAnimation} strict>
      <div className="wd" lang="ru" ref={root}>
        <Hero />
        <Scene name="bridge" title="Идти легче, когда рядом свой человек">Горы, подвесной мост и&nbsp;одинаковые&nbsp;худи.</Scene>
        <Scene name="cafe" title="Лучший столик тот, за которым вы вдвоём" flip>Кофе остывает, а&nbsp;вы никуда не&nbsp;торопитесь.</Scene>
        <Meeting />
        <Scene name="team" title="Одна команда и на трибуне, и дома">Бейджи одинаковые. Улыбки тоже.</Scene>
        <Wishes />
        <Finale />
        <AutoPlay root={root} />
      </div>
    </LazyMotion>
  );
}
