#!/usr/bin/env python3
"""Refresh the demo output in book.md.

Every "跑一跑" section shows the output of `go run ./cmd/sim -step N`
(seed 1) in the code block that follows the command. After changing the
code, run this from the repository root:

    python3 docs/ebook/refresh.py

It reruns each step and replaces those blocks; the rest of the book is
left as it is.
"""
import pathlib
import re
import subprocess

book = pathlib.Path(__file__).with_name("book.md")
text = book.read_text(encoding="utf-8")


def output(step):
    out = subprocess.run(["go", "run", "./cmd/sim", "-step", step, "-seed", "1"],
                         check=True, capture_output=True, text=True, encoding="utf-8").stdout
    lines = [l for l in out.split("\n") if not l.startswith("==== 第")]
    if "-- 结论 --" in lines:  # the chapter's own summary replaces it
        lines = lines[:lines.index("-- 结论 --")]
    return "\n".join(lines).strip("\n")


pattern = re.compile(r"(`go run \./cmd/sim -step (\d+)`：\n\n```\n)(.*?)(\n```)", re.S)
text, n = pattern.subn(lambda m: m.group(1) + output(m.group(2)) + m.group(4), text)
book.write_text(text, encoding="utf-8")
print(f"refreshed {n} blocks")
