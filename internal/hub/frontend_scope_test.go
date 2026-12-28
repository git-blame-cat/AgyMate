package hub

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func frontendDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join("..", "..", "frontend")
	if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil {
		t.Fatalf("未找到 frontend 目录 (%s): %v", dir, err)
	}
	return dir
}

// TestFrontendJSSyntaxCheck 验证前端所有脚本通过 node --check 语法校验。
func TestFrontendJSSyntaxCheck(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("本机未安装 node，跳过前端 JS 语法校验")
	}
	feDir := frontendDir(t)
	scripts := []string{
		"i18n.js",
		filepath.Join("js", "utils.js"),
		filepath.Join("js", "modals.js"),
		filepath.Join("js", "charts.js"),
		filepath.Join("js", "workbench.js"),
		filepath.Join("js", "recap.js"),
		filepath.Join("js", "dock-panel.js"),
		filepath.Join("js", "colab-perks.js"),
		filepath.Join("js", "settings-views.js"),
		"app.js",
	}
	for _, rel := range scripts {
		full := filepath.Join(feDir, rel)
		cmd := exec.Command(nodeBin, "--check", full)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("JS 语法校验失败 (%s): %v\n%s", rel, err, string(out))
		}
	}
}

// TestFrontendCrossIIFEScopeAndLoadOrder 对前端拆分后的 IIFE 模块做静态作用域审计与浏览器加载顺序模拟，
// 防止跨文件未定义符号（如 syncDockNavBadge、telReqSeq、shellQuote、openColabLoginPicker）回流。
func TestFrontendCrossIIFEScopeAndLoadOrder(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("本机未安装 node，跳过前端跨 IIFE 作用域审计")
	}
	feDir := frontendDir(t)

	auditScript := `
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const feDir = process.argv[1];
const indexHtml = fs.readFileSync(path.join(feDir, 'index.html'), 'utf8');
const scriptSrcs = [];
for (const m of indexHtml.matchAll(/<script\s+src="\/([^"]+)"\s*><\/script>/g)) {
  scriptSrcs.push(m[1]);
}
if (scriptSrcs.length === 0) {
  console.error('index.html 中未解析到任何脚本标签');
  process.exit(1);
}

// 1. 静态词法与跨 IIFE 未声明符号审计（排除 i18n.js，仅审计共享 window.__agymate 的业务模块）
const appModules = scriptSrcs.filter((s) => s !== 'i18n.js');
const expectedModules = ['js/utils.js', 'js/modals.js', 'js/charts.js', 'js/workbench.js', 'js/recap.js', 'js/dock-panel.js', 'js/colab-perks.js', 'js/settings-views.js', 'app.js'];
for (const req of expectedModules) {
  if (!appModules.includes(req)) {
    console.error('index.html 缺少预期脚本:', req);
    process.exit(1);
  }
}

function tokenizeJS(src) {
  const tokens = [];
  let i = 0, line = 1;
  const n = src.length;
  const tplBraceStack = [];
  const kwBeforeRegex = new Set(['return','case','throw','in','of','typeof','void','delete','new','yield','await','else','do']);
  const punctBeforeRegex = new Set(['(','[','{',',',';',':','?','=','!','&','|','^','~','+','-','*','/','%','<','>','=>','&&','||','??','==','!=','===','!==','<=','>=']);

  function canBeRegex() {
    const prev = tokens.length ? tokens[tokens.length - 1] : null;
    if (!prev) return true;
    if (prev.type === 'id' && kwBeforeRegex.has(prev.val)) return true;
    if (prev.type === 'punct' && punctBeforeRegex.has(prev.val)) return true;
    return false;
  }

  function scanTemplateChunk() {
    while (i < n) {
      const c = src[i];
      if (c === '\\') { if (src[i + 1] === '\n') line++; i += 2; continue; }
      if (c === '\n') { line++; i++; continue; }
      if (c === '` + "`" + `') { i++; tokens.push({ type: 'str', val: '', line }); return; }
      if (c === '$' && src[i + 1] === '{') {
        i += 2;
        tokens.push({ type: 'str', val: '', line });
        tokens.push({ type: 'punct', val: '+', line });
        tokens.push({ type: 'punct', val: '(', line });
        tplBraceStack.push(1);
        return;
      }
      i++;
    }
  }

  while (i < n) {
    const ch = src[i];
    if (ch === '\n') { line++; i++; continue; }
    if (/\s/.test(ch)) { i++; continue; }
    if (ch === '/' && src[i + 1] === '/') {
      while (i < n && src[i] !== '\n') i++;
      continue;
    }
    if (ch === '/' && src[i + 1] === '*') {
      i += 2;
      while (i < n && !(src[i] === '*' && src[i + 1] === '/')) {
        if (src[i] === '\n') line++;
        i++;
      }
      i += 2;
      continue;
    }
    if (ch === "'" || ch === '"') {
      const q = ch; i++;
      while (i < n && src[i] !== q) {
        if (src[i] === '\\') { if (src[i + 1] === '\n') line++; i += 2; continue; }
        if (src[i] === '\n') line++;
        i++;
      }
      i++;
      tokens.push({ type: 'str', val: '', line });
      continue;
    }
    if (ch === '` + "`" + `') {
      i++;
      scanTemplateChunk();
      continue;
    }
    if (ch === '/' && canBeRegex()) {
      i++;
      let inClass = false;
      while (i < n) {
        const c = src[i];
        if (c === '\\') { i += 2; continue; }
        if (c === '[') inClass = true;
        else if (c === ']') inClass = false;
        else if (c === '/' && !inClass) { i++; break; }
        else if (c === '\n') { line++; i++; break; }
        i++;
      }
      while (i < n && /[a-z]/i.test(src[i])) i++;
      tokens.push({ type: 'regex', val: '', line });
      continue;
    }
    if (ch === '{') {
      if (tplBraceStack.length) tplBraceStack[tplBraceStack.length - 1]++;
      tokens.push({ type: 'punct', val: '{', line });
      i++; continue;
    }
    if (ch === '}') {
      if (tplBraceStack.length) {
        tplBraceStack[tplBraceStack.length - 1]--;
        if (tplBraceStack[tplBraceStack.length - 1] === 0) {
          tplBraceStack.pop();
          tokens.push({ type: 'punct', val: ')', line });
          tokens.push({ type: 'punct', val: '+', line });
          i++;
          scanTemplateChunk();
          continue;
        }
      }
      tokens.push({ type: 'punct', val: '}', line });
      i++; continue;
    }
    if (/[A-Za-z_$]/.test(ch)) {
      const start = i;
      while (i < n && /[A-Za-z0-9_$]/.test(src[i])) i++;
      tokens.push({ type: 'id', val: src.slice(start, i), line });
      continue;
    }
    if (/[0-9]/.test(ch)) {
      while (i < n && /[0-9a-fA-FxXoObBeE._n]/.test(src[i])) i++;
      tokens.push({ type: 'num', val: '', line });
      continue;
    }
    const three = src.slice(i, i + 3);
    if (three === '===' || three === '!==' || three === '...') {
      tokens.push({ type: 'punct', val: three, line });
      i += 3; continue;
    }
    const two = src.slice(i, i + 2);
    if (two === '=>' || two === '?.' || two === '++' || two === '--' || two === '==' || two === '!=' || two === '<=' || two === '>=' || two === '&&' || two === '||' || two === '??') {
      tokens.push({ type: 'punct', val: two, line });
      i += 2; continue;
    }
    tokens.push({ type: 'punct', val: ch, line });
    i++;
  }
  return tokens;
}

const JS_KEYWORDS = new Set([
  'break','case','catch','class','const','continue','debugger','default','delete','do','else','enum','export','extends','false','finally','for','function','if','import','in','instanceof','let','new','null','return','super','switch','this','throw','true','try','typeof','var','void','while','with','yield','async','await','of','from','as','get','set','static','arguments','undefined','NaN','Infinity'
]);
const BROWSER_GLOBALS = new Set([
  'window','document','navigator','location','history','localStorage','sessionStorage','console','setTimeout','clearTimeout','setInterval','clearInterval','requestAnimationFrame','cancelAnimationFrame','fetch','Headers','Request','Response','URL','URLSearchParams','EventSource','AbortController','AbortSignal','Blob','File','FileReader','FormData','TextEncoder','TextDecoder','HTMLElement','Element','Node','Event','CustomEvent','KeyboardEvent','MouseEvent','MutationObserver','ResizeObserver','IntersectionObserver','PerformanceObserver','performance','matchMedia','getComputedStyle','Image','SVGElement','CanvasRenderingContext2D','XMLSerializer','DOMParser','ClipboardItem','atob','btoa','encodeURIComponent','decodeURIComponent','encodeURI','decodeURI','parseInt','parseFloat','isNaN','isFinite','Number','String','Boolean','Object','Array','Map','Set','WeakMap','WeakSet','Date','RegExp','Error','TypeError','RangeError','SyntaxError','ReferenceError','JSON','Math','Promise','Symbol','Proxy','Reflect','Intl','Uint8Array','Int32Array','Float64Array','ArrayBuffer','structuredClone','queueMicrotask','alert','confirm','prompt','open','close','scrollTo','devicePixelRatio','innerWidth','innerHeight','crypto','CSS','Option','Audio','WebSocket','Worker','Notification','screen','globalThis','self','parent','top','frames','AgyI18n'
]);

const errors = [];
const exportedSoFar = new Set();
const nsWrites = new Set();
const nsReads = new Map();

for (const rel of appModules) {
  const full = path.join(feDir, rel);
  const src = fs.readFileSync(full, 'utf8');
  const toks = tokenizeJS(src);
  const declared = new Set();

  // 检查顶层解构 const { ... } = NS; 是否只引用前面模块已导出的符号
  const m = src.match(/const\s*\{([\s\S]*?)\}\s*=\s*NS\s*;/);
  if (m) {
    const names = m[1].split(',').map((s) => s.trim().split(':')[0].trim()).filter(Boolean);
    for (const name of names) {
      if (!exportedSoFar.has(name)) {
        errors.push(rel + ': 顶层解构 NS.' + name + ' 早于导出顺序');
      }
    }
  }

  // 记录本模块导出的 NS 属性
  const assignRe = /Object\.assign\(\s*NS\s*,\s*\{([\s\S]*?)\}\s*\)/g;
  let am;
  while ((am = assignRe.exec(src))) {
    const props = am[1].split(',').map((s) => s.trim().split(':')[0].trim()).filter((s) => /^[A-Za-z_$][\w$]*$/.test(s));
    for (const p of props) { exportedSoFar.add(p); nsWrites.add(p); }
  }
  const propRe = /\bNS\.([A-Za-z_$][\w$]*)\s*=/g;
  let pm;
  while ((pm = propRe.exec(src))) {
    exportedSoFar.add(pm[1]);
    nsWrites.add(pm[1]);
  }

  for (let i = 0; i < toks.length; i++) {
    const t = toks[i];
    if (t.type === 'id' && t.val === 'NS' && toks[i + 1]?.val === '.' && toks[i + 2]?.type === 'id') {
      const prop = toks[i + 2].val;
      const next = toks[i + 3]?.val;
      if (next === '=' || next === '++' || next === '--' || next === '+=' || next === '-=') {
        nsWrites.add(prop);
      } else {
        if (!nsReads.has(prop)) nsReads.set(prop, []);
        nsReads.get(prop).push(rel + ':' + t.line);
      }
    }
    if (t.type === 'id' && (t.val === 'function' || t.val === 'class') && toks[i + 1]?.type === 'id') {
      declared.add(toks[i + 1].val);
    }
    if (t.type === 'id' && (t.val === 'var' || t.val === 'let' || t.val === 'const')) {
      let j = i + 1, depth = 0, expectBinding = true;
      while (j < toks.length) {
        const tj = toks[j];
        if (depth === 0 && (tj.val === ';' || (tj.type === 'id' && (tj.val === 'in' || tj.val === 'of')))) break;
        if (tj.val === '{' || tj.val === '[') { depth++; j++; continue; }
        if (tj.val === '}' || tj.val === ']') { depth--; j++; if (depth < 0) break; continue; }
        if (depth === 0 && tj.val === '=') {
          expectBinding = false;
          let initDepth = 0;
          j++;
          while (j < toks.length) {
            const tk = toks[j];
            if (tk.val === '(' || tk.val === '[' || tk.val === '{') initDepth++;
            else if (tk.val === ')' || tk.val === ']' || tk.val === '}') {
              if (initDepth === 0) break;
              initDepth--;
            } else if (initDepth === 0 && (tk.val === ',' || tk.val === ';')) {
              if (tk.val === ',') expectBinding = true;
              break;
            }
            j++;
          }
          if (toks[j]?.val === ';') break;
          j++; continue;
        }
        if (expectBinding && tj.type === 'id') {
          if (toks[j + 1]?.val === ':') { j += 2; continue; }
          declared.add(tj.val);
        }
        j++;
      }
    }
    if (t.type === 'id' && t.val === 'catch' && toks[i + 1]?.val === '(' && toks[i + 2]?.type === 'id') {
      declared.add(toks[i + 2].val);
    }
    if (t.val === '(') {
      let d = 1, k = i + 1;
      while (k < toks.length && d > 0) {
        if (toks[k].val === '(') d++;
        else if (toks[k].val === ')') d--;
        k++;
      }
      const afterClose = toks[k];
      const beforeOpen = toks[i - 1];
      const beforeBefore = toks[i - 2];
      const isFuncParams =
        afterClose?.val === '=>' ||
        (beforeOpen?.type === 'id' && beforeOpen.val === 'function') ||
        (beforeBefore?.type === 'id' && beforeBefore.val === 'function') ||
        (afterClose?.val === '{' && beforeOpen?.type === 'id' && !JS_KEYWORDS.has(beforeOpen.val));
      if (isFuncParams) {
        for (let p = i + 1; p < k - 1; p++) {
          if (toks[p].type === 'id' && toks[p + 1]?.val !== ':' && toks[p - 1]?.val !== '.' && toks[p - 1]?.val !== '?.') {
            declared.add(toks[p].val);
          }
        }
      }
    }
    if (t.type === 'id' && toks[i + 1]?.val === '=>') {
      declared.add(t.val);
    }
  }

  for (let i = 0; i < toks.length; i++) {
    const t = toks[i];
    if (t.type !== 'id') continue;
    const name = t.val;
    if (JS_KEYWORDS.has(name) || BROWSER_GLOBALS.has(name) || declared.has(name)) continue;
    const prev = toks[i - 1];
    const next = toks[i + 1];
    if (prev && (prev.val === '.' || prev.val === '?.')) continue;
    if (prev && (prev.val === '{' || prev.val === ',') && next && next.val === ':') continue;
    errors.push(rel + ':' + t.line + ' 存在未定义符号引用: ' + name);
  }
}

for (const [prop, locs] of nsReads.entries()) {
  if (!nsWrites.has(prop)) {
    errors.push('NS.' + prop + ' 被读取但未在任何模块挂载: ' + locs.slice(0, 4).join(', '));
  }
}

// 2. 在 vm 沙箱中按浏览器实际加载顺序模拟执行，验证跨 IIFE 共享符号可用且无 ReferenceError
function makeEl() {
  return {
    style: { setProperty() {}, removeProperty() {} },
    dataset: {},
    className: '',
    hidden: false,
    innerHTML: '',
    textContent: '',
    value: '',
    checked: false,
    classList: { add() {}, remove() {}, toggle() { return false; }, contains() { return false; } },
    addEventListener() {},
    removeEventListener() {},
    setAttribute() {},
    getAttribute() { return null; },
    removeAttribute() {},
    querySelector() { return null; },
    querySelectorAll() { return []; },
    closest() { return null; },
    focus() {},
    blur() {},
    scrollIntoView() {},
    getBoundingClientRect() { return { top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0 }; },
    children: [],
  };
}

const elCache = new Map();
const docStub = {
  documentElement: makeEl(),
  body: makeEl(),
  hidden: false,
  activeElement: null,
  getElementById(id) {
    if (!elCache.has(id)) elCache.set(id, makeEl());
    return elCache.get(id);
  },
  querySelector() { return makeEl(); },
  querySelectorAll() { return []; },
  addEventListener() {},
  removeEventListener() {},
  createElement() { return makeEl(); },
};

const winStub = {
  document: docStub,
  location: { search: '', hash: '', pathname: '/', href: '' },
  history: { replaceState() {} },
  navigator: { language: 'zh-CN', clipboard: { writeText: async () => {} } },
  localStorage: { getItem() { return null; }, setItem() {}, removeItem() {} },
  matchMedia: () => ({ matches: false, addEventListener() {} }),
  addEventListener() {},
  removeEventListener() {},
  requestAnimationFrame: () => 0,
  cancelAnimationFrame: () => {},
  setTimeout: () => 0,
  clearTimeout: () => {},
  setInterval: () => 0,
  clearInterval: () => {},
  fetch: async () => ({ ok: true, headers: { get: () => 'application/json' }, json: async () => ({}), text: async () => '' }),
  EventSource: function () { this.addEventListener = () => {}; this.close = () => {}; },
  ResizeObserver: function () { this.observe = () => {}; this.disconnect = () => {}; },
  MutationObserver: function () { this.observe = () => {}; this.disconnect = () => {}; },
  URL,
  URLSearchParams,
  console,
  CSS: { escape: (s) => String(s) },
};
winStub.window = winStub;
winStub.self = winStub;
winStub.globalThis = winStub;

const ctx = vm.createContext(winStub);
for (const rel of scriptSrcs) {
  const code = fs.readFileSync(path.join(feDir, rel), 'utf8');
  vm.runInContext(code, ctx, { filename: rel });
}

const ns = ctx.window.__agymate;
if (!ns || typeof ns.syncDockNavBadge !== 'function') {
  errors.push('window.__agymate.syncDockNavBadge 未正确挂载为函数');
}
if (!ns || typeof ns.telReqSeq !== 'number') {
  errors.push('window.__agymate.telReqSeq 未正确初始化为共享数字序号');
}
if (!ns || typeof ns.shellQuote !== 'function') {
  errors.push('window.__agymate.shellQuote 未正确挂载为函数');
}

// 触发 workbench.js 中对 NS.syncDockNavBadge 的跨模块调用，确认运行时无 ReferenceError
try {
  ns.renderDockRadar({ platform: { supported: true }, runningTasks: [], queuedTasks: [], health: {} }, [], null);
} catch (err) {
  errors.push('运行时调用 renderDockRadar 抛错: ' + (err && err.stack ? err.stack : String(err)));
}

if (errors.length > 0) {
  console.error(errors.join('\n'));
  process.exit(1);
}
`

	cmd := exec.Command(nodeBin, "-e", auditScript, feDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("前端跨 IIFE 作用域审计失败: %v\n%s", err, string(out))
	}
}

