#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""把测试方案 Markdown 渲染成单个完整 HTML（供 doc-converter 转 docx）。

为什么自己渲染而不直接用 source_blocks：build_source_blocks 的 --text-file 分支按行切块，
GFM 表格、``` 代码块（内部 `#` 注释还会被当标题）、列表都会走形。本脚本按块解析，
表格出真 <table>、代码出 <pre>，文字逐字保留。
"""
import re
import sys
from html import escape

SRC = sys.argv[1]
OUT = sys.argv[2]

lines = open(SRC, encoding="utf-8").read().split("\n")


def inline(s: str) -> str:
    s = escape(s, quote=False)
    s = re.sub(r"`([^`]+)`", r"<code>\1</code>", s)
    s = re.sub(r"\*\*([^*]+)\*\*", r"<strong>\1</strong>", s)
    s = re.sub(r"(?<!\*)\*([^*\n]+)\*(?!\*)", r"<em>\1</em>", s)
    s = re.sub(r"\[([^\]]+)\]\(([^)\s]+)\)", r'<a href="\2">\1</a>', s)
    return s


SEP = re.compile(r"^\s*\|?[\s:|-]*-[\s:|-]*\|?\s*$")


def split_row(line: str):
    line = line.strip()
    if line.startswith("|"):
        line = line[1:]
    if line.endswith("|"):
        line = line[:-1]
    return [c.strip() for c in line.split("|")]


# ---------- 分块 ----------
blocks = []
i = 0
n = len(lines)
while i < n:
    ln = lines[i]
    s = ln.strip()

    # 代码块
    if s.startswith("```"):
        lang = s.strip("`").strip()
        buf = []
        i += 1
        while i < n and not lines[i].strip().startswith("```"):
            buf.append(lines[i])
            i += 1
        i += 1
        blocks.append(("code", lang, "\n".join(buf)))
        continue

    if not s:
        i += 1
        continue

    # 标题
    m = re.match(r"^(#{1,4})\s+(.*)$", s)
    if m:
        blocks.append(("h", len(m.group(1)), m.group(2).strip()))
        i += 1
        continue

    # 分隔线（丢弃：docx 里 hr 会变成满版下边框）
    if re.match(r"^(-{3,}|\*{3,}|_{3,})$", s):
        i += 1
        continue

    # 表格
    if "|" in s and i + 1 < n and SEP.match(lines[i + 1]) and "-" in lines[i + 1]:
        head = split_row(s)
        i += 2
        rows = []
        while i < n and lines[i].strip() and "|" in lines[i]:
            rows.append(split_row(lines[i]))
            i += 1
        blocks.append(("table", head, rows))
        continue

    # 引用块
    if s.startswith(">"):
        buf = []
        while i < n and lines[i].strip().startswith(">"):
            buf.append(re.sub(r"^\s*>\s?", "", lines[i]))
            i += 1
        blocks.append(("quote", buf))
        continue

    # 列表
    if re.match(r"^\s*([-*+]|\d+\.)\s+", ln):
        ordered = bool(re.match(r"^\s*\d+\.", ln))
        items = []
        while i < n and re.match(r"^\s*([-*+]|\d+\.)\s+", lines[i]):
            items.append(re.sub(r"^\s*([-*+]|\d+\.)\s+", "", lines[i]).strip())
            i += 1
        blocks.append(("list", ordered, items))
        continue

    # 段落（连续非空、非特殊行）
    buf = []
    while i < n:
        t = lines[i]
        ts = t.strip()
        if not ts or ts.startswith("```") or ts.startswith(">") or re.match(r"^#{1,4}\s", ts):
            break
        if re.match(r"^(-{3,}|\*{3,}|_{3,})$", ts):
            break
        if "|" in ts and i + 1 < n and SEP.match(lines[i + 1]) and "-" in lines[i + 1]:
            break
        buf.append(t)
        i += 1
    blocks.append(("p", buf))

# ---------- 编号与目录 ----------
chapter = 0
toc = []  # (level, id, text)
html_body = []


def anchor_for(level, text):
    global chapter
    if level == 2:  # '## N.' → h1
        chapter += 1
        return f"sec-{chapter}"
    return None


for b in blocks:
    kind = b[0]
    if kind == "h":
        lvl, text = b[1], b[2]
        if lvl == 1:
            continue  # 文档标题进封面
        h = {2: 1, 3: 2, 4: 3}.get(lvl, 3)
        aid = f"sec-{chapter + 1}" if lvl == 2 else ""
        if lvl == 2:
            chapter += 1
            toc.append((1, aid, text))
        elif lvl == 3:
            toc.append((2, "", text))
        idattr = f' id="{aid}"' if aid else ""
        html_body.append(f'<h{h}{idattr}>{inline(text)}</h{h}>')
    elif kind == "p":
        body = "<br>".join(inline(x) for x in b[1])
        cls = ' class="lead"' if False else ""
        html_body.append(f"<p{cls}>{body}</p>")
    elif kind == "quote":
        html_body.append('<div class="note">' + "".join(f"<p>{inline(x)}</p>" for x in b[1] if x.strip()) + "</div>")
    elif kind == "list":
        tag = "ol" if b[1] else "ul"
        html_body.append(f"<{tag}>" + "".join(f"<li>{inline(x)}</li>" for x in b[2]) + f"</{tag}>")
    elif kind == "code":
        html_body.append(
            f'<pre><code data-lang="{escape(b[1])}">{escape(b[2], quote=False)}</code></pre>'
        )
    elif kind == "table":
        head, rows = b[1], b[2]
        out = ['<table><thead><tr>']
        out += [f"<th>{inline(c)}</th>" for c in head]
        out.append("</tr></thead><tbody>")
        for r in rows:
            r = (r + [""] * len(head))[: len(head)]
            out.append("<tr>" + "".join(f"<td>{inline(c)}</td>" for c in r) + "</tr>")
        out.append("</tbody></table>")
        html_body.append("".join(out))

# 目录：一级 + 嵌套二级
toc_items = []
open_sub = False
for lvl, aid, text in toc:
    if lvl == 1:
        if open_sub:
            toc_items.append("</ol></li>")
            open_sub = False
        toc_items.append(f'<li><a href="#{aid}">{escape(text)}</a>')
        toc_items.append("<ol>")
        open_sub = True
    else:
        if open_sub:
            toc_items.append(f"<li><a>{escape(text)}</a></li>")
if open_sub:
    toc_items.append("</ol></li>")
toc_html = "".join(toc_items)

DOC_TITLE = "webMine 三类端到端业务测试方案"

CSS = """
:root {
  --fs-body: 12pt;
  --fs-h1: 18pt;
  --fs-h2: 14.5pt;
  --fs-h3: 12.5pt;
  --fs-table: 9.5pt;
  --fs-code: 9pt;
  --fs-note: 10.5pt;
  --fs-toc: 11pt;
  --fs-toc-sub: 10pt;
  --fs-toc-title: 18pt;
  --fs-cover-meta: 10.5pt;
  --fs-cover-foot: 9.5pt;
  --fs-code-inline: 0.94em;
  --fs-cover-title: 30pt;
  --fs-cover-sub: 13pt;
  --ff-body: "SimSun", "宋体", serif;
  --ff-heading: "SimHei", "黑体", sans-serif;
  --ff-mono: "Consolas", "Courier New", monospace;
  --color-primary: #1F4E79;
  --color-accent: #2E75B6;
  --color-text: #1A1A1A;
  --color-muted: #5A5A5A;
  --color-border: #BFCEDD;
  --color-th-bg: #E8EEF5;
  --color-code-bg: #F6F7F9;
  --color-note-bg: #F2F6FA;
  --spacing-p: 0.55em;
  --spacing-h1: 1.4em;
  --spacing-h2: 1.0em;
  --page-content-width: 16.2cm;
  --margin-page: 2.2cm;
}
@page {
  size: A4;
  margin: 2.2cm 2.0cm 2.0cm 2.0cm;
  @bottom-center { content: "webMine 三类端到端业务测试方案 v1.1   ｜   第 " counter(page) " 页"; }
}
@page cover {
  @bottom-center { content: none; }
}
section[role="cover"] { page: cover; }
html { font-family: var(--ff-body); color: var(--color-text); }
body {
  max-width: var(--page-content-width);
  margin-left: auto;
  margin-right: auto;
  font-family: var(--ff-body);
  font-size: var(--fs-body);
  line-height: 1.72;
  color: var(--color-text);
}
p { font-size: var(--fs-body); line-height: 1.72; text-indent: 2em; margin: var(--spacing-p) 0; text-align: justify; }
h1 {
  font-family: var(--ff-heading); font-size: var(--fs-h1); font-weight: bold;
  color: var(--color-primary); margin: var(--spacing-h1) 0 0.6em 0; line-height: 1.35;
  border-bottom: 1.2pt solid var(--color-primary); padding-bottom: 0.18em;
}
h2 {
  font-family: var(--ff-heading); font-size: var(--fs-h2); font-weight: bold;
  color: var(--color-accent); margin: var(--spacing-h2) 0 0.45em 0; line-height: 1.4;
}
h3 {
  font-family: var(--ff-heading); font-size: var(--fs-h3); font-weight: bold;
  color: var(--color-text); margin: 0.85em 0 0.35em 0;
}
strong { font-weight: bold; }
code { font-family: var(--ff-mono); font-size: var(--fs-code-inline); background: var(--color-code-bg); }
pre {
  font-family: var(--ff-mono); font-size: var(--fs-code);
  background: var(--color-code-bg); border-left: 2.5pt solid var(--color-border);
  padding: 6pt 8pt; margin: 0.55em 0; line-height: 1.45; white-space: pre-wrap;
}
pre code { background: none; font-size: var(--fs-code); }
table { width: 100%; border-collapse: collapse; font-size: var(--fs-table); margin: 0.55em 0 0.75em 0; }
table thead { display: table-header-group; }
th, td { border: 0.6pt solid var(--color-border); padding: 3.2pt 4pt; text-align: left; vertical-align: top; line-height: 1.45; }
th { background: var(--color-th-bg); font-family: var(--ff-heading); font-weight: bold; color: var(--color-primary); }
td { text-indent: 0; }
ul, ol { margin: 0.45em 0 0.55em 0; padding-left: 1.6em; }
li { font-size: var(--fs-body); line-height: 1.7; margin: 0.16em 0; text-align: justify; }
.note {
  background: var(--color-note-bg); border-left: 2.5pt solid var(--color-accent);
  padding: 5pt 9pt; margin: 0.5em 0 0.9em 0;
}
.note p { text-indent: 0; font-size: var(--fs-note); color: var(--color-muted); margin: 0.14em 0; line-height: 1.6; }
/* 封面 */
.cover-wrap { padding-top: 3.2cm; }
.cover-title { font-family: var(--ff-heading); font-size: var(--fs-cover-title); font-weight: bold; color: var(--color-primary); text-align: center; text-indent: 0; line-height: 1.35; margin: 0 0 0.5cm 0; }
.cover-sub { font-size: var(--fs-cover-sub); color: var(--color-accent); text-align: center; text-indent: 0; margin: 0 0 1.2cm 0; }
.cover-meta { font-size: var(--fs-cover-meta); color: var(--color-text); text-indent: 0; text-align: left; margin: 0.2cm 0; line-height: 1.9; }
.cover-box { border-top: 1.5pt solid var(--color-primary); border-bottom: 1.5pt solid var(--color-primary); padding: 0.45cm 0; margin: 1.0cm 0; }
.cover-foot { font-size: var(--fs-cover-foot); color: var(--color-muted); text-align: center; text-indent: 0; margin-top: 4.2cm; }
/* 目录 */
.toc-title { font-family: var(--ff-heading); font-size: var(--fs-toc-title); font-weight: bold; color: var(--color-primary); text-align: center; text-indent: 0; margin: 0 0 0.6cm 0; }
.toc-list, .toc-list ol { list-style: none; padding-left: 0; margin: 0; }
.toc-list > li { font-size: var(--fs-toc); margin: 0.28em 0; }
.toc-list > li > a { font-weight: bold; color: var(--color-text); }
.toc-list ol { padding-left: 1.6em; margin-top: 0.12em; }
.toc-list ol li { font-size: var(--fs-toc-sub); color: var(--color-muted); margin: 0.1em 0; }
"""

COVER_META = [
    "文档对象：webMine 地测采一体化平台（M0~M7 页面已全部接入真实组件）",
    "适用版本：schemaVersion = 28（本机 dev 实测）",
    "配套资产：scripts/qa/e2e/（确定性造数 + 3 份数据集 + 3 个断言脚本，共 65 条自动断言）",
    "编写目的：三类端到端业务场景的可执行、可验收测试方案，并记录本轮真实跑库结果",
]

html = f"""<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="docx-page-size" content="A4">
<title>{escape(DOC_TITLE)}</title>
<style>{CSS}</style>
</head>
<body>

<section role="cover">
  <div class="cover-wrap">
    <p class="cover-title">{escape(DOC_TITLE)}</p>
    <p class="cover-sub">v1.1 ｜ 2026-12-02</p>
    <div class="cover-box">
      {''.join(f'<p class="cover-meta">{escape(m)}</p>' for m in COVER_META)}
    </div>
    <p class="cover-foot">内部资料 · 验收依据</p>
  </div>
</section>

<section role="cover">
<nav class="doc-toc" aria-label="文档目录">
  <p class="toc-title">目录</p>
  <ol class="toc-list">{toc_html}</ol>
</nav>
</section>

<section role="body" data-page-restart="1">
{chr(10).join(html_body)}
</section>

</body>
</html>
"""

open(OUT, "w", encoding="utf-8").write(html)
print(f"html written: {OUT}  blocks={len(blocks)}  toc={len(toc)}  size={len(html)}")
