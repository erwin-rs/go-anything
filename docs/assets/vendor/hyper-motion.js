/* Effects from Animate.css, AOS, Hover.css, Rough Notation and canvas-confetti.
 * See LICENSES-ANIMATIONS.txt for authors and upstream distributions. */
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
  const preference = matchMedia("(prefers-reduced-motion: reduce)");
  const root = document.documentElement;
  const all = (selector) => [...document.querySelectorAll(selector)];
  const disabled = () => preference.matches || root.hasAttribute("data-motion-off");
  const animations = new WeakMap();

  function play(el, effect, delay = 0) {
    if (!el || disabled()) return;
    animations.get(el)?.();
    const classes = ["animated", "fast", effect];
    const done = (e) => {
      if (e && e.target !== el) return;
      clearTimeout(timer);
      el.classList.remove(...classes);
      el.style.removeProperty("animation-delay");
      el.removeEventListener("animationend", done);
      animations.delete(el);
    };
    const timer = setTimeout(done, 1400 + delay);
    animations.set(el, done);
    el.addEventListener("animationend", done);
    el.style.animationDelay = delay + "ms";
    el.classList.add(...classes);
  }

  function entrance() {
    const effects = {
      clicraft: ["bounceInDown", "zoomIn"],
      docpress: ["flipInX", "rotateInDownRight"],
      goanything: ["fadeInLeft", "zoomInRight"],
      mercadolibre: ["bounceInLeft", "jackInTheBox"],
      tiendanube: ["zoomInDown", "bounceInRight"]
    };
    const [title, art] = effects[themeName] || effects.clicraft;
    play(document.querySelector("main h1, h1"), title);
    play(document.querySelector(".hero .lead, .hero .intro, .hero .lede, .hero .wrap > p, .hero-copy .lede, .subhero .lead, main > .intro"), "fadeInUp", 120);
    play(document.querySelector(".hero img, .hero .art, .workbench"), art, 60);
    play(document.querySelector(".hero .actions, .hero-copy .actions, .subhero .actions, .hero [data-copy]"), "bounceIn", 240);
    all("header nav a, header .languages a, header .langs a").forEach((a,i) => play(a, "fadeInDown", 50 * (i % 6)));
    all(".tag, .eyebrow, .wb-bar .wb-count, .hero-stage .badge").forEach((e) => play(e,"flipInX",120));
  }

  function interactive() {
    const cues = [
      ["header nav a, .languages a, .langs a, footer a", "hvr-underline-from-center"],
      [".primary, .btn, .copy, .github, .repo, .nav-gh, .code-actions button, [data-copy]", "hvr-bob"],
      [".secondary, .action-link, .text-link, .inline-links a, a.row, details > summary", "hvr-forward"],
      [".choices button, .wb-tab, .nav-toggle", "hvr-pop"],
      ["header .brand, header .logo, .hero .art", "hvr-grow-rotate"]
    ];
    for (const [selector, cls] of cues) {
      all(selector).forEach(el => el.classList.add(cls));
    }
    all(".choices button, .wb-tab").forEach((tab, i) => {
      tab.addEventListener("click", () => {
        const id = tab.getAttribute("aria-controls") || tab.dataset.demo;
        const panel = id && document.getElementById(id);
        play(panel, ["fadeInUp","flipInX","zoomIn"][i % 3]);
        play(tab.querySelector("svg, .wb-count"), "rubberBand");
      });
    });
    all("details").forEach((el,i) => el.addEventListener("toggle", () => {
      if (el.open) play(el.querySelector("p, pre, div, ul"), i % 2 ? "fadeInLeft" : "fadeInDown");
    }));
    all("main h2, .hero img:not(.landscape), .hero-stage .wb-file").forEach((el) => {
      el.addEventListener("pointerenter", (e) => {
        if (e.pointerType === "mouse" && !animations.has(el)) play(el, el.matches("img") ? "tada" : "pulse");
      });
    });
    // The site's own copy handler publishes a success or failure message.
    all(".copy, [data-copy], .code-actions button, #copy").forEach(btn => {
      btn.addEventListener("click", () => {
        if (disabled()) return;
        play(btn.querySelector("svg"), "bounce");
        const status = document.getElementById("status") || btn.closest(".code-actions") || btn;
        const observer = new MutationObserver(() => {
          if (!/copied|copiad|copiou|copiaste/i.test(status.textContent)) return;
          observer.disconnect();
          if (disabled() || typeof window.confetti !== "function") return;
          const r = btn.getBoundingClientRect();
          window.confetti({
            particleCount: 48, spread: 72, startVelocity: 26, ticks: 135,
            scalar: 0.78, colors: theme.confetti, disableForReducedMotion: true,
            origin: {x: (r.left+r.width/2)/innerWidth, y: (r.top+r.height/2)/innerHeight}
          });
        });
        observer.observe(status, {childList:true, characterData:true, subtree:true});
        setTimeout(() => observer.disconnect(), 2000);
      });
    });
  }

  function reveal() {
    if (!window.AOS || disabled()) return;
    const effects = ["fade-up", "zoom-in-up", "fade-right", "flip-up", "fade-left", "zoom-in"];
    const selectors = [
      "main h2", ".agent-card", ".installation > div", ".installation img", ".steps > div",
      ".split > div", ".ledger-row", ".role-col", ".prompt", ".sample:not([id])", ".upgrade",
      ".sheet", ".folio-rail", ".code-well", ".console", ".card", ".table-wrap", ".faq-item", ".stats-strip > div",
      ".reference > section", "main blockquote", "main figure", ".band > img", ".split > img",
      ".choices", ".snippet", "main article > pre", "main section > .lead", "main details", "footer"
    ];
    let index = 0;
    all(selectors.join(", ")).forEach(el => {
      if (el.hidden || el.hasAttribute("data-reveal") || el.closest(".hero, .hero-stage, [hidden], [data-aos], details:not([open]) > :not(summary)")) return;
      const i = index++;
      el.dataset.aos = el.matches("details, footer") ? "fade-up" : effects[i % effects.length];
      el.dataset.aosDelay = String(50 * (i % 4));
      el.dataset.aosDuration = el.matches("h2, details") ? "550" : "750";
    });
    window.AOS.init({ duration:750, easing:"ease-out-cubic", once:false, mirror:false, offset:24 });
    document.addEventListener("toggle", () => window.AOS.refresh(), true);
    document.addEventListener("focusin", (e) => e.target.closest("[data-aos]")?.classList.add("aos-animate"));
    if (document.fonts) document.fonts.ready.then(() => window.AOS.refresh());
  }

  function accents() {
    if (disabled() || !window.RoughNotation || !window.IntersectionObserver) return;
    const highlights = all(".hero h1 strong, .hero-copy strong, .hero p strong, .flow strong, .wb-verdict span:first-child, .sample strong, .hero .tag, .hero .eyebrow");
    highlights.slice(0, 3).forEach(el => {
      const observer = new IntersectionObserver(([entry]) => {
        if (!entry.isIntersecting || disabled()) return;
        observer.disconnect();
        window.RoughNotation.annotate(el, {type:"underline",color:theme.accent,strokeWidth:2,padding:2,
          iterations:2,animationDuration:850,multiline:true}).show();
      }, {threshold:0.5});
      observer.observe(el);
    });
  }

  function init() {
    if (preference.matches) return;
    const lang = document.documentElement.lang.slice(0,2);
    const labels = {es:["Pausar efectos","Activar efectos"],pt:["Pausar efeitos","Ativar efeitos"],en:["Pause effects","Enable effects"]};
    const toggle = document.createElement("button");
    toggle.type = "button";
    toggle.id = "motion-switch";
    const key = "repo-motion-off";
    let off = false;
    try { off = localStorage.getItem(key) === "yes"; } catch {}
    let started = false;
    function update() {
      const paused = off || preference.matches;
      root.toggleAttribute("data-motion-off", paused);
      const label = (labels[lang] || labels.en)[Number(paused)];
      toggle.setAttribute("aria-label",label);
      toggle.title = label;
      toggle.textContent = paused ? "▶" : "Ⅱ";
      if (paused) {
        window.confetti?.reset?.();
      } else if (!started) {
        started = true;
        entrance();
        reveal();
        accents();
      } else {
        window.AOS?.refresh();
      }
    }
    toggle.addEventListener("click", () => {
      off = !off;
      try { localStorage.setItem(key,off ? "yes" : "no"); } catch {}
      update();
    });
    preference.addEventListener?.("change",update);
    document.body.append(toggle);
    interactive();
    update();
  }
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded",init,{once:true});
  else init();
})();
