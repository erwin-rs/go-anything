const note = document.querySelector("[data-language-note]");
const languageLink = document.querySelector("[data-language]");
const siteLanguage = document.documentElement.lang;
const preferenceKey = "go-anything-site-language";

function storedLanguage() {
  try {
    return sessionStorage.getItem(preferenceKey);
  } catch {
    return null;
  }
}

function remember(language) {
  try {
    sessionStorage.setItem(preferenceKey, language);
  } catch {
    // Links and the current page still work if storage is disabled.
  }
}

const preferredLanguage = storedLanguage() ?? navigator.language?.split("-")[0]?.toLowerCase();
if (note && languageLink?.dataset.language === preferredLanguage) {
  note.hidden = false;
}

languageLink?.addEventListener("click", () => remember(languageLink.dataset.language));
note?.querySelector("a")?.addEventListener("click", () => remember(languageLink.dataset.language));
note?.querySelector("button")?.addEventListener("click", () => {
  remember(siteLanguage);
  note.hidden = true;
  languageLink?.focus();
});

/* Mobile nav menu toggle */
const navPill = document.querySelector("[data-nav-pill]");
const menuBtn = document.querySelector("[data-nav-toggle]");
if (navPill && menuBtn) {
  const closeMenu = () => {
    navPill.classList.remove("is-open");
    menuBtn.setAttribute("aria-expanded", "false");
  };
  menuBtn.addEventListener("click", () => {
    const open = navPill.classList.toggle("is-open");
    menuBtn.setAttribute("aria-expanded", String(open));
  });
  document.addEventListener("keydown", (event) => {
    if (event.key === "Escape" && navPill.classList.contains("is-open")) {
      closeMenu();
      menuBtn.focus();
    }
  });
  document.addEventListener("click", (event) => {
    if (navPill.classList.contains("is-open") && !navPill.contains(event.target)) {
      closeMenu();
    }
  });
}

/* Interactive baseline-to-Go parity workbench tabs */
for (const wb of document.querySelectorAll("[data-workbench]")) {
  const tabs = Array.from(wb.querySelectorAll('[role="tab"]'));
  const panels = Array.from(wb.querySelectorAll('[role="tabpanel"]'));
  const activate = (targetTab) => {
    for (const tab of tabs) {
      const selected = tab === targetTab;
      tab.setAttribute("aria-selected", String(selected));
      tab.tabIndex = selected ? 0 : -1;
    }
    const panelId = targetTab.getAttribute("aria-controls");
    for (const panel of panels) {
      panel.hidden = panel.id !== panelId;
    }
  };
  for (const tab of tabs) {
    tab.addEventListener("click", () => activate(tab));
    tab.addEventListener("keydown", (event) => {
      const idx = tabs.indexOf(tab);
      if (event.key === "ArrowRight") {
        event.preventDefault();
        const next = tabs[(idx + 1) % tabs.length];
        activate(next);
        next.focus();
      } else if (event.key === "ArrowLeft") {
        event.preventDefault();
        const prev = tabs[(idx - 1 + tabs.length) % tabs.length];
        activate(prev);
        prev.focus();
      }
    });
  }
}

/* Copy commands button */
const copyLabels = siteLanguage === "es"
  ? { copy: "Copiar comandos", success: "Comandos copiados", failure: "Seleccioná el texto para copiarlo" }
  : { copy: "Copy commands", success: "Commands copied", failure: "Select the text to copy it" };

if (navigator.clipboard?.writeText) {
  for (const code of document.querySelectorAll("main pre[role='region'] > code")) {
    const actions = document.createElement("div");
    actions.className = "code-actions";
    const button = document.createElement("button");
    button.type = "button";
    button.textContent = copyLabels.copy;
    button.setAttribute("aria-label", `${copyLabels.copy}: ${code.parentElement.getAttribute("aria-label")}`);
    const status = document.createElement("span");
    status.setAttribute("role", "status");
    button.addEventListener("click", async () => {
      try {
        await navigator.clipboard.writeText(code.textContent);
        status.textContent = copyLabels.success;
      } catch {
        status.textContent = copyLabels.failure;
      }
    });
    actions.append(button, status);
    code.parentElement.after(actions);
  }
}

/* Single-pass ambient real-code wall on hero canvas (zero overlapping glyphs, static) */
const wall = document.querySelector("[data-code-wall]");
if (wall && wall.getContext) {
  const drawWall = () => {
    const rect = wall.getBoundingClientRect();
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    const w = Math.max(1, Math.floor(rect.width));
    const h = Math.max(1, Math.floor(rect.height));
    wall.width = Math.floor(w * dpr);
    wall.height = Math.floor(h * dpr);
    const ctx = wall.getContext("2d");
    ctx.scale(dpr, dpr);
    const styles = getComputedStyle(document.documentElement);
    const wallColor = styles.getPropertyValue("--color-wall").trim() || "rgba(239, 233, 221, 0.08)";
    const mono = styles.getPropertyValue("--font-display").trim() || "monospace";
    ctx.font = `400 12px ${mono}`;
    ctx.textBaseline = "top";
    ctx.fillStyle = wallColor;
    const lines = [
      'import { createServer } from "node:http";  import { readFileSync } from "node:fs";  const notes = [];',
      'if (request.method === "GET" && path === "/") return send(res, 200, "text/html; charset=utf-8", page);',
      'if (request.method === "POST" && path === "/api/notes") { const note = body.toString("utf8"); }',
      '//go:embed page.html   var page []byte   //go:embed app.js   var script []byte   type notesApp struct {}',
      'listener, err := net.Listen("tcp4", "127.0.0.1:0")   fmt.Println(listener.Addr().(*net.TCPAddr).Port)',
      'server := &http.Server{Handler: http.HandlerFunc(app.serve), ReadHeaderTimeout: 5 * time.Second}',
      'go-anything app capture --side baseline   go-anything app capture --side candidate   go-anything app gate',
      '{"version":1,"app":"notes","units":["notes-api","web-ui"],"integration":"browser-journey"}',
      'go-anything probe-http -- ./notes-go   GET / 200   GET /app.js 200   POST /api/notes 201   exit 0',
      'case r.Method == http.MethodPost && p == "/api/notes":  if !utf8.Valid(body) { writeJSON(w, 400, err) }'
    ];
    const rowH = 22;
    const rows = Math.ceil(h / rowH) + 1;
    for (let r = 0; r < rows; r++) {
      const line = lines[r % lines.length];
      const repeat = line + "     " + lines[(r + 3) % lines.length] + "     " + line;
      ctx.fillText(repeat, 16 - (r % 3) * 48, r * rowH + 8);
    }
  };
  drawWall();
  let resizeTimer = 0;
  window.addEventListener("resize", () => {
    clearTimeout(resizeTimer);
    resizeTimer = setTimeout(drawWall, 150);
  });
}

/* Progressive scroll reveal */
const reveals = document.querySelectorAll("[data-reveal]");
if (reveals.length && "IntersectionObserver" in window && !matchMedia("(prefers-reduced-motion: reduce)").matches) {
  const io = new IntersectionObserver(
    (entries) => {
      for (const entry of entries) {
        if (entry.isIntersecting) {
          entry.target.classList.add("is-in");
          io.unobserve(entry.target);
        }
      }
    },
    { rootMargin: "0px 0px -8% 0px" }
  );
  for (const el of reveals) {
    io.observe(el);
  }
} else {
  for (const el of reveals) {
    el.classList.add("is-in");
  }
}
