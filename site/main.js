(() => {
  "use strict";

  const reduceMotion = window.matchMedia("(prefers-reduced-motion: reduce)").matches;

  /* ---------- sticky nav border ---------- */

  const nav = document.querySelector(".nav");
  const onScroll = () => nav && nav.classList.toggle("scrolled", window.scrollY > 8);
  window.addEventListener("scroll", onScroll, { passive: true });
  onScroll();

  /* ---------- copy buttons ---------- */

  async function copyText(text) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      const area = document.createElement("textarea");
      area.value = text;
      area.setAttribute("readonly", "");
      area.style.position = "fixed";
      area.style.opacity = "0";
      document.body.append(area);
      area.select();
      const ok = document.execCommand("copy");
      area.remove();
      return ok;
    }
  }

  document.querySelectorAll("[data-copy]").forEach((box) => {
    const button = box.querySelector(".copy");
    if (!button) return;
    const use = button.querySelector("use");
    let timer;
    button.addEventListener("click", async () => {
      if (!(await copyText(box.dataset.copy))) return;
      button.classList.add("done");
      button.setAttribute("aria-label", "Copied");
      use && use.setAttribute("href", "#i-check");
      clearTimeout(timer);
      timer = setTimeout(() => {
        button.classList.remove("done");
        button.setAttribute("aria-label", "Copy command");
        use && use.setAttribute("href", "#i-copy");
      }, 1600);
    });
  });

  /* ---------- latest version ---------- */

  const versionTargets = document.querySelectorAll("[data-version]");
  if (versionTargets.length && window.fetch) {
    fetch("https://api.github.com/repos/redjanym/dan/releases/latest", {
      headers: { Accept: "application/vnd.github+json" },
    })
      .then((res) => (res.ok ? res.json() : null))
      .then((release) => {
        const tag = release && typeof release.tag_name === "string" ? release.tag_name : "";
        if (!/^v?\d+\.\d+/.test(tag)) return;
        const label = "Version " + tag.replace(/^v/, "");
        versionTargets.forEach((el) => (el.textContent = label));
      })
      .catch(() => {});
  }

  /* ---------- hero demo ---------- */

  const screen = document.querySelector("[data-demo]");
  if (!screen) return;
  const term = screen.querySelector("[data-term]");
  const notice = screen.querySelector("[data-notice]");
  const label = notice.querySelector("[data-notice-label]");
  const noticeText = notice.querySelector("[data-notice-text]");

  const esc = (s) => s.replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);
  const span = (cls, text) => `<span class="${cls}">${esc(text)}</span>`;

  let visible = true;
  let running = false;

  const sleep = (ms) =>
    new Promise((resolve) => {
      const start = performance.now();
      const tick = () => {
        // Pause the story while the demo is off screen or the tab is hidden.
        if (!visible || document.hidden) return setTimeout(tick, 250);
        if (performance.now() - start >= ms) return resolve();
        setTimeout(tick, Math.min(120, ms));
      };
      setTimeout(tick, Math.min(120, ms));
    });

  function line(html, extra = "") {
    const el = document.createElement("div");
    el.className = "tl" + (extra ? " " + extra : "");
    el.innerHTML = html;
    term.append(el);
    while (term.children.length > 60) term.firstElementChild.remove();
    return el;
  }

  async function typeInto(el, text, base = 18) {
    el.classList.add("cursor");
    for (const ch of text) {
      el.insertAdjacentText("beforeend", ch);
      await sleep(base + Math.random() * 22);
    }
    el.classList.remove("cursor");
  }

  function setNotice(state, text, opts = {}) {
    notice.dataset.state = state;
    notice.classList.toggle("speaking", !!opts.speaking);
    if (opts.label) label.textContent = opts.label;
    if (text !== undefined) noticeText.textContent = text;
    screen.dataset.mb = opts.mb || "";
  }

  const hideNotice = () => {
    notice.dataset.state = "hidden";
    notice.classList.remove("speaking");
    screen.dataset.mb = "";
  };

  const QUESTION = "Tests pass. Should limits be per API key or per IP address?";
  const ANSWER = "Per API key, and allow bursts of twenty.";
  const VERDICT = "Done: per-key limits with bursts of 20. All 52 tests pass.";

  function renderStatic() {
    line(span("c-dim", "$ ") + esc('dan "add rate limiting to the API and write tests"'));
    line(span("c-mag", "◉ dan") + span("c-dim", "  claude · api · autonomous"));
    line(span("c-green", "● Connected to Dan.app") + span("c-dim", " — messages will be spoken; answer by voice or type here"));
    line("");
    line(span("c-dim", "── claude · turn 1 ──"));
    line(span("c-cyan", "↳ ") + span("c-dim", "Read: src/server.ts"), "indent");
    line(span("c-cyan", "↳ ") + span("c-dim", "Write: src/middleware/rateLimit.ts"), "indent");
    line(span("c-cyan", "↳ ") + span("c-dim", "Bash: npm test"), "indent");
    line("");
    line(span("c-mag", "🔊 QUESTION") + "  " + span("c-bold", QUESTION));
    line(span("c-dim", "(answer in Dan.app or type here)"), "indent");
    setNotice("question", QUESTION, { label: "QUESTION", mb: "unread" });
  }

  async function story() {
    term.textContent = "";
    hideNotice();
    await sleep(400);

    const prompt = line(span("c-dim", "$ "));
    await typeInto(prompt, 'dan "add rate limiting to the API and write tests"');
    await sleep(350);
    line(span("c-mag", "◉ dan") + span("c-dim", "  claude · api · autonomous"));
    await sleep(250);
    line(span("c-green", "● Connected to Dan.app") + span("c-dim", " — messages will be spoken; answer by voice or type here"));
    await sleep(500);

    line("");
    line(span("c-dim", "── claude · turn 1 ──"));
    const tools = ["Read: src/server.ts", "Write: src/middleware/rateLimit.ts", "Edit: src/server.ts", "Bash: npm test"];
    for (const t of tools) {
      await sleep(380 + Math.random() * 260);
      line(span("c-cyan", "↳ ") + span("c-dim", t), "indent");
    }
    await sleep(400);
    line("Added a token-bucket limiter and wired it into the router.", "indent");
    await sleep(500);

    line("");
    line(span("c-mag", "🔊 QUESTION") + "  " + span("c-bold", QUESTION));
    line(span("c-dim", "(answer in Dan.app or type here)"), "indent");
    setNotice("question", QUESTION, { label: "QUESTION", speaking: true, mb: "active" });
    await sleep(5200);
    setNotice("question", QUESTION, { label: "QUESTION", mb: "unread" });
    await sleep(1100);

    // The human answers by voice.
    setNotice("listening", "", { label: "LISTENING", mb: "listening" });
    await sleep(700);
    let spoken = "";
    for (const word of ANSWER.split(" ")) {
      spoken += (spoken ? " " : "") + word;
      noticeText.textContent = spoken;
      await sleep(230 + Math.random() * 160);
    }
    await sleep(1300);
    hideNotice();
    line(span("c-mag", "🎙 " + ANSWER));
    await sleep(600);

    line("");
    line(span("c-dim", "── claude · turn 2 ──"));
    for (const t of ["Edit: src/middleware/rateLimit.ts", "Edit: test/rateLimit.test.ts", "Bash: npm test"]) {
      await sleep(600 + Math.random() * 400);
      line(span("c-cyan", "↳ ") + span("c-dim", t), "indent");
    }
    await sleep(800);
    line("");
    line(span("c-greenb", "🔊 VERDICT") + "  " + span("c-bold", VERDICT));
    setNotice("done", VERDICT, { label: "DONE", speaking: true, mb: "active" });
    await sleep(4600);
    setNotice("done", VERDICT, { label: "DONE", mb: "" });
    await sleep(2400);
    hideNotice();
    await sleep(1800);
  }

  async function loop() {
    if (running) return;
    running = true;
    for (;;) await story();
  }

  if (reduceMotion) {
    renderStatic();
    return;
  }

  if ("IntersectionObserver" in window) {
    new IntersectionObserver((entries) => {
      visible = entries.some((e) => e.isIntersecting);
      if (visible) loop();
    }).observe(screen);
  } else {
    loop();
  }
})();