// TestFrontendReducedMotionCSS 断言 frontend/style.css 的 prefers-reduced-motion: reduce 块
// 正确降级了 .nav-more-chev、.status.lift 及其他空间位移控件（TONE-MOT-004）。
func TestFrontendReducedMotionCSS(t *testing.T) {
	feDir := frontendDir(t)
	raw, err := os.ReadFile(filepath.Join(feDir, "style.css"))
	if err != nil {
		t.Fatalf("读取 frontend/style.css 失败: %v", err)
	}
	css := string(raw)

	idx := strings.Index(css, "@media (prefers-reduced-motion: reduce)")
	if idx < 0 {
		t.Fatalf("frontend/style.css 缺少 @media (prefers-reduced-motion: reduce) 规则块")
	}
	openBrace := strings.Index(css[idx:], "{")
	if openBrace < 0 {
		t.Fatalf("prefers-reduced-motion 规则块语法异常")
	}
	start := idx + openBrace
	depth := 0
	end := -1
	for i := start; i < len(css); i++ {
		if css[i] == '{' {
			depth++
		} else if css[i] == '}' {
			depth--
			if depth == 0 {
				end = i + 1
				break
			}
		}
	}
	if end < 0 {
		t.Fatalf("prefers-reduced-motion 规则块未闭合")
	}
	block := css[idx:end]

	checks := []struct {
		name string
		re   *regexp.Regexp
	}{
		{
			name: ".nav-more-chev 禁止旋转过渡",
			re:   regexp.MustCompile(`(?s)\.nav-more-chev[^{]*\{[^}]*transition-duration:\s*0ms\s*!important;[^}]*transition-property:\s*none\s*!important;`),
		},
		{
			name: ".status.lift 禁止空间位移动画",
			re:   regexp.MustCompile(`(?s)\.status\.lift[^{]*\{[^}]*animation-name:\s*fade-in\s*!important;[^}]*transition-property:\s*opacity\s*!important;[^}]*transform:\s*none\s*!important;`),
		},
		{
			name: ".segs .thumb 禁止水平滑块位移动画",
			re:   regexp.MustCompile(`(?s)\.segs\s+\.thumb[^{]*\{[^}]*transition-duration:\s*0ms\s*!important;[^}]*transition-property:\s*none\s*!important;`),
		},
		{
			name: ".switch i 禁止开关球体位移过渡",
			re:   regexp.MustCompile(`(?s)\.switch\s+i\s*\{[^}]*transition-property:\s*background-color,\s*box-shadow\s*!important;`),
		},
	}
	for _, tc := range checks {
		if !tc.re.MatchString(block) {
			t.Errorf("prefers-reduced-motion 块未满足断言 [%s]\n实际规则块:\n%s", tc.name, block)
		}
	}
}

