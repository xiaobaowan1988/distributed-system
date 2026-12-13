#!/usr/bin/env python3
"""Build the GitHub Pages site from the ebook.

    python3 scripts/build_site.py

reads docs/ebook/book.md and writes the site into docs/ (index.html, one
page per chapter, assets/site.css). GitHub Pages serves docs/ from the
default branch. Needs pandoc. Rerun after changing the book.
"""
import hashlib
import html
import json
import pathlib
import re
import subprocess
import sys
import urllib.parse

sys.dont_write_bytecode = True
sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import draw_chain  # noqa: E402  the chain's data, shared with the figure
import draw_routes  # noqa: E402  the availability-first route, shared with its figure

ROOT = pathlib.Path(__file__).resolve().parent.parent
DOCS = ROOT / "docs"
BOOK = DOCS / "ebook" / "book.md"
REPO = "https://github.com/xiaobaowan1988/distributed-system"
BRANCH = "claude/wonderful-edison-v0jmhh"
EPUB = "ebook/" + urllib.parse.quote("从零推导分布式系统的挑战.epub")
TITLE = "从零推导分布式系统的挑战"

# What starts each step: a lost guarantee, or the cost of the previous fix.
TAGS = {
    0: ("起点", "单机白送的五个保证"),
    1: ("丢掉", "结果是确定的"),
    2: ("丢掉", "读到的就是最新的"),
    3: ("丢掉", "知道谁还活着"),
    4: ("丢掉", "只有一个时钟"),
    5: ("代价", "排不出全局顺序"),
    6: ("代价", "共识要凑够多数派"),
    7: ("丢掉", "一把锁防并发"),
    8: ("代价", "机器和调用变多"),
    9: ("代价", "机制叠加，bug 难找"),
    10: ("代价", "系统要不停地改"),
}


def split_chapters(text):
    chapters = []
    for part in re.split(r"(?m)^(?=# )", text):
        if not part.strip():
            continue
        title = part.splitlines()[0][2:].strip()
        m = re.match(r"第 (\d+) 步：(.*)", title)
        if m:
            n = int(m.group(1))
            slug, short, num = f"step-{n}.html", m.group(2), n
        elif title.startswith("写在前面"):
            slug, short, num = "preface.html", title, None
        elif title.startswith("全书回顾"):
            slug, short, num = "review.html", title, None
        else:
            slug, short, num = "appendix.html", title, None
        body = part.split("\n", 1)[1]
        chapters.append({"title": title, "short": short, "slug": slug, "num": num, "md": body})
    return chapters


def to_html(md):
    out = subprocess.run(
        ["pandoc", "-f", "markdown", "-t", "html5", "--highlight-style=pygments"],
        input=md, capture_output=True, text=True, encoding="utf-8", check=True).stdout
    # Link package names to the code.
    def link(m):
        path = m.group(1)
        return f'<a class="code-link" href="{REPO}/tree/{BRANCH}/{path}"><code>{path}</code></a>'
    out = re.sub(r"<code>((?:internal|cmd)/[a-z/_.0-9]+?)</code>", link, out)
    # Citations point at the reference list at the end of 全书回顾.
    out = out.replace('href="#refs"', 'href="review.html#refs"')
    # Images in the book are relative to docs/ebook/.
    out = out.replace('src="images/', 'src="ebook/images/')
    return out


def nav_list(chapters, current):
    items = []
    for c in chapters:
        cls = ' class="current"' if c["slug"] == current else ""
        label = html.escape(c["short"])
        if c["num"] is not None:
            label = f'<span class="n">{c["num"]}</span>{label}'
        items.append(f'<li{cls}><a href="{c["slug"]}">{label}</a></li>')
    return "\n".join(items)


def ver(path):
    """A short content hash, so browsers fetch a changed file instead of a cached one."""
    return hashlib.sha1((DOCS / path).read_bytes()).hexdigest()[:8]


