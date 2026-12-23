/* Hyper-Motion Orchestrator
 * Wires 12 pre-built open-source (MIT/ISC) animation libraries onto every page element:
 *   1. Animate.css 3.7.2       (entrances, letter waves, attention seekers)
 *   2. Hover.css 2.1.1         (hover micro-interactions on links, buttons, cards)
 *   3. AOS 2.3.4               (bidirectional scroll reveals with mirror: true)
 *   4. Magic.css 1.4.8         (magic CSS3 transitions on heroes, tabs, accordions)
 *   5. CSShake 1.7.0           (playful shakes on badges, icons, interactive controls)
 *   6. Loading.css 3.2.1       (continuous idle floats, jingles, heartbeats, swims)
 *   7. Transition.css 3.0.0    (spring, vortex, rush, flip entrances)
 *   8. Splitting 1.1.0         (character-by-character heading choreography)
 *   9. VanillaTilt 1.8.1       (3D perspective tilt + specular glare)
 *  10. Particles.js 2.0.0      (interactive floating particle constellation canvas)
 *  11. Canvas Confetti 1.9.4   (confetti bursts on CTAs, copy buttons, tabs)
 *  12. Rough Notation 0.5.1    (animated hand-drawn underlines, boxes, highlights)
 */
(function () {
  "use strict";

  const THEMES = {
    clicraft: {
      mode: "dark",
      particles: ["#ff915e", "#88dfc2", "#ffc188", "#9ba7c4"],
      line: "#ff915e",
      confetti: ["#ff915e", "#88dfc2", "#fff6e5", "#febc62", "#f47870"],
      rough: ["#ff915e", "#88dfc2", "#febc62"],
      particleOpacity: 0.42,
      lineOpacity: 0.22,
      count: 68
    },
    docpress: {
      mode: "light",
      particles: ["#9e3a26", "#235c55", "#c8872c", "#524a3e"],
      line: "#9e3a26",
      confetti: ["#9e3a26", "#235c55", "#c8872c", "#e06d53", "#2b4162"],
      rough: ["#c8872c", "#9e3a26", "#235c55"],
      particleOpacity: 0.34,
      lineOpacity: 0.16,
      count: 54
    },
    goanything: {
      mode: "dark",
      particles: ["#00add8", "#34d399", "#fbbf24", "#7dd3fc"],
      line: "#00add8",
      confetti: ["#00add8", "#34d399", "#fbbf24", "#f472b6", "#e0f2fe"],
      rough: ["#00add8", "#34d399", "#fbbf24"],
      particleOpacity: 0.45,
      lineOpacity: 0.22,
      count: 64
    },
    mercadolibre: {
      mode: "light",
      particles: ["#2d3277", "#3483fa", "#d99b00", "#00a650"],
      line: "#3483fa",
      confetti: ["#ffe600", "#3483fa", "#2d3277", "#00a650", "#ff7733"],
      rough: ["#3483fa", "#d99b00", "#00a650"],
      particleOpacity: 0.38,
      lineOpacity: 0.18,
      count: 58
    },
    tiendanube: {
      mode: "light",
      particles: ["#0059d5", "#2c3357", "#e07a3f", "#18866c"],
      line: "#0059d5",
      confetti: ["#0059d5", "#e07a3f", "#18866c", "#f4b942", "#2c3357"],
      rough: ["#0059d5", "#e07a3f", "#18866c"],
      particleOpacity: 0.35,
      lineOpacity: 0.17,
      count: 56
    }
  };

  const scriptEl = document.currentScript || document.querySelector('script[src*="hyper-motion.js"]');
  const themeName = (scriptEl && scriptEl.dataset.theme) || document.documentElement.dataset.hyperTheme || "clicraft";
  const theme = THEMES[themeName] || THEMES.clicraft;
  const isEs = (document.documentElement.lang || "").toLowerCase().startsWith("es");
  const isPt = (document.documentElement.lang || "").toLowerCase().startsWith("pt");

  const reducedMotion = window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  let paused = reducedMotion;

  const AOS_EFFECTS = [
    "zoom-in-up",
    "flip-up",
    "fade-up",
    "fade-right",
    "fade-left",
    "flip-left",
    "zoom-in",
    "flip-right",
    "zoom-in-down"
  ];
  const MAGIC_IN = [
    "puffIn",
    "boingInUp",
    "swashIn",
    "spaceInUp",
    "twisterInDown",
    "tinRightIn",
    "perspectiveUpReturn",
    "foolishIn",
    "vanishIn"
  ];
  const ANIMATE_ATTN = ["rubberBand", "jello", "tada", "swing", "wobble", "heartBeat", "bounce", "pulse"];
  const CHAR_ENTRANCES = ["bounceInDown", "flipInX", "jackInTheBox", "zoomInUp", "rollIn", "lightSpeedIn"];
  const LOADING_IDLE = ["ld-float", "ld-breath", "ld-jingle", "ld-swim", "ld-wander-h", "ld-heartbeat", "ld-rubber-h"];
  const TRANSITION_IN = ["ld-spring-btt-in", "ld-fall-ttb-in", "ld-flip-h-in", "ld-jump-in", "ld-bounce-in", "ld-rush-ltr-in"];
  const HOVER_CARDS = ["hvr-float-shadow", "hvr-glow", "hvr-curl-top-right"];
  const HOVER_BTNS = ["hvr-wobble-vertical", "hvr-buzz-out", "hvr-pulse-grow", "hvr-pop"];
  const HOVER_LINKS = ["hvr-underline-from-center", "hvr-bob", "hvr-forward", "hvr-skew-forward"];

  function pick(arr, idx) {
    return arr[((idx % arr.length) + arr.length) % arr.length];
  }

  function triggerOnce(el, classes, durationMs) {
    if (!el || paused) return;
    const list = Array.isArray(classes) ? classes : classes.split(/\s+/).filter(Boolean);
    el.classList.remove(...list);
    void el.offsetWidth;
    el.classList.add(...list);
    const cleanup = () => {
      el.classList.remove(...list);
      el.removeEventListener("animationend", cleanup);
    };
    el.addEventListener("animationend", cleanup, { once: true });
    setTimeout(cleanup, durationMs || 1400);
  }

  function burstConfetti(originEl, intensity) {
    if (paused || typeof window.confetti !== "function") return;
    let x = 0.5;
    let y = 0.45;
    if (originEl && originEl.getBoundingClientRect) {
      const r = originEl.getBoundingClientRect();
      if (r.width > 0 && r.height > 0) {
        x = Math.min(0.95, Math.max(0.05, (r.left + r.width / 2) / window.innerWidth));
        y = Math.min(0.92, Math.max(0.08, (r.top + r.height / 2) / window.innerHeight));
      }
    }
    const count = intensity === "big" ? 56 : intensity === "mini" ? 18 : 34;
    window.confetti({
      particleCount: count,
      spread: intensity === "big" ? 85 : 58,
      startVelocity: intensity === "mini" ? 22 : 34,
      scalar: intensity === "mini" ? 0.72 : 0.92,
      origin: { x, y },
      colors: theme.confetti,
      disableForReducedMotion: true
    });
  }

  function mountParticles() {
    if (typeof window.particlesJS !== "function") return;
    if (document.getElementById("hyper-particles")) return;
    const holder = document.createElement("div");
    holder.id = "hyper-particles";
    holder.setAttribute("aria-hidden", "true");
    document.body.prepend(holder);
    window.particlesJS("hyper-particles", {
      particles: {
        number: { value: theme.count, density: { enable: true, value_area: 900 } },
        color: { value: theme.particles },
        shape: { type: ["circle", "triangle", "polygon"], polygon: { nb_sides: 6 } },
        opacity: {
          value: theme.particleOpacity,
          random: true,
          anim: { enable: true, speed: 1.4, opacity_min: 0.12, sync: false }
        },
        size: {
          value: 4,
          random: true,
          anim: { enable: true, speed: 3, size_min: 1.2, sync: false }
        },
        line_linked: {
          enable: true,
          distance: 135,
          color: theme.line,
          opacity: theme.lineOpacity,
          width: 1
        },
        move: {
          enable: true,
          speed: 2.3,
          direction: "none",
          random: true,
          straight: false,
          out_mode: "bounce",
          bounce: true,
          attract: { enable: true, rotateX: 600, rotateY: 1200 }
        }
      },
      interactivity: {
        detect_on: "window",
        events: {
          onhover: { enable: true, mode: "grab" },
          onclick: { enable: true, mode: "push" },
          resize: true
        },
        modes: {
          grab: { distance: 165, line_linked: { opacity: 0.55 } },
          push: { particles_nb: 4 }
        }
      },
      retina_detect: true
    });
  }

  function wireSplittingHeadings() {
    if (typeof window.Splitting !== "function") return;
    const headings = document.querySelectorAll("main h1, main h2");
    headings.forEach((h, hIdx) => {
      if (h.dataset.hyperSplit || h.textContent.trim().length > 90) return;
      if (h.querySelector("a, button, input")) return;
      h.dataset.hyperSplit = "1";
      const originalLabel = h.textContent.trim();
      if (!h.getAttribute("aria-label")) h.setAttribute("aria-label", originalLabel);
      window.Splitting({ target: h, by: "chars" });
      const chars = h.querySelectorAll(".char");
      const enterAnim = pick(CHAR_ENTRANCES, hIdx);
      const waveClass = h.tagName === "H1" ? "ld-float" : "ld-breath";
      chars.forEach((ch, cIdx) => {
        ch.setAttribute("aria-hidden", "true");
        ch.style.animationDelay = `${Math.min(cIdx * 38, 700)}ms`;
        if (h.tagName === "H1") {
          triggerOnce(ch, ["animated", enterAnim], 1600 + cIdx * 40);
          setTimeout(() => {
            if (!paused) {
              ch.style.animationDelay = `${(cIdx % 8) * 140}ms`;
              ch.classList.add("ld", waveClass);
            }
          }, 1100 + Math.min(cIdx * 35, 650));
        }
        ch.addEventListener("mouseenter", () => {
          if (paused) return;
          const hadWave = ch.classList.contains(waveClass);
          ch.classList.remove("ld", waveClass);
          const attn = pick(ANIMATE_ATTN, cIdx + hIdx);
          ch.style.animationDelay = "0ms";
          triggerOnce(ch, ["animated", attn], 950);
          if (hadWave) {
            setTimeout(() => {
              if (!paused) ch.classList.add("ld", waveClass);
            }, 980);
          }
        });
      });
    });
  }

  function wireHeaderAndFooter() {
    const header = document.querySelector("header");
    if (header) triggerOnce(header, ["magictime", "spaceInDown"], 1200);

    document.querySelectorAll(".brand").forEach((brand) => {
      brand.classList.add("hvr-wobble-horizontal");
      const img = brand.querySelector("img, svg");
      if (img) img.classList.add("ld", "ld-jingle", "shake-rotate");
      const cursor = brand.querySelector(".brand-cursor");
      if (cursor) cursor.classList.add("animated", "flash", "infinite");
    });

    document.querySelectorAll("header nav a, .langs a, .languages a").forEach((a, i) => {
      a.classList.add("hvr-underline-from-center", "hvr-bob");
      triggerOnce(a, ["animated", "bounceInDown"], 1000 + i * 90);
    });

    document.querySelectorAll("header .github, header .repo, header .nav-gh").forEach((gh) => {
      gh.classList.add("hvr-buzz-out", "shake-little");
      const icon = gh.querySelector("svg");
      if (icon) icon.classList.add("ld", "ld-heartbeat");
    });

    const footer = document.querySelector("footer");
    if (footer) {
      footer.setAttribute("data-aos", "zoom-in-up");
      footer.querySelectorAll("a").forEach((a, i) => {
        a.classList.add(pick(HOVER_LINKS, i));
      });
      const fb = footer.querySelector(".brand img, .brand svg");
      if (fb) fb.classList.add("ld", "ld-float");
    }
  }

  function wireHeroAndMedia() {
    const heroCursor = document.querySelector(".hero h1 span");
    if (heroCursor) heroCursor.classList.add("animated", "flash", "infinite");

    document.querySelectorAll(".hero .landscape").forEach((bg) => {
      triggerOnce(bg, ["animated", "fadeIn"], 1200);
    });

    document.querySelectorAll("main img:not(.landscape)").forEach((img, i) => {
      img.classList.add("hvr-grow-rotate");
      triggerOnce(img, ["magictime", pick(MAGIC_IN, i)], 1300);
      setTimeout(() => {
        if (!paused) img.classList.add("ld", "ld-float");
      }, 1350);
    });

    document.querySelectorAll(".eyebrow, .tag, .folio-num, .wb-count").forEach((badge, i) => {
      badge.classList.add("ld", pick(["ld-breath", "ld-rubber-h", "ld-beat", "ld-jingle"], i), "shake-little");
    });

    document.querySelectorAll(".lights").forEach((lights) => {
      lights.classList.add("ld", "ld-heartbeat");
    });

    document.querySelectorAll(".flow span, .flow strong").forEach((node, i) => {
      node.classList.add("ld", i % 2 === 0 ? "ld-float" : "ld-breath", "hvr-pop");
    });
    document.querySelectorAll(".flow i").forEach((arrow) => {
      arrow.classList.add("ld", "ld-pulse");
    });
  }

  function wireButtonsAndInteractions() {
    const primarySel = ".primary, .btn, .copy, .agent-actions button, .actions a:first-child, .code-actions button";
    document.querySelectorAll(primarySel).forEach((btn, i) => {
      btn.classList.add(pick(HOVER_BTNS, i), "shake-little");
      triggerOnce(btn, ["animated", "jackInTheBox"], 1100 + i * 80);
      const svg = btn.querySelector("svg");
      if (svg) svg.classList.add("ld", "ld-jingle");
      btn.addEventListener("click", () => {
        triggerOnce(btn, ["animated", "rubberBand"], 800);
        burstConfetti(btn, btn.classList.contains("copy") ? "big" : "normal");
      });
    });

    document.querySelectorAll(".secondary, .action-link, .text-link, .files a, .inline-links a, a.row").forEach((lnk, i) => {
      lnk.classList.add(pick(["hvr-bounce-to-right", "hvr-forward", "hvr-float-shadow", "hvr-bob"], i));
      const svg = lnk.querySelector("svg");
      if (svg) svg.classList.add("ld", "ld-wander-h");
    });

    // Example / Workbench tabs: trigger Magic.css entrance + mini confetti on switch
    document.querySelectorAll(".choices button, .wb-tab").forEach((tab, i) => {
      tab.classList.add("hvr-wobble-horizontal", "shake-little");
      tab.addEventListener("click", () => {
        triggerOnce(tab, ["animated", "tada"], 850);
        burstConfetti(tab, "mini");
        const targetId = tab.getAttribute("aria-controls");
        const panel = targetId ? document.getElementById(targetId) : null;
        if (panel) {
          triggerOnce(panel, ["magictime", pick(MAGIC_IN, i + 1)], 1050);
        }
      });
    });

    // FAQ / Command <details>: animate newly opened panel with Magic.css / Transition.css
    const allDetails = document.querySelectorAll("details");
    allDetails.forEach((det, i) => {
      const sum = det.querySelector("summary");
      if (sum) sum.classList.add("hvr-forward");
      if (allDetails.length <= 45) {
        det.setAttribute("data-aos", pick(["fade-up", "flip-up", "zoom-in-up"], i));
        det.setAttribute("data-aos-delay", String((i % 4) * 60));
      }
      det.addEventListener("toggle", () => {
        if (!det.open) return;
        const inner = det.querySelector("p, pre, div");
        if (inner) triggerOnce(inner, ["magictime", pick(MAGIC_IN, i)], 950);
        if (allDetails.length <= 30) burstConfetti(sum || det, "mini");
      });
    });
  }

  function wireScrollAOS() {
    const blocks = document.querySelectorAll(
      "main > section, .band, .folio-body, .folio-rail, .agent-card, .installation > div, " +
      ".steps > div, .split > div, .ledger-row, .role-col, .prompt, .sample, " +
      ".upgrade, .sheet, .code-well, .snippet, .console, .workbench, .card, " +
      ".table-wrap, .faq-item, .stats-strip > div, .findings-list li, .cmd-list li"
    );
    blocks.forEach((el, i) => {
      if (el.hasAttribute("data-aos") || el.hasAttribute("data-reveal")) return;
      if (el.classList.contains("hero") || el.classList.contains("hero-stage")) return;
      if (el.querySelector && el.querySelector("img.plate")) return;
      el.setAttribute("data-aos", pick(AOS_EFFECTS, i));
      el.setAttribute("data-aos-delay", String((i % 4) * 65));
      el.setAttribute("data-aos-duration", "720");
    });

    document.querySelectorAll("table tbody tr").forEach((tr, i) => {
      tr.setAttribute("data-aos", i % 2 === 0 ? "fade-right" : "fade-left");
      tr.setAttribute("data-aos-delay", String((i % 5) * 60));
    });

    if (typeof window.AOS !== "undefined" && typeof window.AOS.init === "function") {
      window.AOS.init({
        duration: 720,
        easing: "ease-out-back",
        once: false,
        mirror: true,
        offset: 36,
        disable: function () {
          return paused;
        }
      });
    }
  }

  function wireVanillaTilt() {
    if (typeof window.VanillaTilt === "undefined") return;
    const tiltSel = [
      ".console", ".agent-card", ".snippet", ".workbench", ".code-well",
      ".role-compare", ".sheet", ".prompt", ".upgrade", ".sample",
      ".card", ".ledger-row", ".stats-strip > div", "main img:not(.landscape):not(.plate)"
    ].join(", ");
    const nodes = [...document.querySelectorAll(tiltSel)].slice(0, 32);
    if (nodes.length > 0 && !paused) {
      window.VanillaTilt.init(nodes, {
        max: 7,
        speed: 450,
        glare: true,
        "max-glare": theme.mode === "dark" ? 0.22 : 0.16,
        scale: 1.015
      });
    }
    nodes.forEach((n, i) => {
      if (!n.matches("img")) n.classList.add(pick(HOVER_CARDS, i));
    });
  }

  function wireRoughNotation() {
    if (!window.RoughNotation || typeof window.RoughNotation.annotate !== "function") return;
    const targets = [
      ...document.querySelectorAll(".hero p strong, .hero-copy strong, .lede strong, .eyebrow, .tag, .flow strong, .wb-verdict span:first-child")
    ].slice(0, 14);
    const styles = ["underline", "highlight", "box", "circle", "bracket"];
    const annotations = [];
    targets.forEach((el, i) => {
      const style = pick(styles, i);
      const color = pick(theme.rough, i);
      const opts = {
        type: style === "highlight" && theme.mode === "dark" ? "underline" : style,
        color,
        strokeWidth: 2,
        animationDuration: 900,
        iterations: 2,
        multiline: true
      };
      if (opts.type === "highlight") {
        opts.color = theme.mode === "light" ? color + "33" : color + "44";
      }
      if (opts.type === "bracket") opts.brackets = ["left", "right"];
      try {
        const ann = window.RoughNotation.annotate(el, opts);
        annotations.push({ el, ann });
      } catch (_) {}
    });

    if (!annotations.length) return;
    const io = new IntersectionObserver((entries) => {
      entries.forEach((entry) => {
        const found = annotations.find((a) => a.el === entry.target);
        if (!found) return;
        if (entry.isIntersecting && !paused) {
          found.ann.show();
        } else {
          found.ann.hide();
        }
      });
    }, { threshold: 0.25 });
    annotations.forEach(({ el }) => io.observe(el));
    window.__hyperRough = annotations;
  }

  function startAmbientLoop() {
    const candidates = () =>
      [...document.querySelectorAll(
        ".primary, .btn, .brand img, .eyebrow, .tag, .folio-num, .wb-count, .flow strong, .stats-strip dd, .github, .copy"
      )].filter((el) => {
        const r = el.getBoundingClientRect();
        return r.width > 0 && r.height > 0 && r.top >= 0 && r.bottom <= window.innerHeight;
      });

    let tick = 0;
    setInterval(() => {
      if (paused || document.hidden) return;
      const visible = candidates();
      if (!visible.length) return;
      const target = pick(visible, tick++);
      if (tick % 3 === 0) {
        triggerOnce(target, ["ld", pick(TRANSITION_IN, tick)], 950);
      } else {
        triggerOnce(target, ["animated", pick(ANIMATE_ATTN, tick)], 950);
      }
    }, 2800);
  }

  function mountControls() {
    const bar = document.createElement("div");
    bar.className = "hyper-controls animated bounceInUp";
    bar.dataset.mode = theme.mode;
    bar.setAttribute("role", "region");
    bar.setAttribute("aria-label", isEs ? "Controles de animación" : isPt ? "Controles de animação" : "Animation controls");

    const toggleBtn = document.createElement("button");
    toggleBtn.type = "button";
    const burstBtn = document.createElement("button");
    burstBtn.type = "button";
    burstBtn.textContent = isEs ? "Confeti" : isPt ? "Confete" : "Confetti";
    burstBtn.title = isEs ? "Disparar confeti" : isPt ? "Disparar confete" : "Fire confetti";
    burstBtn.setAttribute("aria-label", burstBtn.title);

    function syncLabel() {
      if (paused) {
        toggleBtn.textContent = isEs ? "Animaciones: OFF" : isPt ? "Animações: OFF" : "Motion: OFF";
        toggleBtn.setAttribute("aria-pressed", "false");
      } else {
        toggleBtn.textContent = isEs ? "Animaciones: ON" : isPt ? "Animações: ON" : "Motion: ON";
        toggleBtn.setAttribute("aria-pressed", "true");
      }
    }

    toggleBtn.addEventListener("click", () => {
      paused = !paused;
      document.body.classList.toggle("hyper-paused", paused);
      document.body.classList.toggle("hyper-force-on", !paused);
      syncLabel();
      if (!paused) {
        if (!document.getElementById("hyper-particles")) mountParticles();
        if (window.AOS) window.AOS.refreshHard();
        burstConfetti(toggleBtn, "mini");
      } else if (window.__hyperRough) {
        window.__hyperRough.forEach(({ ann }) => ann.hide());
      }
    });

    burstBtn.addEventListener("click", () => {
      if (paused) {
        paused = false;
        document.body.classList.remove("hyper-paused");
        document.body.classList.add("hyper-force-on");
        syncLabel();
      }
      burstConfetti(burstBtn, "big");
      document.querySelectorAll("h1, h2").forEach((h, i) => triggerOnce(h, ["animated", pick(ANIMATE_ATTN, i)], 900));
    });

    syncLabel();
    bar.append(toggleBtn, burstBtn);
    document.body.appendChild(bar);
  }

  function init() {
    if (paused) {
      document.body.classList.add("hyper-paused");
    }
    mountParticles();
    wireHeaderAndFooter();
    wireHeroAndMedia();
    wireButtonsAndInteractions();
    wireSplittingHeadings();
    wireScrollAOS();
    wireVanillaTilt();
    wireRoughNotation();
    mountControls();
    startAmbientLoop();

    if (!paused) {
      setTimeout(() => burstConfetti(document.querySelector("h1"), "mini"), 550);
    }
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }
})();
