#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""把 source_blocks.json 里 Markdown 原文块转成语义 HTML（表格→table、代码→pre、行内标记→标签）。

为什么需要这一步：build_source_blocks.py 的 --text-file 分支按行切块、不解析 Markdown，
51 个 GFM 表格与 6 个代码块会以 `<p>| a | b |</p>` 形式进入 Word（竖线与星号原样显示）。
本脚本只改 html 与 text 的**表示形式**，不改任何一个字。
"""
import json
import re
import sys
from html import escape

PATH = sys.argv[1]
blocks = json.load(open(PATH, encoding="utf-8"))


def inline(s: str) -> str:
    """行内 Markdown → HTML（先转义，再替换标记）。"""
    s = escape(s, quote=False)
    s = re.sub(r"`([^`]+)`", r"<code>\1</code>", s)
    s = re.sub(r"\*\*([^*]+)\*\*", r"<strong>\1</strong>", s)
    s = re.sub(r"(?<!\*)\*([^*\n]+)\*(?!\*)", r"<em>\1</em>", s)
    s = re.sub(r"\[([^\]]+)\]\(([^)\s]+)\)", r'<a href="\2">\1</a>', s)
    return s


def plain(s: str) -> str:
    """与 inline 对应：去掉标记但一个字不丢（供文字覆盖门禁做基线）。"""
    s = re.sub(r"`([^`]+)`", r"\1", s)
    s = re.sub(r"\*\*([^*]+)\*\*", r"\1", s)
    s = re.sub(r"(?<!\*)\*([^*\n]+)\*(?!\*)", r"\1", s)
    s = re.sub(r"\[([^\]]+)\]\(([^)\s]+)\)", r"\1", s)
    return s


SEP = re.compile(r"^\s*\|?[\s:|-]*-[\s:|-]*\|?\s*$")


def split_row(line: str):
    line = line.strip()
    if line.startswith("|"):
        line = line[1:]
    if line.endswith("|"):
        line = line[:-1]
    return [c.strip() for c in line.split("|")]


def is_table(text: str) -> bool:
    lines = [l for l in text.split("\n") if l.strip()]
    return len(lines) >= 2 and "|" in lines[0] and bool(SEP.match(lines[1]))


def build_table(text: str):
    lines = [l for l in text.split("\n") if l.strip()]
    head = split_row(lines[0])
    rows = [split_row(l) for l in lines[2:]]
    html = ['<table class="md-table"><thead><tr>']
    html += [f"<th>{inline(c)}</th>" for c in head]
    html.append("</tr></thead><tbody>")
    for r in rows:
        # 列数不齐时补空，避免 docx 转换器把行截断
        r = (r + [""] * len(head))[: len(head)]
        html.append("<tr>" + "".join(f"<td>{inline(c)}</td>" for c in r) + "</tr>")
    html.append("</tbody></table>")
    text_plain = "\n".join(" ".join(x for x in r if x) for r in [head] + rows)
    return "".join(html), text_plain


def convert(b):
    text = b.get("text") or ""
    t = b.get("type")
    if t == "image" or not text.strip():
        return
    body = text.strip("\n")

    # 1) 代码块
    if body.lstrip().startswith("```"):
        lines = body.split("\n")
        lang = lines[0].strip("`").strip()
        inner = [l for l in lines[1:] if not l.strip().startswith("```")]
        code = "\n".join(inner)
        b["html"] = (
            f'<pre class="code"><code data-lang="{escape(lang)}">'
            + escape(code, quote=False)
            + "</code></pre>"
        )
        b["text"] = code
        return

    # 2) GFM 表格
    if is_table(body):
        b["html"], b["text"] = build_table(body)
        return

    lines = [l for l in body.split("\n")]
    nonempty = [l for l in lines if l.strip()]

    # 3) 引用块
    if nonempty and all(l.lstrip().startswith(">") for l in nonempty):
        inner = []
        for l in lines:
            s = l.lstrip()
            s = s[1:].lstrip() if s.startswith(">") else s
            inner.append(plain(s))
        b["html"] = "<blockquote><p>" + "<br>".join(inline(x) for x in inner) + "</p></blockquote>"
        b["text"] = "\n".join(inner)
        return

    # 4) 列表（无序 / 有序）
    if nonempty and all(re.match(r"^\s*([-*+]|\d+\.)\s+", l) for l in nonempty):
        ordered = bool(re.match(r"^\s*\d+\.", nonempty[0]))
        tag = "ol" if ordered else "ul"
        items, texts = [], []
        for l in nonempty:
            s = re.sub(r"^\s*([-*+]|\d+\.)\s+", "", l)
            items.append(f"<li>{inline(s)}</li>")
            texts.append(plain(s))
        b["html"] = f"<{tag}>" + "".join(items) + f"</{tag}>"
        b["text"] = "\n".join(texts)
        return

    # 5) 普通段落（保留换行）
    b["html"] = "<p>" + "<br>".join(inline(l) for l in lines) + "</p>"
    b["text"] = "\n".join(plain(l) for l in lines)


for b in blocks:
    convert(b)

json.dump(blocks, open(PATH, "w", encoding="utf-8"), ensure_ascii=False, indent=1)
tb = sum(1 for b in blocks if "<table" in (b.get("html") or ""))
cd = sum(1 for b in blocks if "<pre" in (b.get("html") or ""))
print(json.dumps({"success": True, "blocks": len(blocks), "tables": tb, "codes": cd}, ensure_ascii=False))