// TestFrontendI18nEnglishCoverage 在 Node vm 中以 ?lang=en 加载 frontend/i18n.js，
// 验证总览与核心视图的静态与动态中文短语均已完整翻译，且结果不含任何中文字符。
func TestFrontendI18nEnglishCoverage(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("本机未安装 node，跳过前端 i18n 英文覆盖回归单测")
	}
	feDir := frontendDir(t)

	i18nTestScript := `
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const feDir = process.argv[1];
const i18nCode = fs.readFileSync(path.join(feDir, 'i18n.js'), 'utf8');

const docStub = {
  readyState: 'complete',
  documentElement: { lang: '' },
  title: '',
  body: null,
  getElementById() { return null; },
  addEventListener() {},
};

const winStub = {
  document: docStub,
  location: { search: '?lang=en' },
  navigator: { language: 'zh-CN' },
  localStorage: { getItem() { return null; }, setItem() {} },
  URLSearchParams,
  CustomEvent: function (name, opts) { this.type = name; this.detail = opts && opts.detail; },
  dispatchEvent() {},
  queueMicrotask,
  console,
};
winStub.window = winStub;
winStub.self = winStub;
winStub.globalThis = winStub;

const ctx = vm.createContext(winStub);
vm.runInContext(i18nCode, ctx, { filename: 'i18n.js' });

const i18n = ctx.window.AgyI18n;
if (!i18n || i18n.getLang() !== 'en') {
  console.error('AgyI18n 未以 en 语言初始化:', i18n && i18n.getLang());
  process.exit(1);
}

const cases = [
  // 总览与核心视图静态短语
  ['更多模块', 'More'],
  ['进入子代理', 'Open Subagents'],
  ['重新体检', 'Re-run Doctor'],
  ['立即扫描', 'Scan Now'],
  ['暂无可清理缓存记录', 'No cleanable cache found'],
  // recap / workbench / utils 高频静态短语
  ['Antigravity 用量复盘', 'Antigravity Usage Recap'],
  ['本月回本倍率', 'Monthly ROI'],
  ['缓存省下', 'Cache Saved'],
  ['未检测到 Antigravity.app', 'Antigravity.app not detected'],
  ['已暂停', 'Paused'],
  ['子代理就绪', 'Subagents Ready'],
  ['空闲', 'Idle'],
  ['待升级', 'Update Available'],
  // 配额动态规则
  ['Gemini · 周配额 · 100%', 'Gemini · Weekly Quota · 100%'],
  ['Claude · 周配额 · 85%', 'Claude · Weekly Quota · 85%'],
  ['Gemini · 5h配额 · 64%', 'Gemini · 5h Quota · 64%'],
  ['Claude · 5h配额 · 42%', 'Claude · 5h Quota · 42%'],
  // 子代理雷达动态组合规则
  ['槽位空闲 4/16 · 24h 152 次 (90%) · 均值 7m 48s', 'Slots 4/16 idle · 24h 152 runs (90%) · avg 7m 48s'],
  ['槽位空闲 2/8 · 24h 1,234 次 (98.5%) · 均值 12.4s', 'Slots 2/8 idle · 24h 1,234 runs (98.5%) · avg 12.4s'],
  ['槽位空闲 3/6 · 24h 12 次', 'Slots 3/6 idle · 24h 12 runs'],
  ['槽位空闲 1/4', 'Slots 1/4 idle'],
  // 调用/任务动态模式
  ['42 次调用', '42 calls'],
  ['1,280 次调用', '1,280 calls'],
  ['7 次任务', '7 tasks'],
  ['12k/m · 18 次调用', '12k/m · 18 calls'],
];

const cjkRe = /[\u4e00-\u9fff]/;
const failures = [];

for (const [src, expected] of cases) {
  const got = i18n.t(src);
  if (cjkRe.test(got)) {
    failures.push('仍含中文字符: ' + JSON.stringify(src) + ' => ' + JSON.stringify(got));
  } else if (got !== expected) {
    failures.push('译文不匹配: ' + JSON.stringify(src) + ' => ' + JSON.stringify(got) + ' (expected ' + JSON.stringify(expected) + ')');
  }
}

if (failures.length > 0) {
  console.error(failures.join('\n'));
  process.exit(1);
}
`

	cmd := exec.Command(nodeBin, "-e", i18nTestScript, feDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("前端 i18n 英文覆盖回归单测失败: %v\n%s", err, string(out))
	}
}
