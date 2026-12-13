#!/usr/bin/env python3
"""Draw two routes through the same problems (全书回顾·换个人推，会一样吗).

Left: this book's route, consistency first (an account balance).
Right: an availability-first route (a shopping cart, Dynamo-style).
Dashed red lines join the boxes where the same single-machine guarantee
is lost, so the reader sees the set is the same and the order is not.

Writes docs/ebook/images/routes.svg; render it to routes.png with
scripts/render_png.js.
"""
import html
import pathlib

OUT = pathlib.Path(__file__).resolve().parent.parent / "docs" / "ebook" / "images" / "routes.svg"

# (title, remedy, lost guarantee number or None)
BOOK = [
    ("一台机器", "五个保证都还在", None),
    ("网络调用", "请求编号，服务端去重", 1),
    ("主备复制", "多数派确认、读己之写", 2),
    ("主机切换", "投票选主、任期号、租约", 3),
    ("多个时钟", "单调时钟、逻辑时钟", 4),
    ("统一顺序", "共识（Raft），复制日志", None),
    ("网络断开", "账户选 CP，点赞选 AP", None),
    ("数据分片", "两阶段提交", 5),
    ("服务互调", "退避、限流、有界队列", None),
    ("系统变复杂", "确定性模拟、检查器", None),
    ("持续变更", "成员变更、在线迁移", None),
]

AVAIL = [
    ("一台机器", "五个保证都还在", None),
    ("网络调用", "请求编号，服务端去重", 1),
    ("无主复制", "任意副本可写，W + R > N", 2),
    ("并发写冲突", "向量时钟，保留并发版本", 4),
    ("网络断开", "照常写，事后合并（CRDT）", None),
    ("谁还活着", "gossip 传成员，反熵补数据", 3),
    ("数据分片", "一致性哈希", None),
    ("少数强一致操作", "只有扣库存走共识", 5),
    ("服务互调", "退避、限流、有界队列", None),
    ("系统变复杂", "检查最终收敛", None),
    ("持续变更", "兼容格式、在线迁移", None),
]

# The new problem each remedy leaves behind on the availability-first route
# (the animation's "新问题" line from step i to i+1).
AVAIL_EDGES = [
    "一台机器扛不住、会坏、离得远，只好用多台机器",
    "购物车只在一台机器上，坏了就没了",
    "没有主机统一排序，两个人同时写到不同副本",
    "副本之间的网络也会整段断开",
    "没有主机，谁来发现副本掉线、把缺的数据补上",
    "每台机器都存全部购物车，装不下",
    "扣库存、付款没法事后合并",
    "机器和调用变多，慢节点影响面变大",
    "机制叠在一起，bug 只在特定时机出现",
    "系统还要不断改动",
]

MARK = {1: "① 结果是确定的", 2: "② 读到的就是最新的", 3: "③ 知道谁还活着", 4: "④ 只有一个时钟", 5: "⑤ 一把锁防并发"}

W = 760
COL_W, NODE_H, GAP = 280, 54, 22
LX, RX = 40, W - 40 - COL_W
TOP = 120
FONT = "PingFang SC, Hiragino Sans GB, Noto Sans CJK SC, Source Han Sans SC, Microsoft YaHei, sans-serif"

BLUE_FILL, BLUE_LINE = "#eef3fb", "#4a6fa5"
GREEN_FILL, GREEN_LINE = "#eef7f0", "#3d8b5a"
RED_FILL, RED_LINE = "#fdecea", "#c0392b"
INK, MUTED = "#1f2328", "#57606a"


def text(x, y, s, size, color=INK, weight="normal", anchor="start"):
    return (f'<text x="{x}" y="{y}" font-size="{size}" fill="{color}" font-weight="{weight}" '
            f'text-anchor="{anchor}">{html.escape(s)}</text>')