def page(title, body, chapters, current, description=""):
    return f"""<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{html.escape(title)}</title>
<meta name="description" content="{html.escape(description)}">
<link rel="stylesheet" href="assets/site.css?v={ver('assets/site.css')}">
</head>
<body>
<header class="top">
  <a class="brand" href="index.html">{TITLE}</a>
  <nav class="links"><a href="{EPUB}">EPUB</a><a href="{REPO}">GitHub</a></nav>
  <button class="menu" aria-label="目录" onclick="document.body.classList.toggle('open')">目录</button>
</header>
<div class="layout">
<aside class="toc"><ol>
{nav_list(chapters, current)}
</ol></aside>
<main>
{body}
</main>
</div>
</body>
</html>
"""


def chapter_page(chapters, i):
    c = chapters[i]
    head = ""
    if c["num"] is not None:
        kind, what = TAGS[c["num"]]
        head = (f'<p class="kicker">第 {c["num"]} 步 · <span class="tag {"lost" if kind == "丢掉" else "cost" if kind == "代价" else ""}">'
                f'{kind}</span>{html.escape(what)}</p><h1>{html.escape(c["short"])}</h1>')
    else:
        head = f"<h1>{html.escape(c['title'])}</h1>"
    prev = chapters[i - 1] if i > 0 else None
    nxt = chapters[i + 1] if i + 1 < len(chapters) else None
    pager = '<nav class="pager">'
    pager += f'<a class="prev" href="{prev["slug"]}"><small>上一章</small>{html.escape(prev["title"])}</a>' if prev else "<span></span>"
    pager += f'<a class="next" href="{nxt["slug"]}"><small>下一章</small>{html.escape(nxt["title"])}</a>' if nxt else "<span></span>"
    pager += "</nav>"
    body = f'<article class="chapter">{head}\n{to_html(c["md"])}</article>\n{pager}'
    return page(f'{c["title"]} · {TITLE}', body, chapters, c["slug"], c["title"])


def index_page(chapters):
    steps = [c for c in chapters if c["num"] is not None]
    cards = []
    for c in steps:
        kind, what = TAGS[c["num"]]
        cls = "lost" if kind == "丢掉" else "cost" if kind == "代价" else ""
        cards.append(f"""<a class="card" href="{c['slug']}">
  <span class="num">{c['num']}</span>
  <span class="ct">{html.escape(c['short'])}</span>
  <span class="cm"><span class="tag {cls}">{kind}</span>{html.escape(what)}</span>
</a>""")
    body = f"""
<section class="hero">
  <h1>{TITLE}</h1>
  <p class="sub">从一台机器出发，十步推导出一个分布式系统；每一步都有一段能运行的 Go 代码。</p>
  <p class="lead">一个保存账户余额的服务。单机靠共用一块内存，白送了五个保证：结果确定、读到最新、知道谁还活着、只有一个时钟、一把锁防并发。
  变成分布式系统以后，机器之间只能靠可能迟到、可能丢失的网络消息通信，五个保证一个个消失；补回它们的办法各有代价，而这些代价又引出新的问题。</p>
  <p class="actions">
    <a class="button primary" href="preface.html">开始阅读</a>
    <a class="button" href="chain.html">看动画：十步演一遍</a>
    <a class="button" href="{EPUB}">下载 EPUB</a>
    <a class="button" href="{REPO}">查看代码</a>
  </p>
</section>
<section>
  <h2>一环扣一环</h2>
  <p class="legend"><span class="tag lost">丢掉</span>丢掉一个单机保证　<span class="tag cost">代价</span>上一步补救带来的新问题</p>
  <div class="cards">
{chr(10).join(cards)}
  </div>
</section>
<section class="run">
  <h2>边读边跑</h2>
  <p>每章都有“在代码里”和“跑一跑”两节。模拟器是确定性的：同一个种子，网络、宕机、时钟都一模一样。</p>
<pre><code>git clone {REPO}
cd distributed-system
go run ./cmd/sim -step 5     # 运行第 5 步的演示
go test ./...                # 每一步都用 20 个种子检查</code></pre>
  <p>还有 <a href="review.html">全书回顾</a> 和 <a href="appendix.html">代码导读</a>。</p>
</section>
"""
    return page(TITLE, body, chapters, "index.html",
                "以一个账户余额服务为例，从单机出发，一步步推导分布式系统的挑战，每一步配一段能运行的 Go 代码。")


