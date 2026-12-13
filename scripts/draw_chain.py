#!/usr/bin/env python3
"""Draw the chain of the ten steps (全书回顾·一环扣一环) as an SVG.

Writes docs/ebook/images/chain.svg; render it to chain.png with
scripts/render_png.js (the book and the site use the PNG, which every
e-reader can show).
"""
import html
import pathlib

OUT = pathlib.Path(__file__).resolve().parent.parent / "docs" / "ebook" / "images" / "chain.svg"

# (step, title, remedy, lost guarantee or None)
NODES = [
    (0, "一台机器", "五个保证都还在", None),
    (1, "网络调用", "补救：请求编号，服务端去重", "① 结果是确定的"),
    (2, "复制多份", "补救：多数派确认、读己之写", "② 读到的就是最新的"),
    (3, "主机切换", "补救：多数派投票、任期号、租约", "③ 知道谁还活着"),
    (4, "多个时钟", "补救：单调时钟、逻辑时钟", "④ 只有一个时钟"),
    (5, "统一顺序", "补救：共识（Raft），复制日志", None),
    (6, "网络断开", "补救：选 CP 或 AP，CRDT 合并", None),
    (7, "数据分片", "补救：两阶段提交", "⑤ 一把锁防并发"),
    (8, "服务互调", "补救：退避、限流、有界队列", None),
    (9, "系统变复杂", "补救：确定性模拟、检查、trace", None),
    (10, "持续变更", "补救：兼容格式、成员变更、在线迁移", None),
]

# The new problem each remedy leaves behind: the edge from step i to i+1.
EDGES = [
    "扛不住、会坏、离得远，只好用多台机器",
    "编号表只在一台机器上，坏了就没了",
    "一切都依赖主机，主机没响应了怎么办",
    "租约依赖时钟",
    "逻辑时钟也排不出并发操作的先后",
    "每次写入都要凑够多数派",
    "一个共识组的容量有上限",
    "机器和调用变多，慢节点影响面变大",
    "机制叠在一起，bug 只在特定时机出现",
    "系统还要不断改动",
]

# The running example from 全书回顾·用一个例子串起来, one line per step.
STORY = [
    "张三要取 80 元。只有一台机器时，五个保证都还在，一切都很简单。可一台机器扛不住、会坏、离得远。",
    "请求发出去没有回音。重试会扣两次，于是给请求编号，服务端去重。",
    "编号表和余额只在一台机器上，一坏就全没了，于是存三份。",
    "三份由主机统一写入。主机没响应时要换一个，选错了就会有两个主机。",
    "防止两个主机要靠租约，租约要靠时钟，而每台机器的时钟都不准。",
    "时钟靠不住，就排不出全局顺序，只能让机器投票决定顺序，也就是共识。",
    "共识要多数派同意，网络一断，少数派那边就不能用了。",
    "一个共识组装不下所有账户，只好拆开存，跨组转账又需要事务。",
    "机器和互相调用多了，一台变慢就会层层传导，拖垮整个系统。",
    "这么多机制叠在一起，bug 只在特定时机出现，难复现、难定位。",
    "而这一切，还要在不停机的情况下升级、扩容。",
]

GUARANTEES = ["① 结果是确定的", "② 读到的就是最新的", "③ 知道谁还活着", "④ 只有一个时钟", "⑤ 一把锁防并发"]

W = 680
NODE_X, NODE_W, NODE_H = 210, 300, 58
GAP = 46
TOP = 92
FONT = "PingFang SC, Hiragino Sans GB, Noto Sans CJK SC, Source Han Sans SC, Microsoft YaHei, sans-serif"

BLUE_FILL, BLUE_LINE = "#eef3fb", "#4a6fa5"
RED_FILL, RED_LINE = "#fdecea", "#c0392b"
INK, MUTED = "#1f2328", "#57606a"


def text(x, y, s, size, color=INK, weight="normal", anchor="start"):
    return (f'<text x="{x}" y="{y}" font-size="{size}" fill="{color}" font-weight="{weight}" '
            f'text-anchor="{anchor}">{html.escape(s)}</text>')


def main():
    h = TOP + len(NODES) * NODE_H + (len(NODES) - 1) * GAP + 30
    parts = [
        f'<svg xmlns="http://www.w3.org/2000/svg" width="{W}" height="{h}" viewBox="0 0 {W} {h}" '
        f'font-family="{FONT}">',
        '<defs><marker id="arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" '
        f'orient="auto-start-reverse"><path d="M0,0 L10,5 L0,10 z" fill="{BLUE_LINE}"/></marker>'
        '<marker id="arrow-red" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" '
        f'orient="auto-start-reverse"><path d="M0,0 L10,5 L0,10 z" fill="{RED_LINE}"/></marker></defs>',
        f'<rect width="{W}" height="{h}" fill="#ffffff"/>',
        text(W / 2, 34, "十步是一条链：每一环都是上一个补救的副作用", 20, weight="bold", anchor="middle"),
        # Legend.
        f'<rect x="120" y="52" width="16" height="16" rx="3" fill="{RED_FILL}" stroke="{RED_LINE}" stroke-width="2.5"/>',
        text(142, 65, "同时丢掉一个单机保证", 14, MUTED),
        f'<rect x="340" y="52" width="16" height="16" rx="3" fill="{BLUE_FILL}" stroke="{BLUE_LINE}" stroke-width="1.5"/>',
        text(362, 65, "起点只是上一步补救的代价", 14, MUTED),
    ]
    cx = NODE_X + NODE_W / 2
    for i, (n, title, remedy, lost) in enumerate(NODES):
        y = TOP + i * (NODE_H + GAP)
        fill, line, sw = (RED_FILL, RED_LINE, 2.5) if lost else (BLUE_FILL, BLUE_LINE, 1.5)
        parts.append(f'<rect x="{NODE_X}" y="{y}" width="{NODE_W}" height="{NODE_H}" rx="10" '
                     f'fill="{fill}" stroke="{line}" stroke-width="{sw}"/>')
        parts.append(text(NODE_X + 14, y + 24, f"第 {n} 步", 15, line, "bold"))
        parts.append(text(NODE_X + (90 if n >= 10 else 80), y + 24, title, 16, INK, "bold"))
        parts.append(text(NODE_X + 14, y + 46, remedy, 13.5, MUTED))
        if lost:
            # The lost guarantee comes in from the left.
            ty = y + NODE_H / 2
            parts.append(text(18, ty - 4, "丢掉", 13, RED_LINE))
            parts.append(text(18, ty + 14, lost, 14, RED_LINE, "bold"))
            parts.append(f'<line x1="166" y1="{ty}" x2="{NODE_X - 4}" y2="{ty}" stroke="{RED_LINE}" '
                         f'stroke-width="2" stroke-dasharray="5 4" marker-end="url(#arrow-red)"/>')
        if i < len(EDGES):
            y1, y2 = y + NODE_H, y + NODE_H + GAP
            parts.append(f'<line x1="{cx}" y1="{y1 + 2}" x2="{cx}" y2="{y2 - 3}" stroke="{BLUE_LINE}" '
                         f'stroke-width="2" marker-end="url(#arrow)"/>')
            parts.append(text(cx + 12, (y1 + y2) / 2 + 5, "新问题：" + EDGES[i], 13, INK))
    parts.append("</svg>")
    OUT.parent.mkdir(parents=True, exist_ok=True)
    OUT.write_text("\n".join(parts) + "\n", encoding="utf-8")
    print("wrote", OUT)


if __name__ == "__main__":
    main()
