# -*- coding: utf-8 -*-
"""把 M0~M3 操作说明书 Markdown 工作稿排成单个完整 HTML（封面 / 目录 / 正文）。

产物交 html-to-doc 转换层一次性灌入 Word。版式契约见 doc-formatter §2.5：
正文字体第一项必须宋体、小四 12pt；章节标题用 h1/h2；目录用 nav.doc-toc；
封面与目录各占一个 section role=cover；正文第一个 section 带 data-page-restart=1；
页眉页脚页码由 CSS 页面规则承载。
"""
import html
import re
from pathlib import Path

ROOT = Path(r"E:\webMine-platform\docs")
SRC = ROOT / "系统操作说明书_M0-M3.md"
BUILD = ROOT / "_build"
BUILD.mkdir(parents=True, exist_ok=True)
OUT = BUILD / "系统操作说明书_M0-M3.html"

lines = SRC.read_text(encoding="utf-8").splitlines()

CHAPTER_RE = re.compile(r"^##\s+(第[一二三四五]章\s+.+)$")
SCENE_RE = re.compile(r"^###\s+(PG-\d+\s+.+)$")
SUBHEAD_RE = re.compile(r"^###\s+(.+\S)\s*$")
FIELD_RE = re.compile(r"^\*\*(.+?)\*\*[：:]\s*(.*)$")
STEP_RE = re.compile(r"^\s*\d+\.\s+(.+)$")
TABLE_SEP_RE = re.compile(r"^\|[\s\-:|]+\|$")


def inline(text: str) -> str:
    """转义后再还原行内加粗，避免把正文里的 > < & 当成标签。"""
    s = html.escape(text.strip(), quote=False)
    return re.sub(r"\*\*(.+?)\*\*", r"<strong>\1</strong>", s)


def table_html(rows: list[list[str]], cls: str = "meta-table") -> str:
    out = [f'<table class="{cls}" style="border-collapse:collapse;width:100%;margin:8pt 0">']
    for i, cells in enumerate(rows):
        tag = "th" if i == 0 else "td"
        bg = ' background:#eef2f8;' if i == 0 else ""
        out.append("<tr>")
        for c in cells:
            out.append(
                f'<{tag} style="border:1px solid #b9c6d8;padding:5pt 8pt;'
                f'font-size:11pt;line-height:1.5;{bg}">{inline(c)}</{tag}>'
            )
        out.append("</tr>")
    out.append("</table>")
    return "\n".join(out)


def parse_table_rows(raw: list[str]) -> list[list[str]]:
    rows = []
    for ln in raw:
        if TABLE_SEP_RE.match(ln):
            continue
        cells = [c.strip() for c in ln.strip().strip("|").split("|")]
        rows.append(cells)
    return rows


# ---- 第一遍：封面信息表 + 目录结构 -----------------------------------------
cover_rows = []
for i, ln in enumerate(lines):
    if ln.startswith("| 项目 |"):
        j = i
        while j < len(lines) and lines[j].startswith("|"):
            cover_rows.append(lines[j])
            j += 1
        break

chapters = []
cur = None
for ln in lines:
    m = CHAPTER_RE.match(ln)
    if m:
        cur = {"title": m.group(1), "scenes": []}
        chapters.append(cur)
        continue
    m = SCENE_RE.match(ln)
    if m and cur is not None:
        cur["scenes"].append(m.group(1))

toc_items = []
for ci, ch in enumerate(chapters, start=1):
    cid = f"section-{ci}"
    sub = []
    for si, title in enumerate(ch["scenes"], start=1):
        sub.append((f"{cid}-{si}", title))
    toc_items.append((cid, ch["title"], sub))

# ---- 第二遍：正文 HTML -----------------------------------------------------
body = []
chapter_i = 0
scene_i = 0
started = False
steps = []
table_buf = []


def flush_steps():
    global steps
    if steps:
        body.append('<ol class="steps" style="margin:4pt 0 10pt 0;padding-left:22pt">')
        for s in steps:
            body.append(f'<li style="font-size:12pt;line-height:1.6;margin:2pt 0">{inline(s)}</li>')
        body.append("</ol>")
        steps = []


def flush_table():
    global table_buf
    if table_buf:
        body.append(table_html(parse_table_rows(table_buf)))
        table_buf = []