def chain_page(chapters):
    avail = [(i, t, r, draw_routes.MARK.get(g)) for i, (t, r, g) in enumerate(draw_routes.AVAIL)]
    data = {"nodes": draw_chain.NODES, "edges": draw_chain.EDGES,
            "story": draw_chain.STORY, "guarantees": draw_chain.GUARANTEES,
            "avail": {"nodes": avail, "edges": draw_routes.AVAIL_EDGES}}
    chips = "".join(f'<span class="chip">{html.escape(g)}</span>' for g in draw_chain.GUARANTEES)
    pills = "".join(
        f'<button class="{"lost" if lost else ""}" title="第 {n} 步 · {html.escape(t)}">{n}</button>'
        for n, t, _, lost in draw_chain.NODES) + '<button title="整条链">全</button>'
    body = f"""<article class="chapter">
<p class="kicker">动画</p>
<h1>十步是一条链</h1>
<p>把每一步演一遍：机器、副本、主机、日志、分区、分片，请求和消息在它们之间来回。
每一步都先看出什么问题，再看怎么补救，最后看补救留下的新问题，它就是下一步的起点。
红色的五步还会丢掉一个单机保证。</p>
<p>有两条路线可选：本书的<b>一致优先</b>（账户余额），和另一条<b>可用优先</b>（购物车，Dynamo 的做法）。
同样丢掉五个保证，先后和补救不同。</p>
<div id="chain">
  <p class="route"><span class="label">路线：</span><button data-r="book" class="on">一致优先（账户）</button><button data-r="avail">可用优先（购物车）</button></p>
  <p class="chips"><span class="label">单机的五个保证：</span>{chips}</p>
  <div class="steps" aria-label="跳到某一步">{pills}</div>
  <div class="stage"><svg viewBox="0 0 480 360" role="img" aria-label="十步动画"></svg></div>
  <div class="controls">
    <button class="prev">上一步</button><button class="play">暂停</button><button class="next">下一步</button><button class="again">本步重放</button>
    <span class="speed">速度 <button data-v="0.6">慢</button><button data-v="1">正常</button><button data-v="1.6">快</button></span>
  </div>
  <div class="cap-box" aria-live="polite"><div class="cap-head"></div><ul class="cap-list"></ul><p class="cap-src"></p></div>
  <p class="hint">每一步放完会停下，点“下一步”再接着看。键盘：← → 换一步，空格暂停或继续。静态的链条图见 <a href="review.html">全书回顾</a>。</p>
</div>
<script>window.CHAIN = {json.dumps(data, ensure_ascii=False)};</script>
<script src="assets/chain.js?v={ver('assets/chain.js')}"></script>
</article>"""
    return page(f"十步是一条链（动画） · {TITLE}", body, chapters, "chain.html",
                "动画：用机器、副本和消息把分布式系统的十步挑战演一遍。").replace(
        '</head>',
        f'<link rel="stylesheet" href="assets/chain.css?v={ver("assets/chain.css")}">\n</head>')


def main():
    chapters = split_chapters(BOOK.read_text(encoding="utf-8"))
    (DOCS / "assets").mkdir(exist_ok=True)
    (DOCS / ".nojekyll").write_text("")
    (DOCS / "CNAME").write_text("distributedtales.dev\n")  # GitHub Pages 自定义域名
    (DOCS / "index.html").write_text(index_page(chapters), encoding="utf-8")
    for i, c in enumerate(chapters):
        (DOCS / c["slug"]).write_text(chapter_page(chapters, i), encoding="utf-8")
    (DOCS / "chain.html").write_text(chain_page(chapters), encoding="utf-8")
    print(f"wrote index.html and {len(chapters)} chapters to {DOCS}")


if __name__ == "__main__":
    main()
