/**
 * Client half of the Project notes bundle.
 *
 * Contributes a `project-notes` entry to the Sidebar's global panel list and
 * the matching keyed `main` occupant. The page lists every Markdown file in
 * the selected workspace through `remote.workspaceFiles.search`, reads the
 * selected file page by page through `remote.workspaceFiles.read`, and renders
 * a small, safe Markdown subset without importing any Harness Client package.
 */
window.__ModuleLoader__.load({
  id: '@local/project-notes',
  factory(require) {
    const React = require('react')
    const h = React.createElement
    const { useEffect, useMemo, useRef, useState } = React

    const NS = 'projectNotes'
    const PANEL_ID = 'project-notes'
    const EMPTY_ITEMS = []
    const MARKDOWN_FILE = /\.(md|markdown)$/i
    const SEARCH_QUERIES = ['.md', '.markdown']
    const EXCLUDED_PATHS = [
      'node_modules', '.git', '.hg', '.svn', 'dist', 'build', 'coverage',
      '.next', '.turbo', '.yarn', '.pnpm-store',
    ]

    const EN = {
      title: 'Project notes',
      'subtitle.empty': 'No workspace',
      'workspace.label': 'Workspace',
      refresh: 'Refresh',
      'loading.workspace': 'Loading workspace…',
      'loading.sessions': 'Loading sessions…',
      'list.label': 'Markdown files',
      'list.loading': 'Loading Markdown files…',
      'list.empty': 'No Markdown files in this workspace yet.',
      'list.count.one': '{count} file',
      'list.count.other': '{count} files',
      'list.truncated': 'Only the first matches are shown.',
      'list.partial': 'Some Markdown files could not be searched, so the list may be incomplete.',
      'preview.label': 'Preview',
      'preview.placeholder': 'Select a Markdown file to preview it.',
      'preview.loading': 'Loading preview…',
      'preview.loadingMore': 'Loading…',
      'preview.more': 'Load more',
      'preview.partial.one': '{count} line shown',
      'preview.partial.other': '{count} lines shown',
      'doc.lines.one': '{count} line',
      'doc.lines.other': '{count} lines',
      'error.workspaceMissing': 'The workspace folder is missing on disk.',
      'error.workspaceNotDirectory': 'The workspace path is not a directory.',
      'error.searchFailed': 'Searching this workspace failed.',
      'error.outsideWorkspace': 'The workspace path is outside the allowed root.',
      'error.listFailed': 'Could not list this workspace.',
      'error.read': 'Could not read this file. {message}',
      'error.loadMore': 'Could not load more of this file. {message}',
      'error.notFound': 'The file no longer exists.',
      'error.notText': 'This file is not UTF-8 text and cannot be previewed.',
      'error.tooLarge': 'This file is too large to preview.',
      'error.notRegular': 'This path is not a regular file.',
      'error.outside': 'This path is outside the workspace.',
      'error.access': 'This page is not allowed to read workspace files.',
      'error.workspaceRequired': 'No Session exists in this workspace yet, so its files cannot be read. Open or start a Session in this workspace first.',
      'error.noWorkspace': 'No workspace is available yet.',
      'error.generic': 'The request failed.',
      'error.transport': 'The connection failed.',
      retry: 'Retry',
    }

    const ZH = {
      title: '项目笔记',
      'subtitle.empty': '暂无工作区',
      'workspace.label': '工作区',
      refresh: '刷新',
      'loading.workspace': '正在加载工作区…',
      'loading.sessions': '正在加载会话…',
      'list.label': 'Markdown 文件',
      'list.loading': '正在加载 Markdown 文件…',
      'list.empty': '这个工作区还没有 Markdown 文件。',
      'list.count.one': '{count} 个文件',
      'list.count.other': '{count} 个文件',
      'list.truncated': '只显示了前面的匹配项。',
      'list.partial': '部分 Markdown 文件未能搜索到，列表可能不完整。',
      'preview.label': '预览',
      'preview.placeholder': '选择一个 Markdown 文件来预览。',
      'preview.loading': '正在加载预览…',
      'preview.loadingMore': '加载中…',
      'preview.more': '加载更多',
      'preview.partial.one': '已显示 {count} 行',
      'preview.partial.other': '已显示 {count} 行',
      'doc.lines.one': '{count} 行',
      'doc.lines.other': '{count} 行',
      'error.workspaceMissing': '工作区目录在磁盘上不存在。',
      'error.workspaceNotDirectory': '工作区路径不是目录。',
      'error.searchFailed': '搜索这个工作区失败。',
      'error.outsideWorkspace': '工作区路径超出了允许的根目录。',
      'error.listFailed': '无法列出这个工作区。',
      'error.read': '无法读取这个文件。{message}',
      'error.loadMore': '无法继续加载此文件。{message}',
      'error.notFound': '文件已不存在。',
      'error.notText': '这个文件不是 UTF-8 文本，无法预览。',
      'error.tooLarge': '文件过大，无法预览。',
      'error.notRegular': '该路径不是普通文件。',
      'error.outside': '该路径不在工作区内。',
      'error.access': '当前页面无权读取工作区文件。',
      'error.workspaceRequired': '这个工作区还没有会话，无法读取其中的文件。请先在此工作区打开或新建会话。',
      'error.noWorkspace': '还没有可用的工作区。',
      'error.generic': '请求失败。',
      'error.transport': '连接失败。',
      retry: '重试',
    }

    const CSS = `
.pn-root {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  width: 100%;
  height: 100%;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  color: var(--dsw-alias-label-primary);
  background: var(--dsw-alias-bg-base);
  font-family: var(--dsw-font-family);
  font-size: 14px;
  line-height: 1.6;
}
.pn-header {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: 16px;
  row-gap: 12px;
  flex: none;
  padding: 28px clamp(20px, 4vw, 48px) 16px;
  border-bottom: 1px solid var(--dsw-alias-border-l3);
}
html[data-platform='darwin'] .pn-header {
  padding-top: calc(28px + var(--dsh-frame-top-clearance, 0px));
}
.pn-heading { display: flex; flex: 1 1 240px; flex-direction: column; gap: 2px; min-width: 0; }
.pn-title {
  margin: 0;
  font-size: 20px;
  line-height: 28px;
  font-weight: 500;
  color: var(--dsw-alias-label-primary);
}
.pn-subtitle {
  max-width: 100%;
  font-size: 12px;
  line-height: 18px;
  color: var(--dsw-alias-label-tertiary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.pn-header-actions { display: flex; flex-wrap: wrap; align-items: center; justify-content: flex-end; gap: 8px; margin-left: auto; flex: 0 0 auto; }
.pn-workspace { display: flex; align-items: center; gap: 6px; font-size: 12px; color: var(--dsw-alias-label-secondary); }
.pn-select {
  max-width: 220px;
  height: 28px;
  padding: 0 8px;
  border: 1px solid var(--dsw-alias-border-l2);
  border-radius: var(--dsw-radius-md);
  background: var(--dsw-alias-bg-base);
  color: var(--dsw-alias-label-primary);
  font: inherit;
  font-size: 12px;
}
.pn-select:focus-visible { outline: 2px solid var(--dsw-focus-ring-color, var(--dsw-alias-state-business-primary)); outline-offset: 1px; }
.pn-button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 28px;
  padding: 0 12px;
  border: 1px solid var(--dsw-alias-border-l2);
  border-radius: var(--dsw-radius-md);
  background: transparent;
  color: var(--dsw-alias-label-primary);
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}
.pn-button:hover:not(:disabled) { background: var(--dsw-alias-interactive-bg-hover); }
.pn-button:focus-visible { outline: 2px solid var(--dsw-focus-ring-color, var(--dsw-alias-state-business-primary)); outline-offset: 1px; }
.pn-button:disabled { color: var(--dsw-alias-label-tertiary); cursor: default; }
.pn-body { display: flex; flex: 1; min-height: 0; }
.pn-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
  flex: none;
  width: clamp(200px, 26%, 300px);
  min-width: 0;
  padding: 12px 8px;
  overflow: auto;
  border-right: 1px solid var(--dsw-alias-border-l4);
}
.pn-list-head {
  padding: 0 8px 8px;
  font-size: 11px;
  color: var(--dsw-alias-label-tertiary);
}
.pn-items { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 2px; }
.pn-item {
  display: flex;
  flex-direction: column;
  gap: 1px;
  width: 100%;
  padding: 6px 8px;
  border: 0;
  border-radius: var(--dsw-radius-sm);
  background: transparent;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.pn-item:hover { background: var(--dsw-alias-interactive-bg-hover); }
.pn-item[aria-current='true'] {
  background: var(--dsw-alias-interactive-bg-hover);
  box-shadow: inset 2px 0 0 var(--dsw-alias-border-selected);
}
.pn-item:focus-visible { outline: 2px solid var(--dsw-focus-ring-color, var(--dsw-alias-state-business-primary)); outline-offset: -2px; }
.pn-item-name { font-size: 13px; line-height: 18px; }
.pn-item-path {
  font-size: 11px;
  line-height: 16px;
  color: var(--dsw-alias-label-tertiary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.pn-status {
  padding: 10px 8px;
  font-size: 12px;
  color: var(--dsw-alias-label-tertiary);
}
.pn-state {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  min-height: 0;
  padding: 32px clamp(20px, 4vw, 48px);
  text-align: center;
  font-size: 13px;
  color: var(--dsw-alias-label-secondary);
}
.pn-error { color: var(--dsw-alias-state-error-primary); }
.pn-note { padding: 8px; font-size: 11px; color: var(--dsw-alias-label-tertiary); }
.pn-note.pn-error { color: var(--dsw-alias-state-error-primary); }
.pn-preview {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-width: 0;
  min-height: 0;
  overflow: auto;
}
.pn-preview:focus-visible { outline: 2px solid var(--dsw-focus-ring-color, var(--dsw-alias-state-business-primary)); outline-offset: -2px; }
.pn-doc { max-width: 860px; padding: 24px clamp(20px, 4vw, 48px) 64px; }
.pn-doc-head { display: flex; flex-direction: column; gap: 2px; margin-bottom: 20px; }
.pn-doc-title { margin: 0; font-size: 18px; line-height: 26px; font-weight: 500; }
.pn-doc-path {
  font-size: 11px;
  color: var(--dsw-alias-label-tertiary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.pn-doc-meta { font-size: 11px; color: var(--dsw-alias-label-tertiary); }
.pn-markdown { min-width: 0; color: var(--dsw-alias-label-primary); }
.pn-markdown > :first-child { margin-top: 0; }
.pn-markdown h1, .pn-markdown h2, .pn-markdown h3,
.pn-markdown h4, .pn-markdown h5, .pn-markdown h6 {
  margin: 24px 0 10px;
  line-height: 1.4;
  font-weight: 600;
}
.pn-markdown h1 { font-size: 24px; }
.pn-markdown h2 { font-size: 20px; }
.pn-markdown h3 { font-size: 17px; }
.pn-markdown h4, .pn-markdown h5, .pn-markdown h6 { font-size: 15px; }
.pn-markdown p { margin: 0 0 12px; white-space: pre-wrap; overflow-wrap: anywhere; }
.pn-markdown ul, .pn-markdown ol { margin: 0 0 12px; padding-left: 24px; }
.pn-markdown li { margin: 2px 0; }
.pn-markdown a { color: var(--dsw-alias-link); text-decoration: underline; }
.pn-link-plain { color: var(--dsw-alias-label-secondary); text-decoration: underline dotted; cursor: help; }
.pn-markdown blockquote { margin: 12px 0; padding-left: 12px; border-left: 3px solid var(--dsw-alias-border-l2); color: var(--dsw-alias-label-secondary); }
.pn-markdown blockquote p:last-child { margin-bottom: 0; }
.pn-markdown hr { margin: 20px 0; border: 0; border-top: 1px solid var(--dsw-alias-border-l1); }
.pn-inline-code {
  padding: 1px 4px;
  border-radius: 4px;
  background: var(--dsw-alias-markdown-inline-code);
  font-family: var(--ds-font-family-code, var(--dsw-font-family));
  font-size: 0.9em;
}
.pn-code-block {
  margin: 12px 0 16px;
  padding: 12px 14px;
  overflow: auto;
  border-radius: var(--dsw-radius-md);
  background: var(--dsw-alias-markdown-code-block);
  font-family: var(--ds-font-family-code, var(--dsw-font-family));
  font-size: 12px;
  line-height: 1.6;
  white-space: pre;
}
.pn-code-lang {
  display: block;
  margin-bottom: 6px;
  font-family: var(--dsw-font-family);
  font-size: 11px;
  color: var(--dsw-alias-label-tertiary);
}
.pn-frontmatter {
  margin: 0 0 16px;
  padding: 10px 12px;
  border: 1px solid var(--dsw-alias-border-l1);
  border-radius: var(--dsw-radius-md);
  background: var(--dsw-alias-bg-layer-1);
  font-family: var(--ds-font-family-code, var(--dsw-font-family));
  font-size: 11px;
  line-height: 1.6;
  white-space: pre-wrap;
  color: var(--dsw-alias-label-secondary);
}
.pn-table-wrap { margin: 12px 0 16px; overflow-x: auto; }
.pn-markdown table { border-collapse: collapse; width: 100%; font-size: 13px; }
.pn-markdown th, .pn-markdown td {
  padding: 6px 10px;
  border: 1px solid var(--dsw-alias-border-l2);
  text-align: left;
  vertical-align: top;
}
.pn-markdown th { background: var(--dsw-alias-bg-layer-1); font-weight: 600; }
.pn-inline-image { color: var(--dsw-alias-label-secondary); font-style: italic; }
@media (max-width: 720px) {
  .pn-body { flex-direction: column; }
  .pn-list {
    width: 100%;
    max-height: 38%;
    border-right: 0;
    border-bottom: 1px solid var(--dsw-alias-border-l4);
  }
}
`

    function normalizePath(value) {
      return String(value === undefined ? '' : value).replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase()
    }

    function baseName(path) {
      const parts = String(path).split('/')
      return parts[parts.length - 1] || String(path)
    }

    function dirName(path) {
      const index = String(path).lastIndexOf('/')
      return index < 0 ? '' : path.slice(0, index)
    }

    function toMarkdownFiles(matches) {
      const seen = new Set()
      const files = []
      for (const match of matches || []) {
        if (match === null || typeof match !== 'object') continue
        if (match.type !== 'file' || typeof match.path !== 'string') continue
        if (!MARKDOWN_FILE.test(match.path) || seen.has(match.path)) continue
        seen.add(match.path)
        files.push({ path: match.path, name: baseName(match.path) })
      }
      files.sort((left, right) => left.path.localeCompare(right.path, undefined, { numeric: true, sensitivity: 'base' }))
      return files
    }

    function mainViewCount(summary) {
      if (summary === undefined || summary === null || summary.retainedBy === undefined || summary.retainedBy === null) return 0
      const count = summary.retainedBy.mainView
      return typeof count === 'number' ? count : 0
    }

    function pickWorkspace(items, sessions) {
      const byId = sessions.byId === undefined ? {} : sessions.byId
      let current
      for (const id of sessions.ids || []) {
        const summary = byId[id]
        if (summary !== undefined && mainViewCount(summary) > 0) { current = summary; break }
      }
      if (current !== undefined && current.cwd !== undefined) {
        const root = normalizePath(current.cwd)
        const match = (items || []).find(item => normalizePath(item.path) === root)
        if (match !== undefined) return match
      }
      let best
      for (const workspace of items || []) {
        let score = 0
        for (const id of workspace.sessionIds || []) {
          const summary = byId[id]
          if (summary !== undefined && summary.origin !== 'subagent') {
            score = Math.max(score, summary.updatedAt || 0)
          }
        }
        if (best === undefined || score > best.score) best = { workspace, score }
      }
      return best === undefined ? undefined : best.workspace
    }

    function pickSession(workspace, sessions) {
      if (workspace === undefined || sessions === undefined || sessions.byId === undefined) return undefined
      const root = normalizePath(workspace.path)
      const candidates = []
      const listed = new Set(workspace.sessionIds || [])
      const consider = (id) => {
        const summary = sessions.byId[id]
        if (summary === undefined || summary.origin === 'subagent') return
        const known = summary.cwd !== undefined
        const exact = known && normalizePath(summary.cwd) === root
        if (!exact && !(known === false && listed.has(id))) return
        candidates.push({ id, updatedAt: summary.updatedAt || 0, exact, current: mainViewCount(summary) > 0 })
      }
      for (const id of workspace.sessionIds || []) consider(id)
      for (const id of sessions.ids || []) {
        if (!listed.has(id)) consider(id)
      }
      candidates.sort((left, right) => (Number(right.current) - Number(left.current))
        || (Number(right.exact) - Number(left.exact))
        || (right.updatedAt - left.updatedAt))
      return candidates.length === 0 ? undefined : candidates[0]
    }

    function describeFailure(failure) {
      const code = failure !== null && typeof failure === 'object' && typeof failure.code === 'string'
        ? failure.code : ''
      switch (code) {
        case 'workspace-file/not-found': return 'notFound'
        case 'workspace-file/not-text': return 'notText'
        case 'workspace-file/too-large': return 'tooLarge'
        case 'workspace-file/not-regular-file': return 'notRegular'
        case 'workspace-file/outside-workspace': return 'outside'
        case 'transport': return 'transport'
        default: return 'generic'
      }
    }

    function listFailureKey(failure) {
      const code = failure !== null && typeof failure === 'object' && typeof failure.code === 'string'
        ? failure.code : ''
      switch (code) {
        case 'workspace-file/not-found': return 'error.workspaceMissing'
        case 'workspace-file/not-directory': return 'error.workspaceNotDirectory'
        case 'workspace-file/search-failed': return 'error.searchFailed'
        case 'workspace-file/outside-workspace': return 'error.outsideWorkspace'
        case 'transport': return 'error.transport'
        default: return 'error.listFailed'
      }
    }

    function safeHref(href) {
      return /^(?:https?:|mailto:)/i.test(href)
    }

    function renderInline(text, keyPrefix) {
      const nodes = []
      const pattern = /(`[^`\n]+`)|(!\[[^\]\n]*\]\([^)\s]+\))|(\[[^\]\n]*\]\([^)\s]+\))|(\*\*[^*\n]+\*\*)|(__[^_\n]+__)|(~~[^~\n]+~~)|(\*[^*\n]+\*)/g
      let cursor = 0
      let counter = 0
      let match
      while ((match = pattern.exec(text)) !== null) {
        if (match.index > cursor) nodes.push(text.slice(cursor, match.index))
        const token = match[0]
        const key = keyPrefix + '-in' + (counter++)
        if (token.charAt(0) === '`') {
          nodes.push(h('code', { key, className: 'pn-inline-code' }, token.slice(1, -1)))
        } else if (token.slice(0, 2) === '![') {
          const altMatch = /^!\[([^\]]*)\]/.exec(token)
          const hrefMatch = /\]\(([^)\s]+)/.exec(token)
          const alt = altMatch === null ? '' : altMatch[1]
          const href = hrefMatch === null ? '' : hrefMatch[1]
          if (href !== '' && safeHref(href)) {
            nodes.push(h('a', { key, className: 'pn-link', href, target: '_blank', rel: 'noreferrer noopener' }, alt === '' ? href : alt))
          } else {
            nodes.push(h('span', { key, className: 'pn-inline-image', title: href }, alt === '' ? href : alt))
          }
        } else if (token.charAt(0) === '[') {
          const labelMatch = /^\[([^\]]*)\]/.exec(token)
          const hrefMatch = /\]\(([^)\s]+)/.exec(token)
          const label = labelMatch === null ? '' : labelMatch[1]
          const href = hrefMatch === null ? '' : hrefMatch[1]
          if (href !== '' && safeHref(href)) {
            nodes.push(h('a', { key, className: 'pn-link', href, target: '_blank', rel: 'noreferrer noopener' }, label))
          } else {
            nodes.push(h('span', { key, className: 'pn-link-plain', title: href }, label))
          }
        } else if (token.slice(0, 2) === '**' || token.slice(0, 2) === '__') {
          nodes.push(h('strong', { key }, renderInline(token.slice(2, -2), key)))
        } else if (token.slice(0, 2) === '~~') {
          nodes.push(h('span', { key, style: { textDecoration: 'line-through' } }, renderInline(token.slice(2, -2), key)))
        } else {
          nodes.push(h('em', { key }, renderInline(token.slice(1, -1), key)))
        }
        cursor = match.index + token.length
      }
      if (cursor < text.length) nodes.push(text.slice(cursor))
      return nodes
    }

    const FENCE_RE = /^\s{0,3}(`{3,}|~{3,})\s*([^\s`]*)?\s*$/
    const HEADING_RE = /^\s{0,3}(#{1,6})\s+(.*?)\s*#*\s*$/
    const HR_RE = /^\s{0,3}(?:(?:\*\s*){3,}|(?:-\s*){3,}|(?:_\s*){3,})$/
    const QUOTE_RE = /^\s{0,3}>/
    const LIST_RE = /^(\s*)([-*+]|\d{1,9}[.)])\s+(.*)$/

    function splitRow(line) {
      let value = line.trim()
      if (value.charAt(0) === '|') value = value.slice(1)
      if (value.charAt(value.length - 1) === '|') value = value.slice(0, -1)
      return value.split('|').map(cell => cell.trim())
    }

    function isTableStart(lines, index) {
      const line = lines[index]
      if (line === undefined || line.indexOf('|') < 0) return false
      const separator = lines[index + 1]
      if (separator === undefined || separator.indexOf('-') < 0) return false
      const cells = splitRow(separator)
      return cells.length > 0 && cells.every(cell => /^:?-{2,}:?$/.test(cell))
    }

    function isBlockStart(lines, index) {
      const line = lines[index]
      if (line === undefined) return true
      if (line.trim() === '') return true
      if (FENCE_RE.test(line) || HEADING_RE.test(line) || HR_RE.test(line) || QUOTE_RE.test(line) || LIST_RE.test(line)) return true
      return isTableStart(lines, index)
    }

    function parseListBlock(lines, start) {
      const root = []
      const stack = [{ indent: -1, items: root }]
      let index = start
      while (index < lines.length) {
        const line = lines[index]
        const match = LIST_RE.exec(line)
        if (match === null) {
          if (line.trim() === '') {
            let lookahead = index + 1
            while (lookahead < lines.length && lines[lookahead].trim() === '') lookahead += 1
            if (lookahead < lines.length && LIST_RE.test(lines[lookahead])) {
              index = lookahead
              continue
            }
          }
          break
        }
        const indent = match[1].replace(/\t/g, '  ').length
        const ordered = /^\d/.test(match[2])
        while (stack.length > 1 && indent < stack[stack.length - 1].indent) stack.pop()
        let level = stack[stack.length - 1]
        if (indent > level.indent && level.items.length > 0) {
          const parent = level.items[level.items.length - 1]
          parent.children = parent.children || []
          level = { indent, items: parent.children }
          stack.push(level)
        }
        level.items.push({ ordered, text: match[3], children: [] })
        index += 1
      }
      return { items: root, next: index }
    }

    function renderList(items, key, ordered) {
      const children = items.map((item, index) => {
        const itemKey = key + '-li' + index
        return h('li', { key: itemKey },
          renderInline(item.text, itemKey),
          item.children.length > 0
            ? renderList(item.children, itemKey, item.children[0].ordered)
            : null)
      })
      return h(ordered ? 'ol' : 'ul', { key, className: 'pn-list-block' }, children)
    }

    function renderMarkdown(source, keyPrefix) {
      const lines = String(source).replace(/\r\n?/g, '\n').split('\n')
      const blocks = []
      let index = 0
      let counter = 0
      const nextKey = () => keyPrefix + '-b' + (counter++)

      if (lines.length > 0 && lines[0].trim() === '---') {
        let close = -1
        for (let scan = 1; scan < lines.length; scan += 1) {
          const trimmed = lines[scan].trim()
          if (trimmed === '---' || trimmed === '...') { close = scan; break }
        }
        if (close > 0) {
          blocks.push(h('pre', { key: nextKey(), className: 'pn-frontmatter' }, lines.slice(1, close).join('\n')))
          index = close + 1
        }
      }

      while (index < lines.length) {
        const line = lines[index]
        if (line.trim() === '') { index += 1; continue }

        const fence = FENCE_RE.exec(line)
        if (fence !== null) {
          const marker = fence[1].charAt(0)
          const length = fence[1].length
          const language = fence[2] === undefined ? '' : fence[2]
          const body = []
          index += 1
          while (index < lines.length) {
            const closing = FENCE_RE.exec(lines[index])
            if (closing !== null && closing[1].charAt(0) === marker && closing[1].length >= length) {
              index += 1
              break
            }
            body.push(lines[index])
            index += 1
          }
          blocks.push(h('pre', { key: nextKey(), className: 'pn-code-block' },
            language !== '' ? h('span', { className: 'pn-code-lang' }, language) : null,
            h('code', null, body.join('\n'))))
          continue
        }

        const heading = HEADING_RE.exec(line)
        if (heading !== null) {
          const level = heading[1].length
          const key = nextKey()
          blocks.push(h('h' + level, { key }, renderInline(heading[2], key)))
          index += 1
          continue
        }

        if (HR_RE.test(line)) {
          blocks.push(h('hr', { key: nextKey() }))
          index += 1
          continue
        }

        if (QUOTE_RE.test(line)) {
          const quoteLines = []
          while (index < lines.length && QUOTE_RE.test(lines[index])) {
            quoteLines.push(lines[index].replace(/^\s{0,3}>\s?/, ''))
            index += 1
          }
          const key = nextKey()
          const groups = []
          let current = []
          for (const quoteLine of quoteLines) {
            if (quoteLine.trim() === '') {
              if (current.length > 0) { groups.push(current); current = [] }
            } else {
              current.push(quoteLine)
            }
          }
          if (current.length > 0) groups.push(current)
          blocks.push(h('blockquote', { key, className: 'pn-quote' },
            groups.map((group, groupIndex) => h('p', { key: key + '-p' + groupIndex }, renderInline(group.join('\n'), key + '-p' + groupIndex)))))
          continue
        }

        if (isTableStart(lines, index)) {
          const header = splitRow(lines[index])
          const rows = []
          index += 2
          while (index < lines.length && lines[index].trim() !== '' && lines[index].indexOf('|') >= 0) {
            rows.push(splitRow(lines[index]))
            index += 1
          }
          const key = nextKey()
          blocks.push(h('div', { key, className: 'pn-table-wrap' },
            h('table', null,
              h('thead', null, h('tr', null, header.map((cell, cellIndex) => h('th', { key: 'h' + cellIndex }, renderInline(cell, key + '-h' + cellIndex))))),
              h('tbody', null, rows.map((row, rowIndex) => h('tr', { key: 'r' + rowIndex },
                header.map((_, cellIndex) => h('td', { key: 'c' + cellIndex }, renderInline(row[cellIndex] === undefined ? '' : row[cellIndex], key + '-r' + rowIndex + 'c' + cellIndex)))))))))
          continue
        }

        const listMatch = LIST_RE.exec(line)
        if (listMatch !== null) {
          const parsed = parseListBlock(lines, index)
          const key = nextKey()
          blocks.push(renderList(parsed.items, key, parsed.items.length > 0 && parsed.items[0].ordered))
          index = parsed.next
          continue
        }

        const paragraph = []
        while (index < lines.length && !isBlockStart(lines, index)) {
          paragraph.push(lines[index])
          index += 1
        }
        if (paragraph.length > 0) {
          const key = nextKey()
          blocks.push(h('p', { key }, renderInline(paragraph.join('\n'), key)))
        } else {
          index += 1
        }
      }
      return blocks
    }

    function NotesPage(props) {
      const t = props.t
      const useSessions = props.useSessions
      const useWorkspaces = props.useWorkspaces
      const useRemoteAccess = props.useRemoteAccess
      const sessions = useSessions(snapshot => snapshot)
      const workspaces = useWorkspaces(snapshot => snapshot)
      const canSearch = useRemoteAccess('workspaceFiles/search')
      const canRead = useRemoteAccess('workspaceFiles/read')
      const workspaceItems = Array.isArray(workspaces.items) ? workspaces.items : EMPTY_ITEMS
      const [selectedWorkspaceId, setSelectedWorkspaceId] = useState(null)
      const [refresh, setRefresh] = useState(0)
      const [activePath, setActivePath] = useState(null)
      const [listing, setListing] = useState({ status: 'idle', items: [], truncated: false, partial: false, failure: null })
      const [doc, setDoc] = useState({ status: 'idle', path: null })
      const [loadingMore, setLoadingMore] = useState(false)
      const [moreFailure, setMoreFailure] = useState(null)
      const aliveRef = useRef(true)
      const propsRef = useRef(props)
      const moreControllerRef = useRef(null)
      const previousSessionRef = useRef(undefined)
      propsRef.current = props

      useEffect(() => {
        aliveRef.current = true
        return () => {
          aliveRef.current = false
          if (moreControllerRef.current !== null) {
            moreControllerRef.current.abort()
            moreControllerRef.current = null
          }
        }
      }, [])

      const workspace = useMemo(() => {
        if (workspaceItems.length === 0) return undefined
        const chosen = workspaceItems.find(item => item.workspaceId === selectedWorkspaceId)
        return chosen === undefined ? pickWorkspace(workspaceItems, sessions) : chosen
      }, [workspaceItems, selectedWorkspaceId, sessions])

      const session = useMemo(() => pickSession(workspace, sessions), [workspace, sessions])
      const sessionId = session === undefined ? undefined : session.id

      useEffect(() => {
        if (previousSessionRef.current === sessionId) return
        previousSessionRef.current = sessionId
        setActivePath(null)
        setMoreFailure(null)
        setLoadingMore(false)
        setListing({ status: 'idle', items: [], truncated: false, partial: false, failure: null })
      }, [sessionId])

      useEffect(() => {
        if (!canSearch || sessionId === undefined) {
          setListing({ status: 'idle', items: [], truncated: false, partial: false, failure: null })
          return undefined
        }
        const controller = new AbortController()
        let disposed = false
        setListing(previous => ({
          status: 'loading',
          items: previous.status === 'ready' ? previous.items : [],
          truncated: false,
          partial: false,
          failure: null,
        }))
        const searchOne = query => Promise.resolve().then(() => propsRef.current.listMarkdown(sessionId, {
          query,
          excludedPaths: EXCLUDED_PATHS,
          includeHidden: false,
          respectGitignore: true,
        }, controller.signal))
        Promise.all(SEARCH_QUERIES.map(searchOne))
          .then(results => {
            if (disposed || controller.signal.aborted) return
            const passed = []
            let failed = null
            for (const result of results) {
              if (result === undefined || result.ok !== true) {
                if (failed === null) {
                  failed = result === undefined || result.error === undefined ? { code: 'transport' } : result.error
                }
                continue
              }
              passed.push(result)
            }
            if (passed.length === 0) {
              setListing({ status: 'error', items: [], truncated: false, partial: false, failure: failed })
              return
            }
            const matches = []
            let truncated = false
            for (const result of passed) {
              for (const match of result.value.matches || []) matches.push(match)
              if (result.value.truncated === true || result.value.incomplete === true) truncated = true
            }
            const items = toMarkdownFiles(matches)
            setListing({ status: 'ready', items, truncated, partial: failed !== null, failure: null })
            setActivePath(current => (current !== null && items.some(item => item.path === current))
              ? current
              : (items.length > 0 ? items[0].path : null))
          })
          .catch(() => {
            if (!disposed && !controller.signal.aborted) {
              setListing({ status: 'error', items: [], truncated: false, partial: false, failure: { code: 'transport' } })
            }
          })
        return () => { disposed = true; controller.abort() }
      }, [canSearch, sessionId, refresh])

      useEffect(() => {
        if (moreControllerRef.current !== null) {
          moreControllerRef.current.abort()
          moreControllerRef.current = null
        }
        setMoreFailure(null)
        setLoadingMore(false)
        if (!canRead || sessionId === undefined || activePath === null) {
          setDoc({ status: 'idle', path: null })
          return undefined
        }
        const controller = new AbortController()
        let disposed = false
        setDoc({ status: 'loading', path: activePath })
        Promise.resolve()
          .then(() => propsRef.current.readMarkdown(sessionId, activePath, 1, controller.signal))
          .then(result => {
            if (disposed || controller.signal.aborted) return
            if (result === undefined || result.ok !== true) {
              setDoc({ status: 'error', path: activePath, failure: result === undefined || result.error === undefined ? { code: 'transport' } : result.error })
              return
            }
            const value = result.value
            setDoc({
              status: 'ready',
              path: activePath,
              text: value.text,
              lines: value.lines,
              eof: value.eof,
              nextOffset: value.offset + value.lines,
              version: value.version,
            })
          })
          .catch(() => {
            if (!disposed && !controller.signal.aborted) {
              setDoc({ status: 'error', path: activePath, failure: { code: 'transport' } })
            }
          })
        return () => { disposed = true; controller.abort() }
      }, [canRead, sessionId, activePath, refresh])

      const loadMore = () => {
        if (loadingMore || doc.status !== 'ready' || doc.eof === true || sessionId === undefined) return undefined
        if (moreControllerRef.current !== null) moreControllerRef.current.abort()
        const controller = new AbortController()
        moreControllerRef.current = controller
        setLoadingMore(true)
        setMoreFailure(null)
        Promise.resolve()
          .then(() => propsRef.current.readMarkdown(sessionId, doc.path, doc.nextOffset, controller.signal))
          .then(result => {
            if (!aliveRef.current || controller.signal.aborted) return
            setLoadingMore(false)
            if (result === undefined || result.ok !== true) {
              setMoreFailure(result === undefined || result.error === undefined ? { code: 'transport' } : result.error)
              return
            }
            const value = result.value
            setDoc(previous => previous.status !== 'ready' || previous.path !== doc.path ? previous : {
              ...previous,
              text: previous.text + (previous.text.endsWith('\n') || value.text === '' ? '' : '\n') + value.text,
              lines: previous.lines + value.lines,
              eof: value.eof,
              nextOffset: value.offset + value.lines,
              version: value.version,
            })
          })
          .catch(() => {
            if (aliveRef.current && !controller.signal.aborted) {
              setLoadingMore(false)
              setMoreFailure({ code: 'transport' })
            }
          })
        return undefined
      }

      const failureText = (failure, key) => t(key, { message: t('error.' + describeFailure(failure)) })
      const countText = (base, count) => t(base + (count === 1 ? '.one' : '.other'), { count })
      const activeFile = listing.items.find(item => item.path === activePath)
      const docText = doc.status === 'ready' ? doc.text : ''
      const rendered = useMemo(() => (docText === '' ? EMPTY_ITEMS : renderMarkdown(docText, 'pn')), [docText])

      const workspacePhase = workspaces.phase
      const sessionPhase = sessions.phase
      const body = (() => {
        if (workspacePhase !== 'ready') {
          return workspaces.state === 'error'
            ? h('div', { className: 'pn-state pn-error', role: 'alert' }, t('error.listFailed'))
            : h('div', { className: 'pn-state', role: 'status' }, t('loading.workspace'))
        }
        if (workspaceItems.length === 0) {
          return h('div', { className: 'pn-state', role: 'status' }, t('error.noWorkspace'))
        }
        if (!canSearch || !canRead) {
          return h('div', { className: 'pn-state pn-error', role: 'alert' }, t('error.access'))
        }
        if (session === undefined) {
          if (sessionPhase !== 'ready') {
            return h('div', { className: 'pn-state', role: 'status' }, t('loading.sessions'))
          }
          return h('div', { className: 'pn-state', role: 'status' }, t('error.workspaceRequired'))
        }
        if (listing.status === 'idle' || (listing.status === 'loading' && listing.items.length === 0)) {
          return h('div', { className: 'pn-state', role: 'status' }, t('list.loading'))
        }
        if (listing.status === 'error') {
          return h('div', { className: 'pn-state pn-error', role: 'alert' },
            h('span', null, t(listFailureKey(listing.failure))),
            h('button', {
              type: 'button',
              className: 'pn-button',
              onClick: () => { setRefresh(value => value + 1) },
            }, t('retry')))
        }
        if (listing.status === 'ready' && listing.items.length === 0) {
          return h('div', { className: 'pn-state', role: 'status' }, t('list.empty'))
        }
        return h('div', { className: 'pn-body' },
          h('nav', { className: 'pn-list', 'aria-label': t('list.label') },
            listing.status === 'ready' && listing.items.length > 0
              ? h('div', { className: 'pn-list-head' }, countText('list.count', listing.items.length))
              : null,
            listing.status === 'loading' ? h('div', { className: 'pn-status', role: 'status' }, t('list.loading')) : null,
            listing.partial ? h('div', { className: 'pn-status pn-error', role: 'status' }, t('list.partial')) : null,
            h('ul', { className: 'pn-items' }, listing.items.map(item => h('li', { key: item.path },
              h('button', {
                type: 'button',
                className: 'pn-item',
                title: item.path,
                'aria-current': item.path === activePath ? 'true' : undefined,
                onClick: () => { setActivePath(item.path) },
              },
              h('span', { className: 'pn-item-name' }, item.name),
              dirName(item.path) !== '' ? h('span', { className: 'pn-item-path' }, dirName(item.path)) : null)))),
            listing.truncated ? h('div', { className: 'pn-note' }, t('list.truncated')) : null),
          h('div', { className: 'pn-preview', tabIndex: 0, 'aria-label': t('preview.label') },
            activeFile === undefined
              ? h('div', { className: 'pn-state', role: 'status' }, t('preview.placeholder'))
              : h('article', { className: 'pn-doc', 'aria-busy': doc.status === 'loading' ? 'true' : undefined },
                h('div', { className: 'pn-doc-head' },
                  h('h2', { className: 'pn-doc-title' }, activeFile.name),
                  h('span', { className: 'pn-doc-path', title: activeFile.path }, activeFile.path),
                  doc.status === 'ready' && doc.eof === true
                    ? h('span', { className: 'pn-doc-meta' }, countText('doc.lines', doc.lines))
                    : null),
                doc.status === 'loading' ? h('div', { className: 'pn-status', role: 'status' }, t('preview.loading')) : null,
                doc.status === 'error' ? h('div', { className: 'pn-state pn-error', role: 'alert' }, failureText(doc.failure, 'error.read')) : null,
                doc.status === 'ready' ? h('div', { className: 'pn-markdown' }, rendered) : null,
                doc.status === 'ready' && doc.eof !== true
                  ? h('div', { className: 'pn-note' },
                    h('button', { type: 'button', className: 'pn-button', onClick: loadMore, disabled: loadingMore },
                      loadingMore ? t('preview.loadingMore') : t('preview.more')),
                    ' ',
                    h('span', null, countText('preview.partial', doc.lines)))
                  : null,
                doc.status === 'ready' && moreFailure !== null
                  ? h('div', { className: 'pn-note pn-error', role: 'alert' }, failureText(moreFailure, 'error.loadMore'))
                  : null)))
      })()

      return h('section', { className: 'pn-root', 'aria-label': t('title') },
        h('style', null, CSS),
        h('header', { className: 'pn-header' },
          h('div', { className: 'pn-heading' },
            h('h1', { className: 'pn-title' }, t('title')),
            h('span', { className: 'pn-subtitle', title: workspace === undefined ? undefined : workspace.path },
              workspace === undefined ? t('subtitle.empty') : workspace.path)),
          h('div', { className: 'pn-header-actions' },
            workspaceItems.length > 1
              ? h('label', { className: 'pn-workspace' },
                h('span', null, t('workspace.label')),
                h('select', {
                  className: 'pn-select',
                  'aria-label': t('workspace.label'),
                  value: workspace === undefined ? '' : workspace.workspaceId,
                  onChange: event => {
                    setSelectedWorkspaceId(event.target.value)
                    setActivePath(null)
                  },
                }, workspaceItems.map(item => h('option', { key: item.workspaceId, value: item.workspaceId }, item.title + ' — ' + item.path))))
              : null,
            h('button', {
              type: 'button',
              className: 'pn-button',
              disabled: session === undefined,
              onClick: () => { setRefresh(value => value + 1) },
            }, t('refresh')))),
        body)
    }

    function NotesIcon(props) {
      const size = props !== null && typeof props === 'object' && typeof props.size === 'number' ? props.size : 18
      return h('svg', {
        width: size,
        height: size,
        viewBox: '0 0 36 36',
        fill: 'none',
        focusable: 'false',
        'aria-hidden': 'true',
        style: { display: 'block' },
      },
      h('path', {
        d: 'M7.5 6A2.5 2.5 0 0 1 10 3.5h10.5L28.5 11.5v18A2.5 2.5 0 0 1 26 32H10a2.5 2.5 0 0 1-2.5-2.5z',
        fill: 'currentColor',
        opacity: 0.92,
      }),
      h('path', { d: 'M20.5 3.5L28.5 11.5h-8z', fill: 'currentColor', opacity: 0.55 }),
      h('rect', { x: 11.5, y: 15, width: 12, height: 2.4, rx: 1.2, fill: 'var(--dsw-alias-label-primary-inverted)' }),
      h('rect', { x: 11.5, y: 20.5, width: 12, height: 2.4, rx: 1.2, fill: 'var(--dsw-alias-label-primary-inverted)' }),
      h('rect', { x: 11.5, y: 26, width: 8, height: 2.4, rx: 1.2, fill: 'var(--dsw-alias-label-primary-inverted)' }))
    }

    return {
      inject: ['slots', 'locale', 'remote', 'remote.workspaceFiles', 'sessions', 'workspaces'],
      apply(ctx) {
        ctx.effect(() => ctx.locale.register(NS, { en: EN, zh: ZH }), 'project-notes: dictionaries')
        const t = ctx.locale.bind(NS)
        ctx.effect(() => ctx.slots.inject('main', () => ctx.slots.register({
          name: 'main',
          key: PANEL_ID,
          locale: NS,
          inject: () => ({
            listMarkdown: (sessionId, request, signal) => ctx.remote.workspaceFiles.search(sessionId, request, signal),
            readMarkdown: (sessionId, path, offset, signal) => ctx.remote.workspaceFiles.read(sessionId, path, { offset }, signal),
          }),
        }, NotesPage)), 'project-notes: main panel')
        ctx.effect(() => ctx.slots.inject('sidebar.panellist', () => ctx.slots.register({
          name: 'sidebar.panellist',
          id: PANEL_ID,
          order: 20,
          locale: NS,
          label: () => t('title'),
        }, NotesIcon)), 'project-notes: sidebar entry')
      },
    }
  },
})
