// chain.html: each of the ten steps acted out with machines and messages.
// Step titles, guarantees and the "new problem" of each step come from
// scripts/draw_chain.py through window.CHAIN (written by build_site.py).
(function () {
  "use strict";
  const D = window.CHAIN;
  let R = D;  // the route being shown: D (一致优先) or D.avail (可用优先)
  const NS = "http://www.w3.org/2000/svg";
  const ABORT = { abort: true };
  // ?speed=4 plays four times as fast (handy for checking all scenes).
  // Pace: everything runs at BASE times slower than the raw numbers below, divided
  // by the chosen speed (慢 / 正常 / 快, remembered in localStorage).
  // ?speed=8 overrides it (handy for checking all scenes quickly).
  const BASE = 1.8;
  const urlSpeed = +new URLSearchParams(location.search).get("speed") || 0;
  let speed = urlSpeed || +localStorage.getItem("chainSpeed") || 1;
  const pace = ms => ms * BASE / speed;  // only for the pacing of new floods

  const root = document.getElementById("chain");
  const svg = root.querySelector("svg");
  const capHead = root.querySelector(".cap-head");
  const capList = root.querySelector(".cap-list");
  const chips = [...root.querySelectorAll(".chip")];
  const pills = [...root.querySelectorAll(".steps button")];
  const playBtn = root.querySelector(".play");

  // ---------- drawing primitives ----------
  function el(name, attrs, parent, text) {
    const e = document.createElementNS(NS, name);
    for (const k in attrs) e.setAttribute(k, attrs[k]);
    if (text != null) e.textContent = text;
    if (parent) parent.appendChild(e);
    return e;
  }
  const L = {};
  for (const k of ["back", "box", "note", "msg"]) L[k] = el("g", { class: "layer-" + k }, svg);

  function tw(s, size) {
    let w = 0;
    for (const ch of s) w += ch.charCodeAt(0) > 255 ? size : size * 0.6;
    return w;
  }

  let token = 0, paused = false, scene = 0;
  const B = {}, N = {}, X = {};

  function check(t) { if (t !== token) throw ABORT; }

  function wait(ms) {
    const t = token;
    return new Promise((res, rej) => {
      let left = ms * BASE;  // counted down at the current speed, so a change applies at once
      const iv = setInterval(() => {
        if (t !== token) { clearInterval(iv); rej(ABORT); return; }
        if (!paused) left -= 50 * speed;
        if (left <= 0) { clearInterval(iv); res(); }
      }, 50);
    });
  }

  function fadeIn(e) {
    const a = e.animate([{ opacity: 0 }, { opacity: 1 }], { duration: 400 });
    if (paused) a.pause();
  }

  // A machine or a client: centre (x, y), a title and lines of state.
  function box(id, x, y, o = {}) {
    if (B[id]) del(id);
    const lines = o.lines || [];
    const ts = 15, ls = 14;
    const w = Math.max(o.w || 0, 64, tw(o.title || "", ts) + 24, ...lines.map(l => tw(l, ls) + 22));
    const rows = (o.title != null ? 1 : 0) + lines.length;
    const h = rows * 19 + 14;
    const g = el("g", { class: "box " + (o.kind || "server") }, L.box);
    el("rect", { x: x - w / 2, y: y - h / 2, width: w, height: h, rx: 9 }, g);
    let ty = y - h / 2 + 20;
    const title = o.title != null ? el("text", { x, y: ty, class: "bt", "text-anchor": "middle" }, g, o.title) : null;
    if (title) ty += 19;
    const ls_ = lines.map((l, i) => el("text", { x, y: ty + 19 * i, class: "bl", "text-anchor": "middle" }, g, l));
    B[id] = { g, x, y, w, h, title, ls: ls_ };
    fadeIn(g);
    return B[id];
  }
  function del(id) { if (B[id]) { B[id].g.remove(); delete B[id]; } }
  function setLine(id, i, text, mark) {
    const t = B[id].ls[i];
    t.textContent = text;
    t.classList.remove("good", "bad", "info");
    if (mark) {
      t.classList.add(mark);
      const a = t.animate([{ opacity: 0.15 }, { opacity: 1 }], { duration: 600 });
      if (paused) a.pause();
    }
  }
  function setTitle(id, text) { B[id].title.textContent = text; }
  function cls(id, c, on = true) {
    const b = B[id];
    b.g.classList.toggle(c, on);
    if (c === "down") {
      if (on && !b.cross) {
        const x1 = b.x - b.w / 2 + 8, x2 = b.x + b.w / 2 - 8, y1 = b.y - b.h / 2 + 6, y2 = b.y + b.h / 2 - 6;
        b.cross = el("path", { d: `M${x1},${y1} L${x2},${y2} M${x2},${y1} L${x1},${y2}`, class: "cross" }, b.g);
      } else if (!on && b.cross) { b.cross.remove(); b.cross = null; }
    }
  }
  function note(id, x, y, text, kind = "muted") {
    unnote(id);
    N[id] = el("text", { x, y, class: "note " + kind, "text-anchor": "middle" }, L.note, text);
    fadeIn(N[id]);
  }
  function unnote(id) { if (N[id]) { N[id].remove(); delete N[id]; } }
  function wall(x, label) {
    unwall();
    const g = el("g", { class: "wall" }, L.back);
    el("line", { x1: x, y1: 50, x2: x, y2: 345 }, g);
    el("text", { x, y: 40, "text-anchor": "middle" }, g, label);
    X.wall = g;
    fadeIn(g);
  }
  function unwall() { if (X.wall) { X.wall.remove(); delete X.wall; } }
  function bar(x, y, w, h) {
    const g = el("g", { class: "bar" }, L.back);
    el("rect", { x, y, width: w, height: h, rx: 4, class: "track" }, g);
    const fill = el("rect", { x, y, width: 0, height: h, rx: 4, class: "fill" }, g);
    X.bar = { g, fill, w };
  }
  function setBar(frac, kind) {
    const b = X.bar;
    b.fill.setAttribute("width", Math.max(0, Math.min(1, frac)) * b.w);
    b.fill.setAttribute("class", "fill " + (kind || ""));
  }

  function edge(b, tx, ty) {
    const dx = tx - b.x, dy = ty - b.y;
    if (!dx && !dy) return [b.x, b.y];
    const s = Math.min((b.w / 2 + 4) / Math.abs(dx || 1e-9), (b.h / 2 + 4) / Math.abs(dy || 1e-9));
    return [b.x + dx * s, b.y + dy * s];
  }

  // A message flying from one box to another. lost: dropped half way.
  async function msg(a, b, label, o = {}) {
    const t = token;
    const A = B[a], Z = B[b];
    const p1 = edge(A, Z.x, Z.y), p2 = edge(Z, A.x, A.y);
    const end = o.lost ? [(p1[0] + p2[0]) / 2, (p1[1] + p2[1]) / 2] : p2;
    const w = tw(label, 12.5) + 16;
    const g = el("g", { class: "pkt " + (o.kind || "req") }, L.msg);
    el("rect", { x: -w / 2, y: -11, width: w, height: 22, rx: 11 }, g);
    el("text", { x: 0, y: 4, "text-anchor": "middle" }, g, label);
    const an = g.animate(
      [{ transform: `translate(${p1[0]}px,${p1[1]}px)` }, { transform: `translate(${end[0]}px,${end[1]}px)` }],
      { duration: (o.dur || 1100) * (o.lost ? 0.6 : 1) * BASE, easing: "ease-in-out", fill: "forwards" });
    an.playbackRate = speed;
    if (paused) an.pause();
    try { await an.finished; } catch (e) { /* cancelled */ }
    check(t);
    g.remove();
    if (o.lost) {
      const x = el("text", { x: end[0], y: end[1] + 8, class: "lostx", "text-anchor": "middle" }, L.msg, "✕");
      await wait(800);
      x.remove();
    }
  }
  // Fire and forget (for floods); errors after an abort are ignored.
  function fire(a, b, label, o) { msg(a, b, label, o).catch(() => {}); }
  function both(...ps) { return Promise.all(ps); }

  // ---------- captions and the chain strip ----------
  const KINDS = { 问题: "problem", 丢掉: "lost", 补救: "fix", 说明: "info", 新问题: "next" };
  function head(i) {
    const [n, title, , lost] = R.nodes[i];
    capHead.textContent = `第 ${n} 步 · ${title}` + (lost ? `　（丢掉 ${lost}）` : "");
    capList.innerHTML = "";
    cited.clear();
    showSources();
    setChain(i);
  }
  // Short forms of the reference list at the end of 全书回顾.
  const REFS = {
    1: "Akkoyunlu, Ekanadham, Huber，SOSP 1975",
    2: "Gray，Notes on Data Base Operating Systems，1978",
    3: "Halpern, Moses，Journal of the ACM 1990",
    4: "Attiya, Welch，ACM TOCS 1994",
    5: "Gilbert, Lynch，ACM SIGACT News 2002（CAP）",
    6: "Chandra, Toueg，Journal of the ACM 1996",
    7: "Lamport，Communications of the ACM 1978",
    8: "Fischer, Lynch, Paterson，Journal of the ACM 1985（FLP）",
    9: "Herlihy，ACM TOPLAS 1991",
    10: "Burrows，OSDI 2006（Chubby）",
    11: "DeCandia 等，SOSP 2007（Dynamo）",
  };
  const cited = new Set();
  const capSrc = root.querySelector(".cap-src");
  function citeLink(n) {
    const a = document.createElement("a");
    a.href = "review.html#refs";
    a.target = "_blank";
    a.className = "cite";
    a.title = REFS[n] || "";
    a.textContent = `[${n}]`;
    return a;
  }
  function showSources() {
    capSrc.replaceChildren();
    if (!cited.size) return;
    capSrc.append("出处：");
    [...cited].sort((a, b) => a - b).forEach((n, k) => {
      if (k) capSrc.append("；");
      capSrc.append(citeLink(n), " " + REFS[n]);
    });
  }
  function cap(kind, text) {
    capList.querySelectorAll("li.now").forEach(li => li.classList.remove("now"));
    const li = document.createElement("li");
    li.className = "now k-" + KINDS[kind];
    const b = document.createElement("b");
    b.textContent = kind;
    li.appendChild(b);
    // "[n]" becomes a link to the reference list; the scene collects its sources.
    let last = 0;
    for (const m of text.matchAll(/\[(\d+)\]/g)) {
      li.appendChild(document.createTextNode(text.slice(last, m.index)));
      li.appendChild(citeLink(+m[1]));
      cited.add(+m[1]);
      last = m.index + m[0].length;
    }
    li.appendChild(document.createTextNode(text.slice(last)));
    showSources();
    capList.appendChild(li);
    capList.scrollTop = capList.scrollHeight;
  }
  async function say(kind, text) {
    cap(kind, text);
    await wait(Math.max(2000, text.length * 80));
  }
  async function next(i) {
    await say("新问题", R.edges[i] + `。这就是第 ${i + 1} 步的起点。`);
  }
  function setChain(i) {
    pills.forEach((p, j) => {
      p.classList.toggle("done", j < i);
      p.classList.toggle("cur", j === i);
    });
    chips.forEach(c => c.classList.remove("lost", "flash"));
    for (let j = 0; j < Math.min(i, R.nodes.length); j++) loseG(j, false);
  }
  function loseG(step, flash = true) {
    const lost = R.nodes[step][3];
    if (!lost) return;
    const c = chips[D.guarantees.indexOf(lost)];
    c.classList.add("lost");
    if (flash) { c.classList.remove("flash"); void c.offsetWidth; c.classList.add("flash"); }
  }

  function pulseChips() {
    chips.forEach((c, k) => setTimeout(() => {
      c.classList.remove("pulse"); void c.offsetWidth; c.classList.add("pulse");
    }, k * 500));
  }

  function clearStage() {
    svg.getAnimations({ subtree: true }).forEach(a => a.cancel());
    for (const k in L) L[k].replaceChildren();
    for (const k in B) delete B[k];
    for (const k in N) delete N[k];
    for (const k in X) delete X[k];
  }

  const client = (id, x, y, title, line) => box(id, x, y, { title, lines: line ? [line] : [], kind: "client" });

  // ---------- the scenes ----------
  const BOOK = [
    // 0: one machine
    async () => {
      client("z", 70, 180, "张三", "客户端");
      box("s", 320, 180, { title: "服务器", lines: ["张三 1000", "锁：空闲"], w: 130 });
      await say("说明", "张三要取 80 元。只有一台机器的时候：");
      await msg("z", "s", "取 80");
      setLine("s", 1, "锁：张三占用", "info");
      await wait(600);
      setLine("s", 0, "张三 920", "good");
      await wait(600);
      setLine("s", 1, "锁：空闲");
      await msg("s", "z", "成功，余额 920", { kind: "rep" });
      await say("说明", "一台机器白送五个保证：调用要么返回要么崩溃；只有一份数据，读到的就是最新的；程序要么整个在跑要么整个停了；只有一个时钟；一把锁让并发的请求排队。它们都来自共用一块内存。");
      const us = [[60, 50], [60, 310], [190, 40], [190, 320]];
      us.forEach(([x, y], k) => box("u" + k, x, y, { title: "用户", kind: "client small" }));
      await wait(400);
      cls("s", "hot");
      const fl = [];
      for (let r = 0; r < 2; r++) for (let k = 0; k < 4; k++) fl.push(msg("u" + k, "s", "请求", { dur: 900 + r * 350 }));
      await Promise.all(fl);
      note("n", 320, 240, "扛不住 · 会坏 · 离得远", "bad");
      await say("问题", "只好用多台机器。可机器之间没有共用的内存，想知道别处的情况，只能发消息；消息可能迟到，也可能丢。");

      // The two generals: why no fact can become common knowledge.
      clearStage();
      const v = el("g", { class: "valley" }, L.back);
      el("rect", { x: 168, y: 40, width: 144, height: 290, rx: 14 }, v);
      el("text", { x: 240, y: 70, "text-anchor": "middle" }, v, "山谷（敌军）");
      box("A", 82, 180, { title: "将军甲", lines: ["西山"], w: 152 });
      box("B", 398, 180, { title: "将军乙", lines: ["东山"], w: 152 });
      await say("说明", "一个老问题，叫两将军问题 [1][2]：两支军队隔着山谷，约好同时进攻才能赢。只能派信使穿过山谷传信，信使可能被截。");
      await msg("A", "B", "明早进攻");
      setLine("B", 0, "知道：明早进攻", "info");
      note("a", 82, 250, "乙收到了吗？", "bad");
      await wait(1200);
      await msg("B", "A", "收到");
      setLine("A", 0, "知道：乙收到了", "info");
      note("a", 82, 250, "放心了", "good");
      note("b", 398, 250, "甲收到我的回信了吗？", "bad");
      await say("说明", "乙也不敢动：要是回信被截，甲以为乙没收到，就不会进攻，乙单独进攻必败。");
      await msg("A", "B", "收到你的收到");
      setLine("B", 0, "知道：甲收到了回信", "info");
      note("b", 398, 250, "放心了", "good");
      note("a", 82, 250, "乙收到这封了吗？", "bad");
      await wait(1200);
      await msg("B", "A", "收到你的收到的收到", { lost: true });
      note("b", 398, 250, "这封送到了吗？", "bad");
      await say("问题", "无论来回多少次，最后一封信总可能被截。发最后一封的人，永远不能确定对方知道了。");
      unnote("a"); unnote("b");
      note("c", 240, 300, "只靠可能丢失的消息，没法让双方同时确定", "next");
      await say("说明", "推广开来 [3]：只靠可能迟到、可能丢失的消息，没有哪件事能让各方同时确定“大家都知道了”。这一条能证明，是全书的根。");
      await say("说明", "由它得出两个引理。引理甲：没收到消息，什么也证明不了。引理乙：最后一封信，发信人永远不能确定对方收到了。");
      await say("说明", "顺着引理甲，还能推出两个著名的定理。CAP [5]：网络断开时，一侧证明不了对面没有新写入，回答可能答旧值，不回答就不可用，一致和可用只能二选一。FLP [8]：一台机器不回话，分不清它是慢了还是坏了，等也不是、不等也不是，共识没法保证一定结束。第 5、6 步会演到它们。");
      pulseChips();
      await say("说明", "单机的五个保证，都是靠共用内存白得的“大家都知道的事”：做了没有、现在的值、还活着吗、谁先谁后、归谁做。换成网络，它们都会由这两个引理推出丢掉，依次出现在第 1、2、3、4、7 步。");
      await next(0);
    },

    // 1: network calls, lose ①
    async () => {
      client("z", 70, 180, "张三", "客户端");
      box("s", 360, 180, { title: "服务器", lines: ["张三 1000", " "], w: 160 });
      el("line", { x1: 115, y1: 180, x2: 280, y2: 180, class: "link" }, L.back);
      el("text", { x: 197, y: 160, class: "linklabel", "text-anchor": "middle" }, L.back, "网络");
      await say("问题", "请求要走网络了。网络调用除了成功、失败，还有第三种结果：不知道。");
      await msg("z", "s", "取 80");
      setLine("s", 0, "张三 920", "good");
      await msg("s", "z", "成功", { kind: "rep", lost: true });
      note("q", 75, 240, "超时了……扣了没有？", "bad");
      loseG(1);
      await say("丢掉", "① 结果是确定的：没回复，证明不了没扣（引理甲）；有回复，回复的人也不知道你收到了（引理乙）。这正是两将军问题 [1][2]。");
      await msg("z", "s", "取 80（重试）");
      setLine("s", 0, "张三 840", "bad");
      note("d", 360, 240, "扣了两次！", "bad");
      await msg("s", "z", "成功", { kind: "rep" });
      await wait(800);
      unnote("q"); unnote("d");
      await say("补救", "每个请求带一个唯一编号。服务端把编号和结果记进编号表，同一个编号再来，直接回上次的结果。");
      setLine("s", 0, "张三 1000");
      note("d", 360, 240, "重来一遍", "muted");
      await wait(900);
      unnote("d");
      await msg("z", "s", "#7 取 80");
      setLine("s", 0, "张三 920", "good");
      setLine("s", 1, "编号表：#7 → 成功", "info");
      await msg("s", "z", "成功", { kind: "rep", lost: true });
      note("q", 75, 240, "超时，用同一个编号重试", "muted");
      await msg("z", "s", "#7 取 80（重试）");
      setLine("s", 1, "编号表：#7 → 成功", "good");
      note("d", 360, 240, "#7 执行过，不再扣钱", "good");
      await msg("s", "z", "成功，余额 920", { kind: "rep" });
      await wait(800);
      unnote("q");
      note("d", 360, 240, "编号表只在这一台机器上", "next");
      await next(1);
    },

    // 2: replicas, lose ③
    async () => {
      client("z", 70, 180, "张三", "客户端");
      box("s", 330, 180, { title: "服务器", lines: ["张三 920", "编号表：#7"], w: 130 });
      await wait(900);
      cls("s", "down");
      note("d", 330, 245, "硬盘坏了：余额和编号表都没了", "bad");
      await say("问题", "只有一台机器，它一坏，数据就没了。");
      del("s"); unnote("d");
      box("A", 290, 180, { title: "A（主）", lines: ["张三 920"], kind: "server leader" });
      box("B", 410, 75, { title: "B", lines: ["张三 920"] });
      box("C", 410, 285, { title: "C", lines: ["张三 920"] });
      await say("补救", "存三份。写入先到主机 A，A 复制给 B 和 C，多数派（两台）确认了才回复。");
      await msg("z", "A", "取 80");
      setLine("A", 0, "张三 840", "good");
      const pc = msg("A", "C", "复制", { dur: 5200 });
      pc.catch(() => {});
      await msg("A", "B", "复制");
      setLine("B", 0, "张三 840", "good");
      await msg("B", "A", "收到", { kind: "rep" });
      note("m", 290, 228, "2/3 已确认", "good");
      await msg("A", "z", "成功", { kind: "rep" });
      unnote("m");
      cap("说明", "C 还没收到这次复制。这时张三去 C 上查余额：");
      await msg("z", "C", "查余额", { dur: 800 });
      await msg("C", "z", "920", { kind: "bad", dur: 800 });
      note("q", 90, 240, "刚取了钱，怎么还是 920？", "bad");
      loseG(2);
      await say("丢掉", "② 读到的就是最新的：没听说有新写入，证明不了没有新写入（引理甲）。C 还没收到这次复制，就答了旧值。要确定，只能等所有副本回答，可回答可能等不到。精确版：确认最新至少要一次消息往返 [4]。");
      await pc;
      setLine("C", 0, "张三 840", "good");
      unnote("q");
      await say("补救", "读己之写：自己的读走主机，或者等副本追上自己写入的位置再读。");
      await msg("z", "A", "查余额");
      await msg("A", "z", "840", { kind: "rep" });
      cls("A", "spot");
      note("n", 290, 232, "所有写入都经过 A", "next");
      await next(2);
    },

    // 3: failover
    async () => {
      client("z", 70, 180, "张三", "客户端");
      box("A", 250, 180, { title: "A 主 · 任期 1", lines: ["张三 840"], kind: "server leader" });
      box("B", 400, 75, { title: "B · 任期 1", lines: ["张三 840"] });
      box("C", 400, 285, { title: "C · 任期 1", lines: ["张三 840"] });
      await wait(700);
      cls("A", "slow");
      note("a", 250, 235, "卡住了（比如长时间 GC）", "muted");
      await say("问题", "主机 A 没响应了。B、C 收不到它的心跳。");
      loseG(3);
      await say("丢掉", "③ 知道谁还活着：收不到心跳，证明不了 A 坏了（引理甲）：可能是慢了，也可能是消息丢了。B、C 只能猜它宕机了。精确版：做不出不会误判的故障检测 [6]。");
      await msg("B", "C", "选我当主机（任期 2）");
      await msg("C", "B", "同意", { kind: "rep" });
      setTitle("B", "B 主 · 任期 2"); cls("B", "leader"); setTitle("C", "C · 任期 2");
      await say("说明", "B 拿到多数派（B、C）的票，成为任期 2 的主机。");
      cls("A", "slow", false);
      note("a", 250, 235, "我还是主机吧？", "bad");
      await say("问题", "A 醒过来，还以为自己是主机：同时出现两个主机（脑裂），两边都可能接受写入。");
      await msg("z", "A", "取 80");
      await msg("A", "C", "复制（任期 1）");
      await msg("C", "A", "拒绝：任期 1 < 2", { kind: "bad" });
      cls("A", "leader", false); setTitle("A", "A · 任期 2");
      note("a", 250, 235, "看到更高的任期，退下", "good");
      await msg("A", "z", "我不是主机，去找 B", { kind: "rep" });
      await say("补救", "多数派投票加任期号：旧任期的消息一律拒绝。再加租约：旧主机的租约到期前不选新主机，旧主机到期就自己停止服务。");
      note("n", 400, 180, "租约：10 秒内我说了算", "next");
      await next(3);
    },

    // 4: clocks, lose ②
    async () => {
      client("z", 70, 180, "张三", "客户端");
      box("A", 330, 75, { title: "A", lines: ["钟 10:00:05", "手机 —"], w: 190 });
      box("B", 330, 285, { title: "B（钟慢 3 秒）", lines: ["钟 10:00:02", "手机 —"], w: 190 });
      await say("问题", "每台机器都有自己的时钟，快慢不一。租约靠时钟计时；如果再用时间戳判断谁先谁后，会怎样？");
      await msg("z", "A", "改手机号 138");
      setLine("A", 1, "手机 138 @10:00:05", "good");
      await msg("A", "B", "同步");
      setLine("B", 1, "手机 138 @10:00:05");
      setLine("A", 0, "钟 10:00:06"); setLine("B", 0, "钟 10:00:03");
      await wait(500);
      await msg("z", "B", "改手机号 139（后改的）");
      setLine("B", 1, "手机 139 @10:00:03", "info");
      await msg("B", "A", "同步");
      note("c", 330, 185, "10:00:03 早于 10:00:05，丢弃", "bad");
      await wait(800);
      await msg("A", "B", "同步");
      setLine("B", 1, "手机 138 @10:00:05", "bad");
      note("c", 330, 185, "后改的 139 被悄悄覆盖了", "bad");
      loseG(4);
      await say("丢掉", "④ 只有一个时钟：共用一个“现在”，就是两将军要的“同时进攻”，做不到（引理乙）[3]。时间戳排不出真正的先后，租约也可能重叠。能确定的只有靠消息连起来的因果先后 [7]。");
      unnote("c");
      await say("补救", "测时长用单调时钟；排先后用逻辑时钟 [7]：每次通信把计数器带过去，收到的一方取较大值再加一；租约预留时钟误差。");
      setLine("A", 0, "逻辑钟 5"); setLine("A", 1, "手机 138 @5");
      setLine("B", 0, "逻辑钟 2"); setLine("B", 1, "手机 —");
      await msg("A", "B", "同步（钟 5）");
      setLine("B", 0, "逻辑钟 6", "good"); setLine("B", 1, "手机 138 @5");
      await msg("z", "B", "改手机号 139");
      setLine("B", 0, "逻辑钟 7"); setLine("B", 1, "手机 139 @7", "good");
      await msg("B", "A", "同步（钟 7）");
      setLine("A", 0, "逻辑钟 8"); setLine("A", 1, "手机 139 @7", "good");
      note("c", 330, 185, "7 > 5：后改的赢了", "good");
      await wait(1500);
      note("c", 330, 185, "可两台机器同时收到的两个写，谁先谁后？", "next");
      await next(4);
    },

    // 5: consensus
    async () => {
      client("z", 115, 60, "张三", "取 80");
      client("y", 365, 60, "李四", "给张三存 50");
      box("B", 115, 250, { title: "B", lines: ["张三 50"], w: 190 });
      box("C", 365, 250, { title: "C", lines: ["张三 50"], w: 190 });
      await say("问题", "排不出全局顺序，两台副本收到同样两个请求，顺序可能正好相反：");
      await both(msg("z", "B", "取 80"), msg("y", "C", "存 50"));
      setLine("B", 0, "50：取 80 余额不足", "bad");
      setLine("C", 0, "张三 100", "info");
      await both(msg("B", "C", "转发：取 80"), msg("C", "B", "转发：存 50"));
      setLine("B", 0, "张三 100", "info");
      setLine("C", 0, "张三 20", "info");
      note("d", 240, 320, "同样两个请求，结果分叉：100 和 20", "bad");
      await say("问题", "副本按不同顺序执行，结果就不同。");
      clearStage();
      client("z", 55, 75, "张三", "取 80");
      client("y", 425, 75, "李四", "存 50");
      box("A", 240, 75, { title: "A（主）", lines: ["张三 50", "日志：—", "提交到：0"], w: 180, kind: "server leader" });
      box("B", 115, 280, { title: "B", lines: ["张三 50", "日志：—"], w: 180 });
      box("C", 365, 280, { title: "C", lines: ["张三 50", "日志：—"], w: 180 });
      await say("补救", "共识（Raft）：请求都交给主机 A，排进日志；日志复制到多数派才算提交；每台机器按日志顺序执行。");
      await both(msg("y", "A", "存 50"), msg("z", "A", "取 80", { dur: 1500 }));
      setLine("A", 1, "日志：1 存50 · 2 取80", "info");
      const pc = msg("A", "C", "日志 1–2", { dur: 2200 });
      pc.catch(() => {});
      await msg("A", "B", "日志 1–2");
      setLine("B", 1, "日志：1 存50 · 2 取80", "info");
      await msg("B", "A", "收到", { kind: "rep" });
      setLine("A", 2, "提交到：2（多数派）", "good");
      setLine("A", 0, "张三 100"); await wait(500); setLine("A", 0, "张三 20", "good");
      await pc;
      setLine("C", 1, "日志：1 存50 · 2 取80", "info");
      await both(msg("A", "B", "提交到 2"), msg("A", "C", "提交到 2"));
      setLine("B", 0, "张三 20", "good"); setLine("C", 0, "张三 20", "good");
      await both(msg("A", "y", "成功", { kind: "rep" }), msg("A", "z", "成功", { kind: "rep" }));
      await say("说明", "三台机器按同一个顺序执行，结果一定相同。这就是第 0 步的确定性状态机，复制到了多台机器上。");
      await say("问题", "现在 C 不回话了。李四再存 10：");
      await msg("y", "A", "存 10");
      setLine("A", 1, "日志：1–2 · 3 存10", "info");
      await both(msg("A", "B", "日志 3"), msg("A", "C", "日志 3", { lost: true }));
      note("q", 365, 205, "C：坏了？还是慢了？", "bad");
      await say("说明", "A 看到的只有：C 没回复。由引理甲，这证明不了 C 坏了。等 C：它要是真坏了，就永远等下去。不等 C：它可能还活着，手里有别人没见过的写入。");
      setLine("B", 1, "日志：1–2 · 3 存10", "info");
      await msg("B", "A", "收到", { kind: "rep" });
      setLine("A", 2, "提交到：3（A + B）", "good");
      setLine("A", 0, "张三 30", "good");
      await msg("A", "y", "成功", { kind: "rep" });
      await say("补救", "多数派：只等够一半以上。A 和 B 是三台里的两台，就能提交。任意两个多数派至少重叠一台机器，所以跳过 C 也不会丢掉已提交的写入。");
      unnote("q");
      await say("问题", "可如果 B 也不回话呢？");
      await msg("z", "A", "取 10");
      setLine("A", 1, "日志：1–3 · 4 取10", "info");
      await both(msg("A", "B", "日志 4", { lost: true }), msg("A", "C", "日志 4", { lost: true }));
      note("q", 240, 205, "凑不齐多数派：只能等", "bad");
      await say("说明", "由引理甲，A 还是证明不了它们坏了，只能等。精确版：这样的网络里，没有哪个共识算法能保证一定结束（FLP）[8]。Raft 保证结果不出错，网络太糟时只是暂时停下。");
      unnote("q");
      note("n", 240, 180, "每次写入都要等多数派", "next");
      await next(5);
    },

    // 6: partitions, CAP
    async () => {
      const setAll = (s, mark) => ["A", "B", "C"].forEach(k => setLine(k, 0, s, mark));
      box("A", 85, 120, { title: "A", lines: ["张三 100"], w: 130 });
      box("B", 290, 120, { title: "B", lines: ["张三 100"], w: 130 });
      box("C", 420, 120, { title: "C", lines: ["张三 100"], w: 110 });
      client("j", 85, 290, "甲", "客户端");
      client("k", 350, 290, "乙", "客户端");
      wall(185, "网络断开");
      await say("问题", "网络断开：A 一边，B、C 一边。先看第 5 步的账户服务：");
      await msg("j", "A", "存 10");
      await msg("A", "B", "复制", { lost: true });
      note("a", 85, 175, "凑不够多数派", "bad");
      note("q", 85, 230, "对面有新写入吗？", "bad");
      await say("说明", "A 收不到 B、C 的消息。由引理甲，它证明不了对面没有新写入。只有两条路：回答，可能答了旧值，放弃一致；不回答，答案不会错，放弃可用。第 5 步的共识选后者。");
      unnote("q");
      await msg("A", "j", "超时", { kind: "bad" });
      await msg("k", "B", "存 10");
      await msg("B", "C", "复制");
      await msg("C", "B", "收到", { kind: "rep" });
      setLine("B", 0, "张三 110", "good"); setLine("C", 0, "张三 110", "good");
      await msg("B", "k", "成功", { kind: "rep" });
      await say("说明", "CP：少数派一侧拒绝服务，换来一致；多数派一侧照常服务。网络断开时，一致和可用只能二选一，这就是 CAP 定理 [5]。");
      unnote("a");
      setAll("点赞 0");
      await say("说明", "AP：每台机器都直接接受写，事后合并。拿点赞数来说：");
      await both(msg("j", "A", "点赞 ×10"), msg("k", "B", "点赞 ×10"));
      setLine("A", 0, "点赞 10（A:10）", "info"); setLine("B", 0, "点赞 10（B:10）", "info");
      await msg("B", "C", "同步");
      setLine("C", 0, "点赞 10（B:10）", "info");
      await say("说明", "两边都可用，各自只看到自己这边的 10。网络恢复后，机器之间互相同步：");
      unwall();
      await both(msg("A", "B", "A:10"), msg("B", "A", "B:10"));
      setLine("A", 0, "点赞 20", "good"); setLine("B", 0, "点赞 20", "good");
      await msg("B", "C", "A:10");
      setLine("C", 0, "点赞 20", "good");
      await say("补救", "CRDT：按机器分别计数，合并时各取最大值再相加，一次都不丢。计数、集合、购物车都能这样自动合并。");
      setAll("张三 100");
      wall(185, "网络断开");
      await say("问题", "可余额不能这样做：");
      await both(msg("j", "A", "取 80"), msg("k", "B", "取 80"));
      setLine("A", 0, "张三 20", "info"); setLine("B", 0, "张三 20", "info");
      note("a", 85, 175, "余额 ≥ 80，通过", "muted");
      note("b", 290, 175, "余额 ≥ 80，通过", "muted");
      await wait(1200);
      unwall(); unnote("a"); unnote("b");
      await both(msg("A", "B", "-80"), msg("B", "A", "-80"));
      setAll("张三 -60", "bad");
      note("m", 240, 205, "合并后余额：-60", "bad");
      await say("说明", "有约束的数据（余额不能为负）必须 CP：本系统的账户走 Raft，点赞走 AP。");
      note("m", 240, 205, "一个 Raft 组装得下的账户有限", "next");
      await next(6);
    },

    // 7: sharding and 2PC, lose ④
    async () => {
      box("G1", 115, 90, { title: "分片 1（Raft 组）", lines: ["张三 100", "锁：—"], w: 180 });
      box("G2", 365, 90, { title: "分片 2（Raft 组）", lines: ["李四 100", "锁：—"], w: 180 });
      client("z", 240, 295, "张三", "转 80 给李四");
      await say("问题", "账户太多，一个组装不下，拆成多个分片。张三在分片 1，李四在分片 2。张三要转 80 给李四。");
      await say("说明", "先试试分别去改两个分片：");
      await msg("z", "G1", "扣张三 80");
      setLine("G1", 0, "张三 20", "info");
      cls("G2", "down");
      await msg("z", "G2", "加李四 80", { lost: true });
      note("t", 240, 200, "张三扣了，李四没加：总额少了 80", "bad");
      loseG(7);
      await say("丢掉", "⑤ 一把锁防并发：交接锁时，接锁的一方必须确定对方已经放手；“我放了”可能丢（引理甲），“我拿到了”对方也不确定（引理乙）。所以没有一把锁能同时锁住两个分片，跨分片转账做不到“要么都成，要么都不成”。精确版：锁能解两方共识 [9]，而共识在这种网络里没有保证（FLP）[8]；实际的锁服务底下用的是共识 [10]。");
      cls("G2", "down", false);
      setLine("G1", 0, "张三 100");
      unnote("t");
      await say("补救", "两阶段提交：分片 1 当协调者。第一阶段准备（锁住账户、记下投票），都同意了，第二阶段再提交。");
      await msg("z", "G1", "转 80 给李四");
      setLine("G1", 0, "张三 20（预扣）", "info"); setLine("G1", 1, "锁：张三", "info");
      await msg("G1", "G2", "准备：加李四 80");
      setLine("G2", 1, "锁：李四", "info");
      await msg("G2", "G1", "同意", { kind: "rep" });
      note("t", 115, 160, "决定：提交", "good");
      await msg("G1", "G2", "提交");
      setLine("G2", 0, "李四 180", "good"); setLine("G2", 1, "锁：—");
      await msg("G2", "G1", "完成", { kind: "rep" });
      setLine("G1", 0, "张三 20", "good"); setLine("G1", 1, "锁：—");
      unnote("t");
      await msg("G1", "z", "成功", { kind: "rep" });
      await say("说明", "协调者和参与者都是 Raft 组：中途有机器宕机，准备和决定都已写进日志，不会丢。");
      note("n", 240, 200, "锁住期间，别的请求只能等", "next");
      await next(7);
    },

    // 8: a slow node takes everything down
    async () => {
      const ys = [55, 135, 215, 295];
      ys.forEach((y, k) => box("u" + k, 55, y, { title: "用户", kind: "client small" }));
      box("S", 320, 150, { title: "服务器", lines: ["每秒处理 200", "队列 0"], w: 170 });
      bar(235, 210, 170, 14);
      let k = 0, retry = false, limit = 0, q = 0;
      const t = token;
      (async () => {
        while (t === token) {
          fire("u" + (k++ % 4), "S", retry && k % 2 ? "重试" : "存", { dur: 900, kind: retry && k % 2 ? "bad" : "req" });
          try { await wait(330); } catch (e) { return; }
        }
      })();
      await say("说明", "40 个用户一起存钱，服务器负载 80%，队列几乎是空的。");
      cls("S", "slow");
      setLine("S", 0, "每秒处理 100（变慢）", "bad");
      note("s", 320, 250, "磁盘抖动，慢了一秒", "muted");
      retry = true;
      for (q of [40, 150, 400]) { setLine("S", 1, `队列 ${q}`, "bad"); setBar(q / 1152, "bad"); await wait(700); }
      await say("问题", "排队超过 100 毫秒，客户端就超时重发；服务端还在处理早已没人等的旧请求，重发的又排在后面，负载翻倍。");
      note("c", 190, 22, "客户端：慢了？还是坏了？", "bad");
      await say("说明", "客户端为什么要重发？由引理甲，没收到回复，证明不了服务器坏了，也证明不了它还在处理。只能等，等不及就重发。分不清慢和坏 → 只能等、只能重试 → 等和重试都占资源：这是问题的形状。");
      unnote("c");
      cls("S", "slow", false);
      setLine("S", 0, "每秒处理 200（已恢复）");
      for (q of [700, 950, 1152]) { setLine("S", 1, `队列 ${q}`, "bad"); setBar(q / 1152, "bad"); await wait(700); }
      note("s", 320, 250, "慢了一秒，之后再也没恢复", "bad");
      await say("问题", "短暂的变慢变成了永久的瘫痪（亚稳态故障）：有效完成数一直是 0。");
      await say("说明", "放大多少倍，取决于有多少用户、多少层调用、每层重试几次。这是排队和乘法，是规模，没有对应的定理。");
      retry = false;
      setBar(0); setLine("S", 1, "队列 0"); unnote("s");
      await say("补救", "既然只能等、只能重试，就给“等”和“重试”设上限。客户端：指数退避加抖动、重试预算、截止时间。服务端：有界队列（上限 15），满了立刻回“忙”，过期的请求直接丢掉。");
      limit = 15;
      cls("S", "slow");
      setLine("S", 0, "每秒处理 100（变慢）", "bad");
      for (q of [5, 11, 15]) { setLine("S", 1, `队列 ${q} / ${limit}`, "info"); setBar(q / limit, "info"); await wait(600); }
      await both(msg("S", "u1", "忙", { kind: "bad" }), msg("S", "u3", "忙", { kind: "bad" }));
      note("s", 320, 250, "退避后再试，不再一窝蜂重发", "muted");
      await wait(800);
      cls("S", "slow", false);
      setLine("S", 0, "每秒处理 200（已恢复）");
      for (q of [9, 3, 0]) { setLine("S", 1, `队列 ${q} / ${limit}`, "good"); setBar(q / limit, "good"); await wait(600); }
      note("s", 320, 250, "一秒后恢复正常", "good");
      await say("说明", "拒绝一部分请求，是为了让剩下的请求能成功。");
      note("s", 320, 250, "机制越来越多，bug 只在特定时机出现", "next");
      await next(8);
    },

    // 9: testing
    async () => {
      box("A", 85, 140, { title: "A 旧主 · 任期 1", lines: ["张三 100", "钟慢到 20%"], w: 140 });
      box("B", 300, 140, { title: "B 主 · 任期 2", lines: ["张三 100"], w: 120 });
      box("C", 425, 140, { title: "C", lines: ["张三 100"], w: 90 });
      client("j", 85, 300, "甲", "读者");
      client("k", 360, 300, "乙", "存钱");
      wall(190, "网络断开");
      await say("问题", "bug 只在特定时机出现。比如：旧主机 A 和读者甲被隔离到一边，A 的时钟又慢，按它的钟，租约还没到期。");
      await msg("k", "B", "存 10");
      await msg("B", "C", "复制");
      await msg("C", "B", "收到", { kind: "rep" });
      setLine("B", 0, "张三 110", "good"); setLine("C", 0, "张三 110", "good");
      await msg("B", "k", "成功", { kind: "rep" });
      await msg("j", "A", "查余额");
      note("a", 85, 210, "租约没到期，直接读本地", "muted");
      await msg("A", "j", "100", { kind: "bad" });
      await say("问题", "单看每个答复都“合理”。只有把整段历史放在一起，才看出甲读到了已被覆盖的值。");
      await say("说明", "A 为什么还以为自己是主机？由引理甲，它收不到 B、C 的消息，证明不了已经有了新主机。为什么这个 bug 难碰上？它要网络断开、A 的钟慢、甲正好去问 A 三件事凑在一起；由引理乙，几台机器没有共用的“现在”，这些事的先后每次运行都可能不同。");
      await say("说明", "组合多到测不完，是机器和消息数量的乘法，不是定理。所以补救的思路，是把引理带来的不确定，变成一个可以控制的输入。");
      box("K", 240, 32, { title: "检查器：乙存完是 110，之后甲读到 100 ✗", kind: "checker bad" });
      await say("补救", "确定性模拟器让消息顺序和故障都由一个随机种子决定，按种子重放同一场故障，想看几遍看几遍；线性一致性检查器把整段历史排成单机顺序，排不出来就是 bug。");
      await say("补救", "修法：读之前先向多数派确认“我还是主机”（ReadIndex）。");
      unnote("a");
      await msg("j", "A", "查余额");
      await msg("A", "B", "我还是主机吗？", { lost: true });
      note("a", 85, 210, "确认不了，不回答", "good");
      box("K", 240, 32, { title: "检查器：通过 ✓", kind: "checker good" });
      await say("说明", "再加上链路追踪和分布指标，一个请求慢在哪一步，一眼就能看出来。");
      note("n", 300, 215, "系统还要不断改动", "next");
      await next(9);
    },

    // 10: change while running
    async () => {
      box("n1", 90, 100, { title: "n1", lines: ["张三 506"] });
      box("n2", 90, 260, { title: "n2", lines: ["张三 506"] });
      box("n3", 330, 100, { title: "n3 主", lines: ["张三 506"], kind: "server leader" });
      note("g", 210, 40, "成员 {n1, n2, n3}", "muted");
      await say("问题", "系统要一直改：换机器、升级版本、迁移数据，而且不能停。");
      await say("说明", "能不能让所有机器在同一时刻切到新的成员名单？“同时切换”就是两将军要的“同时进攻”，由引理乙做不到 [3]。所以一定有一段时间，有的机器按旧名单，有的按新名单：新旧必然并存。");
      await say("问题", "先把 n3 换成新机器 n4：");
      box("n4", 330, 260, { title: "n4（新）", lines: ["日志：空"], kind: "server new" });
      await msg("n3", "n4", "加入 n4");
      note("g", 210, 40, "成员 {n1, n2, n3, n4}，多数派 3", "info");
      await msg("n3", "n4", "追日志", { dur: 1600 });
      setLine("n4", 0, "张三 506", "good");
      await both(msg("n3", "n1", "移除 n3"), msg("n3", "n2", "移除 n3"));
      cls("n3", "down");
      note("g", 210, 40, "成员 {n1, n2, n4}", "good");
      cls("n1", "leader"); setTitle("n1", "n1 主"); setTitle("n4", "n4");
      await say("补救", "新旧名单并存时，各按各的名单算多数派，就可能选出两个主机。所以成员变更一次只加或只减一台：新旧多数派总有交集，不会同时选出两个主机。");
      clearStage();
      box("G3", 110, 90, { title: "组 3", lines: ["张三 100", "编号表：#7"], w: 150 });
      box("G1", 370, 90, { title: "组 1", lines: ["—", "—"], w: 150 });
      box("M", 240, 300, { title: "元数据组", lines: ["分片表 v1：张三 → 组 3"], w: 210 });
      client("z", 240, 195, "张三", "客户端");
      await say("问题", "再看迁移数据：张三所在的槽要从组 3 搬到组 1，客户端照常存钱。");
      await say("说明", "同样由引理乙，组 3 和组 1 没法同时切换“谁负责张三”，新旧两处必然并存一段时间。要保证任何时刻只有一处在写：先冻结旧的，再导入新的，最后改分片表。");
      await msg("M", "G3", "冻结");
      setTitle("G3", "组 3（冻结）"); cls("G3", "frozen");
      await msg("z", "G3", "#8 存 10");
      await msg("G3", "z", "locked：稍后重试", { kind: "bad" });
      await msg("M", "G1", "导入");
      await msg("G3", "G1", "张三 100 + 编号表", { dur: 1600 });
      setLine("G1", 0, "张三 100", "good"); setLine("G1", 1, "编号表：#7", "good");
      await say("说明", "编号表跟着账户一起搬：迁移前执行过、答复丢了的请求，到新组重试也不会再执行一次。");
      setLine("M", 0, "分片表 v2：张三 → 组 1", "good");
      cls("G3", "frozen", false); setTitle("G3", "组 3");
      setLine("G3", 0, "—"); setLine("G3", 1, "—");
      await msg("z", "G3", "#8 存 10（重试）");
      await msg("G3", "z", "不归我管", { kind: "bad" });
      await msg("z", "M", "新分片表？");
      await msg("M", "z", "v2：组 1", { kind: "rep" });
      await msg("z", "G1", "#8 存 10");
      setLine("G1", 0, "张三 110", "good"); setLine("G1", 1, "编号表：#7 #8");
      await msg("G1", "z", "成功", { kind: "rep" });
      await say("补救", "每一步都写进 Raft 日志，可以重发，不怕主机宕机。升级版本也是一样：新旧版本必然同时在线，所以数据格式要兼容（旧版本保留不认识的字段）；配置也没法同时切换，所以要校验、分批推。系统才能边跑边改。");
      await say("说明", "这一切，都在不停机的情况下完成。");
    },

    // finale
    async () => {
      el("image", { href: "ebook/images/chain.png", x: 140, y: 6, width: 200, height: 348 }, L.back);
      await say("说明", "五个保证在第 1、2、3、4、7 步丢掉：原来靠共用内存直接知道的事，现在只能靠可能迟到、可能送不到的消息；两将军问题 [1][2][3] 说明，这样的消息让任何事都没法“大家同时确定”。其余五步的起点都是上一步补救的代价。");
      await say("说明", "这五步里，第 5、6 步仍然能追到两将军问题：分不清慢和坏，共识没法保证一定结束 [8]；网络断开时只能在一致和可用里二选一 [5]。第 8、9、10 步（过载、难测、持续变更）的样子也由两个引理决定：分不清慢和坏，只能等和重试；没有共用的“现在”，先后每次不同；做不到同时切换，新旧必然并存。但它们有多严重取决于规模，没有对应的定理：机器少、机制少、改得少，它们就小得多。");
    },
  ];
  // ---------- the availability-first route (购物车, Dynamo-style) ----------
  // Same machinery, another scenario: each choice goes to availability.
  const AVAIL = [
    // A0: one machine
    async () => {
      client("z", 70, 180, "张三", "客户端");
      box("s", 330, 180, { title: "购物车服务", lines: ["张三：牙膏"], w: 160 });
      await say("说明", "换一个场景：购物车。任何时候都要能往里加商品，加进去的东西不能丢；偶尔看到的不是最新，可以接受。");
      await msg("z", "s", "加 牙刷");
      setLine("s", 0, "张三：牙膏 牙刷", "good");
      await msg("s", "z", "成功", { kind: "rep" });
      await say("说明", "一台机器时，五个保证都还在。和一致优先一样，它扛不住、会坏、离得远，只好用多台机器；两将军问题和两个引理也一样（见一致优先路线的第 0 步）。");
      await say("说明", "不同的是取舍：账户错一分钱都不行，每次二选一都先选一致；购物车宁可偶尔看到旧的，也不能加不进去，所以每次都先选可用。Amazon 的 Dynamo 走的就是这条路 [11]。");
      pulseChips();
      await say("说明", "五个保证还是会一个不少地丢掉，只是先后不同：在第 1、2、3、5、7 步，③ 和 ④ 的先后互换。");
      await next(0);
    },

    // A1: network calls, lose ①
    async () => {
      client("z", 70, 180, "张三", "客户端");
      box("s", 360, 180, { title: "购物车服务", lines: ["张三：牙膏", " "], w: 170 });
      el("line", { x1: 115, y1: 180, x2: 275, y2: 180, class: "link" }, L.back);
      el("text", { x: 195, y: 160, class: "linklabel", "text-anchor": "middle" }, L.back, "网络");
      await say("问题", "请求要走网络了。这一步和一致优先的第 1 步一模一样：");
      await msg("z", "s", "加 牙刷");
      setLine("s", 0, "张三：牙膏 牙刷", "good");
      await msg("s", "z", "成功", { kind: "rep", lost: true });
      note("q", 75, 240, "超时了……加上了吗？", "bad");
      loseG(1);
      await say("丢掉", "① 结果是确定的：没回复，证明不了没加上（引理甲）；有回复，回复的人也不知道你收到了（引理乙）[1][2]。");
      await msg("z", "s", "加 牙刷（重试）");
      setLine("s", 0, "张三：牙膏 牙刷 ×2", "bad");
      note("d", 360, 240, "加了两支！", "bad");
      await wait(1000);
      unnote("q"); unnote("d");
      setLine("s", 0, "张三：牙膏");
      await say("补救", "同样的补救：每个请求带一个唯一编号，服务端记下来，同一个编号只执行一次。");
      await msg("z", "s", "#3 加 牙刷");
      setLine("s", 0, "张三：牙膏 牙刷", "good");
      setLine("s", 1, "编号表：#3", "info");
      await msg("s", "z", "成功", { kind: "rep", lost: true });
      await msg("z", "s", "#3 加 牙刷（重试）");
      note("d", 360, 240, "#3 执行过，不再加", "good");
      await msg("s", "z", "成功", { kind: "rep" });
      await say("说明", "这一步换谁推都躲不开，补救也没有别的选择。");
      note("d", 360, 240, "购物车只在这一台机器上", "next");
      await next(1);
    },

    // A2: leaderless replication, lose ②
    async () => {
      client("z", 70, 90, "张三", "手机");
      client("y", 70, 280, "张三", "电脑");
      box("R1", 350, 60, { title: "R1", lines: ["牙膏"], w: 150 });
      box("R2", 350, 180, { title: "R2", lines: ["牙膏"], w: 150 });
      box("R3", 350, 300, { title: "R3", lines: ["牙膏"], w: 150 });
      await say("补救", "存三份，但不设主机：任意一份都能写。一共 N = 3 份，写到 W = 2 份就算成功。");
      await both(msg("z", "R1", "加 牙刷"), msg("z", "R2", "加 牙刷"), msg("z", "R3", "加 牙刷", { lost: true }));
      setLine("R1", 0, "牙膏 牙刷", "good"); setLine("R2", 0, "牙膏 牙刷", "good");
      await both(msg("R1", "z", "好", { kind: "rep" }), msg("R2", "z", "好", { kind: "rep" }));
      note("n", 350, 345, "R3 没收到", "bad");
      await say("说明", "两份写成了，就回成功。发给 R3 的那份丢了，它还以为购物车里只有牙膏。");
      await msg("y", "R3", "看购物车");
      await msg("R3", "y", "牙膏", { kind: "bad" });
      loseG(2);
      await say("丢掉", "② 读到的就是最新的：R3 没收到这次写入，也就不知道有这次写入（引理甲）。只问一份，就可能读到旧的。精确版：确认最新至少要一次消息往返 [4]。");
      unnote("n");
      await both(msg("y", "R2", "看购物车"), msg("y", "R3", "看购物车"));
      await both(msg("R2", "y", "牙膏 牙刷", { kind: "rep" }), msg("R3", "y", "牙膏", { kind: "rep" }));
      note("n", 190, 345, "W + R = 4 > N = 3", "info");
      await say("补救", "读也问 R = 2 份。W + R > N，读的两份里至少有一份写过，取较新的那份；顺手把旧的补上（读修复）。");
      await msg("y", "R3", "补：牙刷");
      setLine("R3", 0, "牙膏 牙刷", "good");
      note("n", 190, 345, "没有主机排序，两个人可能同时写", "next");
      await next(2);
    },

    // A3: concurrent writes, lose ④
    async () => {
      client("p", 70, 80, "手机", "张三");
      client("c", 70, 290, "电脑", "张三");
      box("R1", 330, 80, { title: "R1", lines: ["牙膏", "版本 { }"], w: 170 });
      box("R2", 330, 290, { title: "R2", lines: ["牙膏", "版本 { }"], w: 170 });
      await say("问题", "张三在手机上加牙刷，同时在电脑上删掉牙膏。两个请求落在不同副本上：");
      await both(msg("p", "R1", "加 牙刷"), msg("c", "R2", "删 牙膏"));
      setLine("R1", 0, "牙膏 牙刷", "info"); setLine("R2", 0, "（空）", "info");
      await both(msg("R1", "R2", "同步"), msg("R2", "R1", "同步"));
      note("q", 330, 190, "谁先谁后？听谁的？", "bad");
      loseG(3);
      await say("丢掉", "④ 只有一个时钟：两台副本要共用一个“现在”，才说得清谁先谁后，这就是同时进攻，做不到（引理乙）[3]。按时间戳“后写的赢”，钟一偏就悄悄丢掉一个。");
      setLine("R1", 1, "版本 {R1:1}", "good"); setLine("R2", 1, "版本 {R2:1}", "good");
      note("q", 330, 190, "{R1:1} 和 {R2:1} 互不包含 → 并发", "info");
      await say("补救", "向量时钟：每台副本记自己写了几次。一个版本包含另一个，就是先后；互不包含，就是并发。靠消息连起来的因果先后，说得清 [7]。");
      setLine("R1", 0, "两个版本：牙膏 牙刷 | 空", "info"); setLine("R2", 0, "两个版本：牙膏 牙刷 | 空", "info");
      await say("补救", "并发的两个版本都留下，交给读的人合并，谁也不悄悄丢掉。");
      note("q", 330, 190, "网络整段断开时，两边会各写各的", "next");
      await next(3);
    },

    // A4: partition, choose A, merge with a CRDT
    async () => {
      box("R1", 85, 150, { title: "R1", lines: ["牙膏"], w: 130 });
      box("R2", 300, 150, { title: "R2", lines: ["牙膏"], w: 120 });
      box("R3", 425, 150, { title: "R3", lines: ["牙膏"], w: 100 });
      client("j", 85, 300, "手机", "张三");
      client("k", 360, 300, "电脑", "张三");
      wall(190, "网络断开");
      await say("问题", "网络断开：R1 一边，R2、R3 一边。");
      await msg("j", "R1", "加 牙刷");
      await msg("R1", "R2", "同步", { lost: true });
      note("a", 85, 215, "对面有新写入吗？", "bad");
      await say("说明", "R1 收不到对面的消息，证明不了对面没有新写入（引理甲）。一致优先在这里拒绝服务；可用优先照常写，事后再合并。这就是 CAP 里选可用 [5]。");
      unnote("a");
      setLine("R1", 0, "牙膏 牙刷", "good");
      await msg("R1", "j", "成功", { kind: "rep" });
      await msg("k", "R2", "删 牙膏");
      await msg("R2", "R3", "同步");
      setLine("R2", 0, "（空）", "good"); setLine("R3", 0, "（空）", "good");
      await msg("R2", "k", "成功", { kind: "rep" });
      await say("说明", "两边都可用。Dynamo 还会找一台临时的机器，替联系不上的副本代存，网络恢复后再送回去 [11]。");
      unwall();
      await both(msg("R1", "R2", "牙膏 牙刷"), msg("R2", "R1", "空"));
      await say("补救", "合并用 CRDT：购物车按“加过的商品取并集”合并，加进去的东西一样都不会丢。");
      setLine("R1", 0, "牙膏 牙刷", "bad"); setLine("R2", 0, "牙膏 牙刷", "bad");
      await msg("R2", "R3", "牙膏 牙刷");
      setLine("R3", 0, "牙膏 牙刷", "bad");
      note("a", 300, 215, "删掉的牙膏又出现了", "bad");
      await say("问题", "代价：电脑上删掉的牙膏，合并后又冒了出来。只记“加了什么”，就分不清“删了”和“还没听说”，又是引理甲。");
      await say("补救", "改进：删除也记下来（带删除标记的集合）。合并规则要按数据专门设计，这是可用优先付出的代价。");
      note("a", 240, 215, "没有主机，谁来发现副本掉线、补齐数据？", "next");
      await next(4);
    },

    // A5: who is alive: gossip and anti-entropy, lose ③
    async () => {
      box("R1", 110, 90, { title: "R1", lines: ["数据：齐"], w: 120 });
      box("R2", 370, 90, { title: "R2", lines: ["数据：齐"], w: 120 });
      box("R3", 110, 280, { title: "R3", lines: ["数据：齐"], w: 120 });
      box("R4", 370, 280, { title: "R4", lines: ["数据：齐"], w: 120 });
      await say("说明", "没有主机，也就不需要选主：一致优先第 3 步那一大块，这里没有。可写的时候要挑副本，补数据要找对方，还是得知道谁在。");
      await say("补救", "gossip：每台机器每隔一会儿随便挑一台，交换自己知道的成员和心跳，几轮就传遍。");
      await both(msg("R1", "R2", "成员表"), msg("R3", "R4", "成员表"));
      await both(msg("R2", "R4", "成员表"), msg("R4", "R3", "成员表"));
      cls("R3", "slow");
      await both(msg("R1", "R3", "成员表", { lost: true }), msg("R4", "R3", "成员表", { lost: true }));
      note("q", 240, 185, "R3：坏了？还是慢了？", "bad");
      loseG(5);
      await say("丢掉", "③ 知道谁还活着：收不到 R3 的消息，证明不了它坏了（引理甲）。精确版：做不出不会误判的故障检测 [6]。");
      await msg("R1", "R4", "加 毛巾");
      setLine("R1", 0, "数据：齐"); setLine("R4", 0, "数据：齐");
      setLine("R3", 0, "数据：缺 2 条", "bad");
      await say("说明", "但这里误判的代价小：R3 不回话，写就先写到别的副本；就算它其实还活着，也不会出现两个主机。");
      cls("R3", "slow", false);
      unnote("q");
      await msg("R3", "R1", "我回来了");
      await say("补救", "反熵：R3 回来后，和 R1 比对 Merkle 树（按数据分段算出的哈希树），只传不一样的那几段。");
      await msg("R1", "R3", "树根哈希");
      await msg("R3", "R1", "不一样", { kind: "rep" });
      await msg("R1", "R3", "差的 2 条", { dur: 1400 });
      setLine("R3", 0, "数据：齐", "good");
      note("q", 240, 185, "每台机器都存全部购物车，装不下", "next");
      await next(5);
    },

    // A6: consistent hashing
    async () => {
      const cx = 240, cy = 185, r = 125;
      const at = d => [cx + r * Math.sin(d * Math.PI / 180), cy - r * Math.cos(d * Math.PI / 180)];
      await say("问题", "每台机器都存全部购物车，装不下了，要拆开存。");
      el("circle", { cx, cy, r, class: "ring" }, L.back);
      const keys = {};
      function key(name, d) {
        const [x, y] = at(d), [lx, ly] = [cx + (r + 22) * Math.sin(d * Math.PI / 180), cy - (r + 22) * Math.cos(d * Math.PI / 180)];
        const g = el("g", {}, L.back);
        el("circle", { cx: x, cy: y, r: 5, class: "key" }, g);
        el("text", { x: lx, y: ly + 4, class: "keylabel", "text-anchor": "middle" }, g, name);
        keys[name] = g;
        fadeIn(g);
      }
      [["R1", 0], ["R2", 90], ["R3", 180], ["R4", 270]].forEach(([n, d]) => {
        const [x, y] = at(d);
        box(n, x, y, { title: n, lines: ["—"], w: 74 });
      });
      key("张三", 45); key("李四", 140); key("王五", 230); key("赵六", 320);
      await say("补救", "一致性哈希：机器和购物车都按哈希值放到一个环上，每个购物车归顺时针方向的下一台机器。");
      setLine("R2", 0, "张三", "info"); setLine("R3", 0, "李四", "info");
      setLine("R4", 0, "王五", "info"); setLine("R1", 0, "赵六", "info");
      await wait(1200);
      // R5 sits on the ring at 70 degrees; its box goes outside, joined by a short line.
      const [d5x, d5y] = at(70);
      const [x5, y5] = [cx + 175 * Math.sin(70 * Math.PI / 180), cy - 175 * Math.cos(70 * Math.PI / 180)];
      el("line", { x1: d5x, y1: d5y, x2: x5, y2: y5, class: "ring" }, L.back);
      el("circle", { cx: d5x, cy: d5y, r: 5, class: "key" }, L.back);
      box("R5", x5, y5, { title: "R5（新）", lines: ["—"], w: 86, kind: "server new" });
      await say("说明", "加一台 R5，放在环上 R1 和 R2 之间：");
      await msg("R2", "R5", "张三的购物车");
      setLine("R2", 0, "—"); setLine("R5", 0, "张三", "good");
      await say("说明", "只有 R1 到 R5 这一小段要搬，别的购物车都不动。机器越多，每次加减搬的越少。");
      note("q", cx, cy + 5, "扣库存、付款没法事后合并", "next");
      await next(6);
    },

    // A7: the few operations that need consensus, lose ⑤
    async () => {
      client("z", 70, 90, "张三", "买牙刷");
      client("l", 70, 280, "李四", "买牙刷");
      box("I1", 330, 90, { title: "库存副本 1", lines: ["牙刷 剩 1"], w: 150 });
      box("I2", 330, 280, { title: "库存副本 2", lines: ["牙刷 剩 1"], w: 150 });
      await say("问题", "最后一支牙刷，张三和李四同时下单。要是库存也按可用优先，各写各的：");
      await both(msg("z", "I1", "扣 1"), msg("l", "I2", "扣 1"));
      setLine("I1", 0, "牙刷 剩 0", "info"); setLine("I2", 0, "牙刷 剩 0", "info");
      await both(msg("I1", "z", "成功", { kind: "rep" }), msg("I2", "l", "成功", { kind: "rep" }));
      await both(msg("I1", "I2", "同步"), msg("I2", "I1", "同步"));
      setLine("I1", 0, "牙刷 剩 -1", "bad"); setLine("I2", 0, "牙刷 剩 -1", "bad");
      note("q", 330, 185, "卖超了：没法事后合并", "bad");
      loseG(7);
      await say("丢掉", "⑤ 一把锁防并发：要一支牙刷只卖一次，两台副本得交接一把锁。“我放了”可能丢（引理甲），“我拿到了”对方也不确定（引理乙）。精确版：锁能解两方共识 [9]，而共识在这种网络里没有保证 [8]。");
      clearStage();
      client("z", 70, 90, "张三", "买牙刷");
      client("l", 70, 280, "李四", "买牙刷");
      box("K", 330, 185, { title: "库存（共识组）", lines: ["牙刷 剩 1"], w: 170, kind: "server leader" });
      await say("补救", "只把这几种操作交给共识：库存放进一个共识组（底下是 Raft 或锁服务 [10]），扣减排成一个顺序。");
      await msg("z", "K", "扣 1");
      setLine("K", 0, "牙刷 剩 0", "good");
      await msg("K", "z", "成功", { kind: "rep" });
      await msg("l", "K", "扣 1");
      await msg("K", "l", "卖完了", { kind: "bad" });
      await say("说明", "一致优先在第 5 步就请出共识，管所有写入；这里到第 7 步才请出来，只管扣库存、付款这几种。购物车本身照旧可用优先。");
      note("q", 330, 260, "机器和调用变多，慢节点影响面变大", "next");
      await next(7);
    },

    // A8: same as the consistency-first route
    async () => {
      await say("说明", "第 8 到 10 步，两条路线几乎一样。先看过载：同样分不清慢和坏，只能等、只能重试（引理甲）。下面用一致优先路线的同一段演示：");
      await BOOK[8]();
    },

    // A9: testing: check convergence, not linearizability
    async () => {
      box("K", 240, 40, { title: "检查器：停止写入后，副本最终应一致", kind: "checker" });
      box("R1", 90, 180, { title: "R1", lines: ["牙膏 牙刷"], w: 130 });
      box("R2", 240, 180, { title: "R2", lines: ["牙膏"], w: 120 });
      box("R3", 390, 180, { title: "R3", lines: ["牙膏 毛巾"], w: 130 });
      await say("问题", "bug 同样只在特定时机出现：事件的先后每次运行都不同（引理乙），丢失、延迟、宕机从接收方看一样（引理甲）。");
      await say("说明", "但检查的东西不同。一致优先查“历史能不能排成单机顺序”；可用优先本来允许读到旧的，查的是：停止写入、网络恢复后，所有副本最终是否一样。");
      await both(msg("R1", "R2", "牙膏 牙刷"), msg("R3", "R2", "牙膏 毛巾"));
      setLine("R2", 0, "牙膏 毛巾", "bad");
      await both(msg("R2", "R1", "牙膏 毛巾"), msg("R2", "R3", "牙膏 毛巾"));
      setLine("R1", 0, "牙膏 毛巾", "bad");
      box("K", 240, 40, { title: "检查器：牙刷丢了 ✗", kind: "checker bad" });
      await say("问题", "合并代码有 bug：R2 同时收到两个并发版本，按时间戳只留了后到的那个，牙刷丢了。");
      await say("补救", "确定性模拟按种子重放这场故障，想看几遍看几遍。修成按并集合并：");
      setLine("R1", 0, "牙膏 牙刷"); setLine("R2", 0, "牙膏"); setLine("R3", 0, "牙膏 毛巾");
      await both(msg("R1", "R2", "牙膏 牙刷"), msg("R3", "R2", "牙膏 毛巾"));
      setLine("R2", 0, "牙膏 牙刷 毛巾", "good");
      await both(msg("R2", "R1", "合并结果"), msg("R2", "R3", "合并结果"));
      setLine("R1", 0, "牙膏 牙刷 毛巾", "good"); setLine("R3", 0, "牙膏 牙刷 毛巾", "good");
      box("K", 240, 40, { title: "检查器：三份一致 ✓", kind: "checker good" });
      note("n", 240, 270, "系统还要不断改动", "next");
      await next(9);
    },

    // A10: change while running: old and new versions side by side
    async () => {
      box("R1", 110, 150, { title: "R1 · 旧版本", lines: ["牙膏"], w: 170 });
      box("R2", 370, 150, { title: "R2 · 新版本", lines: ["牙膏"], w: 170, kind: "server new" });
      client("z", 370, 300, "张三", "客户端");
      await say("问题", "系统要一直改。升级只能一台一台换：所有机器同时切到新版本，就是同时进攻，做不到（引理乙）[3]。所以新旧版本必然同时在线。");
      await say("问题", "新版本给购物车加了“优惠券”字段：");
      await msg("z", "R2", "用券 #88");
      setLine("R2", 0, "牙膏 · 券 #88", "good");
      await msg("R2", "R1", "同步（带券）");
      setLine("R1", 0, "牙膏（不认识券，丢掉）", "bad");
      await msg("R1", "R2", "同步");
      setLine("R2", 0, "牙膏", "bad");
      note("n", 240, 230, "券没了", "bad");
      await say("问题", "旧版本不认识新字段，读进来就丢掉，再同步回去，新版本写的券也没了。");
      unnote("n");
      setLine("R1", 0, "牙膏"); setLine("R2", 0, "牙膏 · 券 #88");
      await msg("R2", "R1", "同步（带券）");
      setLine("R1", 0, "牙膏 · ？（原样保留）", "good");
      await msg("R1", "R2", "同步");
      setLine("R2", 0, "牙膏 · 券 #88", "good");
      await say("补救", "兼容的数据格式：旧版本保留不认识的字段，原样写回。加减机器则靠第 6 步的一致性哈希，只搬一小段。");
      await say("说明", "这一切，同样在不停机的情况下完成。");
    },

    // A finale: both routes side by side
    async () => {
      el("image", { href: "ebook/images/routes.png", x: 118, y: 6, width: 244, height: 348 }, L.back);
      await say("说明", "两条路线放在一起看：五个保证一个不少都丢了，每一个都能追到引理甲或乙 [1][2][3]；不同的是先后和补救。可用优先没有选主，③ 和 ④ 的先后互换，共识从第 5 步挪到第 7 步，只管少数操作 [11]。");
      await say("说明", "所以十步不是唯一的路线：问题的集合由两将军问题决定；怎么分、怎么排、走哪条补救路线，由场景决定。");
    },
  ];
  let SCENES = BOOK;
  const LAST = BOOK.length - 1;  // both routes: steps 0-10 and the finale

  // ---------- running ----------
  async function run(i) {
    const t = ++token;
    scene = Math.max(0, Math.min(LAST, i));
    clearStage();
    if (scene < LAST) head(scene);
    else {
      capHead.textContent = R === D ? "整条链" : "两条路线对照";
      capList.innerHTML = "";
      cited.clear();
      showSources();
      setChain(R.nodes.length);
      pills[pills.length - 1].classList.add("cur");
    }
    try {
      await SCENES[scene]();
      if (t === token) finished();
    } catch (e) {
      if (e !== ABORT) console.error(e);
    }
  }

  // A scene has played to the end: stop and wait for a click.
  function finished() {
    paused = false;
    playBtn.dataset.state = "done";
    const nextBtn = root.querySelector(".next");
    if (scene >= LAST) {
      playBtn.textContent = "从头重播";
      nextBtn.classList.remove("ready");
    } else {
      playBtn.textContent = scene + 1 < LAST ? `播放第 ${scene + 1} 步` : "看整条链";
      nextBtn.classList.add("ready");
    }
  }

  function setPaused(p) {
    paused = p;
    svg.getAnimations({ subtree: true }).forEach(a => (p ? a.pause() : a.play()));
    playBtn.textContent = p ? "继续" : "暂停";
    playBtn.dataset.state = p ? "paused" : "playing";
    root.querySelector(".next").classList.remove("ready");
  }

  const speedBtns = [...root.querySelectorAll(".speed button")];
  function showSpeed() { speedBtns.forEach(b => b.classList.toggle("on", +b.dataset.v === speed)); }
  speedBtns.forEach(b => (b.onclick = () => {
    speed = +b.dataset.v;
    // Messages already in flight change speed too.
    svg.getAnimations({ subtree: true }).forEach(a => { if (a.effect && a.effect.getTiming().fill === "forwards") a.updatePlaybackRate(speed); });
    try { localStorage.setItem("chainSpeed", speed); } catch (e) { /* private mode */ }
    showSpeed();
  }));
  showSpeed();

  pills.forEach((p, j) => (p.onclick = () => { setPaused(false); run(j); }));
  root.querySelector(".prev").onclick = () => { setPaused(false); run(scene - 1); };
  root.querySelector(".next").onclick = () => { setPaused(false); run(scene + 1); };
  root.querySelector(".again").onclick = () => { setPaused(false); run(scene); };
  playBtn.onclick = () => {
    if (playBtn.dataset.state === "done") { setPaused(false); run(scene >= LAST ? 0 : scene + 1); return; }
    setPaused(!paused);
  };
  document.addEventListener("keydown", e => {
    if (e.target.closest && e.target.closest("input,textarea")) return;
    if (e.key === "ArrowRight") root.querySelector(".next").click();
    else if (e.key === "ArrowLeft") root.querySelector(".prev").click();
    else if (e.key === " ") { e.preventDefault(); playBtn.click(); }
  });

  // Route switch: 一致优先 (the book) or 可用优先 (?route=avail).
  const routeBtns = [...root.querySelectorAll(".route button")];
  function setRoute(r) {
    R = r === "avail" ? D.avail : D;
    SCENES = r === "avail" ? AVAIL : BOOK;
    routeBtns.forEach(b => b.classList.toggle("on", b.dataset.r === r));
    pills.forEach((p, j) => {
      const nd = R.nodes[j];
      p.classList.toggle("lost", !!(nd && nd[3]));
      p.title = nd ? `第 ${nd[0]} 步 · ${nd[1]}` : (R === D ? "整条链" : "两条路线对照");
    });
    const u = new URL(location.href);
    if (r === "avail") u.searchParams.set("route", "avail"); else u.searchParams.delete("route");
    history.replaceState(null, "", u);
  }
  routeBtns.forEach(b => (b.onclick = () => { setRoute(b.dataset.r); setPaused(false); run(0); }));
  setRoute(new URLSearchParams(location.search).get("route") === "avail" ? "avail" : "book");

  setPaused(false);
  run(0);
})();