def column(parts, x, nodes, fill, line, arrow):
    cx = x + COL_W / 2
    for i, (title, remedy, lost) in enumerate(nodes):
        y = TOP + i * (NODE_H + GAP)
        f, l, sw = (RED_FILL, RED_LINE, 2.5) if lost else (fill, line, 1.5)
        parts.append(f'<rect x="{x}" y="{y}" width="{COL_W}" height="{NODE_H}" rx="9" '
                     f'fill="{f}" stroke="{l}" stroke-width="{sw}"/>')
        parts.append(text(x + 12, y + 22, f"{i}", 14, l, "bold"))
        parts.append(text(x + 34, y + 22, title, 15, INK, "bold"))
        if lost:
            parts.append(text(x + COL_W - 10, y + 22, "丢" + MARK[lost][0], 13, RED_LINE, "bold", "end"))
        parts.append(text(x + 34, y + 42, remedy, 13, MUTED))
        if i < len(nodes) - 1:
            y1, y2 = y + NODE_H, y + NODE_H + GAP
            parts.append(f'<line x1="{cx}" y1="{y1 + 2}" x2="{cx}" y2="{y2 - 3}" stroke="{line}" '
                         f'stroke-width="1.8" marker-end="url(#{arrow})"/>')


def mid_y(i):
    return TOP + i * (NODE_H + GAP) + NODE_H / 2


def main():
    n = len(BOOK)
    legend_y = TOP + n * (NODE_H + GAP) + 6
    h = legend_y + 5 * 22 + 20
    parts = [
        f'<svg xmlns="http://www.w3.org/2000/svg" width="{W}" height="{h}" viewBox="0 0 {W} {h}" '
        f'font-family="{FONT}">',
        '<defs>'
        f'<marker id="ab" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto">'
        f'<path d="M0,0 L10,5 L0,10 z" fill="{BLUE_LINE}"/></marker>'
        f'<marker id="ag" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto">'
        f'<path d="M0,0 L10,5 L0,10 z" fill="{GREEN_LINE}"/></marker></defs>',
        f'<rect width="{W}" height="{h}" fill="#ffffff"/>',
        text(W / 2, 34, "同样的问题，两条路线：丢掉的五个保证相同，先后和补救不同", 19, weight="bold", anchor="middle"),
        text(LX + COL_W / 2, 78, "本书：一致优先", 16, BLUE_LINE, "bold", "middle"),
        text(LX + COL_W / 2, 98, "账户余额，错一分钱都不行", 13, MUTED, anchor="middle"),
        text(RX + COL_W / 2, 78, "另一条：可用优先", 16, GREEN_LINE, "bold", "middle"),
        text(RX + COL_W / 2, 98, "购物车，任何时候都要能加商品", 13, MUTED, anchor="middle"),
    ]
    # Same guarantee lost on both sides: join them, under the boxes.
    where = {}
    for side, nodes in (("L", BOOK), ("R", AVAIL)):
        for i, (_, _, lost) in enumerate(nodes):
            if lost:
                where.setdefault(lost, {})[side] = i
    for g in sorted(where):
        li, ri = where[g]["L"], where[g]["R"]
        parts.append(f'<line x1="{LX + COL_W}" y1="{mid_y(li)}" x2="{RX}" y2="{mid_y(ri)}" '
                     f'stroke="{RED_LINE}" stroke-width="1.8" stroke-dasharray="5 4" opacity="0.8"/>')
    column(parts, LX, BOOK, BLUE_FILL, BLUE_LINE, "ab")
    column(parts, RX, AVAIL, GREEN_FILL, GREEN_LINE, "ag")
    # Legend: the five guarantees.
    for k in range(1, 6):
        parts.append(text(LX, legend_y + 18 + (k - 1) * 22, MARK[k], 13.5, RED_LINE))
    notes = ["红框：这一步丢掉一个单机保证", "红虚线：两条路线丢掉同一个保证",
             "③ ④ 的先后互换；可用优先没有“选主”", "共识从第 5 步挪到第 7 步，只管少数操作"]
    for k, s in enumerate(notes):
        parts.append(text(RX - 40, legend_y + 18 + k * 22, s, 13.5, MUTED))
    parts.append("</svg>")
    OUT.write_text("\n".join(parts) + "\n", encoding="utf-8")
    print("wrote", OUT)


if __name__ == "__main__":
    main()
