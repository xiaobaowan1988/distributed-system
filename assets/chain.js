// Animation of the ten-step chain (chain.html). Data comes from
// scripts/draw_chain.py through window.CHAIN, written by build_site.py.
(function () {
  const D = window.CHAIN;
  const NS = "http://www.w3.org/2000/svg";
  const W = 420, X = 20, CW = 380, CH = 66, GAP = 82, TOP = 24, STEP = CH + GAP;
  const HOLD = 5200;          // how long a scene stays before auto-advancing
  const LAST = D.nodes.length; // scene LAST is the overview
  const reduce = window.matchMedia("(prefers-reduced-motion: reduce)").matches;

  const root = document.getElementById("chain");
  const svg = root.querySelector("svg");
  const cap = root.querySelector(".cap");
  const capHead = root.querySelector(".cap-head");
  const chips = [...root.querySelectorAll(".chip")];
  const playBtn = root.querySelector(".play");
  const dotsBox = root.querySelector(".dots");

  function el(name, attrs, parent, text) {
    const e = document.createElementNS(NS, name);
    for (const k in attrs) e.setAttribute(k, attrs[k]);
    if (text != null) e.textContent = text;
    if (parent) parent.appendChild(e);
    return e;
  }

  // Build the whole chain once; scenes only toggle classes.
  const world = el("g", {}, svg);
  const cards = [], edges = [], badges = [];
  D.nodes.forEach(([n, title, remedy, lost], i) => {
    const y = TOP + i * STEP;
    if (i > 0) {
      const g = el("g", { class: "edge" }, world);
      const y1 = y - GAP + 4, y2 = y - 6;
      el("line", { x1: 44, y1, x2: 44, y2, pathLength: 1 }, g);
      el("path", { d: `M38,${y2 - 8} L44,${y2} L50,${y2 - 8}`, class: "head" }, g);
      el("text", { x: 60, y: (y1 + y2) / 2 - 4, class: "elabel" }, g, "新问题");
      el("text", { x: 60, y: (y1 + y2) / 2 + 16, class: "etext" }, g, D.edges[i - 1]);
      edges[i] = g;
    }
    const g = el("g", { class: "card" + (lost ? " is-lost" : "") }, world);
    el("rect", { x: X, y, width: CW, height: CH, rx: 12 }, g);
    el("text", { x: X + 16, y: y + 27, class: "num" }, g, `第 ${n} 步`);
    el("text", { x: X + (n >= 10 ? 92 : 84), y: y + 27, class: "title" }, g, title);
    el("text", { x: X + 16, y: y + 52, class: "remedy" }, g, remedy);
    cards[i] = g;
    if (lost) {
      const b = el("g", { class: "badge" }, world);
      const label = "丢掉 " + lost, bw = 22 + label.length * 12.5, bx = X + CW - bw - 10, by = y - 12;
      el("rect", { x: bx, y: by, width: bw, height: 24, rx: 12 }, b);
      el("text", { x: bx + bw / 2, y: by + 17, "text-anchor": "middle" }, b, label);
      badges[i] = b;
    }
  });
  const total = TOP * 2 + D.nodes.length * STEP - GAP;

  // Camera: tween the viewBox.
  let vb = [0, 0, W, 380], anim = 0;
  function setVB(v) { vb = v; svg.setAttribute("viewBox", v.join(" ")); }
  function frameFor(scene) {
    if (scene >= LAST) {
      const h = total, w = Math.max(W, h * 1.05);
      return [(W - w) / 2, 0, w, h];
    }
    const cy = TOP + scene * STEP + CH / 2;
    return [0, Math.max(-10, cy - 280), W, 380];
  }
  function moveTo(target, instant) {
    cancelAnimationFrame(anim);
    if (instant || reduce) return setVB(target);
    const from = vb.slice(), t0 = performance.now(), dur = 900;
    const ease = t => t < .5 ? 2 * t * t : 1 - Math.pow(-2 * t + 2, 2) / 2;
    (function tick(now) {
      const t = Math.min(1, (now - t0) / dur), k = ease(t);
      setVB(from.map((a, i) => a + (target[i] - a) * k));
      if (t < 1) anim = requestAnimationFrame(tick);
    })(t0);
  }

  // Scene state.
  let scene = 0, playing = !reduce, timers = [];
  function clearTimers() { timers.forEach(clearTimeout); timers = []; }
  function later(ms, f) { timers.push(setTimeout(f, reduce ? 0 : ms)); }

  function lostIndex(i) {
    const lost = D.nodes[i][3];
    return lost ? D.guarantees.indexOf(lost) : -1;
  }

  // Put everything up to scene s-1 in its final state, instantly.
  function settle(s) {
    root.classList.add("instant");
    cards.forEach((c, i) => c.classList.toggle("shown", i < s));
    edges.forEach((e, i) => e && e.classList.toggle("shown", i < s));
    badges.forEach((b, i) => b && b.classList.toggle("shown", i < s));
    chips.forEach(c => c.classList.remove("lost", "flash"));
    for (let i = 0; i < Math.min(s, LAST); i++) {
      const g = lostIndex(i);
      if (g >= 0) chips[g].classList.add("lost");
    }
    void svg.getBoundingClientRect();
    root.classList.remove("instant");
  }

  function caption(s) {
    if (s >= LAST) {
      capHead.textContent = "整条链";
      cap.textContent = "四个保证在第 1、2、4、7 步丢掉，其余六步的起点都是上一步补救的代价。每一环都是上一个补救的副作用。";
    } else {
      const [n, title, , lost] = D.nodes[s];
      capHead.textContent = `第 ${n} 步 · ${title}` + (lost ? `　丢掉 ${lost}` : "");
      cap.textContent = D.story[s];
    }
    cap.classList.remove("in"); capHead.classList.remove("in");
    void cap.offsetWidth;
    cap.classList.add("in"); capHead.classList.add("in");
  }

  function show(s, animate) {
    clearTimers();
    scene = Math.max(0, Math.min(LAST, s));
    settle(scene);
    [...dotsBox.children].forEach((d, i) => d.classList.toggle("on", i === scene));
    if (!animate) {
      if (scene < LAST) {
        cards[scene].classList.add("shown");
        edges[scene] && edges[scene].classList.add("shown");
        badges[scene] && badges[scene].classList.add("shown");
        const g = lostIndex(scene);
        if (g >= 0) chips[g].classList.add("lost");
      } else settle(LAST + 1);
      moveTo(frameFor(scene), true);
      caption(scene);
      schedule();
      return;
    }
    moveTo(frameFor(scene));
    if (scene >= LAST) {
      settle(LAST + 1);
      caption(scene);
      schedule();
      return;
    }
    // Arrow grows, then the new card arrives, then the guarantee is lost.
    const e = edges[scene];
    if (e) later(500, () => e.classList.add("shown"));
    later(e ? 1300 : 300, () => { cards[scene].classList.add("shown"); caption(scene); });
    const g = lostIndex(scene);
    if (g >= 0) later(e ? 2000 : 1000, () => {
      badges[scene].classList.add("shown");
      chips[g].classList.add("flash", "lost");
    });
    schedule(e ? 1300 : 300);
  }

  function schedule(extra = 0) {
    if (!playing) return;
    if (scene >= LAST) return setPlaying(false);
    later(extra + HOLD, () => show(scene + 1, true));
  }

  function setPlaying(p) {
    playing = p;
    playBtn.textContent = p ? "暂停" : (scene >= LAST ? "重播" : "播放");
    playBtn.setAttribute("aria-pressed", p);
  }

  for (let i = 0; i <= LAST; i++) {
    const d = document.createElement("button");
    d.setAttribute("aria-label", i < LAST ? `第 ${i} 步` : "整条链");
    d.onclick = () => { setPlaying(false); show(i, false); };
    dotsBox.appendChild(d);
  }
  root.querySelector(".prev").onclick = () => { setPlaying(false); show(scene - 1, false); };
  root.querySelector(".next").onclick = () => { setPlaying(false); show(scene + 1, true); };
  playBtn.onclick = () => {
    if (playing) { setPlaying(false); clearTimers(); return; }
    setPlaying(true);
    if (scene >= LAST) show(0, true); else schedule();
  };
  document.addEventListener("keydown", e => {
    if (e.key === "ArrowRight") root.querySelector(".next").click();
    else if (e.key === "ArrowLeft") root.querySelector(".prev").click();
    else if (e.key === " ") { e.preventDefault(); playBtn.click(); }
  });

  setPlaying(playing);
  setVB(frameFor(0));
  show(0, true);
})();