for ln in lines:
    m = CHAPTER_RE.match(ln)
    if m:
        started = True
        flush_steps()
        flush_table()
        chapter_i += 1
        scene_i = 0
        body.append(
            f'<h1 id="section-{chapter_i}" style="font-size:18pt;font-weight:bold;'
            f'color:#1f3864;margin:22pt 0 12pt 0">'
            f'{inline(m.group(1))}</h1>'
        )
        continue
    if not started:
        continue

    m = SCENE_RE.match(ln)
    if m:
        flush_steps()
        flush_table()
        scene_i += 1
        body.append(
            f'<h2 id="section-{chapter_i}-{scene_i}" style="font-size:14pt;font-weight:bold;'
            f'color:#1f3864;border-bottom:1px solid #c9d4e5;padding-bottom:4pt;'
            f'margin:18pt 0 8pt 0">{inline(m.group(1))}</h2>'
        )
        continue

    if ln.startswith("|"):
        flush_steps()
        table_buf.append(ln)
        continue
    flush_table()

    m = STEP_RE.match(ln)
    if m:
        steps.append(m.group(1))
        continue
    flush_steps()

    m = FIELD_RE.match(ln)
    if m:
        label, value = m.group(1), m.group(2)
        body.append(
            f'<p class="field" style="font-size:12pt;line-height:1.6;margin:6pt 0 2pt 0">'
            f'<strong>{inline(label)}：</strong>{inline(value)}</p>'
        )
        continue

    m = SUBHEAD_RE.match(ln)
    if m:
        body.append(
            f'<p class="subhead" style="font-size:13pt;font-weight:bold;color:#2f5597;'
            f'margin:14pt 0 6pt 0">{inline(m.group(1))}</p>'
        )
        continue

    if ln.strip():
        body.append(
            f'<p class="body-text" style="font-size:12pt;line-height:1.6;'
            f'text-indent:2em;margin:4pt 0">{inline(ln)}</p>'
        )

flush_steps()
flush_table()

# ---- 目录 -------------------------------------------------------------------
toc_lines = [
    '<nav class="doc-toc" aria-label="文档目录">',
    '<p class="toc-title" style="font-size:20pt;font-weight:bold;text-align:center;'
    'color:#1f3864;margin:0 0 18pt 0">目录</p>',
    '<ol class="toc-list" style="margin:0;padding-left:0;list-style:none">',
]
for cid, title, sub in toc_items:
    toc_lines.append(
        f'<li style="font-size:12pt;line-height:1.9;margin:2pt 0">'
        f'<a href="#{cid}" style="color:#1f3864">{inline(title)}</a></li>'
    )
    if sub:
        toc_lines.append('<ol style="margin:0 0 6pt 0;padding-left:20pt;list-style:none">')
        for sid, stitle in sub:
            toc_lines.append(
                f'<li style="font-size:11pt;line-height:1.75;margin:1pt 0">'
                f'<a href="#{sid}" style="color:#44546a">{inline(stitle)}</a></li>'
            )
        toc_lines.append("</ol>")
toc_lines.append("</ol>")
toc_lines.append("</nav>")
toc_html = "\n".join(toc_lines)

cover_table = table_html(parse_table_rows(cover_rows), "cover-table")

cover_html = f"""<section role="cover">
  <p style="font-size:30pt;font-weight:bold;text-align:center;color:#1f3864;margin:120pt 0 0 0">webMine 系统操作说明书</p>
  <p style="font-size:18pt;text-align:center;color:#44546a;margin:10pt 0 0 0">（M0～M3 阶段）</p>
  <p style="font-size:12pt;text-align:center;color:#44546a;margin:30pt 0 0 0">V1.0</p>
  <p style="font-size:12pt;text-align:center;color:#44546a;margin:6pt 0 0 0">2026 年 11 月 11 日</p>
  <div style="margin:50pt 40pt 0 40pt">{cover_table}</div>
  <p style="font-size:11pt;text-align:center;color:#44546a;margin:18pt 0 0 0">本说明书适用于 M0～M3 阶段的全部已上线业务场景。</p>
</section>"""

# ---- 样式：页面规则全部集中这一处（注释不写规则名，避免干扰 CSS 解析） ------
style = """<style>
body, section, p, li, ol, ul, td, th, h1, h2, h3, strong, nav, a, table, tr, div {
  font-family: "SimSun", "宋体", serif;
}
p, li, td, th { font-size: 12pt; line-height: 1.6; }
h1, h2, h3 { font-family: "SimSun", "宋体", serif; }
.toc-list, .toc-list ol, .toc-list ul { list-style: none; }
@page { @bottom-center { content: "第 " counter(page) " 页"; } }
@page cover { @bottom-center { content: none; } }
section[role="cover"] { page: cover; }
</style>"""

doc = f"""<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<title>webMine 系统操作说明书（M0～M3 阶段）</title>
{style}
</head>
<body>
{cover_html}
<section role="cover">
{toc_html}
</section>
<section class="chapter" data-page-restart="1">
{chr(10).join(body)}
</section>
</body>
</html>
"""

OUT.write_text(doc, encoding="utf-8")
print(f"HTML={OUT}")
print(f"chapters={len(chapters)} scenes={sum(len(c['scenes']) for c in chapters)}")
for c in chapters:
    print(f"  {c['title']}: {len(c['scenes'])} 个场景")
