/* Balanced UX Motion Orchestrator
 * Uses 5 unmodified, pre-built open-source (MIT/ISC) libraries with restraint:
 *   1. AOS 2.3.4             — one-time smooth fade-up scroll reveals (once: true)
 *   2. Animate.css 3.7.2     — fast, subtle entrances on hero, tab switch, and FAQ open
 *   3. Hover.css 2.1.1       — quiet hover cues (hvr-float, hvr-forward, hvr-underline-from-center)
 *   4. Rough Notation 0.5.1  — single subtle underline on 1–2 focal hero phrases
 *   5. Canvas Confetti 1.9.4 — tiny confirmation burst only when clicking a Copy button
 */
(function () {
  "use strict";

  const THEMES = {
    clicraft: {
      accent: "#ff915e",
      confetti: ["#ff915e", "#88dfc2", "#fff6e5"]
    },
    docpress: {
      accent: "#b4340b",
      confetti: ["#b4340b", "#073f37", "#c8872c"]
    },
    goanything: {
      accent: "#00add8",
      confetti: ["#00add8", "#34d399", "#fbbf24"]
    },
    mercadolibre: {
      accent: "#174fc7",
      confetti: ["#ffda3d", "#174fc7", "#11294a"]
    },
    tiendanube: {
      accent: "#2145d4",
      confetti: ["#2145d4", "#daf582", "#152141"]
    }
  };

  const scriptEl = document.currentScript || document.querySelector('script[src*="hyper-motion.js"]');
  const themeName = (scriptEl && scriptEl.dataset.theme) || document.documentElement.dataset.hyperTheme || "clicraft";
  const theme = THEMES[themeName] || THEMES.clicraft;
  const reducedMotion = Boolean(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches);

  function animateOnce(el, animName) {
    if (!el || reducedMotion) return;
    const classes = ["animated", "fast", animName];
    el.classList.remove(...classes);
    void el.offsetWidth;
    el.classList.add(...classes);
    const done = () => el.classList.remove(...classes);
    el.addEventListener("animationend", done, { once: true });
    setTimeout(done, 850);
  }

  function confirmCopyBurst(btn) {
    if (reducedMotion || typeof window.confetti !== "function" || !btn) return;
    const r = btn.getBoundingClientRect();
    const x = Math.min(0.95, Math.max(0.05, (r.left + r.width / 2) / window.innerWidth));
    const y = Math.min(0.92, Math.max(0.08, (r.top + r.height / 2) / window.innerHeight));
    window.confetti({
      particleCount: 16,
      spread: 42,
      startVelocity: 20,
      scalar: 0.72,
      gravity: 1.15,
      ticks: 110,
      origin: { x, y },
      colors: theme.confetti,
      disableForReducedMotion: true
    });
  }

  function wireHero() {
    if (reducedMotion) return;
    const h1 = document.querySelector("main h1");
    const lead = document.querySelector(".hero p, .hero-copy .lede, .intro .lede, .intro .lead, .subhero .lead");
    const actions = document.querySelector(".hero .actions, .hero-copy .actions, .subhero .actions");
    const media = document.querySelector(".hero img:not(.landscape), .hero .art, .workbench");

    if (h1) animateOnce(h1, "fadeInUp");
    if (lead) setTimeout(() => animateOnce(lead, "fadeIn"), 90);
    if (actions) setTimeout(() => animateOnce(actions, "fadeIn"), 160);
    if (media) setTimeout(() => animateOnce(media, "fadeIn"), 140);
  }

  function wireHoverCues() {
    // Quiet underline glide on top navigation links
    document.querySelectorAll("header nav a:not(.github):not(.repo):not(.nav-gh)").forEach((a) => {
      a.classList.add("hvr-underline-from-center");
    });

    // Subtle lift on primary buttons and action links (safe with ::before icons like .copy)
    document.querySelectorAll(".primary, .btn, .copy, .github, .repo, .nav-gh, .agent-actions button, .code-actions button").forEach((el) => {
      el.classList.add("hvr-float");
    });

    // Subtle rightward nudge on secondary links, list rows, and FAQ summaries
    document.querySelectorAll(".secondary, .action-link, .text-link, .inline-links a, a.row, details > summary").forEach((el) => {
      el.classList.add("hvr-forward");
    });
  }

  function wireInteractiveTransitions() {
    // Crisp fade-in when switching example or workbench tabs
    document.querySelectorAll(".choices button, .wb-tab").forEach((tab) => {
      tab.addEventListener("click", () => {
        const targetId = tab.getAttribute("aria-controls");
        const panel = targetId ? document.getElementById(targetId) : null;
        if (panel) animateOnce(panel, "fadeIn");
      });
    });

    // Crisp fade-in when opening FAQ / detail panels
    document.querySelectorAll("details").forEach((det) => {
      det.addEventListener("toggle", () => {
        if (!det.open) return;
        const content = det.querySelector("p, pre, div");
        if (content) animateOnce(content, "fadeIn");
      });
    });

    // Tasteful mini confetti confirmation ONLY on Copy actions
    document.querySelectorAll(".copy, [data-copy], .code-actions button, #copy").forEach((btn) => {
      btn.addEventListener("click", () => confirmCopyBurst(btn));
    });
  }

  function wireScrollReveals() {
    if (reducedMotion) return;
    // Apply gentle one-time fade-up to major content blocks, avoiding blend-mode image wrappers
    const selectors = [
      ".agent-card",
      ".installation > div",
      ".installation img",
      ".steps > div",
      ".split > div",
      ".ledger-row",
      ".role-col",
      ".prompt",
      ".sample",
      ".upgrade",
      ".sheet",
      ".code-well",
      ".console",
      ".card",
      ".table-wrap",
      ".faq-item",
      ".stats-strip > div"
    ].join(", ");

    document.querySelectorAll(selectors).forEach((el, i) => {
      if (el.hasAttribute("data-aos") || el.hasAttribute("data-reveal")) return;
      if (el.closest(".hero, .hero-stage")) return;
      if (el.querySelector && el.querySelector("img.plate")) return;
      el.setAttribute("data-aos", "fade-up");
      el.setAttribute("data-aos-delay", String((i % 3) * 55));
    });

    const details = document.querySelectorAll("details");
    if (details.length <= 24) {
      details.forEach((det, i) => {
        if (det.closest(".hero, .hero-stage") || det.hasAttribute("data-aos")) return;
        det.setAttribute("data-aos", "fade-up");
        det.setAttribute("data-aos-delay", String((i % 3) * 45));
      });
    }

    if (typeof window.AOS !== "undefined" && typeof window.AOS.init === "function") {
      window.AOS.init({
        duration: 460,
        easing: "ease-out-cubic",
        once: true,
        mirror: false,
        offset: 40,
        disable: () => reducedMotion
      });
    }
  }

  function wireFocalUnderline() {
    if (reducedMotion || !window.RoughNotation || typeof window.RoughNotation.annotate !== "function") return;
    // Highlight at most 2 focal phrases per page, drawn once and left steady
    const targets = [
      ...document.querySelectorAll(".hero-copy strong, .hero p strong, .flow strong, .wb-verdict span:first-child")
    ].slice(0, 2);

    targets.forEach((el) => {
      try {
        const ann = window.RoughNotation.annotate(el, {
          type: "underline",
          color: theme.accent,
          strokeWidth: 2,
          padding: 2,
          animationDuration: 650,
          iterations: 1,
          multiline: true
        });
        const io = new IntersectionObserver((entries) => {
          for (const entry of entries) {
            if (entry.isIntersecting) {
              ann.show();
              io.disconnect();
              break;
            }
          }
        }, { threshold: 0.4 });
        io.observe(el);
      } catch (_) {}
    });
  }

  function init() {
    wireHero();
    wireHoverCues();
    wireInteractiveTransitions();
    wireScrollReveals();
    wireFocalUnderline();
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }
})();
