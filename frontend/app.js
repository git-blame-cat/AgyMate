'use strict';

(function () {
  const qs = new URLSearchParams(location.search);

  const state = {
    view: 'overview',
    overview: null,
    telemetry: null,
    heatmap: null,
    sessions: null,
    dock: null,
    fleet: null,
    colabWB: null,
    colabInspect: null,
    perks: null,
    doctor: null,
    cache: null,
    config: null,
    currency: 'USD',
    curOverridden: false,
    usdToCny: 7.20,
    preset: 'today',
    mode: 'std',
    telInst: 'all',
    telWs: 'all',
    telSource: 'all',
    searchInst: 'all',
    searchWs: 'all',
    sessionSelected: new Set(),
    sessionPage: null,
    cacheInst: 'all',
    recapTheme: 'light',
    recapRedact: true,
    knownWorkspaces: [],
    cdpPos: 'top-right',
    cwGpu: 'L4',
    nbGpu: 'T4',
    csGpu: 'L4',
    perksTier: 'auto',
    cfgPriceMode: 'std',
    cfgPriceCur: 'USD',
    cpLinks: 'minimal',
    cpInherit: 'host',
    toneAccent: 'obsidian',
    toneDensity: 'default',
    toneMotion: 'normal',
    defaultChartMeta: '',
    syncMeta: '',
    recommend: null,
    updater: null,
    updaterError: '',
    dockCpTab: 'guardian',
    dockGuardian: null,
    dockGuardianErr: '',
    dockGcResult: null,
    dockConversations: null,
    dockConversationsErr: '',
    dockConvFilter: 'all',
    dockConvExpanded: {},
    dockSkills: null,
    dockSkillsErr: '',
    dockSkillsQuery: '',
    dockSkillsFilter: 'all',
  };
  let lastRecommendFetchAt = 0;
  let recommendInFlight = false;
  const renderFp = {
    overviewKpis: '',
    instanceGrid: '',
    colabRadar: '',
    dockRadar: '',
    fleetOverview: '',
    recommendStrip: '',
  };

  const NS = (window.__agymate = window.__agymate || {});
  NS.state = state;
  NS.renderFp = renderFp;
  NS.telReqSeq = NS.telReqSeq || 0;
  const {
    activeLocale,
    isEnglishUI,
    $,
    esc,
    shellQuote,
    numOr,
    localizeColabState,
    getLocalStorage,
    safeStorageGet,
    safeStorageSet,
    safeStorageRemove,
    getSwitch,
    setSwitch,
    fmtTokens,
    fmtBytes,
    fmtMsShort,
    fmtMoney,
    fmtResetShort,
    fmtExhaustShort,
    fmtExhaustTip,
    localizeQuotaGroupShort,
    RING_C,
    renderRingItem,
    fmtResetLeft,
    fmtDurationZh,
    humanizeError,
    CTX_GROUP_ZH,
    localizeContextGroup,
    localizeQuotaGroup,
    shortPlanName,
    localizeQuotaWindow,
    localizeQuotaName,
    sortQuotaBuckets,
    localizeGranularity,
    localizePresetLabel,
    renderEmptyState,
    localizeUpdaterIssue,
    fmtDockSec,
    fmtFleetDir,
    fleetModelBadge,
    fleetStatusBadge,
    fmtCpTime,
    isActiveConvStatus,
    fmtDeadlineCountdown,
    localizeBustReason,
    localizeCompactAdvice,
    positionTip,
    showTip,
    hideTip,
    syncActiveTipAfterRender,
    getActiveTipTarget,
    showStatus,
    flashEl,
    copyText,
    syncSegThumb,
    syncAllSegs,
    modalStack,
    getFocusableElements,
    openModal,
    closeModal,
    setBtnBusy,
    openConfirmModal,
    openDetailModal,
    isModalBusy,
    setModalBusy,
    runActiveConfirm,
    updatePopFocusVisual,
    closePop,
    openPopoverHost,
    handlePopKeydown,
    renderHeatmapCard,
    renderTrendSVG,
    renderFleetModelSplit,
    render100DotGridHTML,
    renderRestoredTranscriptHTML,
    renderForensicsHTML,
    renderExportToolbarHTML,
    renderTurnCurveAndListHTML,
    renderColabRadar,
    buildUpdaterCardHtml,
    renderDockRadar,
    renderDockFleet,
    syncColabNavBadge,
    renderColabInspectBox,
    renderColabWorkbench,
    syncPerksNavBadge,
    renderPerks,
    buildRecapSVG,
    renderRecapPreview,
    svgToPngBlob,
  } = NS;


  const SELECT_DEFS = {
    'tel-ws-filter': {
      get: () => state.telWs,
      set: (v) => { state.telWs = v; },
      options: [
        { value: 'all', label: '全部项目' },
      ],
      onChange: () => {
        syncHashRoute();
        loadTelemetry();
      },
    },
    'tel-inst-filter': {
      get: () => state.telInst,
      set: (v) => { state.telInst = v; },
      options: [
        { value: 'all', label: '全部账号' },
      ],
      onChange: () => loadTelemetry(),
    },
    'tel-mode-select': {
      get: () => state.mode,
      set: (v) => { state.mode = v; },
      options: [
        { value: 'std', label: '标准 + 缓存', desc: '官方标准单价，计入缓存读取折扣' },
        { value: 'promo', label: '优惠 + 缓存', desc: '活动优惠单价，计入缓存读取折扣' },
        { value: 'nc_std', label: '标准无缓存', desc: '按标准原价估算未命中缓存成本' },
        { value: 'nc_promo', label: '优惠无缓存', desc: '按优惠单价估算未命中缓存成本' },
      ],
      onChange: () => loadTelemetry(),
    },
    'session-search-ws': {
      get: () => state.searchWs,
      set: (v) => { state.searchWs = v; },
      options: [
        { value: 'all', label: '全部项目' },
      ],
      onChange: () => {
        syncHashRoute();
        loadSessions();
      },
    },
    'session-search-inst': {
      get: () => state.searchInst,
      set: (v) => { state.searchInst = v; },
      options: [
        { value: 'all', label: '全部账号' },
      ],
      onChange: () => loadSessions(),
    },
    'cache-inst-filter': {
      get: () => state.cacheInst,
      set: (v) => { state.cacheInst = v; },
      options: [
        { value: 'all', label: '全部账号' },
      ],
      onChange: () => renderCache(),
    },
    'cfg-lang': {
      get: () => state.cfgLang || 'zh',
      set: (v) => { state.cfgLang = v; },
      options: [
        { value: 'zh', label: '简体中文' },
        { value: 'auto', label: '跟随系统' },
        { value: 'en', label: 'English' },
      ],
    },
    'cfg-tone-accent': {
      get: () => state.toneAccent || 'obsidian',
      set: (v) => {
        state.toneAccent = v || 'obsidian';
        const root = document.documentElement;
        if (state.toneAccent === 'obsidian') {
          delete root.dataset.toneAccent;
          safeStorageRemove('agymate-tone-accent');
        } else {
          root.dataset.toneAccent = state.toneAccent;
          safeStorageSet('agymate-tone-accent', state.toneAccent);
        }
      },
      options: [
        { value: 'obsidian', label: '纯墨单色' },
        { value: 'terracotta', label: '陶土红' },
        { value: 'cobalt', label: '钴蓝' },
        { value: 'forest', label: '森林绿' },
        { value: 'indigo', label: '靛蓝' },
        { value: 'crimson', label: '绯红' },
      ],
    },
    'cfg-tone-density': {
      get: () => state.toneDensity || 'default',
      set: (v) => {
        state.toneDensity = v || 'default';
        const root = document.documentElement;
        if (state.toneDensity === 'default') {
          delete root.dataset.toneDensity;
          safeStorageRemove('agymate-tone-density');
        } else {
          root.dataset.toneDensity = state.toneDensity;
          safeStorageSet('agymate-tone-density', state.toneDensity);
        }
      },
      options: [
        { value: 'compact', label: '紧凑' },
        { value: 'default', label: '标准' },
        { value: 'spacious', label: '宽松' },
      ],
    },
    'cfg-tone-motion': {
      get: () => state.toneMotion || 'normal',
      set: (v) => {
        state.toneMotion = v || 'normal';
        const root = document.documentElement;
        if (state.toneMotion === 'instant') {
          root.dataset.toneMotion = 'instant';
          safeStorageSet('agymate-tone-motion', 'instant');
        } else {
          delete root.dataset.toneMotion;
          safeStorageRemove('agymate-tone-motion');
        }
      },
      options: [
        { value: 'normal', label: '标准' },
        { value: 'instant', label: '极速 (0ms)' },
      ],
    },
    'cfg-cdp-pos': {
      get: () => state.cdpPos,
      set: (v) => { state.cdpPos = v; },
      options: [
        { value: 'top-right', label: '右上角' },
        { value: 'bottom-right', label: '右下角' },
        { value: 'top-left', label: '左上角' },
        { value: 'bottom-left', label: '左下角' },
      ],
    },
    'cfg-wh-format': {
      get: () => state.cfgWhFormat || 'auto',
      set: (v) => { state.cfgWhFormat = v; },
      options: [
        { value: 'auto', label: '自动识别' },
        { value: 'generic', label: '标准 JSON' },
        { value: 'slack', label: 'Slack' },
        { value: 'discord', label: 'Discord' },
        { value: 'feishu', label: '飞书 / Lark' },
        { value: 'dingtalk', label: '钉钉' },
        { value: 'wecom', label: '企业微信' },
        { value: 'bark', label: 'Bark (iOS)' },
      ],
    },
    'cfg-price-mode': {
      get: () => state.cfgPriceMode,
      set: (v) => { state.cfgPriceMode = v; },
      options: [
        { value: 'std', label: '标准 + 缓存' },
        { value: 'promo', label: '优惠 + 缓存' },
        { value: 'nc_std', label: '标准无缓存' },
        { value: 'nc_promo', label: '优惠无缓存' },
      ],
    },
    'cfg-price-cur': {
      get: () => state.cfgPriceCur,
      set: (v) => { state.cfgPriceCur = v; },
      options: [
        { value: 'USD', label: '美元 ($)' },
        { value: 'CNY', label: '人民币 (¥)' },
      ],
    },
    'cp-links': {
      get: () => state.cpLinks,
      set: (v) => { state.cpLinks = v; },
      options: [
        { value: 'minimal', label: '精简隔离', desc: '独立认证与会话，隔离敏感目录' },
        { value: 'full', label: '完整继承', desc: '复用宿主机开发环境目录' },
        { value: 'none', label: '空白沙盒', desc: '完全独立，不共享宿主文件' },
      ],
    },
    'cp-inherit': {
      get: () => state.cpInherit,
      set: (v) => { state.cpInherit = v; },
      options: [
        { value: 'host', label: '宿主机脱敏继承', desc: '保留偏好设置并清除登录态' },
        { value: '', label: '空白初始化', desc: '使用默认配置' },
      ],
    },
    'cw-gpu': {
      get: () => state.cwGpu || 'L4',
      set: (v) => { state.cwGpu = v || 'L4'; },
      options: [
        { value: 'L4', label: 'L4 (24GB)' },
        { value: 'A100', label: 'A100 (40/80GB)' },
        { value: 'H100', label: 'H100 (80GB)' },
        { value: 'T4', label: 'T4 (16GB)' },
        { value: 'G4', label: 'G4' },
      ],
    },
    'nb-gpu': {
      get: () => state.nbGpu || 'T4',
      set: (v) => { state.nbGpu = v || 'T4'; },
      options: [
        { value: 'T4', label: 'T4' },
        { value: 'L4', label: 'L4' },
        { value: 'A100', label: 'A100' },
        { value: 'CPU', label: 'CPU' },
      ],
    },
    'cs-gpu': {
      get: () => state.csGpu || 'L4',
      set: (v) => { state.csGpu = v || 'L4'; },
      options: [
        { value: 'L4', label: 'L4 (24GB)' },
        { value: 'A100', label: 'A100 (40/80GB)' },
        { value: 'H100', label: 'H100 (80GB)' },
        { value: 'T4', label: 'T4 (16GB)' },
        { value: 'G4', label: 'G4' },
        { value: 'CPU', label: 'CPU 仅计算' },
      ],
    },
    'perks-tier-select': {
      get: () => state.perksTier || 'auto',
      set: (v) => { state.perksTier = v || 'auto'; },
      options: [
        { value: 'auto', label: '自动识别套餐' },
        { value: 'ultra_20x', label: 'Ultra 20x ($200/月)' },
        { value: 'ultra_5x', label: 'Ultra 5x ($100/月)' },
        { value: 'pro', label: 'Pro ($20/月)' },
      ],
      onChange: async (val) => {
        try {
          const res = await api('/api/perks/checkin', {
            method: 'POST',
            body: JSON.stringify({ planTier: val }),
          });
          state.perks = res.perks || state.perks;
          renderPerks();
          showStatus('已更新订阅套餐核算口径', 'ok');
        } catch (err) {
          showStatus('切换套餐失败：' + humanizeError(err), 'err');
        }
      },
    },
  };



  const HUB_TOKEN = document.querySelector('meta[name="agymate-token"]')?.content || '';

  async function api(url, opts = {}) {
    let res;
    try {
      const headers = { ...(opts.headers || {}) };
      if (HUB_TOKEN && !headers['X-AgyMate-Token']) {
        headers['X-AgyMate-Token'] = HUB_TOKEN;
      }
      if (opts.body !== undefined && !headers['Content-Type']) {
        headers['Content-Type'] = 'application/json';
      }
      res = await fetch(url, { ...opts, headers });
    } catch (netErr) {
      if (url.startsWith('/api/updater/')) {
        throw new Error('更新请求中断，结果尚未确认，请重新检测版本');
      }
      throw new Error(humanizeError(netErr));
    }
    const ct = res.headers.get('content-type') || '';
    const data = ct.includes('application/json') ? await res.json() : await res.text();
    if (!res.ok) {
      const msg = (data && data.error) ? data.error : `HTTP ${res.status}`;
      throw new Error(humanizeError(msg));
    }
    return data;
  }

  const THEME_ICONS = {
    moon: '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20.5 14.5A8.5 8.5 0 0 1 9.5 3.5a8.5 8.5 0 1 0 11 11Z"/></svg>',
    sun: '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="4"/><path d="M12 2v2"/><path d="M12 20v2"/><path d="m4.93 4.93 1.41 1.41"/><path d="m17.66 17.66 1.41 1.41"/><path d="M2 12h2"/><path d="M20 12h2"/><path d="m6.34 17.66-1.41 1.41"/><path d="m19.07 4.93-1.41 1.41"/></svg>',
  };

  function syncThemeButtonIcon(dark) {
    const btn = $('btn-theme');
    if (btn) btn.innerHTML = dark ? THEME_ICONS.sun : THEME_ICONS.moon;
  }

  function applyThemeName(dark, withTransition = true) {
    const root = document.documentElement;
    const target = dark ? 'dark' : 'light';
    if (withTransition) {
      root.classList.add('theming');
      setTimeout(() => root.classList.remove('theming'), 220);
    }
    root.dataset.theme = target;
    root.dataset.toneMode = target;
    root.classList.toggle('dark', dark);
    syncThemeButtonIcon(dark);
    const meta = document.querySelector('meta[name="color-scheme"]');
    if (meta) meta.content = target;
  }

  function initThemeAndBridge() {
    const meta = document.querySelector('meta[name="color-scheme"]');
    const mq = window.matchMedia('(prefers-color-scheme: dark)');

    const syncSystemTheme = () => {
      const root = document.documentElement;
      if (!root.dataset.theme) {
        root.classList.toggle('dark', mq.matches);
        root.dataset.toneMode = mq.matches ? 'dark' : 'light';
      }
      syncThemeButtonIcon(root.classList.contains('dark'));
    };
    syncSystemTheme();
    if (typeof mq.addEventListener === 'function') {
      mq.addEventListener('change', syncSystemTheme);
    }

    // ToneScrollHeader: flush & borderless at top, floats into Apple Liquid Glass on scroll
    const scrollEl = $('view-scroll');
    const pageTop = $('page-top');
    if (scrollEl && pageTop) {
      const syncScrollHeader = () => {
        pageTop.dataset.scrolled = scrollEl.scrollTop > 8 ? 'true' : 'false';
      };
      scrollEl.addEventListener('scroll', syncScrollHeader, { passive: true });
      syncScrollHeader();
    }

    // Desktop Menu Bar Quick Panel -> expand to full standalone window
    const expandBtn = $('btn-desktop-expand');
    if (expandBtn) {
      expandBtn.addEventListener('click', () => {
        fetch('/_desktop/open-main', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ view: state.view || 'overview' }),
        }).catch(() => {});
      });
    }

    const langBtn = $('btn-lang');
    if (langBtn && window.AgyI18n) {
      langBtn.addEventListener('click', () => {
        const next = window.AgyI18n.toggle();
        state.cfgLang = next;
        syncAllSelectLabels();
        api('/api/config', { method: 'PUT', body: JSON.stringify({ language: next }) }).catch(() => {});
      });
    }

    const themeBtn = $('btn-theme');
    const savedAccent = safeStorageGet('agymate-tone-accent');
    if (savedAccent && /^(terracotta|cobalt|forest|indigo|crimson)$/.test(savedAccent)) {
      state.toneAccent = savedAccent;
      document.documentElement.dataset.toneAccent = savedAccent;
    }
    const savedDensity = safeStorageGet('agymate-tone-density');
    if (savedDensity === 'compact' || savedDensity === 'default' || savedDensity === 'spacious') {
      state.toneDensity = savedDensity;
      if (savedDensity !== 'default') document.documentElement.dataset.toneDensity = savedDensity;
    }
    const savedMotion = safeStorageGet('agymate-tone-motion');
    if (savedMotion === 'instant') {
      state.toneMotion = 'instant';
      document.documentElement.dataset.toneMotion = 'instant';
    }
    if (themeBtn) {
      themeBtn.addEventListener('click', () => {
        const root = document.documentElement;
        const cur = root.dataset.theme;
        const renderedDark = cur ? cur === 'dark' : mq.matches;
        const target = renderedDark ? 'light' : 'dark';
        applyThemeName(target === 'dark', true);
        if ((target === 'dark') === mq.matches) {
          safeStorageRemove('agymate-color-scheme');
          delete root.dataset.theme;
          root.dataset.toneMode = mq.matches ? 'dark' : 'light';
          root.classList.toggle('dark', mq.matches);
          syncThemeButtonIcon(mq.matches);
          if (meta) meta.content = 'light dark';
        } else {
          safeStorageSet('agymate-color-scheme', target);
        }
      });
    }

  }

  // ---- 分段滑块动画同步 ----
  // ---- 自定义毛玻璃下拉菜单控制器（完整键盘可达性 + 边缘防裁剪） ----

  function syncFieldLabel(id) {
    const def = SELECT_DEFS[id];
    const btn = $(id);
    if (!def || !btn) return;
    const cur = def.get();
    const match = def.options.find((o) => o.value === cur) || def.options[0];
    const vEl = btn.querySelector('.v');
    if (vEl && match) vEl.textContent = match.shortLabel || match.label;
  }

  NS.syncFieldLabel = syncFieldLabel;

  function syncAllSelectLabels() {
    Object.keys(SELECT_DEFS).forEach(syncFieldLabel);
  }

  function syncAccountSelectOptions(accounts, instances) {
    const acctList = Array.isArray(accounts) ? accounts : [];
    const instList = Array.isArray(instances) ? instances : [];
    const base = [{ value: 'all', label: '全部账号' }];
    if (acctList.length > 0) {
      acctList.forEach((acct) => {
        base.push({
          value: acct.key,
          label: acct.displayName || acct.email || acct.key,
        });
        const slots = acct.instances || [];
        if (slots.length > 1) {
          slots.forEach((iv) => {
            base.push({
              value: iv.id,
              label: `  ↳ ${iv.label || iv.id}`,
            });
          });
        }
      });
    } else {
      instList.forEach((inst) => {
        base.push({
          value: inst.id,
          label: inst.label || inst.id,
        });
      });
    }
    const allowed = new Set(base.map((o) => o.value));
    const singleAccountOnly = acctList.length <= 1 && instList.length <= 1;
    ['tel-inst-filter', 'session-search-inst', 'cache-inst-filter'].forEach((id) => {
      const def = SELECT_DEFS[id];
      if (!def) return;
      def.options = base.slice();
      if (!allowed.has(def.get())) {
        def.set('all');
      }
      syncFieldLabel(id);
      const btn = $(id);
      if (btn) btn.hidden = singleAccountOnly;
    });
  }

  function syncWorkspaceSelectOptions(byWorkspace) {
    const list = Array.isArray(byWorkspace) ? byWorkspace : [];
    const seen = new Set();
    const merged = [];
    const pushWS = (ws, name) => {
      const val = ws || '__unassigned__';
      if (seen.has(val)) return;
      seen.add(val);
      merged.push({
        value: val,
        label: val === '__unassigned__' ? '未关联工作区' : (name || ws),
        desc: val === '__unassigned__' ? '' : ws,
      });
    };
    list.forEach((item) => pushWS(item.workspace, item.name));
    (state.knownWorkspaces || []).forEach((item) => pushWS(item.workspace, item.name));
    if (list.length > 0) {
      state.knownWorkspaces = list.map((w) => ({ workspace: w.workspace, name: w.name }));
    }
    const base = [{ value: 'all', label: '全部项目' }, ...merged];
    const allowed = new Set(base.map((o) => o.value));
    ['tel-ws-filter', 'session-search-ws'].forEach((id) => {
      const def = SELECT_DEFS[id];
      if (!def) return;
      def.options = base.slice();
      if (!allowed.has(def.get()) && def.get() !== 'all') {
        const cur = def.get();
        def.options.push({ value: cur, label: cur === '__unassigned__' ? '未关联工作区' : cur.split(/[\\/]/).pop() || cur });
      }
      syncFieldLabel(id);
      const btn = $(id);
      if (btn) btn.hidden = base.length <= 1 && def.get() === 'all';
    });
  }

  function openPop(fieldBtn) {
    const key = fieldBtn.dataset.select;
    const def = SELECT_DEFS[key];
    if (!def) return;
    openPopoverHost(fieldBtn, def.options, def.get(), (picked) => {
      def.set(picked.value);
      syncFieldLabel(key);
      if (def.onChange) def.onChange(picked.value);
    });
  }

  // ---- Colab 网页授权与账号绑定菜单 ----
  async function triggerColabLogin(loginHint = '') {
    try {
      showStatus('正在请求网页授权地址…', 'busy');
      const res = await api('/api/colab/accounts/login', {
        method: 'POST',
        body: JSON.stringify({ loginHint, openBrowser: true }),
      });
      if (res.opened) {
        showStatus('已在浏览器打开 Google 授权页，授权完成后将自动同步', 'ok', 4500);
      } else if (res.authUrl) {
        $('status-pill').hidden = true;
        openDetailModal({
          title: '完成云算力账号网页授权',
          sub: loginHint ? `目标账号：${loginHint}` : '请在浏览器中打开下方授权链接',
          tone: 'accent',
          bodyHtml: `
            <p class="cfm-desc">请在浏览器中打开下方授权链接完成登录：</p>
            <div class="dtl-codebox">
              <div class="dtl-codebox-head">
                <span>授权链接</span>
                <button type="button" class="text" data-copy-text="${esc(res.authUrl)}" data-copy-label="授权链接">复制链接</button>
              </div>
              <code>${esc(res.authUrl)}</code>
            </div>`,
          actions: [
            {
              label: '在新窗口打开',
              cls: 'primary',
              closeOnDone: true,
              onClick: () => { openExternalLink(res.authUrl); },
            },
          ],
          closeLabel: '稍后处理',
        });
      }
    } catch (err) {
      showStatus('发起授权失败：' + humanizeError(err), 'err');
    }
  }

  function openColabBindPop(anchorBtn) {
    const ov = state.overview || {};
    const bound = new Set(
      ((ov.colab && ov.colab.accounts) || [])
        .filter((c) => c.account && (c.ok || c.source === 'oauth'))
        .map((c) => c.account.toLowerCase()),
    );
    const localEmails = [];
    const seen = new Set();
    (ov.accounts || []).forEach((acct) => {
      const em = (acct.email || '').trim();
      const low = em.toLowerCase();
      if (em && !bound.has(low) && !seen.has(low)) {
        seen.add(low);
        localEmails.push(em);
      }
    });

    const options = localEmails.map((em) => ({
      value: em,
      label: `绑定 ${em}`,
      desc: '使用客户端已登录的同邮箱账号快速授权',
    }));
    options.push({
      value: '',
      label: '绑定其他 Google 账号…',
      desc: '在浏览器中选择任意账号完成网页授权',
    });

    openPopoverHost(anchorBtn, options, undefined, (picked) => {
      triggerColabLogin(picked.value);
    });
  }

  const VIEW_TITLES = {
    overview: '总览',
    telemetry: '账单',
    sessions: '会话',
    dock: '子代理',
    colab: '算力',
    perks: '权益',
    doctor: '体检',
    storage: '缓存',
    settings: '设置',
  };

  const VALID_VIEWS = new Set(['overview', 'telemetry', 'sessions', 'dock', 'colab', 'perks', 'doctor', 'storage', 'settings']);

  function parseHashRoute() {
    const raw = String(location.hash || '').replace(/^#\/?/, '').trim();
    if (!raw) return null;
    const qIdx = raw.indexOf('?');
    let viewPart = (qIdx >= 0 ? raw.slice(0, qIdx) : raw).toLowerCase();
    if (viewPart === 'profiles') viewPart = 'overview';
    if (!VALID_VIEWS.has(viewPart)) return null;
    const params = qIdx >= 0 ? new URLSearchParams(raw.slice(qIdx + 1)) : new URLSearchParams();
    return {
      view: viewPart,
      workspace: params.get('workspace') || '',
      action: params.get('action') || '',
    };
  }

  function syncHashRoute() {
    try {
      const view = VALID_VIEWS.has(state.view) ? state.view : 'overview';
      const params = new URLSearchParams();
      if (view === 'telemetry' && state.telWs && state.telWs !== 'all') {
        params.set('workspace', state.telWs);
      } else if (view === 'sessions' && state.searchWs && state.searchWs !== 'all') {
        params.set('workspace', state.searchWs);
      }
      const suffix = params.toString();
      const target = '#' + view + (suffix ? '?' + suffix : '');
      if (location.hash !== target) {
        history.replaceState(null, '', location.pathname + location.search + target);
      }
    } catch {}
  }

  // ---- 视图切换 ----
  function switchView(view, opts = {}) {
    if (!VALID_VIEWS.has(view)) view = 'overview';
    state.view = view;
    hideTip(true);
    closePop();
    document.querySelectorAll('#sidebar .opt[data-view], #mobile-nav .mnav-btn').forEach((btn) => {
      const on = btn.dataset.view === view;
      btn.classList.toggle('on', on);
      if (btn.getAttribute('role') === 'tab') {
        btn.setAttribute('aria-selected', on ? 'true' : 'false');
      }
    });
    if (view === 'colab' || view === 'perks' || view === 'doctor' || view === 'storage') {
      const navMore = $('nav-more');
      if (navMore && !navMore.open) navMore.open = true;
    }
    const crumb = $('crumb-current');
    if (crumb) crumb.textContent = VIEW_TITLES[view] || view;
    document.querySelectorAll('.view-panel').forEach((sec) => {
      sec.hidden = sec.id !== `view-${view}`;
    });
    if (!opts.fromHash) syncHashRoute();
    clearDelayedOverviewTimers();
    requestAnimationFrame(() => syncAllSegs(true));
    if (view === 'telemetry') loadTelemetry();
    if (view === 'sessions') loadSessions();
    if (view === 'dock') loadDock(false);
    if (view === 'colab') loadColabWorkbench(false);
    if (view === 'perks') loadPerks(false);
    if (view === 'doctor') loadDoctor();
    if (view === 'storage') {
      if (!state.cache) renderCache();
      loadCache();
    }
    if (view === 'settings') {
      loadConfig();
      loadUpdaterStatus(false);
    }
  }

  function syncSSEPillTooltip() {
    const pill = $('sse-pill');
    if (!pill) return;
    const chip = $('top-running-chip')?.textContent || '0/0';
    const syncPart = state.syncMeta ? ` · ${state.syncMeta}` : '';
    if (pill.classList.contains('ok')) {
      pill.dataset.tip = `在线 ${chip}${syncPart}`;
    } else if (pill.classList.contains('err')) {
      pill.dataset.tip = '连接中断，重连中…';
    } else {
      pill.dataset.tip = '连接中…';
    }
  }

  // ---- 视图 1：总览 ----
  function renderOverview() {
    const ov = state.overview;
    if (!ov) return;

    if (ov.pricing) {
      state.usdToCny = ov.pricing.usdToCny || 7.2;
      if (!state.curOverridden && ov.pricing.currency) {
        state.currency = ov.pricing.currency;
      }
      state.mode = ov.pricing.mode || state.mode;
      syncFieldLabel('tel-mode-select');
    }
    syncCurrencyButtons();

    const ts = ov.updatedAt ? new Date(ov.updatedAt * 1000).toLocaleTimeString(activeLocale(), { hour12: false }) : '--';
    state.syncMeta = ts;

    const accounts = ov.accounts || [];
    const instances = ov.instances || [];
    syncAccountSelectOptions(accounts, instances);
    const onlineAccounts = accounts.filter((a) => (a.onlineCount || 0) > 0).length;
    const onlineInstances = instances.filter((i) => i.running).length;
    $('top-running-chip').textContent = accounts.length > 0
      ? `${onlineAccounts}/${accounts.length}`
      : `${onlineInstances}/${instances.length}`;
    syncSSEPillTooltip();

    const waitCount = (ov.liveSessions || []).filter((s) => s.state === 'waiting_approval').length;
    const runCount = (ov.liveSessions || []).filter((s) => s.state === 'running').length;
    const sessBadge = $('badge-sessions');
    if (waitCount + runCount > 0) {
      sessBadge.textContent = String(waitCount + runCount);
      sessBadge.classList.toggle('warn', waitCount > 0);
      sessBadge.hidden = false;
    } else {
      sessBadge.hidden = true;
    }

    const warnDocs = (ov.doctorCounts?.warn || 0) + (ov.doctorCounts?.error || 0);
    const docBadge = $('badge-doctor');
    if (warnDocs > 0) {
      docBadge.textContent = String(warnDocs);
      docBadge.hidden = false;
      const navMore = $('nav-more');
      if (navMore && !navMore.open) navMore.open = true;
    } else {
      docBadge.hidden = true;
    }

    const sum = ov.todaySummary || {};
    const burn = ov.burnRate15m || {};
    const roi = ov.monthRoi || {};

    const subUsd = roi.subUsd || 0;
    const acctCount = accounts.length || instances.length;
    const burnRateLabel = Number(burn.usdPerHour || 0) >= 0.01 ? ` · ${fmtMoney(burn.usdPerHour)}/h` : '';
    const kpiFp = [
      state.currency, state.usdToCny,
      sum.totalUsd, sum.calls, sum.cacheHitRate, sum.savedByCacheUsd,
      burn.usdPerHour, burn.tokensPerMin,
      subUsd, roi.allMonthUsd, roi.roiMultiple,
      runCount, waitCount, onlineAccounts, acctCount, onlineInstances, instances.length,
    ].join('|');

    if (renderFp.overviewKpis !== kpiFp) {
      renderFp.overviewKpis = kpiFp;
      const roiKpiHtml = subUsd > 0
        ? `<div class="kpi" data-tip="订阅基准 ${fmtMoney(subUsd)} · ${acctCount} 个账号">
            <div class="kpi-head"><span class="kpi-label">本月回本</span></div>
            <div class="kpi-val"><b>${fmtMoney(roi.allMonthUsd)}</b><span class="kpi-pill">${(roi.roiMultiple || 0).toFixed(1)}×</span></div>
            <span class="kpi-sub">基准 ${fmtMoney(subUsd)}</span>
          </div>`
        : `<div class="kpi" data-tip="${acctCount} 个账号 · 在线 ${onlineInstances}/${instances.length}">
            <div class="kpi-head"><span class="kpi-label">本月累计</span></div>
            <div class="kpi-val"><b>${fmtMoney(roi.allMonthUsd)}</b></div>
            <span class="kpi-sub">${acctCount} 个账号</span>
          </div>`;

      $('overview-kpis').innerHTML = `
        <div class="kpi" data-tip="15m 速率 ${fmtMoney(burn.usdPerHour)}/h · ${fmtTokens(burn.tokensPerMin)}/m">
          <div class="kpi-head"><span class="kpi-label">今日消费</span></div>
          <div class="kpi-val"><b>${fmtMoney(sum.totalUsd)}</b></div>
          <span class="kpi-sub">${(sum.calls || 0).toLocaleString()} 次调用${burnRateLabel}</span>
        </div>
        ${roiKpiHtml}
        <div class="kpi" data-tip="运行中 ${runCount} · 待确认 ${waitCount}">
          <div class="kpi-head"><span class="kpi-label">活跃会话</span></div>
          <div class="kpi-val"><b>${runCount + waitCount}</b>${waitCount > 0 ? `<span class="kpi-pill warn">${waitCount} 待确认</span>` : ''}</div>
          <span class="kpi-sub">在线 ${onlineAccounts}/${acctCount}</span>
        </div>
        <div class="kpi" data-tip="已省 ${fmtMoney(sum.savedByCacheUsd)}">
          <div class="kpi-head"><span class="kpi-label">缓存命中</span></div>
          <div class="kpi-val"><b>${(sum.cacheHitRate || 0).toFixed(1)}%</b></div>
          <span class="kpi-sub">省 ${fmtMoney(sum.savedByCacheUsd)}</span>
        </div>
      `;
    }

    renderRecommendStrip(ov);
    refreshQuotaRecommend(false);
    renderColabRadar(ov.colab);
    renderDockRadar(ov.dock, accounts, ov.geminiDockFleet);
    renderOverviewFleet(ov.geminiDockFleet);
    renderVersionSyncBanner(ov);

    const slotKindText = (inst) => {
      if (!inst) return '';
      if (inst.kind === 'main') return '系统默认';
      if (inst.kind === 'ide') return 'IDE';
      if (inst.kind === 'profile') return '独立空间';
      return '外部实例';
    };

    const renderSlotButtons = (inst) => {
      if (!inst) return '';
      const isRO = !!inst.readOnlyLifecycle;
      const isBuiltinSlot = inst.kind === 'main' || inst.kind === 'ide';
      const missingCDP = !!inst.running && !inst.cdpPort && !!state.overview && (isBuiltinSlot || !isRO);
      const enableHudBtn = missingCDP
        ? `<button type="button" class="text soft-blue" data-act="relaunch-cdp" data-id="${esc(inst.id)}" data-tip="优雅重启该窗口以启用窗口悬浮窗">开启浮窗</button>`
        : '';
      if (isRO) {
        if (inst.running) {
          return `<button type="button" class="text ghost" data-act="focus" data-id="${esc(inst.id)}">聚焦</button>${enableHudBtn}`;
        }
        return isBuiltinSlot
          ? `<button type="button" class="text soft-blue" data-act="launch" data-id="${esc(inst.id)}">启动</button>`
          : '';
      }
      const syncBtn = inst.versionStale
        ? `<button type="button" class="text soft-blue" data-act="heal" data-id="${esc(inst.id)}" data-tip="清理旧版本 Chromium 缓存、修复软链并记录客户端 ${esc(inst.appVersion || '')}">同步更新</button>`
        : '';
      const restartUpdateBtn = inst.runtimeStale
        ? `<button type="button" class="text soft-blue" data-act="restart-update" data-id="${esc(inst.id)}" data-tip="优雅重启该窗口以加载 Antigravity ${esc(inst.appVersion || '')}，并清理旧版本缓存">重启更新</button>`
        : '';
      return inst.running
        ? `<button type="button" class="text ghost" data-act="focus" data-id="${esc(inst.id)}">聚焦</button>${enableHudBtn}${restartUpdateBtn}
           <button type="button" class="text ghost" data-act="heal" data-id="${esc(inst.id)}">自愈</button>
           <button type="button" class="text danger" data-act="stop" data-id="${esc(inst.id)}">停止</button>`
        : `<button type="button" class="text soft-blue" data-act="launch" data-id="${esc(inst.id)}">启动</button>
           ${syncBtn}
           <button type="button" class="text ghost" data-act="heal" data-id="${esc(inst.id)}">自愈</button>
           <button type="button" class="text danger" data-act="delete" data-id="${esc(inst.id)}">删除</button>`;
    };

    const gridEl = $('instance-grid');

    // Compute lightweight fingerprint so identical SSE ticks skip all DOM & i18n work.
    const gridFp = JSON.stringify([
      state.currency,
      state.usdToCny,
      accounts.map((a) => [
        a.key, a.displayName, a.planName, a.onlineCount, a.liveState, a.activeSessions,
        Math.round((a.todayUsd || 0) * 100), Math.round(a.todayTokens || 0), Math.round(a.todayCacheHitRate || 0),
        a.cachedQuota ? 1 : 0,
        (a.buckets || []).filter((b) => !b.disabled).slice(0, 4).map((b) => [
          b.groupName, b.window, Math.round((b.remainingPct || 0) * 10),
          Math.floor((b.resetUnix || 0) / 60),
          b.exhaustsBeforeReset ? 1 : 0,
          Math.round((b.minutesUntilEmpty || (b.hoursUntilEmpty || 0) * 60)),
          Math.round((b.paceRatio || 0) * 10),
        ]),
        a.context ? [a.context.cascadeId, Math.round((a.context.usagePct || 0) * 10), Math.round((a.context.estimatedTokensUsed || 0) / 100)] : null,
        (a.instances || []).map((s) => [s.id, s.running ? 1 : 0, s.cdpPort || 0, s.liveState, s.accountMismatch || '', s.hostKeychainLinked ? 1 : 0, s.versionStale ? 1 : 0, s.runtimeStale ? 1 : 0]),
      ]),
    ]);
    if (renderFp.instanceGrid === gridFp) {
      return;
    }
    renderFp.instanceGrid = gridFp;

    const openFolds = new Set(
      Array.from(gridEl.querySelectorAll('details.acct-slots-fold[open][data-acct-fold]'))
        .map((d) => d.dataset.acctFold),
    );

    const prefixCounts = {};
    accounts.forEach((a) => {
      const p = String(a.displayName || '').split('@')[0].toLowerCase();
      prefixCounts[p] = (prefixCounts[p] || 0) + 1;
    });
    const shortAcctLabel = (full) => {
      const s = String(full || '');
      if (!s.includes('@')) return s;
      const p = s.split('@')[0];
      return prefixCounts[p.toLowerCase()] === 1 ? p : s;
    };

    const buildAccountRingsData = (acct) => {
      const activeBuckets = sortQuotaBuckets(acct.buckets || []).filter((b) => !b.disabled);
      const list = activeBuckets.slice(0, 4).map((b) => {
        const pct = Math.max(0, Math.min(100, b.remainingPct || 0));
        const minsEmpty = Number(b.minutesUntilEmpty || 0);
        const hrsEmpty = Number(b.hoursUntilEmpty || 0);
        const exhaustSoon = Boolean(b.exhaustsBeforeReset && (minsEmpty > 0 || hrsEmpty > 0) && (pct <= 50 || (minsEmpty > 0 ? minsEmpty <= 360 : hrsEmpty <= 6)));
        const tone = pct <= 15 ? 'danger' : (pct <= 35 || exhaustSoon) ? 'warn' : '';
        const reset = fmtResetLeft(b.resetUnix);
        const resetShort = fmtResetShort(b.resetUnix);
        const resetText = reset ? (reset === '即将重置' ? reset : `${reset}后重置`) : (acct.cachedQuota ? '离线快照' : '');
        const exhaustText = exhaustSoon ? fmtExhaustTip(b) : '';
        const grp = localizeQuotaGroupShort(b.groupName);
        const win = localizeQuotaWindow(b);
        const ringLbl = grp ? `${grp} ${win}` : win;
        const ringSub = exhaustSoon ? fmtExhaustShort(b) : resetShort;
        const qName = localizeQuotaName(b);
        const qTip = [resetText, exhaustText].filter(Boolean).join(' · ') || '配额正常';
        return {
          ringKey: `q:${b.groupName || ''}:${b.window || ''}`,
          pct,
          label: ringLbl,
          sub: ringSub,
          subWarn: exhaustSoon,
          tone,
          tipTitle: qName,
          tip: qTip,
        };
      });
      const ctx = acct.context;
      if (ctx) {
        const cpct = Math.max(0, Math.min(100, ctx.usagePct || 0));
        const cTone = cpct >= 80 ? 'danger' : cpct >= 60 ? 'warn' : 'ctx';
        const ctxTitle = ctx.title || ctx.cascadeId || '当前会话';
        list.push({
          ringKey: 'ctx',
          pct: cpct,
          label: '上下文',
          sub: fmtTokens(ctx.estimatedTokensUsed),
          subWarn: false,
          tone: cTone,
          tipTitle: ctxTitle,
          tip: `${ctx.model ? `${ctx.model} · ` : ''}${fmtTokens(ctx.estimatedTokensUsed)} / ${fmtTokens(ctx.maxContextTokens)}`,
        });
      }
      return list;
    };

    // Fast path: zero-flicker in-place SVG & metric patching when card/ring/slot topology is unchanged.
    const existingCards = Array.from(gridEl.children).filter((el) => el.matches && el.matches('article.subscription-card[data-acct-key]'));
    const canPatchInPlace = accounts.length > 0 && existingCards.length === accounts.length && accounts.every((acct, idx) => {
      const card = existingCards[idx];
      if (!card || card.dataset.acctKey !== String(acct.key || '')) return false;
      const slots = acct.instances || [];
      const structSig = [
        (acct.onlineCount || 0) > 0 ? 1 : 0,
        acct.liveState || '',
        acct.activeSessions || 0,
        acct.planName || '',
        slots.map((s) => `${s.id}:${s.running ? 1 : 0}:${s.cdpPort ? 1 : 0}:${s.accountMismatch || ''}:${s.hostKeychainLinked ? 1 : 0}:${s.versionStale ? 1 : 0}:${s.runtimeStale ? 1 : 0}`).join(','),
        buildAccountRingsData(acct).map((r) => r.ringKey).join(','),
        (Number(acct.todayUsd || 0) > 0 || Number(acct.todayTokens || 0) > 0) ? 1 : 0,
      ].join('|');
      return card.dataset.structSig === structSig;
    });

    if (canPatchInPlace) {
      accounts.forEach((acct, idx) => {
        const card = existingCards[idx];
        const ringsData = buildAccountRingsData(acct);
        ringsData.forEach((r) => {
          const itemEl = card.querySelector(`.ring-item[data-ring-key="${CSS.escape(r.ringKey)}"]`);
          if (!itemEl) return;
          const p = Math.max(0, Math.min(100, Number(r.pct || 0)));
          const offset = (RING_C * (1 - p / 100)).toFixed(2);
          const arcCls = ['ring-arc', r.tone, p <= 0.1 ? 'empty' : ''].filter(Boolean).join(' ');
          const pctCls = ['ring-pct', (r.tone === 'danger' || r.tone === 'warn') ? r.tone : ''].filter(Boolean).join(' ');
          const arcEl = itemEl.querySelector('.ring-arc');
          if (arcEl) {
            if (arcEl.getAttribute('stroke-dashoffset') !== offset) arcEl.setAttribute('stroke-dashoffset', offset);
            if (arcEl.getAttribute('class') !== arcCls) arcEl.setAttribute('class', arcCls);
          }
          const pctEl = itemEl.querySelector('.ring-pct');
          const pctTxt = `${p.toFixed(0)}%`;
          if (pctEl) {
            if (pctEl.textContent !== pctTxt) pctEl.textContent = pctTxt;
            if (pctEl.className !== pctCls) pctEl.className = pctCls;
          }
          const subEl = itemEl.querySelector('.ring-sub');
          if (subEl) {
            const subCls = r.subWarn ? 'ring-sub warn' : 'ring-sub';
            if (subEl.className !== subCls) subEl.className = subCls;
            subEl.hidden = !r.sub;
            if (r.sub && subEl.dataset.rawText !== r.sub) {
              subEl.dataset.rawText = r.sub;
              subEl.textContent = r.sub;
            }
          }
          if (r.tipTitle && itemEl.dataset.rawTipTitle !== r.tipTitle) {
            itemEl.dataset.rawTipTitle = r.tipTitle;
            itemEl.dataset.tipTitle = r.tipTitle;
          }
          if (r.tip && itemEl.dataset.rawTip !== r.tip) {
            itemEl.dataset.rawTip = r.tip;
            itemEl.dataset.tip = r.tip;
          }
        });
        const usageEl = card.querySelector('[data-acct-usage]');
        if (usageEl) {
          const nextUsage = `今日 ${fmtMoney(acct.todayUsd)}`;
          const nextTip = `吞吐 ${fmtTokens(acct.todayTokens)} · 命中 ${(acct.todayCacheHitRate || 0).toFixed(0)}%`;
          if (usageEl.dataset.rawText !== nextUsage) {
            usageEl.dataset.rawText = nextUsage;
            usageEl.textContent = nextUsage;
          }
          if (usageEl.dataset.rawTip !== nextTip) {
            usageEl.dataset.rawTip = nextTip;
            usageEl.dataset.tip = nextTip;
          }
        }
      });
      syncActiveTipAfterRender();
      return;
    }

    gridEl.innerHTML = accounts.length ? accounts.map((acct) => {
      const slots = acct.instances || [];
      const isOnline = (acct.onlineCount || 0) > 0;
      const isWait = acct.liveState === 'waiting_approval';
      const mismatchSlot = slots.find((s) => s.accountMismatch);
      const keychainSlot = slots.find((s) => s.hostKeychainLinked);
      const noCdpSlot = slots.find((s) => s.running && !s.cdpPort);
      const restartSlot = slots.find((s) => s.runtimeStale);
      const staleSlot = slots.find((s) => s.versionStale);
      const isoWarnBadge = mismatchSlot
        ? `<span class="badge pill err" data-tip="${esc(`账号串号：当前读到 ${mismatchSlot.accountMismatch}（期望 ${mismatchSlot.sandboxAccount || acct.displayName}），请勿在该窗口内退出登录，先执行安全修复并重启实例`)}"><i class="b-dot"></i>账号串号</span>`
        : keychainSlot
          ? `<span class="badge pill warn" data-tip="${esc('沙盒仍软链宿主钥匙串，Antigravity >= 2.36 启动后会串号，请点击自愈或安全修复')}">共享钥匙串</span>`
          : restartSlot
            ? `<span class="badge pill warn" data-tip="${esc(`客户端已更新到 ${restartSlot.appVersion}，窗口仍运行旧版本内核（${restartSlot.runtimeVersion || restartSlot.recordedAppVersion || '旧版'}），点击「重启更新」加载新版本`)}">待重启</span>`
            : staleSlot
              ? `<span class="badge pill warn" data-tip="${esc(`实例记录版本 ${staleSlot.recordedAppVersion || '未记录'}，当前客户端 ${staleSlot.appVersion}，点击「同步更新」清理旧版本缓存`)}">待同步</span>`
              : noCdpSlot
                ? `<span class="badge pill warn" data-tip="${esc('该窗口未开启 CDP 调试口，点击「开启浮窗」即可优雅重启并启用窗口悬浮窗')}">无浮窗</span>`
                : '';
      const stateLabel = !isOnline
        ? '<span class="badge pill">离线</span>'
        : isWait
          ? '<span class="badge pill warn"><i class="b-dot"></i>待确认</span>'
          : acct.liveState === 'running'
            ? `<span class="badge pill ok"><i class="b-dot"></i>运行 ${acct.activeSessions || 1}</span>`
            : '<span class="badge pill ok"><i class="b-dot"></i>空闲</span>';
      const shortPlan = shortPlanName(acct.planName);
      const plan = shortPlan ? `<span class="plan" data-tip="${esc(acct.planName)}">${esc(shortPlan)}</span>` : '';

      let subText = '';
      if (slots.length === 1) {
        const s0 = slots[0];
        const versionMeta = s0.versionStale
          ? `${s0.recordedAppVersion || '未记录'} → ${s0.appVersion}（待同步）`
          : s0.runtimeStale
            ? `${s0.runtimeVersion || s0.recordedAppVersion || '旧版'} → ${s0.appVersion}（待重启）`
            : '';
        const metaVer = [s0.hub?.lsVersion ? `内核 ${s0.hub.lsVersion}` : '', versionMeta, s0.cdpPort ? `端口 ${s0.cdpPort}` : ''].filter(Boolean).join(' · ');
        subText = [s0.label || s0.id, metaVer, slotKindText(s0)].filter(Boolean).join(' · ');
      } else {
        subText = `${slots.length} 个实例 · ${acct.onlineCount || 0} 在线`;
      }
      const todayDetail = `今日 ${fmtMoney(acct.todayUsd)} · ${fmtTokens(acct.todayTokens)} · 命中 ${(acct.todayCacheHitRate || 0).toFixed(0)}%`;
      const headTip = [acct.displayName, acct.planName || '', subText, todayDetail, acct.cachedQuota ? '离线快照' : ''].filter(Boolean).join(' · ');

      const ringsData = buildAccountRingsData(acct);
      const rings = ringsData.map(renderRingItem);

      const hasUsage = Number(acct.todayUsd || 0) > 0 || Number(acct.todayTokens || 0) > 0;
      const usageSpan = hasUsage
        ? `<span data-acct-usage="1" data-tip="吞吐 ${fmtTokens(acct.todayTokens)} · 命中 ${(acct.todayCacheHitRate || 0).toFixed(0)}%">今日 ${fmtMoney(acct.todayUsd)}</span>`
        : '';

      const slotsHTML = slots.length > 1
        ? `<details class="acct-slots-fold acct-foot" data-acct-fold="${esc(acct.key)}"${openFolds.has(acct.key) ? ' open' : ''}>
            <summary>
              <span>${usageSpan ? `${usageSpan} · ` : ''}${slots.length} 个实例 (${acct.onlineCount || 0} 在线)</span>
              <span class="fold-chev"><svg width="10" height="10" viewBox="0 0 10 10"><path d="M2.5 3.75 5 6.25 7.5 3.75" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"/></svg></span>
            </summary>
            <div class="acct-slots">${slots.map((s) => {
              const sDot = !s.running ? '' : s.accountMismatch ? 'err' : s.liveState === 'waiting_approval' ? 'warn' : 'ok';
              const sMeta = [
                s.accountMismatch ? `串号：当前读到 ${s.accountMismatch}（请勿在该窗口内登出，先执行安全修复并重启）` : '',
                s.hostKeychainLinked ? '仍软链宿主钥匙串（请执行自愈或安全修复）' : '',
                s.hub?.lsVersion ? `内核 ${s.hub.lsVersion}` : '',
                s.versionStale ? `客户端 ${s.recordedAppVersion || '未记录'} → ${s.appVersion}（待同步）` : '',
                s.runtimeStale ? `内核 ${s.runtimeVersion || s.recordedAppVersion || '旧版'} → ${s.appVersion}（待重启）` : '',
                s.cdpPort ? `端口 ${s.cdpPort}` : (s.running ? '未开 CDP（点击「开启浮窗」重启启用）' : ''),
                slotKindText(s),
              ].filter(Boolean).join(' · ');
              const sWarnBadge = s.accountMismatch
                ? '<span class="badge pill err">账号串号</span>'
                : s.hostKeychainLinked
                  ? '<span class="badge pill warn">共享钥匙串</span>'
                  : s.runtimeStale
                    ? '<span class="badge pill warn">待重启</span>'
                    : s.versionStale
                      ? '<span class="badge pill warn">待同步</span>'
                      : (s.running && !s.cdpPort)
                        ? '<span class="badge pill warn">无浮窗</span>'
                        : '';
              return `
                <div class="acct-slot">
                  <span class="acct-slot-main"${sMeta ? ` data-tip="${esc(sMeta)}"` : ''}>
                    <span class="ci-dot ${sDot}"></span>
                    <b>${esc(s.label || s.id)}</b>${sWarnBadge}
                  </span>
                  <div class="acts">${renderSlotButtons(s)}</div>
                </div>`;
            }).join('')}</div>
          </details>`
        : '';

      const singleActs = slots.length === 1 ? renderSlotButtons(slots[0]) : '';
      const footHTML = slots.length <= 1 && (singleActs || hasUsage)
        ? `<div class="subscription-foot acct-foot">
            ${usageSpan || '<span></span>'}
            ${singleActs ? `<div class="acts">${singleActs}</div>` : ''}
          </div>`
        : '';

      const structSig = [
        isOnline ? 1 : 0,
        acct.liveState || '',
        acct.activeSessions || 0,
        acct.planName || '',
        slots.map((s) => `${s.id}:${s.running ? 1 : 0}:${s.cdpPort ? 1 : 0}:${s.accountMismatch || ''}:${s.hostKeychainLinked ? 1 : 0}:${s.versionStale ? 1 : 0}:${s.runtimeStale ? 1 : 0}`).join(','),
        ringsData.map((r) => r.ringKey).join(','),
        hasUsage ? 1 : 0,
      ].join('|');

      const cardCls = `subscription-card ${isOnline ? 'is-online' : 'is-offline'}${isWait ? ' waiting' : ''}`;
      return `
        <article class="${cardCls}" data-acct-key="${esc(acct.key || '')}" data-struct-sig="${esc(structSig)}">
          <div class="subscription-head" data-tip-title="${esc(acct.displayName)}" data-tip="${esc(headTip)}">
            <b data-no-i18n>${esc(shortAcctLabel(acct.displayName))}</b>
            <div class="subscription-head-right">
              ${isoWarnBadge}
              ${plan}
              ${stateLabel}
            </div>
          </div>
          ${rings.length ? `<div class="ring-row${rings.length <= 3 ? ' few' : ''}">${rings.join('')}</div>` : `<span class="badge">${isOnline ? '同步中…' : '未运行'}</span>`}
          ${slotsHTML}
          ${footHTML}
        </article>`;
    }).join('') : `<div class="list grid-span-full">${renderEmptyState(
      '暂无账号',
      '启动 Antigravity 或新建隔离实例',
      '<button type="button" class="text primary" data-open-create="1">+ 新建实例</button>',
    )}</div>`;
    syncActiveTipAfterRender();
  }

  function refreshQuotaRecommend(force = false) {
    const now = Date.now();
    if (!force && (recommendInFlight || now - lastRecommendFetchAt < 15000)) return;
    recommendInFlight = true;
    api('/api/quota/recommend?pool=auto')
      .then((rec) => {
        lastRecommendFetchAt = Date.now();
        state.recommend = rec;
        if (state.overview) renderRecommendStrip(state.overview);
      })
      .catch(() => {})
      .finally(() => {
        recommendInFlight = false;
      });
  }

  function pickLatestHandoffTarget(ov) {
    const live = (ov?.liveSessions || []).find((s) => s.conversationId);
    if (live) return { cascadeId: live.conversationId, instance: live.instanceId || 'all' };
    const ctx = (ov?.accounts || []).map((a) => a.context).find((c) => c && c.cascadeId);
    if (ctx) return { cascadeId: ctx.cascadeId, instance: 'all' };
    return null;
  }

  async function copyLatestHandoff(btn) {
    const target = pickLatestHandoffTarget(state.overview);
    if (!target) {
      showStatus('暂无可交接的活跃会话', 'warn');
      return;
    }
    if (btn) setBtnBusy(btn, true, '生成中…');
    try {
      const lang = isEnglishUI() ? 'en' : 'zh';
      const q = new URLSearchParams({
        cascadeId: target.cascadeId,
        instance: target.instance || 'all',
        mode: 'handoff',
        redact: '1',
        lang,
      }).toString();
      const res = await api('/api/conversation/export?' + q);
      const md = res?.export?.markdown || '';
      if (!md) throw new Error('导出内容为空');
      await copyText(md, '交接简报');
    } catch (e) {
      showStatus('生成交接简报失败：' + humanizeError(e), 'err');
    } finally {
      if (btn) setBtnBusy(btn, false);
    }
  }

  function renderRecommendStrip(ov) {
    const host = $('recommend-strip-host');
    if (!host) return;
    const accounts = ov?.accounts || [];
    const instances = ov?.instances || [];
    const rec = state.recommend;

    // Detect if any active account is running low or exhausting soon
    let hasPressure = false;
    for (const a of accounts) {
      if ((a.onlineCount || 0) <= 0) continue;
      for (const b of a.buckets || []) {
        if (b.disabled) continue;
        const pct = Number(b.remainingPct || 0);
        if (pct <= 35 || b.exhaustsBeforeReset) {
          hasPressure = true;
          break;
        }
      }
      if (hasPressure) break;
    }

    let best = null;
    let isStandby = false;
    if (rec && rec.ok && rec.instanceId) {
      best = {
        instanceId: rec.instanceId,
        email: rec.email || rec.instanceId,
        remainingPct: Number(rec.remainingPct || 0),
        windowName: rec.windowName || rec.pool || '',
        running: true,
      };
    } else if (rec && Array.isArray(rec.standbyCandidates) && rec.standbyCandidates.length > 0) {
      const sb = rec.standbyCandidates[0];
      best = {
        instanceId: sb.instanceId,
        email: sb.email || sb.instanceId,
        remainingPct: Number(sb.remainingPct || 100),
        windowName: sb.windowName || '',
        running: false,
      };
      isStandby = true;
    } else if (accounts.length >= 2) {
      // Pure client-side fallback before /api/quota/recommend returns
      let topScore = -1;
      for (const a of accounts) {
        const slot = (a.instances || []).find((s) => s.running && !s.accountMismatch) || (a.instances || []).find((s) => !s.accountMismatch);
        if (!slot) continue;
        const activeB = (a.buckets || []).filter((b) => !b.disabled);
        if (!activeB.length) continue;
        const minPct = Math.min(...activeB.map((b) => Number(b.remainingPct || 0)));
        const score = minPct + (slot.running ? 1 : 0);
        if (score > topScore) {
          topScore = score;
          best = {
            instanceId: slot.id,
            email: a.displayName || slot.id,
            remainingPct: minPct,
            windowName: '',
            running: !!slot.running,
          };
          isStandby = !slot.running;
        }
      }
    }

    const showStrip = Boolean(best && (accounts.length >= 2 || hasPressure || isStandby));
    const handoffTarget = pickLatestHandoffTarget(ov);
    const ovHandoffBtn = $('btn-overview-handoff');
    if (ovHandoffBtn) ovHandoffBtn.hidden = showStrip || !handoffTarget;
    const fp = showStrip
      ? JSON.stringify([best.instanceId, best.email, Math.round(best.remainingPct), best.windowName, best.running, isStandby, hasPressure, Boolean(handoffTarget)])
      : 'hidden';
    if (renderFp.recommendStrip === fp) return;
    renderFp.recommendStrip = fp;

    if (!showStrip) {
      host.innerHTML = '';
      return;
    }

    const shortLabel = String(best.email || best.instanceId).split('@')[0];
    const instObj = instances.find((i) => i.id === best.instanceId);
    const isRunning = instObj ? !!instObj.running : !!best.running;
    const actBtn = isRunning
      ? `<button type="button" class="text" data-act="focus" data-id="${esc(best.instanceId)}">聚焦</button>`
      : `<button type="button" class="text soft-blue" data-act="launch" data-id="${esc(best.instanceId)}">启动</button>`;
    const handoffBtn = handoffTarget
      ? `<button type="button" class="text ghost" data-rec-act="handoff" data-tip="导出最近会话脱敏交接简报到剪贴板">复制交接</button>`
      : '';
    const standbyTag = isStandby ? '<span class="badge ok">待命已满</span>' : '';
    const metaParts = [
      best.windowName || '',
      `${Math.round(best.remainingPct)}%`,
    ].filter(Boolean).join(' · ');

    host.innerHTML = `
      <div class="recommend-strip${hasPressure ? ' is-urgent' : ''}">
        <div class="recommend-strip-main">
          <span class="badge pill ${hasPressure ? 'warn' : 'ok'}"><i class="b-dot"></i>推荐切换</span>
          <strong data-no-i18n>${esc(shortLabel)}</strong>
          ${standbyTag}
          <span class="recommend-strip-meta">${esc(metaParts)}</span>
        </div>
        <div class="recommend-strip-acts">
          ${handoffBtn}
          ${actBtn}
        </div>
      </div>
    `;
  }

  // 客户端自动更新后的实例收敛横幅：提示版本变更、已自动同步的实例、以及一键恢复更新前窗口。
  function renderVersionSyncBanner(ov) {
    const el = $('version-sync-banner');
    if (!el) return;
    const vu = ov && ov.versionUpdate;
    const pending = Array.isArray(ov && ov.pendingRestart) ? ov.pendingRestart : [];
    const stale = ((ov && ov.instances) || [])
      .filter((it) => it.kind === 'profile' && it.versionStale)
      .map((it) => it.id);
    if (!vu && !pending.length && !stale.length) {
      el.hidden = true;
      el.innerHTML = '';
      return;
    }

    const appLabel = ov && ov.appVersion ? `Antigravity ${ov.appVersion}` : 'Antigravity';
    const parts = [];
    if (vu) {
      const arrow = vu.from ? `（${esc(vu.from)} → ${esc(vu.to || (ov && ov.appVersion) || '')}）` : '';
      parts.push(`<strong>${esc(appLabel)} 已更新</strong>${arrow}`);
      if (vu.autoSynced) {
        parts.push(`已自动同步 ${vu.autoSynced} 个已停止实例`);
      } else if (vu.autoSyncPending) {
        parts.push('正在自动同步已停止实例…');
      }
      if (vu.autoSyncFailed) {
        parts.push(`<span class="warn-text">${vu.autoSyncFailed} 个实例同步失败</span>`);
      }
    } else {
      parts.push(`<strong>${esc(appLabel)}</strong>`);
    }
    if (stale.length) {
      parts.push(`${stale.length} 个实例待同步`);
    }
    if (pending.length) {
      parts.push(`<span class="warn-text">${pending.length} 个窗口仍在运行旧版本，需重启加载新版本</span>`);
    }

    const resume = Array.isArray(vu && vu.resumeCandidates) ? vu.resumeCandidates : [];
    const actions = [
      stale.length
        ? `<button type="button" class="text soft-blue" data-version-act="sync">一键同步 (${stale.length})</button>`
        : '',
      pending.length
        ? `<button type="button" class="text soft-blue" data-version-act="sync-restart">同步并重启 (${pending.length})</button>`
        : '',
      resume.length
        ? `<button type="button" class="text primary" data-version-act="resume">恢复更新前窗口 (${resume.length})</button>`
        : '',
      '<button type="button" class="text ghost" data-version-act="ack">知道了</button>',
    ].filter(Boolean).join('');

    el.className = `forensics-banner${pending.length ? ' tone-watch' : ''}`;
    el.innerHTML = `
      <div class="forensics-banner-main">${parts.join('<span aria-hidden="true">·</span>')}</div>
      <div class="acts">${actions}</div>`;
    el.hidden = false;
  }

  async function loadTelemetry() {
    const seq = ++NS.telReqSeq;
    try {
      const qsParams = new URLSearchParams({
        preset: state.preset,
        mode: state.mode,
        instance: state.telInst,
        workspace: state.telWs || 'all',
      });
      if (state.telSource && state.telSource !== 'all') {
        qsParams.set('source', state.telSource);
      }
      const qsStr = qsParams.toString();
      const [res, hm] = await Promise.all([
        api('/api/telemetry?' + qsStr),
        api('/api/telemetry/heatmap?' + new URLSearchParams({ instance: state.telInst, mode: state.mode, weeks: '26' }).toString()).catch(() => null),
      ]);
      if (seq !== NS.telReqSeq) return;
      state.telemetry = res;
      if (hm && hm.ok) state.heatmap = hm;
      if (res.pricing) state.usdToCny = res.pricing.usdToCny || state.usdToCny;
      renderTelemetry();
      syncSegThumb($('telemetry-presets'), true);
    } catch (e) {
      if (seq === NS.telReqSeq) showStatus('加载账单失败：' + humanizeError(e), 'err');
    }
  }

  function renderTelemetryHealthStrip(sum) {
    const el = $('tel-health-strip');
    if (!el) return;
    if (!sum || !sum.calls) {
      el.hidden = true;
      return;
    }
    const busts = Number(sum.cacheBustCount || 0);
    const compacted = Number(sum.compactedTurns || 0);
    const wasted = Number(sum.estimatedWastedUsd || 0);
    const cacheRate = Number(sum.cacheHitRate || 0);
    let tone = 'tone-healthy';
    let lead = `缓存健康 · 命中率 ${cacheRate.toFixed(1)}%`;
    if (busts >= 3 || wasted >= 0.5) {
      tone = 'tone-critical';
      lead = `检测到 ${busts} 次缓存断崖 · 估算多花 ${fmtMoney(wasted)}`;
    } else if (busts > 0 || (sum.calls >= 8 && cacheRate < 55)) {
      tone = 'tone-watch';
      lead = busts > 0
        ? `检测到 ${busts} 次缓存断崖${wasted >= 0.01 ? ` · 估算多花 ${fmtMoney(wasted)}` : ''}`
        : `当前缓存命中率偏低（${cacheRate.toFixed(1)}%）`;
    }
    const meta = [
      compacted > 0 ? `上下文压缩 ${compacted} 次` : '',
      sum.savedByCacheUsd > 0 ? `缓存累计省下 ${fmtMoney(sum.savedByCacheUsd)}` : '',
    ].filter(Boolean).join(' · ');
    el.className = `forensics-banner ${tone}`;
    el.innerHTML = `
      <div class="forensics-banner-main">
        <strong>${esc(lead)}</strong>
        ${meta ? `<span>${esc(meta)}</span>` : ''}
      </div>
    `;
    el.hidden = false;
  }

  function renderTelemetry() {
    const data = state.telemetry;
    if (!data || !data.report) return;
    const rep = data.report;
    const sum = rep.summary || {};
    syncWorkspaceSelectOptions(rep.byWorkspace || []);

    const srcFilter = $('tel-source-filter');
    if (srcFilter) {
      const avail = Array.isArray(data.availableSources)
        ? data.availableSources
        : (Array.isArray(rep.availableSources) ? rep.availableSources : []);
      const showSrc = avail.includes('gemini-cli');
      srcFilter.hidden = !showSrc;
      if (!showSrc && state.telSource !== 'all') {
        state.telSource = 'all';
      }
      if (showSrc) {
        srcFilter.querySelectorAll('.opt').forEach((t) => t.classList.toggle('on', t.dataset.source === state.telSource));
        syncSegThumb(srcFilter, true);
      }
    }

    const pLabel = localizePresetLabel(rep.presetLabel, state.preset);
    const gLabel = localizeGranularity(rep.granularity);
    state.defaultChartMeta = [pLabel, gLabel].filter(Boolean).join(' · ');
    const chartTipEl = $('chart-tooltip');
    if (chartTipEl) {
      chartTipEl.textContent = state.defaultChartMeta;
      chartTipEl.dataset.tip = `扫描耗时 ${(rep.scanMs || 0).toFixed(1)}ms`;
    }

    $('tel-kpis').innerHTML = `
      <div class="kpi" data-tip="共 ${sum.calls || 0} 次调用${sum.imageCalls ? ` · ${sum.imageCalls} 次生图` : ''}">
        <div class="kpi-head"><span class="kpi-label">${esc(pLabel)}消费</span></div>
        <div class="kpi-val"><b>${fmtMoney(sum.totalUsd)}</b></div>
        <span class="kpi-sub">${(sum.calls || 0).toLocaleString()} 次调用</span>
      </div>
      <div class="kpi" data-tip="输入 ${fmtTokens(sum.inputTokens)} · 输出 ${fmtTokens(sum.outputTokens)}">
        <div class="kpi-head"><span class="kpi-label">总 Tokens</span></div>
        <div class="kpi-val"><b>${fmtTokens(sum.totalTokens)}</b></div>
        <span class="kpi-sub">入 ${fmtTokens(sum.inputTokens)} · 出 ${fmtTokens(sum.outputTokens)}</span>
      </div>
      <div class="kpi" data-tip="读取 ${fmtTokens(sum.cacheTokens)} · 已省 ${fmtMoney(sum.savedByCacheUsd)}">
        <div class="kpi-head"><span class="kpi-label">缓存命中</span></div>
        <div class="kpi-val"><b>${(sum.cacheHitRate || 0).toFixed(1)}%</b></div>
        <span class="kpi-sub">省 ${fmtMoney(sum.savedByCacheUsd)}</span>
      </div>
      <div class="kpi" data-tip="${fmtTokens(rep.burnRate15m?.tokensPerMin)}/m · ${rep.burnRate15m?.calls15m || 0} 次调用">
        <div class="kpi-head"><span class="kpi-label">15m 速率</span></div>
        <div class="kpi-val"><b>${fmtMoney(rep.burnRate15m?.usdPerHour)}/h</b></div>
        <span class="kpi-sub">${fmtTokens(rep.burnRate15m?.tokensPerMin)}/m</span>
      </div>
    `;

    renderTelemetryHealthStrip(sum);

    const insightsHost = $('tel-insights-host');
    if (insightsHost) {
      const insights = Array.isArray(rep.insights) ? rep.insights : [];
      insightsHost.innerHTML = insights.length
        ? `<div class="tel-insights-list">${insights.slice(0, 3).map((ins) => {
            const sev = String(ins.severity || 'info').toLowerCase();
            const savedBadge = Number(ins.savedUsd || 0) >= 0.01
              ? `<span class="badge ${sev === 'critical' || sev === 'error' ? 'err' : 'warn'}">${fmtMoney(ins.savedUsd)}</span>`
              : '';
            return `
              <div class="tel-insight-item ${esc(sev)}">
                <div class="tel-insight-main">
                  <strong>${esc(ins.title || '')}</strong>
                  ${ins.detail ? `<span class="tel-insight-detail">${esc(ins.detail)}</span>` : ''}
                </div>
                ${savedBadge}
              </div>`;
          }).join('')}</div>`
        : '';
    }

    renderTrendSVG(rep.trend || []);
    renderHeatmapCard(state.heatmap);

    const wsList = rep.byWorkspace || [];
    const wsSec = $('tel-projects-section');
    const wsActs = $('tel-ws-head-acts');
    if (wsSec) {
      if (wsList.length > 0) {
        wsSec.hidden = false;
        if (wsActs) {
          wsActs.innerHTML = state.telWs !== 'all'
            ? `<button type="button" class="text ghost" data-ws-clear="1">查看全部项目</button>`
            : '';
        }
        const maxWsUsd = Math.max(0.0001, ...wsList.map((w) => w.totalUsd || 0));
        $('tel-ws-list').innerHTML = wsList.map((w) => {
          const val = w.workspace || '__unassigned__';
          const isActive = state.telWs === val;
          const sharePct = Math.max(2, Math.round(((w.totalUsd || 0) / maxWsUsd) * 100));
          const dispName = val === '__unassigned__' ? '未关联工作区' : (w.name || w.workspace);
          const eff = Number(w.efficiencyScore || 0);
          const effBadge = eff > 0
            ? `<span class="ws-eff-badge ${eff >= 80 ? 'good' : eff >= 55 ? 'warn' : 'bad'}" data-tip="缓存与上下文效率评分 (${eff}/100)">${eff}分</span>`
            : '';
          const boundTag = w.boundInstance
            ? `<span class="ws-bound-tag" data-no-i18n data-tip="已绑定实例 ${esc(w.boundInstance)}">@${esc(w.boundInstance)}</span>`
            : '';
          const subParts = [
            `${w.sessions || 0} 会话`,
            w.subagentCalls ? `含子代理 ${w.subagentCalls} 次` : '',
            `缓存 ${(w.cacheRate || 0).toFixed(0)}%`,
            Number(w.wastedUsd || 0) >= 0.01 ? `断崖多花 ${fmtMoney(w.wastedUsd)}` : '',
            w.topModel || '',
          ].filter(Boolean).join(' · ');
          const wTip = [
            w.workspace || '未关联工作区',
            `${w.calls || 0} 次调用`,
            `已省 ${fmtMoney(w.savedUsd)}`,
            w.cacheBusts ? `断崖 ${w.cacheBusts} 次` : '',
          ].filter(Boolean).join(' · ');
          return `
            <div class="row stat clickable${isActive ? ' is-active' : ''}" data-ws-filter="${esc(val)}" data-tip-title="${esc(dispName)}" data-tip="${esc(wTip)}">
              <div class="who">
                <div class="ws-name-row">
                  <div class="name" data-no-i18n>${esc(dispName)}</div>
                  ${effBadge}
                  ${boundTag}
                </div>
                <div class="ws-meta">${esc(subParts)}</div>
              </div>
              <div class="share"><i style="width:${sharePct}%"></i></div>
              <div class="num"><b>${fmtTokens(w.totalTokens)}</b></div>
              <div class="cost">${fmtMoney(w.totalUsd)}</div>
              <div class="ws-actions">
                <button type="button" class="text ghost" data-ws-sessions="${esc(val)}">会话</button>
              </div>
            </div>`;
        }).join('');
      } else {
        wsSec.hidden = true;
      }
    }

    const models = rep.byModel || [];
    const maxModelUsd = Math.max(0.0001, ...models.map((m) => m.totalUsd || 0));
    $('tel-models-list').innerHTML = models.length ? models.map((m) => {
      const sharePct = Math.max(2, Math.round(((m.totalUsd || 0) / maxModelUsd) * 100));
      const mTip = `${m.calls || 0} 次 · 缓存 ${fmtTokens(m.cacheTokens)} · 入 ${fmtTokens(m.inputTokens)} / 出 ${fmtTokens(m.outputTokens)}`;
      return `
        <div class="row stat" data-tip-title="${esc(m.modelName)}" data-tip="${esc(mTip)}">
          <div class="who">
            <div class="name">${esc(m.modelName)}</div>
          </div>
          <div class="share"><i style="width:${sharePct}%"></i></div>
          <div class="num"><b>${fmtTokens(m.totalTokens)}</b></div>
          <div class="cost">${fmtMoney(m.totalUsd)}</div>
        </div>`;
    }).join('') : renderEmptyState('暂无模型统计');

    const accts = (rep.byAccount && rep.byAccount.length) ? rep.byAccount : (rep.byInstance || []);
    const instSec = $('tel-inst-section');
    const singleAcct = (state.overview?.accounts?.length || accts.length) <= 1 && (state.overview?.instances?.length || 0) <= 1;
    if (instSec) instSec.hidden = singleAcct && accts.length <= 1;
    const maxAcctUsd = Math.max(0.0001, ...accts.map((a) => a.totalUsd || 0));
    $('tel-inst-list').innerHTML = accts.length ? accts.map((a) => {
      const sharePct = Math.max(2, Math.round(((a.totalUsd || 0) / maxAcctUsd) * 100));
      const label = a.account || a.instanceId || '--';
      const slots = (a.instanceIds && a.instanceIds.length > 1) ? ` · ${a.instanceIds.join(' + ')}` : '';
      const aTip = `${a.calls || 0} 次 · 命中 ${(a.cacheRate || 0).toFixed(1)}%${slots}`;
      return `
        <div class="row stat" data-tip-title="${esc(label)}" data-tip="${esc(aTip)}">
          <div class="who">
            <div class="name">${esc(label)}</div>
          </div>
          <div class="share"><i style="width:${sharePct}%"></i></div>
          <div class="num"><b>${fmtTokens(a.totalTokens)}</b></div>
          <div class="cost">${fmtMoney(a.totalUsd)}</div>
        </div>`;
    }).join('') : renderEmptyState('暂无账号统计');

    const calls = rep.recentCalls || [];
    $('tel-calls-body').innerHTML = calls.length ? calls.map((rc, idx) => `
      <tr class="clickable" data-call-idx="${idx}">
        <td class="mono">${esc(rc.timeStr)}</td>
        <td class="clip" data-no-i18n data-tip="${esc(rc.account || rc.instanceId)}">${esc(rc.account || rc.instanceId)}</td>
        <td class="clip" data-no-i18n data-tip="${esc([rc.title || rc.cascadeId || '未命名', rc.workspace || ''].filter(Boolean).join(' · '))}">${esc(rc.title || rc.cascadeId || '未命名')}</td>
        <td class="clip">${esc(rc.modelName)}</td>
        <td class="num">${fmtTokens(rc.inputTokens)}</td>
        <td class="num">${fmtTokens(rc.cacheTokens)}</td>
        <td class="num">${fmtTokens(rc.outputTokens)}</td>
        <td class="num mono">${rc.tps > 0 ? `${rc.tps.toFixed(1)}` : '--'}${rc.ttftMs > 0 ? ` · ${fmtMsShort(rc.ttftMs)}` : ''}</td>
        <td class="num td-cost">${fmtMoney(rc.usd)}</td>
      </tr>
    `).join('') : '<tr><td colspan="9" class="td-empty">暂无调用记录</td></tr>';
    syncActiveTipAfterRender();
  }


  // ---- 视图 3：会话与上下文 ----
  // ---- 页面可见性感知、单飞合并与 SSE 节流刷新（防止隐藏桌面窗口/标签空转耗电） ----
  let overviewInFlight = null;
  let sessionsInFlight = null;
  let dockInFlight = null;
  let fleetInFlight = null;
  let updaterInFlight = null;
  let updaterCheckedAt = 0;
  let updaterBusy = false;
  let dockGuardianInFlight = null;
  let dockConversationsInFlight = null;
  let dockSkillsInFlight = null;
  let colabInFlight = null;
  let perksInFlight = null;
  let lastOverviewFetchAt = 0;
  let lastSessionsFetchAt = 0;
  let pendingOverviewRefresh = false;
  let pendingSessionsRefresh = false;
  let sseRefreshTimer = null;
  let sseQueuedKind = '';
  const delayedOverviewTimers = new Set();
  const MIN_SSE_REFRESH_MS = 1200;
  const VISIBLE_STALE_MS = 15000;

  function clearDelayedOverviewTimers() {
    for (const id of delayedOverviewTimers) clearTimeout(id);
    delayedOverviewTimers.clear();
  }

  function scheduleDeferredOverview(delayMs) {
    const id = setTimeout(() => {
      delayedOverviewTimers.delete(id);
      if (!isPageHidden()) loadOverview(true);
      else pendingOverviewRefresh = true;
    }, delayMs);
    delayedOverviewTimers.add(id);
  }

  function isPageHidden() {
    return Boolean(document.hidden);
  }

  async function loadSessions(reset = true) {
    if (sessionsInFlight) return sessionsInFlight;
    const run = (async () => {
      try {
        const q = $('session-search-input').value.trim();
        const offset = reset ? 0 : (state.sessionPage?.offset || 0);
        const data = await api('/api/sessions?' + new URLSearchParams({
          q,
          instance: state.searchInst,
          workspace: state.searchWs || 'all',
          limit: '30',
          offset: String(offset),
        }).toString());
        lastSessionsFetchAt = Date.now();
        pendingSessionsRefresh = false;
        const incoming = data.hits || [];
        if (reset || !state.sessions) {
          state.sessions = data;
          state.sessionSelected.clear();
        } else {
          state.sessions = {
            ...data,
            hits: [...(state.sessions.hits || []), ...incoming],
          };
        }
        state.sessionPage = {
          offset: offset + incoming.length,
          hasMore: Boolean(data.hasMore),
        };
        const wsFromHits = incoming
          .filter((h) => h.workspace)
          .map((h) => ({ workspace: h.workspace, name: h.workspace.split(/[\\/]/).pop() || h.workspace }));
        if (wsFromHits.length > 0) syncWorkspaceSelectOptions(wsFromHits);
        renderSessions();
      } catch (e) {
        showStatus('加载会话失败：' + humanizeError(e), 'err');
      } finally {
        sessionsInFlight = null;
      }
    })();
    sessionsInFlight = run;
    return run;
  }

  function renderSessions() {
    const data = state.sessions;
    if (!data) return;

    const live = (data.live || []).slice().sort((a, b) => {
      const rank = (st) => (st === 'waiting_approval' ? 0 : st === 'running' ? 1 : st === 'error' ? 2 : 3);
      return rank(a.state) - rank(b.state);
    });
    const renderLiveRow = (s) => {
      const wait = s.state === 'waiting_approval';
      const cls = wait ? 'warn' : s.state === 'running' ? 'ok' : s.state === 'error' ? 'err' : '';
      const label = wait ? '待确认' : s.state === 'running' ? '运行' : s.state === 'error' ? '异常' : '空闲';
      const modelLabel = (!s.model || s.model.toLowerCase() === 'unknown') ? '默认模型' : s.model;
      const liveTip = [s.workspace || '', modelLabel, fmtDurationZh(s.durationSec), s.lastTool || ''].filter(Boolean).join(' · ');
      return `
        <div class="row" data-tip="${esc(liveTip)}">
          <span class="ci-dot ${cls}"></span>
          <div class="who">
            <div class="name" data-no-i18n>${esc(s.title || s.conversationId || '活跃会话')}</div>
          </div>
          <span class="badge pill ${cls}">${label}</span>
          <button type="button" class="text ghost" data-act="focus" data-id="${esc(s.instanceId)}">聚焦</button>
        </div>`;
    };
    const liveLimit = 6;
    $('live-sessions-list').innerHTML = live.length
      ? live.slice(0, liveLimit).map(renderLiveRow).join('')
        + (live.length > liveLimit
          ? `<details class="more-fold"><summary>展开其余 ${live.length - liveLimit} 条</summary>${live.slice(liveLimit).map(renderLiveRow).join('')}</details>`
          : '')
      : renderEmptyState('暂无进行中会话');

    const ctxs = data.contexts || [];
    $('context-cards').innerHTML = ctxs.length ? ctxs.map((entry, idx) => {
      const c = entry.context || {};
      const pct = Math.max(0, Math.min(100, c.usagePct || 0));
      const cls = pct >= 80 ? 'danger' : pct >= 60 ? 'warn' : 'ctx';
      const owner = entry.account || entry.instanceId;
      const topGroups = (c.tokenBreakdown || []).slice(0, 4).map((g) => `${localizeContextGroup(g.name)} ${fmtTokens(g.numTokens)}`).join(' · ');
      const ctxTip = [c.model || '默认模型', topGroups].filter(Boolean).join(' · ');
      return `
        <div class="subscription-card is-online clickable" data-ctx-idx="${idx}" data-tip="${esc(ctxTip)}">
          <div class="subscription-head">
            <b>${esc(owner)}</b>
            <span class="inst-name">${esc(c.title || c.cascadeId || '当前会话')}</span>
            <div class="subscription-head-right">
              <span class="badge pill ${pct >= 80 ? 'err' : pct >= 60 ? 'warn' : 'accent'}">${pct.toFixed(1)}%</span>
            </div>
          </div>
          <div class="quota-track"><i class="${cls}" style="width:${pct}%"></i></div>
          <div class="ctx-foot-meta">
            <span class="mono">${fmtTokens(c.estimatedTokensUsed)} / ${fmtTokens(c.maxContextTokens)}</span>
            ${pct >= 80 ? '<span class="badge warn">建议压缩</span>' : `<span>${esc(c.model || '默认模型')}</span>`}
          </div>
        </div>`;
    }).join('') : `<div class="list grid-span-full">${renderEmptyState('暂无活跃上下文')}</div>`;

    const hits = data.hits || [];
    const hasQuery = $('session-search-input').value.trim().length > 0;
    const selected = state.sessionSelected || new Set();
    $('session-hits').innerHTML = hits.length ? hits.map((h, idx) => {
      const hitTip = `${h.workspace || '无工作区'} · ${h.stepCount || 0} 步${h.modifiedAt ? ` · ${h.modifiedAt}` : ''}`;
      const key = sessionHitKey(h);
      return `
        <div class="row clickable" data-hit-idx="${idx}" data-tip="${esc(hitTip)}">
          <input type="checkbox" class="session-hit-check" data-hit-check="${idx}" aria-label="选择会话" ${selected.has(key) ? 'checked' : ''}>
          <div class="who">
            <div class="name" data-no-i18n>${esc(h.title || h.cascadeId || '未命名')}</div>
            ${hasQuery && h.snippet ? `<div class="sub hit-snippet" data-no-i18n>${esc(h.snippet)}</div>` : ''}
          </div>
          <span class="badge">${esc(h.account || h.instanceId)}</span>
          <button type="button" class="text ghost" data-hit-handoff="${idx}">交接</button>
        </div>`;
    }).join('') : renderEmptyState(hasQuery ? '未找到匹配会话' : '暂无历史会话');

    const bar = $('session-batch-bar');
    if (bar) {
      bar.hidden = hits.length === 0;
      const countEl = $('session-selected-count');
      if (countEl) countEl.textContent = `已选 ${selected.size} 条`;
      const loadState = $('session-load-state');
      if (loadState) loadState.textContent = `已加载 ${hits.length} 条`;
      const loadMore = $('session-load-more');
      if (loadMore) loadMore.hidden = !state.sessionPage?.hasMore;
      const selectAll = $('session-select-all');
      if (selectAll) {
        const pageKeys = hits.map(sessionHitKey);
        const chosen = pageKeys.filter((k) => selected.has(k)).length;
        selectAll.checked = pageKeys.length > 0 && chosen === pageKeys.length;
        selectAll.indeterminate = chosen > 0 && chosen < pageKeys.length;
      }
    }
    syncActiveTipAfterRender();
  }

  function sessionHitKey(hit) {
    return `${hit?.instanceId || 'all'}|${hit?.cascadeId || ''}`;
  }

  // ---- 视图 4：体检与窗口注入 ----
  async function loadDoctor(notify = false) {
    try {
      state.doctor = await api('/api/doctor');
      renderDoctor();
      if (notify) showStatus('环境体检已完成', 'ok');
    } catch (e) {
      showStatus('执行体检失败：' + humanizeError(e), 'err');
    }
  }

  function renderDoctor() {
    const rep = state.doctor;
    if (!rep) return;
    const verParts = [`版本 ${rep.mainVersion || '--'}`];
    if (rep.ideVersion) verParts.push(`内核 ${rep.ideVersion}`);
    const warnErr = (rep.warnCount || 0) + (rep.errorCount || 0);
    const total = (rep.okCount || 0) + warnErr;
    const docVerEl = $('doctor-versions-sub');
    if (docVerEl) {
      docVerEl.textContent = `${rep.mainVersion || '--'} · ${rep.okCount || 0}/${total}`;
      docVerEl.dataset.tip = verParts.join(' · ');
    }

    const docGrid = $('doctor-grid');
    const openDocs = new Set(
      Array.from(docGrid.querySelectorAll('details.doc-item[open][data-doc-key]'))
        .map((d) => d.dataset.docKey),
    );
    const statusTextMap = { ok: '正常', warn: '警告', error: '异常' };
    docGrid.innerHTML = (rep.checks || []).length ? (rep.checks || []).map((c) => {
      const cls = c.status === 'ok' ? 'ok' : c.status === 'error' ? 'err' : 'warn';
      const label = statusTextMap[c.status] || '提示';
      const detailText = [c.summary, c.detail].filter(Boolean).join(' · ');
      const docKey = String(c.id || c.title || '');
      return `
        <details class="doc-item" data-doc-key="${esc(docKey)}"${openDocs.has(docKey) ? ' open' : ''}>
          <summary class="row">
            <span class="ci-dot ${cls}"></span>
            <div class="who"><div class="name" data-no-i18n>${esc(c.title)}</div></div>
            <span class="badge pill ${cls}">${label}</span>
          </summary>
          ${detailText ? `<div class="doc-detail" data-no-i18n>${esc(detailText)}</div>` : ''}
        </details>`;
    }).join('') : renderEmptyState('暂无体检项');

    const targets = state.overview?.cdpTargets || [];
    const missingCDP = (state.overview?.instances || []).filter((inst) => inst.running && !inst.cdpPort);
    const targetRows = targets.map((t, idx) => `
      <tr class="clickable" data-cdp-idx="${idx}">
        <td class="mono">${esc(t.instanceId)}</td>
        <td class="mono">${t.port}</td>
        <td class="clip" data-tip="${esc(t.title)}">${esc(t.title || '客户端窗口')}</td>
        <td>${t.hudActive ? '<span class="badge pill ok">已就绪</span>' : '<span class="badge pill">未挂载</span>'}</td>
        <td class="num">
          <button type="button" class="text cdp-act-btn ${t.lastError ? 'danger' : 'ghost'}" data-cdp-idx="${idx}">
            ${t.lastError ? '异常' : '详情'}
          </button>
        </td>
      </tr>
    `);
    const missingRows = missingCDP.map((inst) => {
      const hint = inst.readOnlyLifecycle
        ? '退出客户端 (⌘Q) 后通过 agymate launch 或 Antigravity (AgyMate).app 启动即可开启 CDP'
        : '停止并重新启动该隔离实例即可自动附加 --remote-debugging-port=0';
      return `
      <tr>
        <td class="mono">${esc(inst.id)}</td>
        <td class="mono muted-text">—</td>
        <td class="clip" data-tip="${esc(hint)}">${esc(inst.label || inst.id)}</td>
        <td><span class="badge pill warn" data-tip="${esc(hint)}">未开 CDP</span></td>
        <td class="num"><span class="badge" data-tip="${esc(hint)}">需重启</span></td>
      </tr>
    `;
    });
    const allCdpRows = targetRows.concat(missingRows);
    $('cdp-table-body').innerHTML = allCdpRows.length
      ? allCdpRows.join('')
      : '<tr><td colspan="5" class="td-empty">暂无 CDP 注入窗口</td></tr>';
    syncActiveTipAfterRender();
  }

  // ---- 视图 5：本地缓存管理 ----
  async function loadCache() {
    try {
      const keep = Number($('cache-keep-input').value || 20);
      state.cache = await api(`/api/cache?keep=${keep}`);
      renderCache();
    } catch (e) {
      showStatus('扫描缓存失败：' + humanizeError(e), 'err');
    }
  }

  function getFilteredCacheItems(allItems) {
    return (allItems || []).filter((it) => {
      if (state.cacheInst === 'all') return true;
      if (state.cacheInst.startsWith('acct:')) {
        const target = state.cacheInst.slice(5).toLowerCase();
        return (it.account || '').toLowerCase() === target;
      }
      return it.instanceId === state.cacheInst;
    });
  }

  function renderCache() {
    const sum = state.cache;
    const tbody = $('cache-body');
    const table = tbody?.closest('table');
    const wrap = tbody?.closest('.qt-wrap');
    const setCacheEmpty = (emptyHtml) => {
      if (table) table.hidden = Boolean(emptyHtml);
      if (!wrap) return;
      let emptyHost = wrap.querySelector('.cache-empty-host');
      if (emptyHtml) {
        if (!emptyHost) {
          emptyHost = document.createElement('div');
          emptyHost.className = 'cache-empty-host';
          wrap.appendChild(emptyHost);
        }
        emptyHost.innerHTML = emptyHtml;
        emptyHost.hidden = false;
      } else if (emptyHost) {
        emptyHost.hidden = true;
        emptyHost.innerHTML = '';
      }
    };

    if (!sum) {
      if ($('cache-kpis')) {
        $('cache-kpis').innerHTML = `
          <div class="kpi"><div class="kpi-head"><span class="kpi-label">总占用</span></div><div class="kpi-val"><b>--</b></div></div>
          <div class="kpi"><div class="kpi-head"><span class="kpi-label">可释放</span></div><div class="kpi-val"><b class="accent-text">--</b></div></div>
          <div class="kpi"><div class="kpi-head"><span class="kpi-label">保留条数</span></div><div class="kpi-val"><b>${Number($('cache-keep-input')?.value || 20)}</b></div></div>
          <div class="kpi"><div class="kpi-head"><span class="kpi-label">已扫描</span></div><div class="kpi-val"><b>0</b></div></div>
        `;
      }
      if (tbody) tbody.innerHTML = '';
      setCacheEmpty(renderEmptyState('暂无可清理缓存记录', '点击右上角「扫描」可检测各账号推理缓存与旧会话体积'));
      syncActiveTipAfterRender();
      return;
    }
    if ($('cache-kpis')) {
      $('cache-kpis').innerHTML = `
        <div class="kpi"><div class="kpi-head"><span class="kpi-label">总占用</span></div><div class="kpi-val"><b>${fmtBytes(sum.totalBytes)}</b></div></div>
        <div class="kpi"><div class="kpi-head"><span class="kpi-label">可释放</span></div><div class="kpi-val"><b class="accent-text">${fmtBytes(sum.reclaimableBytes)}</b></div></div>
        <div class="kpi"><div class="kpi-head"><span class="kpi-label">保留条数</span></div><div class="kpi-val"><b>${sum.keepCount}</b></div></div>
        <div class="kpi"><div class="kpi-head"><span class="kpi-label">已扫描</span></div><div class="kpi-val"><b>${(sum.items || []).length}</b></div></div>
      `;
    }

    const items = getFilteredCacheItems(sum.items).slice(0, 120);
    if (!items.length) {
      if (tbody) tbody.innerHTML = '';
      setCacheEmpty(renderEmptyState('暂无可清理缓存记录', '点击右上角「扫描」可检测各账号推理缓存与旧会话体积'));
    } else {
      setCacheEmpty('');
      if (tbody) {
        tbody.innerHTML = items.map((it) => `
          <tr>
            <td class="clip" data-no-i18n data-tip="${esc(it.instanceId)}">${esc(it.account || it.instanceId)}</td>
            <td class="clip" data-no-i18n data-tip="${esc(it.uuid)}">${esc(it.title || it.uuid)}</td>
            <td class="num">${fmtBytes(it.brainBytes)}</td>
            <td class="num">${fmtBytes(it.convBytes)}</td>
            <td class="num"><b>${fmtBytes(it.totalBytes)}</b></td>
            <td>${it.protected ? '<span class="badge pill ok">保留</span>' : '<span class="badge pill warn">可清理</span>'}</td>
          </tr>
        `).join('');
      }
    }
    syncActiveTipAfterRender();
  }

  // ---- 视图 6：系统设置 ----
  async function loadConfig(notifyLoaded = false) {
    try {
      const cfg = await api('/api/config?masked=1');
      state.config = cfg;
      state.cfgLang = cfg.language || window.AgyI18n?.getPref?.() || 'zh';
      if (window.AgyI18n && cfg.language && cfg.language !== 'auto') {
        window.AgyI18n.setPreference(cfg.language, { persist: false });
      }
      setSwitch('cfg-cdp-enabled', !!cfg.cdp?.enabled);
      setSwitch('cfg-cdp-hud', !!cfg.cdp?.windowHud);
      state.cdpPos = cfg.cdp?.hudPosition || 'top-right';
      $('cfg-cdp-insts').value = (cfg.cdp?.hudInstances || []).join(',');

      setSwitch('cfg-tg-enabled', !!cfg.telegram?.enabled);
      $('cfg-tg-token').value = cfg.telegram?.botToken || '';
      $('cfg-tg-chatid').value = cfg.telegram?.chatId || '';
      $('cfg-tg-mindur').value = cfg.telegram?.notifyMinDurationSec ?? 60;
      $('cfg-tg-stuck').value = cfg.telegram?.notifyOnStuckSec ?? 45;
      setSwitch('cfg-tg-stop', !!cfg.telegram?.notifyOnStop);
      setSwitch('cfg-tg-err', !!cfg.telegram?.notifyOnError);
      setSwitch('cfg-tg-lowq', !!cfg.telegram?.notifyLowQuota);
      setSwitch('cfg-tg-refill', cfg.telegram?.notifyQuotaRefill !== false);

      setSwitch('cfg-wh-enabled', !!cfg.webhook?.enabled);
      if ($('cfg-wh-url')) $('cfg-wh-url').value = cfg.webhook?.url || '';
      state.cfgWhFormat = cfg.webhook?.format || 'auto';
      if ($('cfg-wh-secret')) $('cfg-wh-secret').value = cfg.webhook?.secret || '';

      state.cfgPriceMode = cfg.pricing?.mode || 'std';
      state.cfgPriceCur = cfg.pricing?.currency || 'USD';
      $('cfg-price-rate').value = cfg.pricing?.usdToCny ?? 7.20;
      $('cfg-price-sub').value = cfg.pricing?.ultraMonthlyUsd ?? 0;
      $('cfg-warn-quota').value = cfg.quotaWarnPct ?? 20;
      $('cfg-warn-ctx').value = cfg.contextWarnPct ?? 80;

      setSwitch('cfg-colab-enabled', !!cfg.colab?.enabled);
      $('cfg-colab-poll').value = cfg.colab?.pollIntervalSec ?? 60;
      $('cfg-colab-allowance').value = cfg.colab?.monthlyAllowance ?? 2000;
      $('cfg-colab-warnmin').value = cfg.colab?.warnActiveMinutes ?? 30;
      $('cfg-colab-lowccu').value = cfg.colab?.lowBalanceCcu ?? 200;
      $('cfg-colab-cli').value = cfg.colab?.cliPath || '';

      setSwitch('cfg-dock-enabled', !!cfg.dock?.enabled);
      if ($('cfg-dock-statedir')) $('cfg-dock-statedir').value = cfg.dock?.stateDir || '';
      if ($('cfg-dock-maxidle')) $('cfg-dock-maxidle').value = cfg.dock?.maxIdlePerMount ?? 3;
      if ($('cfg-dock-timeout')) $('cfg-dock-timeout').value = cfg.dock?.defaultTimeoutMin ?? 15;
      setSwitch('cfg-dock-autorestart', cfg.dock?.autoRestart !== false);
      setSwitch('cfg-dock-ndone', cfg.dock?.notifyOnDone !== false);
      setSwitch('cfg-dock-nattn', cfg.dock?.notifyOnAttention !== false);
      setSwitch('cfg-dock-nfail', cfg.dock?.notifyOnFailure !== false);
      syncAllSelectLabels();
      if (notifyLoaded) showStatus('已重新读取当前配置', 'ok');
    } catch (e) {
      showStatus('读取配置失败：' + humanizeError(e), 'err');
    }
  }

  function syncCurrencyButtons() {
    document.querySelectorAll('#cur-seg .opt[data-currency]').forEach((b) => {
      b.classList.toggle('on', b.dataset.currency === state.currency);
    });
    syncSegThumb($('cur-seg'), false);
  }

  async function loadOverview(force = false) {
    if (!force && overviewInFlight) return overviewInFlight;
    const refreshBtn = $('btn-refresh');
    if (force && refreshBtn) refreshBtn.classList.add('spin');
    if (!updaterBusy && (force || Date.now() - updaterCheckedAt > 60000)) loadUpdaterStatus(force);
    const run = (async () => {
      try {
        const ov = await api('/api/overview' + (force ? '?refresh=1' : ''));
        lastOverviewFetchAt = Date.now();
        pendingOverviewRefresh = false;
        state.overview = ov;
        renderOverview();
        if (state.view === 'doctor') renderDoctor();
      } catch (e) {
        showStatus('刷新数据失败：' + humanizeError(e), 'err');
      } finally {
        if (refreshBtn) refreshBtn.classList.remove('spin');
        overviewInFlight = null;
      }
    })();
    overviewInFlight = run;
    return run;
  }

  // ---- AGY 更新助手卡片 (Overview & Settings) ----
  async function loadUpdaterStatus(refresh = false) {
    if (updaterInFlight) return updaterInFlight;
    const run = (async () => {
      try {
        const res = await api('/api/updater/status' + (refresh ? '?refresh=1' : ''));
        state.updater = res?.updater || null;
        updaterCheckedAt = Date.now();
        state.updaterError = '';
        renderUpdaterCards();
        if (refresh) showStatus('已完成 AGY 更新状态检测', 'ok');
      } catch (err) {
        state.updaterError = humanizeError(err);
        renderUpdaterCards();
        if (refresh) showStatus('检测 AGY 更新状态失败：' + state.updaterError, 'err');
      } finally {
        updaterInFlight = null;
      }
    })();
    updaterInFlight = run;
    return run;
  }

  function renderUpdaterCards() {
    const ovHost = $('updater-card-overview-host');
    if (ovHost) ovHost.innerHTML = buildUpdaterCardHtml('overview');
    const setHost = $('updater-card-settings-host');
    if (setHost) setHost.innerHTML = buildUpdaterCardHtml('settings');
  }

  function handleUpdaterCardClick(e) {
    const btn = e.target.closest('button[data-updater-act]');
    if (!btn) return;
    const act = btn.dataset.updaterAct;
    if (act === 'refresh') {
      loadUpdaterStatus(true);
      return;
    }
    if (act === 'copy-cmd') {
      const cmd = state.updater?.fixCommand || '';
      if (cmd) copyText(cmd, '权限修复命令');
      return;
    }
    if (updaterBusy || !['fix-permissions', 'apply'].includes(act)) return;
    const apply = act === 'apply';
    openConfirmModal({
      title: apply ? '一键安全更新 Antigravity' : '修复 Antigravity 目录权限',
      sub: apply ? `目标版本 ${state.updater?.pendingVersion || ''}` : state.updater?.appPath,
      desc: apply
        ? '请先保存工作。将校验安装包和 Google 签名，正常退出应用后更新并重新打开。退出失败时会停止更新。'
        : '请先退出 Antigravity。将验证应用副本的签名并替换原应用，保留原版备份。',
      okLabel: apply ? '立即更新' : '确认修复',
      busyLabel: apply ? '更新中…' : '修复中…',
      onConfirm: async () => {
        updaterBusy = true;
        try {
          const result = await runUpdaterAction(act);
          // Let any pre-action read finish before publishing the final status.
          await updaterInFlight;
          await loadUpdaterStatus();
          if (state.updaterError) throw new Error(state.updaterError);
          const current = state.updater;
          if (!current?.appExists || current.ownershipMismatch ||
              (apply && (!result.newVersion || current.installedVersion !== result.newVersion))) {
            throw new Error('尚未确认安装结果，请重新检测版本和属主');
          }
          showStatus(result.summary + (result.backupPath ? ' · '+result.backupPath : ''), 'ok', 6500);
        } finally {
          updaterBusy = false;
        }
      },
    });
  }

  async function runUpdaterAction(act) {
    const opts = act === 'apply'
      ? { dryRun: false, quitRunning: true, relaunch: true, allowPrivilegePrompt: true }
      : { interactive: true };
    const request = (path, options = {}) => api('/api/updater/' + path, {
      ...options, signal: AbortSignal.timeout(10000),
    });
    // Never retry a mutation after a lost response. Only poll its job ID.
    const ack = await request(act, { method: 'POST', body: JSON.stringify({ ...opts, async: true }) });
    const id = ack?.job?.id;
    if (!id) throw new Error('未收到更新任务编号，请重新检测版本并检查 Hub 版本');
    const deadline = Date.now() + 130000;
    while (Date.now() < deadline) {
      await new Promise(resolve => setTimeout(resolve, 700));
      const job = await request('job?id=' + encodeURIComponent(id));
      if (job.running) continue;
      if (!job.result?.ok || job.error) throw new Error(job.error || job.result?.summary || '更新失败');
      return job.result;
    }
    throw new Error('尚未确认安装结果，请重新检测版本和属主');
  }

  function scheduleLiveRefresh(kind = 'overview') {
    if (isPageHidden()) {
      pendingOverviewRefresh = true;
      if (kind === 'sessions' || state.view === 'sessions') {
        pendingSessionsRefresh = true;
      }
      if (sseRefreshTimer) {
        clearTimeout(sseRefreshTimer);
        sseRefreshTimer = null;
      }
      return;
    }

    // Merge queued event priority (sessions/overview > cdp)
    if (!sseQueuedKind || sseQueuedKind === 'cdp') {
      sseQueuedKind = kind || 'overview';
    } else if (kind === 'sessions') {
      sseQueuedKind = 'sessions';
    }

    if (sseRefreshTimer) return;
    const elapsed = Date.now() - lastOverviewFetchAt;
    const delay = elapsed >= MIN_SSE_REFRESH_MS ? 180 : Math.max(180, MIN_SSE_REFRESH_MS - elapsed);
    sseRefreshTimer = setTimeout(() => {
      sseRefreshTimer = null;
      const activeKind = sseQueuedKind || 'overview';
      sseQueuedKind = '';
      if (isPageHidden()) {
        pendingOverviewRefresh = true;
        if (activeKind === 'sessions' || state.view === 'sessions') {
          pendingSessionsRefresh = true;
        }
        return;
      }
      loadOverview(false);
      if (state.view === 'sessions' && activeKind !== 'cdp') {
        loadSessions();
      }
      if (state.view === 'dock' && activeKind !== 'cdp') {
        loadDock(false);
      }
      if (state.view === 'colab' && activeKind !== 'cdp') {
        loadColabWorkbench(false);
      }
      if (state.view === 'perks' && activeKind !== 'cdp') {
        loadPerks(false);
      }
    }, delay);
  }

  // ---- 视图 3.5：子代理 (Pure Go GeminiDock) ----
  function syncDockNavBadge(dockSnap) {
    const badge = $('badge-dock');
    if (!badge) return;
    if (!dockSnap) {
      badge.hidden = true;
      return;
    }
    const active = (dockSnap.runningTasks || []).length + (dockSnap.queuedTasks || []).length;
    const attn = (dockSnap.runningTasks || []).filter((t) => t.app_state === 'needs_attention').length;
    const paused = !!dockSnap.health?.paused;
    if (paused) {
      badge.textContent = '!';
      badge.className = 'opt-badge warn';
      badge.hidden = false;
    } else if (attn > 0) {
      badge.textContent = String(attn);
      badge.className = 'opt-badge warn';
      badge.hidden = false;
    } else if (active > 0) {
      badge.textContent = String(active);
      badge.className = 'opt-badge';
      badge.hidden = false;
    } else {
      badge.hidden = true;
    }
  }
  NS.syncDockNavBadge = syncDockNavBadge;

  function renderOverviewFleet() {
    // 概览页已将子代理舰队关键指标收口至单行 dock-radar-host，完整遥测与控制面保留在「子代理」视图，确保首屏聚焦账号与配额。
    const host = $('geminidock-fleet-host');
    if (!host) return;
    if (renderFp.fleetOverview !== 'compact') {
      renderFp.fleetOverview = 'compact';
      host.innerHTML = '';
    }
  }

  async function loadGeminiDockFleet(refresh = false) {
    if (!refresh && fleetInFlight) return fleetInFlight;
    const run = (async () => {
      try {
        const snap = await api('/api/geminidock/fleet' + (refresh ? '?refresh=1' : ''));
        state.fleet = snap;
        renderDockFleet();
        renderDockGuardianPane();
      } catch (err) {
        if (refresh) showStatus('加载 Dock 舰队遥测失败：' + humanizeError(err), 'err');
      } finally {
        fleetInFlight = null;
      }
    })();
    fleetInFlight = run;
    return run;
  }

  function setDockCpTab(tab) {
    const next = (tab === 'conversations' || tab === 'skills') ? tab : 'guardian';
    state.dockCpTab = next;
    document.querySelectorAll('#dock-cp-tabs .settings-tab[data-dcptab]').forEach((b) => {
      const on = b.dataset.dcptab === next;
      b.classList.toggle('on', on);
      b.setAttribute('aria-selected', on ? 'true' : 'false');
    });
    document.querySelectorAll('#dock-control-plane .dock-cp-pane[data-dcppane]').forEach((p) => {
      p.hidden = p.dataset.dcppane !== next;
    });
    if (next === 'guardian') {
      if (!state.dockGuardian) loadDockGuardian(false);
      else renderDockGuardianPane();
    } else if (next === 'conversations') {
      if (!state.dockConversations) loadDockConversations(false);
      else renderDockConversationsPane();
    } else if (next === 'skills') {
      if (!state.dockSkills) loadDockSkills(false);
      else renderDockSkillsPane();
    }
  }

  async function loadDockGuardian(refresh = false) {
    if (!refresh && dockGuardianInFlight) return dockGuardianInFlight;
    const run = (async () => {
      try {
        const res = await api('/api/geminidock/guardian' + (refresh ? '?refresh=1' : ''));
        state.dockGuardian = res?.guardian || res || null;
        state.dockGuardianErr = '';
        renderDockGuardianPane();
      } catch (err) {
        state.dockGuardianErr = humanizeError(err);
        renderDockGuardianPane();
        if (refresh) showStatus('加载 Guardian 状态失败：' + state.dockGuardianErr, 'err');
      } finally {
        dockGuardianInFlight = null;
      }
    })();
    dockGuardianInFlight = run;
    return run;
  }

  async function loadDockConversations(refresh = false) {
    if (!refresh && dockConversationsInFlight) return dockConversationsInFlight;
    const run = (async () => {
      try {
        const res = await api('/api/geminidock/conversations' + (refresh ? '?refresh=1' : ''));
        state.dockConversations = res || { total: 0, conversations: [] };
        state.dockConversationsErr = '';
        renderDockConversationsPane();
      } catch (err) {
        state.dockConversationsErr = humanizeError(err);
        renderDockConversationsPane();
        if (refresh) showStatus('加载对话台账失败：' + state.dockConversationsErr, 'err');
      } finally {
        dockConversationsInFlight = null;
      }
    })();
    dockConversationsInFlight = run;
    return run;
  }

  async function loadDockSkills(refresh = false) {
    if (!refresh && dockSkillsInFlight) return dockSkillsInFlight;
    const run = (async () => {
      try {
        const res = await api('/api/geminidock/skills' + (refresh ? '?refresh=1' : ''));
        state.dockSkills = res || { total: 0, visibleCount: 0, isolatedCount: 0, skills: [] };
        state.dockSkillsErr = '';
        renderDockSkillsPane();
      } catch (err) {
        state.dockSkillsErr = humanizeError(err);
        renderDockSkillsPane();
        if (refresh) showStatus('加载本机 Skills 清单失败：' + state.dockSkillsErr, 'err');
      } finally {
        dockSkillsInFlight = null;
      }
    })();
    dockSkillsInFlight = run;
    return run;
  }

  function loadDockControlPlane(refresh = false) {
    loadDockGuardian(refresh);
    if (state.dockCpTab === 'conversations' || refresh) loadDockConversations(refresh);
    if (state.dockCpTab === 'skills' || refresh) loadDockSkills(refresh);
  }

  function renderDockGuardianPane() {
    const host = $('dock-cp-guardian');
    if (!host) return;
    const fl = state.fleet || state.overview?.geminiDockFleet || {};
    const tc = fl.toolchain || state.dockGuardian?.toolchain || null;
    const gd = state.dockGuardian || fl.guardian || null;

    const tcInstalled = !!tc?.installed;
    const tcCmds = Array.isArray(tc?.commands)
      ? tc.commands.map((c) => ({ name: String(c), tag: '' }))
      : (tc?.commands && typeof tc.commands === 'object'
        ? Object.entries(tc.commands).map(([k, v]) => ({ name: k, tag: v === 'native' ? '原生' : String(v || '') }))
        : []);
    const tcHtml = `
      <div class="dock-cp-card">
        <div class="dock-cp-head">
          <div class="dock-cp-head-left">
            <b>工具链就绪度</b>
            ${tc ? (tcInstalled ? '<span class="badge pill ok"><i class="b-dot"></i>已就绪</span>' : '<span class="badge warn">未安装</span>') : '<span class="badge">未检测到</span>'}
            ${tc?.binDir ? `<span class="badge mono" data-no-i18n>${esc(tc.binDir)}</span>` : ''}
          </div>
          <div class="dock-cp-chips">
            ${tcCmds.length > 0 ? tcCmds.map((c) => `<span class="badge mono" data-no-i18n>${esc(c.name)}${c.tag ? ` · ${esc(c.tag)}` : ''}</span>`).join('') : '<span class="dock-cp-sub">暂无已注册 CLI 命令</span>'}
          </div>
        </div>
      </div>
    `;

    if (!gd && state.dockGuardianErr) {
      host.innerHTML = tcHtml + renderEmptyState('自动审批接口暂不可用', state.dockGuardianErr);
      return;
    }
    const installed = Boolean(gd?.launchAgentInstalled ?? gd?.installed);
    const running = !!gd?.running;
    const mode = String(gd?.mode || 'balanced').toLowerCase();
    const approved24 = Number(gd?.approvedCount ?? gd?.approvedCount24h ?? 0);
    const blocked24 = Number(gd?.blockedCount ?? gd?.blockedCount24h ?? 0);
    const approvals = Array.isArray(gd?.recentApprovals) ? gd.recentApprovals : [];
    const axObserverOn = Boolean(gd?.axObserverActive);

    const modeLabels = {
      strict: '严格',
      balanced: '均衡',
      auto: '自动',
      all: '全部放行',
      managed: '仅托管',
      pause: '暂停',
      off: '已关闭',
    };
    const modeLabel = modeLabels[mode] || mode;

    let statusBadge = '<span class="badge">未安装</span>';
    if (installed && running) statusBadge = '<span class="badge pill ok"><i class="b-dot"></i>运行中</span>';
    else if (installed) statusBadge = '<span class="badge warn">已停止</span>';

    const modes = [
      { id: 'strict', label: '严格' },
      { id: 'balanced', label: '均衡' },
      { id: 'auto', label: '自动' },
      { id: 'all', label: '全部放行' },
    ];

    const gc = state.dockGcResult;
    let gcBoxHtml = '';
    if (gc) {
      const title = gc._dryRun ? 'GC 预览结果（未删除）' : 'GC 执行完成';
      const summary = gc.summary || gc.message || `扫描 ${Number(gc.scanned ?? gc.total ?? 0)} 项 · 候选/清理 ${Number(gc.removed ?? gc.deleted ?? gc.candidates ?? 0)} 项 · 保留 ${Number(gc.kept ?? gc.retained ?? 0)} 项`;
      gcBoxHtml = `
        <div class="dock-cp-gc-box">
          <strong>${esc(title)}</strong>
          <span class="mono" data-no-i18n>${esc(summary)}</span>
        </div>
      `;
    }

    const auditHtml = approvals.length > 0
      ? `<div class="list">${approvals.map((a) => {
          const dec = String(a.decision || a.action || a.status || 'approved').toLowerCase();
          const isBlocked = dec.includes('block') || dec.includes('deny') || dec.includes('reject');
          const badge = isBlocked ? '<span class="badge err">已拦截</span>' : '<span class="badge ok">已审批</span>';
          const title = a.title || a.cardTitle || a.tool || a.command || a.summary || a.reason || '审批事件';
          const subParts = [];
          if (a.reason && a.reason !== title) subParts.push(esc(a.reason));
          if (a.convId) subParts.push(`<span data-no-i18n>${esc(a.convId)}</span>`);
          if (a.mode) subParts.push(`<span data-no-i18n>${esc(a.mode)}</span>`);
          if (a.timestamp || a.at || a.createdAt) subParts.push(`<span data-no-i18n>${esc(fmtCpTime(a.timestamp || a.at || a.createdAt))}</span>`);
          return `
            <div class="row">
              <div class="who">
                <div class="name" data-no-i18n>${esc(title)}</div>
                ${subParts.length ? `<div class="sub mono">${subParts.join(' · ')}</div>` : ''}
              </div>
              <div class="acts">${badge}</div>
            </div>
          `;
        }).join('')}</div>`
      : renderEmptyState('暂无近期自动审批审计记录');

    host.innerHTML = `
      ${tcHtml}
      <div class="dock-cp-card">
        <div class="dock-cp-head">
          <div class="dock-cp-head-left">
            <b>自动审批守护 (Guardian)</b>
            ${statusBadge}
            ${running && axObserverOn ? '<span class="badge pill ok"><i class="b-dot"></i>事件驱动已启</span>' : ''}
            ${running && gd?.pid ? `<span class="badge mono" data-no-i18n>PID ${esc(gd.pid)}</span>` : ''}
          </div>
          <div class="dock-cp-toolbar-right">
            <div class="dock-cp-mode-group" role="group" aria-label="自动审批模式">
              ${modes.map((m) => `<button type="button" class="dock-cp-mode-btn ${mode === m.id ? 'on' : ''}" data-guardian-act="mode" data-mode="${m.id}">${m.label}</button>`).join('')}
            </div>
            ${installed
              ? '<button type="button" class="text danger-outline" data-guardian-act="uninstall">卸载守护</button>'
              : '<button type="button" class="text primary" data-guardian-act="install">安装守护</button>'}
          </div>
        </div>
        <div class="fleet-metrics">
          <div class="fleet-metric">
            <span class="fleet-metric-label">守护状态</span>
            <span class="fleet-metric-val">${running ? '运行中' : (installed ? '已停止' : '未安装')}</span>
            <span class="fleet-metric-sub">策略：${esc(modeLabel)}</span>
          </div>
          <div class="fleet-metric">
            <span class="fleet-metric-label">自动审批</span>
            <span class="fleet-metric-val">${approved24}</span>
            <span class="fleet-metric-sub">${axObserverOn ? 'AXObserver 实时监听' : '放行安全操作'}</span>
          </div>
          <div class="fleet-metric">
            <span class="fleet-metric-label">拦截次数</span>
            <span class="fleet-metric-val">${blocked24}</span>
            <span class="fleet-metric-sub">高危卡片阻断</span>
          </div>
          <div class="fleet-metric">
            <span class="fleet-metric-label">审计记录</span>
            <span class="fleet-metric-val">${approvals.length}</span>
            <span class="fleet-metric-sub">${gd?.lastSweepAt ? `最近巡检 ${esc(fmtCpTime(gd.lastSweepAt))}` : '最近审批流水'}</span>
          </div>
        </div>
        <div class="dock-cp-toolbar">
          <div class="dock-cp-toolbar-left">
            <button type="button" class="text primary" data-guardian-act="approve-all">审批当前卡片</button>
            <button type="button" class="text" data-guardian-act="gc-preview">预览 GC</button>
            <button type="button" class="text danger-outline" data-guardian-act="gc-exec">执行 GC</button>
          </div>
          <span class="dock-cp-sub">默认策略：保留最近 15 条，清理超过 6 小时的旧归档</span>
        </div>
        ${gcBoxHtml}
      </div>
      <div class="section-block" style="margin-bottom:0">
        <div class="row-head">
          <span class="label">近期自动审批审计</span>
          <span class="badge mono" data-no-i18n>${approvals.length}</span>
        </div>
        ${auditHtml}
      </div>
    `;
  }

  function renderDockConversationsPane() {
    const host = $('dock-cp-conversations');
    if (!host) return;
    if (!state.dockConversations && state.dockConversationsErr) {
      host.innerHTML = renderEmptyState('对话台账暂不可用', state.dockConversationsErr);
      return;
    }
    const data = state.dockConversations || { total: 0, conversations: [] };
    const all = Array.isArray(data.conversations) ? data.conversations : [];
    const filter = state.dockConvFilter || 'all';
    const filtered = all.filter((c) => {
      if (filter === 'dock') return !!c.ownedByGeminiDock;
      if (filter === 'active') return isActiveConvStatus(c.status);
      return true;
    });
    const dockCount = all.filter((c) => c.ownedByGeminiDock).length;
    const activeCount = all.filter((c) => isActiveConvStatus(c.status)).length;

    const rowsHtml = filtered.length > 0
      ? `<div class="list">${filtered.map((c, idx) => {
          const key = c.convId || c.taskId || `conv-${idx}`;
          const actionId = c.taskId || c.convId || '';
          const active = isActiveConvStatus(c.status);
          const expanded = !!state.dockConvExpanded[key];
          const preview = String(c.resultPreview || '').trim();
          const subParts = [];
          if (c.dir) subParts.push(`<span data-no-i18n>${esc(c.dir)}</span>`);
          if (c.createdAt) subParts.push(`<span>创建 ${esc(fmtCpTime(c.createdAt))}</span>`);
          if (c.finishedAt) subParts.push(`<span>结束 ${esc(fmtCpTime(c.finishedAt))}</span>`);
          const previewHtml = preview
            ? (expanded
              ? `<button type="button" class="dock-conv-preview-btn" data-conv-act="toggle-preview" data-key="${esc(key)}">收起结果预览</button><div class="dock-conv-preview-full" data-no-i18n>${esc(preview)}</div>`
              : `<button type="button" class="dock-conv-preview-btn" data-conv-act="toggle-preview" data-key="${esc(key)}"><span class="dock-conv-preview-snippet" data-no-i18n>${esc(preview)}</span><span>展开</span></button>`)
            : '';
          const activeBtns = (active && actionId)
            ? `<button type="button" class="text" data-conv-act="steer" data-id="${esc(actionId)}">纠偏</button><button type="button" class="text danger-outline" data-conv-act="cancel" data-id="${esc(actionId)}">取消</button>`
            : '';
          return `
            <div class="row">
              <div class="who">
                <div class="name" data-no-i18n>
                  ${esc(fmtFleetDir(c.dir) || c.convId || '未命名会话')}
                  ${c.taskId ? `<span class="mono dock-task-id">${esc(c.taskId)}</span>` : ''}
                  ${c.convId && c.convId !== c.taskId ? `<span class="mono dock-task-id">${esc(c.convId)}</span>` : ''}
                </div>
                ${subParts.length ? `<div class="sub mono">${subParts.join(' · ')}</div>` : ''}
                ${previewHtml}
              </div>
              <div class="acts">
                ${c.ownedByGeminiDock ? '<span class="badge accent">AI 工单</span>' : '<span class="badge">普通对话</span>'}
                ${c.model ? fleetModelBadge(c.model) : ''}
                ${fleetStatusBadge(c.status)}
                ${activeBtns}
              </div>
            </div>
          `;
        }).join('')}</div>`
      : renderEmptyState('暂无符合条件的对话记录');

    host.innerHTML = `
      <div class="dock-cp-toolbar">
        <div class="dock-cp-toolbar-left">
          <div class="dock-cp-mode-group" role="group" aria-label="对话筛选">
            <button type="button" class="dock-cp-mode-btn ${filter === 'all' ? 'on' : ''}" data-conv-act="filter" data-filter="all">全部 (${data.total || all.length})</button>
            <button type="button" class="dock-cp-mode-btn ${filter === 'dock' ? 'on' : ''}" data-conv-act="filter" data-filter="dock">AI 工单 (${dockCount})</button>
            <button type="button" class="dock-cp-mode-btn ${filter === 'active' ? 'on' : ''}" data-conv-act="filter" data-filter="active">活跃中 (${activeCount})</button>
          </div>
        </div>
        <div class="dock-cp-toolbar-right">
          <button type="button" class="text ghost" data-conv-act="refresh">刷新台账</button>
        </div>
      </div>
      ${rowsHtml}
    `;
  }

  function renderDockSkillsListOnly() {
    const listHost = $('dock-skills-list');
    if (!listHost) return;
    const data = state.dockSkills || { skills: [] };
    const all = Array.isArray(data.skills) ? data.skills : [];
    const q = String(state.dockSkillsQuery || '').trim().toLowerCase();
    const filter = state.dockSkillsFilter || 'all';
    const filtered = all.filter((s) => {
      if (filter === 'visible' && !s.visibleInGeminiApp) return false;
      if (filter === 'isolated' && !s.isolatedAntiRecursion) return false;
      if (!q) return true;
      return String(s.name || '').toLowerCase().includes(q)
        || String(s.path || '').toLowerCase().includes(q)
        || String(s.targetPath || '').toLowerCase().includes(q);
    });
    if (filtered.length === 0) {
      listHost.innerHTML = renderEmptyState('未找到匹配的本机 Skill');
      return;
    }
    listHost.innerHTML = filtered.map((s) => {
      const tipParts = [];
      if (s.path) tipParts.push(`源路径: ${s.path}`);
      if (s.targetPath) tipParts.push(`目标路径: ${s.targetPath}`);
      const tipText = tipParts.join(' → ');
      return `
        <div class="row">
          <div class="who">
            <div class="name mono" data-no-i18n>${esc(s.name || 'unnamed')}</div>
            <div class="dock-skill-paths mono" data-no-i18n title="${esc(tipText)}">
              ${s.path ? `<span class="dock-skill-path-chip" data-tip="${esc(s.path)}">${esc(s.path)}</span>` : ''}
              ${s.targetPath ? `<span>→</span><span class="dock-skill-path-chip" data-tip="${esc(s.targetPath)}">${esc(s.targetPath)}</span>` : ''}
            </div>
          </div>
          <div class="acts">
            ${s.visibleInGeminiApp ? '<span class="badge ok">Gemini.app 可见</span>' : '<span class="badge">未暴露</span>'}
            ${s.inAgentsDir ? '<span class="badge mono" data-no-i18n>.agents</span>' : ''}
            ${s.isolatedAntiRecursion ? '<span class="badge warn">防递归隔离</span>' : ''}
            ${s.path ? `<button type="button" class="text ghost" data-skill-copy="${esc(s.path)}">复制路径</button>` : ''}
          </div>
        </div>
      `;
    }).join('');
  }

  function renderDockSkillsPane() {
    const host = $('dock-cp-skills');
    if (!host) return;
    if (!state.dockSkills && state.dockSkillsErr) {
      host.innerHTML = renderEmptyState('本机 Skills 清单暂不可用', state.dockSkillsErr);
      return;
    }
    const data = state.dockSkills || { total: 0, visibleCount: 0, isolatedCount: 0, skills: [] };
    const total = Number(data.total ?? (data.skills || []).length);
    const visible = Number(data.visibleCount ?? 0);
    const isolated = Number(data.isolatedCount ?? 0);
    const filter = state.dockSkillsFilter || 'all';

    host.innerHTML = `
      <div class="fleet-metrics" style="grid-template-columns:repeat(3,minmax(0,1fr))">
        <div class="fleet-metric">
          <span class="fleet-metric-label">本机 Skills 总数</span>
          <span class="fleet-metric-val">${total}</span>
          <span class="fleet-metric-sub">已扫描技能目录</span>
        </div>
        <div class="fleet-metric">
          <span class="fleet-metric-label">Gemini.app 可见</span>
          <span class="fleet-metric-val">${visible}</span>
          <span class="fleet-metric-sub">可直接调用</span>
        </div>
        <div class="fleet-metric">
          <span class="fleet-metric-label">防递归隔离</span>
          <span class="fleet-metric-val">${isolated}</span>
          <span class="fleet-metric-sub">子代理安全隔离</span>
        </div>
      </div>
      <div class="dock-cp-toolbar">
        <div class="dock-cp-toolbar-left">
          <input type="search" class="set-field dock-skills-search" id="dock-skills-search" placeholder="按名称或路径筛选 Skills…" value="${esc(state.dockSkillsQuery || '')}">
          <div class="dock-cp-mode-group" role="group" aria-label="Skills 筛选">
            <button type="button" class="dock-cp-mode-btn ${filter === 'all' ? 'on' : ''}" data-skill-filter="all">全部</button>
            <button type="button" class="dock-cp-mode-btn ${filter === 'visible' ? 'on' : ''}" data-skill-filter="visible">可见 (${visible})</button>
            <button type="button" class="dock-cp-mode-btn ${filter === 'isolated' ? 'on' : ''}" data-skill-filter="isolated">已隔离 (${isolated})</button>
          </div>
        </div>
        <div class="dock-cp-toolbar-right">
          <button type="button" class="text ghost" data-skill-act="refresh">刷新清单</button>
        </div>
      </div>
      <div class="list" id="dock-skills-list"></div>
    `;
    renderDockSkillsListOnly();
  }

  async function loadDock(refresh = false) {
    if (!refresh && dockInFlight) return dockInFlight;
    const btn = $('btn-dock-check');
    if (refresh && btn) setBtnBusy(btn, true, '检测中…');
    loadGeminiDockFleet(refresh);
    loadDockControlPlane(refresh);
    const run = (async () => {
      try {
        const snap = await api('/api/dock' + (refresh ? '?refresh=1' : ''));
        state.dock = snap;
        renderDock();
        renderDockFleet();
        if (refresh) showStatus('已完成子代理环境检测', 'ok');
      } catch (err) {
        showStatus('加载子代理状态失败：' + humanizeError(err), 'err');
      } finally {
        if (refresh && btn) setBtnBusy(btn, false);
        dockInFlight = null;
      }
    })();
    dockInFlight = run;
    return run;
  }

  function renderDock() {
    const snap = state.dock;
    if (!snap) return;
    syncDockNavBadge(snap);

    const plat = snap.platform || {};
    const pool = snap.pool || { slots: [] };
    const health = snap.health || {};
    const running = snap.runningTasks || [];
    const queued = snap.queuedTasks || [];
    const recent = snap.recentTasks || [];

    // 顶部告警/引导横幅
    const banner = $('dock-alert-banner');
    if (banner) {
      if (!plat.supported) {
        banner.hidden = false;
        banner.innerHTML = `
          <div class="dock-alert warn">
            <div class="dock-alert-text">
              <b>不支持本地 Gemini.app 驱动</b>
              <span>${esc(plat.unsupportedMsg || '需 Apple Silicon macOS 15+')}</span>
            </div>
          </div>`;
      } else if (!plat.appInstalled) {
        banner.hidden = false;
        banner.innerHTML = `
          <div class="dock-alert warn">
            <div class="dock-alert-text">
              <b>未安装 Gemini.app</b>
              <span>请先安装并登录 /Applications/Gemini.app。</span>
            </div>
          </div>`;
      } else if (health.paused) {
        banner.hidden = false;
        banner.innerHTML = `
          <div class="dock-alert err">
            <div class="dock-alert-text">
              <b>已触发停工熔断（${esc(health.pause?.reason || 'paused')}）</b>
              <span>排查权限或挂载后恢复派发。</span>
            </div>
            <div class="dock-alert-acts">
              <button type="button" class="text primary" data-dock-banner="resume">恢复派发</button>
            </div>
          </div>`;
      } else if (!plat.helperBuilt) {
        banner.hidden = false;
        banner.innerHTML = `
          <div class="dock-alert warn">
            <div class="dock-alert-text">
              <b>辅助助手未编译</b>
              <span>${plat.swiftcPath ? '点击右侧即可编译。' : '请先运行 xcode-select --install。'}</span>
            </div>
            <div class="dock-alert-acts">
              <button type="button" class="text primary" data-dock-banner="build-helper">编译助手</button>
            </div>
          </div>`;
      } else if (snap.trusted === false) {
        banner.hidden = false;
        banner.innerHTML = `
          <div class="dock-alert err">
            <div class="dock-alert-text">
              <b>缺少辅助功能权限</b>
              <span>在「系统设置 → 隐私与安全性 → 辅助功能」勾选 AgyMate 与助手。</span>
            </div>
            <div class="dock-alert-acts">
              <button type="button" class="text" data-dock-banner="recheck">重新检测</button>
            </div>
          </div>`;
      } else {
        banner.hidden = true;
        banner.innerHTML = '';
      }
    }

    // 4 KPI Cards
    const kpiHost = $('dock-kpis');
    if (kpiHost) {
      const appVal = !plat.supported ? '不支持' : !plat.appInstalled ? '未安装' : plat.appRunning ? '运行中' : '待唤醒';
      const appSub = plat.appRunning
        ? `<span>已运行 ${esc(fmtDockSec(plat.appUptimeSec))}</span>${snap.activeUserAlias ? ` · <span data-no-i18n>${esc(snap.activeUserAlias)}</span>` : ''}`
        : (snap.activeUserAlias ? `<span>账号</span> <span data-no-i18n>${esc(snap.activeUserAlias)}</span>` : '派活时纯后台拉起');
      const attnCount = running.filter((t) => t.app_state === 'needs_attention').length;
      const medSec = Number(health.convStatusMedianSec || 0);
      const medLabel = medSec > 0
        ? (medSec < 1 ? `${Math.round(medSec * 1000)}ms` : `${medSec.toFixed(1)}s`)
        : '--';
      const perfTip = [
        health.sampleCount ? `采样 ${health.sampleCount} 次` : '',
        health.lastRestartReason ? `上次自愈：${health.lastRestartReason}` : '',
      ].filter(Boolean).join(' · ');
      kpiHost.innerHTML = `
        <div class="kpi">
          <div class="kpi-head"><span class="kpi-label">Gemini.app</span></div>
          <div class="kpi-val"><b>${esc(appVal)}</b></div>
          <span class="kpi-sub">${appSub}</span>
        </div>
        <div class="kpi">
          <div class="kpi-head"><span class="kpi-label">复用槽位池</span></div>
          <div class="kpi-val"><b>${pool.idle || 0}</b><span class="u">/ ${pool.total || 0}</span></div>
          <span class="kpi-sub">运行 ${pool.busy || 0} · 保留 ${pool.reserved || 0} · 异常 ${pool.unhealthy || 0}</span>
        </div>
        <div class="kpi">
          <div class="kpi-head"><span class="kpi-label">活跃任务</span></div>
          <div class="kpi-val"><b>${running.length}</b>${queued.length ? `<span class="u">+${queued.length}</span>` : ''}</div>
          <span class="kpi-sub">${attnCount > 0 ? `等待确认 ${attnCount} 件` : `最近记录 ${recent.length} 件`}</span>
        </div>
        <div class="kpi"${perfTip ? ` data-tip="${esc(perfTip)}"` : ''}>
          <div class="kpi-head"><span class="kpi-label">AX 性能</span></div>
          <div class="kpi-val"><b>${esc(medLabel)}</b></div>
          <span class="kpi-sub">${health.slow ? '响应偏慢' : '响应正常'}${health.sampleCount ? ` · ${health.sampleCount} 次采样` : ''} · 自愈 ${health.restartCount || 0} 次</span>
        </div>
      `;
    }

    // 已连接父目录列表
    const foldersHost = $('dock-folders-list');
    if (foldersHost) {
      const folders = snap.connectedFolders || [];
      if (folders.length === 0) {
        foldersHost.innerHTML = renderEmptyState('暂无已连接父目录');
      } else {
        foldersHost.innerHTML = folders.map((f) => `
          <div class="row">
            <div class="who">
              <div class="name mono" data-no-i18n>${esc(f)}</div>
              <div class="sub"><span>当前激活账号</span> ${snap.activeUserAlias ? `<span data-no-i18n>${esc(snap.activeUserAlias)}</span>` : '<span>默认</span>'} <span>已授权</span></div>
            </div>
            <div class="acts">
              <button type="button" class="text ghost" data-dock-folder-act="prepare" data-dir="${esc(f)}">预建 2 槽</button>
              <button type="button" class="text" data-dock-folder-act="dispatch" data-dir="${esc(f)}">派活</button>
            </div>
          </div>
        `).join('');
      }
    }

    // 槽位池
    const poolMeta = $('dock-pool-meta');
    if (poolMeta) {
      poolMeta.innerHTML = `<span class="badge mono"${snap.stateDir ? ` data-tip="状态目录：${esc(snap.stateDir)}"` : ''}>空闲 ${pool.idle || 0} / 总计 ${pool.total || 0}</span>`;
    }
    const poolHost = $('dock-pool-list');
    if (poolHost) {
      const slots = pool.slots || [];
      if (slots.length === 0) {
        poolHost.innerHTML = renderEmptyState('暂无复用槽位');
      } else {
        poolHost.innerHTML = slots.map((sl) => {
          let pill = '<span class="badge pill ok"><i class="b-dot"></i>空闲</span>';
          if (sl.status === 'busy') pill = `<span class="badge pill accent"><i class="b-dot"></i>运行中 · PID ${sl.busyPid}</span>`;
          else if (sl.status === 'reserved') pill = `<span class="badge pill warn"><i class="b-dot"></i>保留 ${fmtDockSec(sl.reservedLeftSec)}</span>`;
          else if (sl.status === 'unhealthy') pill = `<span class="badge pill err"><i class="b-dot"></i>异常 (${esc(sl.lastOutcome || 'unfinished')})</span>`;

          const titleText = sl.convTitle ? `${sl.convTitle} (${sl.convId})` : sl.convId;
          return `
            <div class="row">
              <div class="who">
                <div class="name mono" data-no-i18n>${esc(titleText)}</div>
                <div class="sub"><span>挂载</span> <span data-no-i18n>${esc(sl.mountDir || '-')}</span> · <span>累计 ${sl.turns || 0} 轮</span>${sl.taskId ? ` · <span>任务</span> <span data-no-i18n>${esc(sl.taskId)}</span>` : ''}</div>
              </div>
              <div class="acts">
                ${pill}
                ${sl.status !== 'busy' ? `<button type="button" class="text ghost" data-dock-slot-act="followup" data-cid="${esc(sl.convId)}" data-dir="${esc(sl.mountDir || '')}">追问</button>` : ''}
                ${(sl.status === 'reserved' || sl.status === 'unhealthy') ? `<button type="button" class="text ghost" data-dock-slot-act="reset" data-cid="${esc(sl.convId)}">释放回池</button>` : ''}
                ${sl.status !== 'busy' ? `<button type="button" class="text ghost" data-dock-slot-act="remove" data-cid="${esc(sl.convId)}">移出池</button>` : ''}
              </div>
            </div>
          `;
        }).join('');
      }
    }

    // 任务列表（排队 + 运行中 + 最近历史）
    const tasksMeta = $('dock-tasks-meta');
    if (tasksMeta) {
      tasksMeta.innerHTML = `<span class="badge">共 ${queued.length + running.length + recent.length} 条</span>`;
    }
    const tasksHost = $('dock-tasks-list');
    if (tasksHost) {
      const combined = [
        ...queued.map((t) => ({ ...t, _group: 'queued' })),
        ...running.map((t) => ({ ...t, _group: 'running' })),
        ...recent.map((t) => ({ ...t, _group: 'recent' })),
      ];
      if (combined.length === 0) {
        tasksHost.innerHTML = renderEmptyState('暂无任务记录');
      } else {
        const nowSec = Date.now() / 1000;
        tasksHost.innerHTML = combined.map((t) => {
          const isRunning = t._group === 'running';
          const isQueued = t._group === 'queued';
          let badge = '<span class="badge">未知</span>';
          if (isQueued) badge = '<span class="badge pill">排队中</span>';
          else if (isRunning && t.app_state === 'needs_attention') badge = '<span class="badge pill warn"><i class="b-dot"></i>等待确认</span>';
          else if (isRunning) badge = '<span class="badge pill accent"><i class="b-dot"></i>运行中</span>';
          else if (t.status === 'done') badge = '<span class="badge pill ok"><i class="b-dot"></i>已完成</span>';
          else if (t.status === 'timeout') badge = '<span class="badge pill warn">超时</span>';
          else if (t.status === 'cancelled') badge = '<span class="badge">已取消</span>';
          else badge = `<span class="badge pill err">失败${t.exit_code ? ` (${t.exit_code})` : ''}</span>`;

          const durSec = t.elapsed_sec != null
            ? t.elapsed_sec
            : (isRunning || isQueued)
              ? Math.max(0, nowSec - Number(t.dispatched_at || t.started_ts || nowSec))
              : 0;
          const extras = [];
          if (t.conv_id) extras.push(`<span>会话</span> <span data-no-i18n>${esc(t.conv_id)}</span>`);
          if (t.continue_count > 0) extras.push(`<span>续跑 ${t.continue_count}</span>`);
          if (t.steered > 0) extras.push(`<span>插话 ${t.steered}</span>`);
          if (t.extended > 0) extras.push(`<span>延时 ${t.extended}</span>`);
          if (t.error) extras.push(`<span data-no-i18n>${esc(t.error)}</span>`);

          return `
            <div class="row">
              <div class="who">
                <div class="name" data-no-i18n>${esc(t.conv_title || t.task_id)} <span class="mono dock-task-id">${esc(t.task_id)}</span></div>
                <div class="sub mono">${t.dir ? `<span data-no-i18n>${esc(t.dir)}</span> · ` : ''}<span>耗时 ${esc(fmtDockSec(durSec))}</span>${extras.length ? ' · ' + extras.join(' · ') : ''}</div>
              </div>
              <div class="acts">
                ${badge}
                <button type="button" class="text ghost" data-dock-task-act="view" data-tid="${esc(t.task_id)}">查看结果</button>
                ${isRunning ? `<button type="button" class="text ghost" data-dock-task-act="steer" data-tid="${esc(t.task_id)}" data-cid="${esc(t.conv_id || '')}">插话</button>` : ''}
                ${(isRunning || isQueued) ? `<button type="button" class="text danger" data-dock-task-act="stop" data-tid="${esc(t.task_id)}" data-cid="${esc(t.conv_id || '')}">停止</button>` : ''}
                ${(!isRunning && !isQueued && t.conv_id) ? `<button type="button" class="text ghost" data-dock-task-act="followup" data-cid="${esc(t.conv_id)}" data-dir="${esc(t.dir || '')}">继续追问</button>` : ''}
              </div>
            </div>
          `;
        }).join('');
      }
    }
    syncActiveTipAfterRender();
  }

  function openDockDispatchModal(preset = {}) {
    const modal = $('dock-dispatch-modal');
    if (!modal) return;
    $('dd-error').hidden = true;
    $('dd-dir').value = preset.dir || (state.dock?.connectedFolders?.[0] || '');
    $('dd-conv-id').value = preset.convId || '';
    $('dd-conv-title').value = preset.convTitle || '';
    $('dd-timeout').value = state.config?.dock?.defaultTimeoutMin || 15;
    $('dd-brief').value = preset.briefText || '';
    const mountHint = $('dd-mount-hint');
    if (mountHint) {
      mountHint.textContent = '';
      mountHint.hidden = true;
    }
    $('dd-title').textContent = preset.convId ? `同一对话追问 (${preset.convId})` : '派发后台任务';
    setSwitch('dd-quality-gate', false);
    setSwitch('dd-allow-menu', false);
    openModal(modal, preset.dir ? $('dd-brief') : $('dd-dir'));
  }

  function openDockPrepareModal(defaultDir = '') {
    const modal = $('dock-prepare-modal');
    if (!modal) return;
    $('dp-error').hidden = true;
    $('dp-dir').value = defaultDir || (state.dock?.connectedFolders?.[0] || '');
    $('dp-count').value = 2;
    openModal(modal, $('dp-dir'));
  }

  async function openDockTaskResult(taskId) {
    try {
      const art = await api('/api/dock/tasks/' + encodeURIComponent(taskId));
      const t = art.task || {};
      const bodyHtml = `
        <div class="dtl-grid">
          <div class="dtl-row"><span class="dtl-k">任务 ID</span><span class="dtl-val mono">${esc(t.task_id || taskId)}</span></div>
          <div class="dtl-row"><span class="dtl-k">状态</span><span class="dtl-val">${esc(t.status || '-')} (${esc(t.app_state || '-')})</span></div>
          <div class="dtl-row"><span class="dtl-k">会话 ID</span><span class="dtl-val mono">${esc(t.conv_id || '-')}</span></div>
          <div class="dtl-row"><span class="dtl-k">目录</span><span class="dtl-val mono">${esc(t.dir || '-')}</span></div>
          <div class="dtl-row"><span class="dtl-k">结果状态</span><span class="dtl-val">${art.resultDone ? '已完成 (DONE)' : esc(art.resultNote || '尚未生成')}</span></div>
        </div>
        <div class="dtl-block-gap">
          <div class="dtl-section-title">result.md 输出</div>
          <pre class="dock-pre">${esc(art.resultText || '（暂无 result.md 输出）')}</pre>
        </div>
        ${art.briefText ? `
        <div class="dtl-block-gap">
          <div class="dtl-section-title">brief.md 任务书</div>
          <pre class="dock-pre">${esc(art.briefText)}</pre>
        </div>` : ''}
      `;
      const actions = [];
      if (art.resultText) {
        actions.push({ label: '复制结果', onClick: () => copyText(art.resultText, 'result.md') });
      }
      if (t.result_path) {
        actions.push({ label: '复制路径', onClick: () => copyText(t.result_path, '结果路径') });
      }
      if (t.conv_id) {
        actions.push({
          label: '继续追问',
          cls: 'primary',
          closeOnDone: true,
          onClick: () => openDockDispatchModal({ dir: t.dir, convId: t.conv_id }),
        });
      }
      openDetailModal({
        title: t.conv_title || `任务 ${taskId}`,
        sub: t.result_path || '',
        bodyHtml,
        actions,
      });
    } catch (err) {
      showStatus('读取任务结果失败：' + humanizeError(err), 'err');
    }
  }

  function openExternalLink(rawUrl) {
    const raw = String(rawUrl || '').trim();
    if (!raw) return;
    let safeUrl = '';
    try {
      const parsed = new URL(raw);
      if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return;
      safeUrl = parsed.href;
    } catch {
      return;
    }
    if (qs.get('desktop') === '1') {
      fetch('/_desktop/open-url', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ url: safeUrl }),
      }).catch(() => {
        window.open(safeUrl, '_blank', 'noopener,noreferrer');
      });
      return;
    }
    window.open(safeUrl, '_blank', 'noopener,noreferrer');
  }

  // ---- 视图 3.6：算力 (Colab 云端模型工作台，吸收 colab-playground) ----
  async function loadColabWorkbench(refresh = false) {
    if (!refresh && colabInFlight) return colabInFlight;
    const run = (async () => {
      try {
        const data = await api(`/api/colab/workbench${refresh ? '?refresh=1' : ''}`);
        state.colabWB = data;
        renderColabWorkbench();
      } catch (err) {
        showStatus('加载 Colab 云算力工作台失败：' + humanizeError(err), 'err');
      } finally {
        colabInFlight = null;
      }
    })();
    colabInFlight = run;
    return run;
  }

  function openColabStartModal() {
    const errBox = $('cs-error');
    if (errBox) errBox.hidden = true;
    openModal($('colab-start-modal'), $('cs-gpu'));
  }

  // ---- 视图 3.7：权益 (Google AI Ultra 全家桶权益宝库 + GCP/API 防反薅工作台) ----
  async function loadPerks(refresh = false) {
    if (!refresh && perksInFlight) return perksInFlight;
    const run = (async () => {
      try {
        const data = await api(`/api/perks${refresh ? '?refresh=1' : ''}`);
        state.perks = data;
        renderPerks();
      } catch (err) {
        showStatus('加载权益页失败：' + humanizeError(err), 'err');
      } finally {
        perksInFlight = null;
      }
    })();
    perksInFlight = run;
    return run;
  }

  function flushPendingOnVisible(forceCheck = false) {
    if (isPageHidden()) return;
    const now = Date.now();
    const overviewStale = pendingOverviewRefresh || (forceCheck && now - lastOverviewFetchAt > MIN_SSE_REFRESH_MS) || (now - lastOverviewFetchAt > VISIBLE_STALE_MS);
    const sessionsStale = state.view === 'sessions' && (pendingSessionsRefresh || (now - lastSessionsFetchAt > VISIBLE_STALE_MS));
    if (overviewStale) {
      pendingOverviewRefresh = false;
      loadOverview(false);
    }
    if (sessionsStale) {
      pendingSessionsRefresh = false;
      loadSessions();
    }
  }

  // ---- 详情弹窗视图组装（调用详情 / 上下文详情 / 历史会话 / 窗口注入诊断） ----
  async function triggerConversationExport(toolbarEl, mode) {
    const cid = toolbarEl?.dataset?.expCid || '';
    const inst = toolbarEl?.dataset?.expInst || 'all';
    if (!cid) return;
    const redact = Boolean(toolbarEl.querySelector('[data-exp-redact]')?.checked);
    const lang = isEnglishUI() ? 'en' : 'zh';
    const q = new URLSearchParams({
      cascadeId: cid,
      instance: inst,
      mode,
      redact: redact ? '1' : '0',
      lang,
    }).toString();

    if (mode === 'handoff') {
      try {
        const res = await api('/api/conversation/export?' + q);
        const md = res?.export?.markdown || '';
        if (!md) throw new Error('导出内容为空');
        await copyText(md, '交接简报');
      } catch (e) {
        showStatus('生成交接简报失败：' + humanizeError(e), 'err');
      }
      return;
    }

    try {
      const res = await api('/api/conversation/export?' + q);
      const exp = res?.export;
      if (!exp || !exp.markdown) throw new Error('导出内容为空');
      const blob = new Blob([exp.markdown], { type: 'text/markdown;charset=utf-8' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = exp.filename || `agymate-${mode}.md`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
      showStatus(`已导出 ${a.download}${exp.redacted ? '（已脱敏）' : ''}`, 'ok');
    } catch (e) {
      showStatus('导出 Markdown 失败：' + humanizeError(e), 'err');
    }
  }

  async function copySessionHandoff(hit) {
    if (!hit?.cascadeId) return;
    const q = new URLSearchParams({
      cascadeId: hit.cascadeId,
      instance: hit.instanceId || 'all',
      mode: 'handoff',
      redact: '1',
      lang: isEnglishUI() ? 'en' : 'zh',
    }).toString();
    try {
      const res = await api('/api/conversation/export?' + q);
      const md = res?.export?.markdown || '';
      if (!md) throw new Error('导出内容为空');
      await copyText(md, '交接简报');
    } catch (e) {
      showStatus('生成交接简报失败：' + humanizeError(e), 'err');
    }
  }

  async function exportSelectedSessions(mode) {
    const items = Array.from(state.sessionSelected || [])
      .map((key) => {
        const idx = key.indexOf('|');
        return { instanceId: key.slice(0, idx), cascadeId: key.slice(idx + 1) };
      })
      .filter((it) => it.instanceId && it.cascadeId);
    if (!items.length) {
      showStatus('请先勾选要导出的会话', 'warn');
      return;
    }
    const triggerBtn = mode === 'handoff' ? $('session-export-handoff') : $('session-export-digest');
    if (triggerBtn) setBtnBusy(triggerBtn, true, '导出中…');
    try {
      const res = await fetch('/api/sessions/export', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          ...(HUB_TOKEN ? { 'X-AgyMate-Token': HUB_TOKEN } : {}),
        },
        body: JSON.stringify({
          items,
          mode,
          redact: true,
          lang: isEnglishUI() ? 'en' : 'zh',
        }),
      });
      if (!res.ok) {
        const text = await res.text();
        throw new Error(text || `HTTP ${res.status}`);
      }
      const blob = await res.blob();
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `agymate-sessions-${new Date().toISOString().replace(/[:T]/g, '-').slice(0, 19)}.zip`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
      showStatus(`已打包导出 ${items.length} 条脱敏会话`, 'ok');
    } catch (e) {
      showStatus('批量导出失败：' + humanizeError(e), 'err');
    } finally {
      if (triggerBtn) setBtnBusy(triggerBtn, false);
    }
  }

  function showCallDetailModal(rc) {
    if (!rc) return;
    const tot = (rc.inputTokens || 0) + (rc.cacheTokens || 0) + (rc.outputTokens || 0);
    const actions = rc.cascadeId ? [{
      label: '会话法医与导出',
      cls: 'primary',
      onClick: () => showSessionHitDetailModal({
        cascadeId: rc.cascadeId,
        instanceId: rc.instanceId,
        account: rc.account,
        title: rc.title,
        workspace: rc.workspace,
        modifiedAt: rc.timeStr,
      }),
    }] : [];
    openDetailModal({
      title: '模型调用详情',
      sub: `${rc.timeStr || '--'} · ${rc.modelName || '未知模型'}`,
      tone: 'accent',
      actions,
      bodyHtml: `
        <div class="dtl-grid">
          <div class="dtl-row"><span class="dtl-k">所属账号</span><span class="dtl-val">${esc(rc.account || rc.instanceId || '--')}</span></div>
          <div class="dtl-row"><span class="dtl-k">会话标题</span><span class="dtl-val">${esc(rc.title || '未命名会话')}</span></div>
          ${rc.workspace ? `<div class="dtl-row"><span class="dtl-k">所属项目</span><span class="dtl-val mono">${esc(rc.workspace)}</span></div>` : ''}
          <div class="dtl-row"><span class="dtl-k">调用模型</span><span class="dtl-val">${esc(rc.modelName || '--')}</span></div>
          <div class="dtl-row"><span class="dtl-k">输入量</span><span class="dtl-val mono">${fmtTokens(rc.inputTokens)}（${(rc.inputTokens || 0).toLocaleString()}）</span></div>
          <div class="dtl-row"><span class="dtl-k">缓存命中</span><span class="dtl-val mono">${fmtTokens(rc.cacheTokens)}（${(rc.cacheTokens || 0).toLocaleString()}）</span></div>
          <div class="dtl-row"><span class="dtl-k">输出量</span><span class="dtl-val mono">${fmtTokens(rc.outputTokens)}（思 ${fmtTokens(rc.thinkingTokens)} / 答 ${fmtTokens(rc.responseTokens)}）</span></div>
          <div class="dtl-row"><span class="dtl-k">生成速度 · TTFT</span><span class="dtl-val mono">${rc.tps > 0 ? `${rc.tps.toFixed(1)} tok/s` : '--'} · 首字 ${fmtMsShort(rc.ttftMs)} · 流式 ${fmtMsShort(rc.streamMs)}</span></div>
          <div class="dtl-row"><span class="dtl-k">Prefill · 总吞吐</span><span class="dtl-val mono">${rc.prefillTps > 0 ? `${fmtTokens(rc.prefillTps)}/s` : '--'} · 总计 ${fmtTokens(tot)}</span></div>
          <div class="dtl-row"><span class="dtl-k">等效费用</span><span class="dtl-val mono" style="color:var(--green)">${fmtMoney(rc.usd)}</span></div>
        </div>
        ${rc.cascadeId ? `
          <div class="dtl-codebox">
            <div class="dtl-codebox-head">
              <span>会话标识</span>
              <button type="button" class="text" data-copy-text="${esc(rc.cascadeId)}" data-copy-label="会话标识">复制</button>
            </div>
            <code>${esc(rc.cascadeId)}</code>
          </div>` : ''}
      `,
    });
  }

  async function showContextDetailModal(entry) {
    if (!entry || !entry.context) return;
    const c = entry.context;
    const pct = Math.max(0, Math.min(100, c.usagePct || 0));
    const maxTok = Math.max(1, c.maxContextTokens || 1);
    const groups = c.tokenBreakdown || [];
    const gridHtml = render100DotGridHTML(groups, maxTok);
    const barsHtml = groups.length ? `
      <div class="dtl-section-title">上下文构成明细</div>
      <div class="dtl-bars">
        ${groups.map((g) => {
          const gPct = Math.min(100, ((g.numTokens || 0) / maxTok) * 100);
          const chTip = (g.children || []).slice(0, 8).map((ch) => `${localizeContextGroup(ch.name)}: ${fmtTokens(ch.numTokens)}`).join(' · ');
          return `
            <div${chTip ? ` data-tip="${esc(chTip)}"` : ''}>
              <div class="quota-labels">
                <span class="quota-name" style="color:var(--fg);font-weight:500">${esc(localizeContextGroup(g.name))}</span>
                <span class="quota-n">${fmtTokens(g.numTokens)}（${gPct.toFixed(1)}%）</span>
              </div>
              <div class="quota-track"><i style="width:${Math.max(1, gPct)}%"></i></div>
            </div>`;
        }).join('')}
      </div>` : '';

    openDetailModal({
      title: '上下文 /context 与遥测详情',
      sub: `${entry.account || entry.instanceId} · 占用 ${pct.toFixed(1)}%`,
      tone: pct >= 80 ? 'warn' : 'accent',
      bodyHtml: `
        <div class="dtl-grid">
          <div class="dtl-row"><span class="dtl-k">会话标题</span><span class="dtl-val">${esc(c.title || '当前活跃会话')}</span></div>
          <div class="dtl-row"><span class="dtl-k">当前模型</span><span class="dtl-val">${esc(c.model || '默认模型')}</span></div>
          <div class="dtl-row"><span class="dtl-k">容量水位</span><span class="dtl-val mono">${fmtTokens(c.estimatedTokensUsed)} / ${fmtTokens(c.maxContextTokens)}（${pct.toFixed(1)}%）</span></div>
          <div class="dtl-row"><span class="dtl-k">对话步数</span><span class="dtl-val">${c.stepCount || 0} 步</span></div>
          ${c.workspace ? `<div class="dtl-row"><span class="dtl-k">工作区目录</span><span class="dtl-val mono">${esc(c.workspace)}</span></div>` : ''}
        </div>
        ${gridHtml}
        ${barsHtml}
        <div id="dtl-turns-slot"><div class="dtl-loading">加载中…</div></div>
        ${c.cascadeId ? `
          <div class="dtl-codebox">
            <div class="dtl-codebox-head">
              <span>会话标识</span>
              <button type="button" class="text" data-copy-text="${esc(c.cascadeId)}" data-copy-label="会话标识">复制</button>
            </div>
            <code>${esc(c.cascadeId)}</code>
          </div>` : ''}
      `,
    });

    if (c.cascadeId) {
      try {
        const res = await api('/api/conversation?' + new URLSearchParams({ cascadeId: c.cascadeId, instance: entry.instanceId || '' }).toString());
        const slot = $('dtl-turns-slot');
        if (slot && res?.ok) {
          slot.innerHTML = renderTurnCurveAndListHTML(res.detail, res.context?.maxContextTokens || maxTok) || '<div class="dtl-loading">暂无多轮记录</div>';
        }
      } catch {
        const slot = $('dtl-turns-slot');
        if (slot) slot.innerHTML = '';
      }
    }
  }

  async function showSessionHitDetailModal(h) {
    if (!h) return;
    openDetailModal({
      title: '历史会话详情',
      sub: h.account || h.instanceId || '',
      tone: 'accent',
      bodyHtml: `
        <div class="dtl-grid">
          <div class="dtl-row"><span class="dtl-k">会话标题</span><span class="dtl-val">${esc(h.title || '未命名会话')}</span></div>
          <div class="dtl-row"><span class="dtl-k">所属账号</span><span class="dtl-val">${esc(h.account || h.instanceId || '--')}</span></div>
          <div class="dtl-row"><span class="dtl-k">对话步数</span><span class="dtl-val">${h.stepCount || 0} 步对话</span></div>
          ${h.modifiedAt ? `<div class="dtl-row"><span class="dtl-k">最后活跃</span><span class="dtl-val mono">${esc(h.modifiedAt)}</span></div>` : ''}
          ${h.workspace ? `<div class="dtl-row"><span class="dtl-k">工作区路径</span><span class="dtl-val mono">${esc(h.workspace)}</span></div>` : ''}
        </div>
        ${h.snippet ? `
          <div class="dtl-codebox">
            <div class="dtl-codebox-head"><span>匹配内容摘要</span></div>
            <code>${esc(h.snippet)}</code>
          </div>` : ''}
        <div id="dtl-hit-turns-slot"><div class="dtl-loading">加载中…</div></div>
        ${h.cascadeId ? `
          <div class="dtl-codebox">
            <div class="dtl-codebox-head">
              <span>会话标识</span>
              <button type="button" class="text" data-copy-text="${esc(h.cascadeId)}" data-copy-label="会话标识">复制</button>
            </div>
            <code>${esc(h.cascadeId)}</code>
          </div>` : ''}
      `,
    });

    if (h.cascadeId) {
      try {
        const res = await api('/api/conversation?' + new URLSearchParams({ cascadeId: h.cascadeId, instance: h.instanceId || '' }).toString());
        const slot = $('dtl-hit-turns-slot');
        if (slot && res?.ok) {
          const c = res.context;
          const grid = c ? render100DotGridHTML(c.tokenBreakdown, c.maxContextTokens) : '';
          const turnHtml = renderTurnCurveAndListHTML(res.detail, c?.maxContextTokens || 256000);
          slot.innerHTML = grid + turnHtml;
        }
      } catch {
        const slot = $('dtl-hit-turns-slot');
        if (slot) slot.innerHTML = '';
      }
    }
  }

  function showCDPTargetDetailModal(t) {
    if (!t) return;
    const hasErr = !!t.lastError;
    openDetailModal({
      title: '窗口注入诊断详情',
      sub: `实例 ${t.instanceId} · 调试端口 ${t.port}`,
      tone: hasErr ? 'danger' : 'ok',
      bodyHtml: `
        <div class="dtl-grid">
          <div class="dtl-row"><span class="dtl-k">窗口标题</span><span class="dtl-val">${esc(t.title || '客户端窗口')}</span></div>
          <div class="dtl-row"><span class="dtl-k">所属实例</span><span class="dtl-val mono">${esc(t.instanceId)}</span></div>
          <div class="dtl-row"><span class="dtl-k">远程端口</span><span class="dtl-val mono">${t.port}</span></div>
          <div class="dtl-row"><span class="dtl-k">监控浮窗</span><span class="dtl-val">${t.hudActive ? '已挂载就绪' : '未挂载'}</span></div>
        </div>
        ${hasErr ? `
          <div class="dtl-codebox is-err">
            <div class="dtl-codebox-head">
              <span>最近异常信息</span>
              <button type="button" class="text" data-copy-text="${esc(t.lastError)}" data-copy-label="异常信息">复制</button>
            </div>
            <code>${esc(t.lastError)}</code>
          </div>` : ''}
        ${t.url ? `
          <div class="dtl-codebox">
            <div class="dtl-codebox-head">
              <span>宿主页面地址</span>
              <button type="button" class="text" data-copy-text="${esc(t.url)}" data-copy-label="页面地址">复制</button>
            </div>
            <code>${esc(t.url)}</code>
          </div>` : ''}
      `,
      actions: [
        {
          label: '立即重新注入',
          cls: 'primary',
          closeOnDone: true,
          onClick: async () => {
            const res = await syncCDPNow();
            if (state.overview) state.overview.cdpTargets = res.targets;
            renderDoctor();
            showStatus(`窗口浮窗已同步（共 ${(res.targets || []).length} 个窗口）`, 'ok');
          },
        },
      ],
    });
  }

  async function syncCDPNow() {
    try {
      return await api('/api/cdp/sync', { method: 'POST', body: '{}' });
    } catch {
      return api('/api/cdp/inject-now', { method: 'POST', body: '{}' });
    }
  }

  // ---- ⌘K 快速跳转 ----
  let qfItems = [];
  let qfFocusIdx = 0;

  function buildQuickFindItems(rawQuery) {
    const q = String(rawQuery || '').trim().toLowerCase();
    const matchItem = (it) => {
      if (!q) return true;
      const hay = [it.label, it.meta, it.id, it.kw].filter(Boolean).join(' ').toLowerCase();
      return hay.includes(q);
    };
    const groups = [];
    const views = [
      { id: 'overview', label: '总览', meta: '视图 · 1', kw: 'overview dashboard home quota accounts', run: () => switchView('overview') },
      { id: 'telemetry', label: '账单', meta: '视图 · 2', kw: 'billing telemetry spend cost tokens usage', run: () => switchView('telemetry') },
      { id: 'sessions', label: '会话', meta: '视图 · 3', kw: 'sessions conversations history search context', run: () => switchView('sessions') },
      { id: 'dock', label: '子代理', meta: '视图 · 4', kw: 'subagents dock gemini background tasks', run: () => switchView('dock') },
      { id: 'colab', label: '算力 · Colab 云模型工作台', meta: '视图 · 5', kw: 'colab compute gpu gguf workbench vm', run: () => switchView('colab') },
      { id: 'perks', label: '权益 · Ultra 全家桶与防反薅', meta: '视图 · 6', kw: 'perks ultra gcp credits budget api key', run: () => switchView('perks') },
      { id: 'doctor', label: '体检', meta: '视图 · 7', kw: 'doctor health check fix cdp diagnostics', run: () => switchView('doctor') },
      { id: 'storage', label: '缓存', meta: '视图 · 8', kw: 'storage cache disk clean brain', run: () => switchView('storage') },
      { id: 'settings', label: '设置', meta: '视图 · 9', kw: 'settings config preferences theme language', run: () => switchView('settings') },
    ].filter(matchItem);
    if (views.length) groups.push({ title: '页面', items: views });

    const instActions = (state.overview?.instances || []).map((inst) => {
      const acct = (state.overview?.accounts || []).find((a) => (a.instances || []).some((s) => s.id === inst.id));
      const activeB = (acct?.buckets || []).filter((b) => !b.disabled);
      const minPct = activeB.length ? Math.round(Math.min(...activeB.map((b) => Number(b.remainingPct || 0)))) : null;
      const pctHint = minPct !== null ? ` · ${minPct}%` : '';
      const disp = inst.label || inst.id;
      const email = inst.account || acct?.displayName || '';
      if (inst.running) {
        return {
          label: `聚焦 ${disp}`,
          meta: `在线${pctHint}`,
          kw: `focus window switch ${inst.id} ${disp} ${email}`,
          run: () => api(`/api/instances/${encodeURIComponent(inst.id)}/focus`, { method: 'POST', body: '{}' })
            .then(() => showStatus(`已聚焦 ${disp}`, 'ok'))
            .catch((err) => showStatus('聚焦失败：' + humanizeError(err), 'err')),
        };
      }
      return {
        label: `启动 ${disp}`,
        meta: `离线${pctHint}`,
        kw: `launch start open profile ${inst.id} ${disp} ${email}`,
        run: () => api(`/api/instances/${encodeURIComponent(inst.id)}/launch`, { method: 'POST', body: '{}' })
          .then(() => { showStatus(`已启动 ${disp}`, 'ok'); scheduleDeferredOverview(1200); })
          .catch((err) => showStatus('启动失败：' + humanizeError(err), 'err')),
      };
    }).filter(matchItem);
    if (instActions.length) groups.push({ title: '实例窗口', items: instActions });

    const accts = (state.overview?.accounts || [])
      .map((a) => ({
        label: a.displayName || a.email || a.key,
        meta: (a.onlineCount || 0) > 0 ? '在线 · 账单' : '离线 · 账单',
        kw: `account billing ${a.displayName || ''} ${a.email || ''} ${a.key || ''}`,
        run: () => {
          state.telInst = a.key;
          syncFieldLabel('tel-inst-filter');
          switchView('telemetry');
        },
      }))
      .filter(matchItem);
    if (accts.length) groups.push({ title: '账号', items: accts });

    const actions = [
      { label: '复制最新会话交接简报', meta: '交接', kw: 'handoff export copy session markdown redact', run: () => copyLatestHandoff(null) },
      { label: '一键部署云端 GGUF 模型', meta: '算力', kw: 'deploy gguf huggingface colab gpu model', run: () => { switchView('colab'); $('cw-repo')?.focus(); } },
      { label: 'Ultra 权益与 GCP 防反薅体检', meta: '权益', kw: 'ultra perks gcp budget guard audit', run: () => { switchView('perks'); loadPerks(true); } },
      { label: '派发后台任务', meta: '子代理', kw: 'dispatch subagent dock background task', run: () => { switchView('dock'); openDockDispatchModal(); } },
      { label: '新建实例', meta: '操作', kw: 'new create profile instance sandbox', run: () => openCreateModal() },
      { label: '同步窗口浮窗', meta: '操作', kw: 'sync hud cdp overlay window', run: () => $('btn-cdp-now')?.click() },
      { label: '刷新数据', meta: '操作 · R', kw: 'refresh reload sync overview', run: () => loadOverview(true) },
      { label: '切换深浅外观', meta: '外观', kw: 'theme dark light appearance mode toggle', run: () => $('btn-theme')?.click() },
      { label: '切换中 / EN 语言', meta: '语言', kw: 'language chinese english zh en i18n toggle', run: () => $('btn-lang')?.click() },
    ].filter(matchItem);
    if (actions.length) groups.push({ title: '操作', items: actions });

    return groups;
  }

  function renderQuickFindList() {
    const host = $('qf-list');
    if (!host) return;
    const groups = buildQuickFindItems($('qf-input')?.value || '');
    qfItems = [];
    if (!groups.length) {
      host.innerHTML = '<div class="qf-empty">无匹配项</div>';
      qfFocusIdx = -1;
      return;
    }
    let idx = 0;
    host.innerHTML = groups.map((g) => {
      const rows = g.items.map((item) => {
        const curIdx = idx++;
        qfItems.push(item);
        return `
          <button type="button" class="qf-item${curIdx === qfFocusIdx ? ' focus' : ''}" data-qf-idx="${curIdx}">
            <span class="qf-item-main"><span>${esc(item.label)}</span></span>
            <span class="qf-item-meta">${esc(item.meta)}</span>
          </button>`;
      }).join('');
      return `<div><div class="qf-group-title">${esc(g.title)}</div>${rows}</div>`;
    }).join('');
    if (qfFocusIdx < 0 || qfFocusIdx >= qfItems.length) qfFocusIdx = 0;
    updateQuickFindFocus();
  }

  function updateQuickFindFocus() {
    const host = $('qf-list');
    if (!host) return;
    host.querySelectorAll('.qf-item').forEach((el, i) => {
      const on = i === qfFocusIdx;
      el.classList.toggle('focus', on);
      if (on) el.scrollIntoView({ block: 'nearest' });
    });
  }

  function openQuickFind() {
    const modal = $('quick-find-modal');
    if (!modal) return;
    const input = $('qf-input');
    if (input) input.value = '';
    qfFocusIdx = 0;
    renderQuickFindList();
    openModal(modal, input);
  }

  // ---- 新建隔离实例弹窗打开 / 关闭 ----
  function openCreateModal() {
    $('cp-error').hidden = true;
    syncAllSelectLabels();
    openModal($('create-modal'), $('cp-name'));
  }
  function closeCreateModal() {
    closeModal($('create-modal'));
    $('cp-error').hidden = true;
  }
  // Desktop companion tray menu contract (race-free quick create)
  window.__agymateOpenCreateModal = openCreateModal;

  // ---- 全局交互事件绑定 ----
  function wireEvents() {
    document.querySelectorAll('#sidebar .opt[data-view], #mobile-nav .mnav-btn').forEach((btn) => {
      btn.addEventListener('click', () => switchView(btn.dataset.view));
    });

    // 侧栏折叠（持久化）
    const shell = $('app-shell');
    if (shell && safeStorageGet('agymate-sidebar-collapsed') === '1') {
      shell.classList.add('sidebar-collapsed');
    }
    $('btn-sidebar-toggle')?.addEventListener('click', () => {
      if (!shell) return;
      const collapsed = shell.classList.toggle('sidebar-collapsed');
      safeStorageSet('agymate-sidebar-collapsed', collapsed ? '1' : '0');
    });

    // 设置页分组切换
    document.querySelectorAll('#settings-nav .settings-tab[data-stab]').forEach((btn) => {
      btn.addEventListener('click', () => {
        const target = btn.dataset.stab;
        document.querySelectorAll('#settings-nav .settings-tab').forEach((t) => {
          const on = t.dataset.stab === target;
          t.classList.toggle('on', on);
          t.setAttribute('aria-selected', on ? 'true' : 'false');
        });
        document.querySelectorAll('#settings-form .settings-pane[data-spane]').forEach((p) => {
          p.hidden = p.dataset.spane !== target;
        });
      });
    });

    // ⌘K 快速跳转事件
    $('btn-quick-find')?.addEventListener('click', openQuickFind);
    $('qf-close-btn')?.addEventListener('click', () => closeModal($('quick-find-modal')));
    $('qf-input')?.addEventListener('input', () => {
      qfFocusIdx = 0;
      renderQuickFindList();
    });
    $('qf-list')?.addEventListener('click', (e) => {
      const btn = e.target.closest('.qf-item[data-qf-idx]');
      if (!btn) return;
      const picked = qfItems[Number(btn.dataset.qfIdx)];
      closeModal($('quick-find-modal'), true);
      if (picked && typeof picked.run === 'function') picked.run();
    });
    $('qf-list')?.addEventListener('mouseover', (e) => {
      const btn = e.target.closest('.qf-item[data-qf-idx]');
      if (!btn) return;
      qfFocusIdx = Number(btn.dataset.qfIdx);
      updateQuickFindFocus();
    });

    document.querySelectorAll('#cur-seg .opt[data-currency]').forEach((btn) => {
      btn.addEventListener('click', () => {
        const nextCur = btn.dataset.currency;
        state.currency = nextCur;
        state.cfgPriceCur = nextCur;
        state.curOverridden = true;
        syncCurrencyButtons();
        syncFieldLabel('cfg-price-cur');
        renderOverview();
        renderTelemetry();
        api('/api/config', {
          method: 'PUT',
          body: JSON.stringify({ pricing: { currency: nextCur } }),
        }).catch(() => {});
      });
    });

    $('btn-refresh').addEventListener('click', () => {
      loadOverview(true);
      if (state.view === 'dock') loadDock(true);
    });
    $('updater-card-overview-host')?.addEventListener('click', handleUpdaterCardClick);
    $('updater-card-settings-host')?.addEventListener('click', handleUpdaterCardClick);
    $('btn-cdp-now').addEventListener('click', async () => {
      const btn = $('btn-cdp-now');
      btn.disabled = true;
      try {
        const res = await syncCDPNow();
        const syncedCount = (res.targets || []).length;
        const missingCount = (state.overview?.instances || []).filter((inst) => inst.running && !inst.cdpPort).length;
        const msg = missingCount > 0
          ? `浮窗已同步（${syncedCount} 个窗口，另有 ${missingCount} 个运行中实例未开 CDP）`
          : `浮窗已同步（${syncedCount} 个窗口）`;
        showStatus(msg, missingCount > 0 && syncedCount === 0 ? 'warn' : 'ok');
        loadOverview(false);
      } catch (e) {
        showStatus('同步浮窗失败：' + humanizeError(e), 'err');
      } finally {
        btn.disabled = false;
      }
    });

    // 模态框关闭与确认绑定
    $('btn-open-create-top')?.addEventListener('click', openCreateModal);
    $('btn-open-create')?.addEventListener('click', openCreateModal);
    $('cp-close-btn').addEventListener('click', closeCreateModal);
    $('cp-cancel-btn').addEventListener('click', closeCreateModal);

    $('cfm-close-btn').addEventListener('click', () => closeModal($('confirm-modal')));
    $('cfm-cancel-btn').addEventListener('click', () => closeModal($('confirm-modal')));
    $('cfm-ok-btn').addEventListener('click', () => {
      runActiveConfirm();
    });

    $('dtl-close-btn').addEventListener('click', () => closeModal($('detail-modal')));

    // 点击遮罩关闭模态框（统一覆盖全部 8 个模态框，并防提交中误关）
    ['create-modal', 'confirm-modal', 'detail-modal', 'quick-find-modal', 'recap-modal', 'dock-dispatch-modal', 'dock-prepare-modal', 'colab-start-modal'].forEach((mid) => {
      const mEl = $(mid);
      if (!mEl) return;
      mEl.addEventListener('click', (e) => {
        if (e.target === mEl && !isModalBusy()) closeModal(mEl);
      });
    });

    // 滚动或调整窗口大小时自动收起悬浮下拉菜单与提示，避免位置脱节
    $('view-scroll').addEventListener('scroll', () => {
      if (!$('pop-host').hidden) closePop();
      hideTip(true);
    }, { passive: true });
    window.addEventListener('resize', () => {
      if (!$('pop-host').hidden) closePop();
      hideTip(true);
      syncAllSegs(true);
    });

    // 全局悬停 / 键盘焦点提示委托
    document.addEventListener('mouseover', (e) => {
      const target = e.target.closest?.('[data-tip]');
      if (target && target.dataset.tip && !(target.tagName === 'SUMMARY' && target.parentElement?.open)) {
        if (target !== getActiveTipTarget()) showTip(target);
      } else if (getActiveTipTarget()) {
        hideTip(false);
      }
    });
    document.addEventListener('mouseout', (e) => {
      if (!getActiveTipTarget()) return;
      const next = e.relatedTarget?.closest?.('[data-tip]');
      if (!next) hideTip(false);
    });
    document.addEventListener('focusin', (e) => {
      const help = e.target.closest?.('button.help-dot[data-tip]');
      if (help) showTip(help, true);
    });
    document.addEventListener('focusout', (e) => {
      if (e.target.closest?.('button.help-dot[data-tip]')) hideTip(true);
    });

    // 全局点击事件委托
    document.body.addEventListener('click', async (e) => {
      const helpBtn = e.target.closest('button.help-dot[data-tip]');
      if (helpBtn) {
        e.preventDefault();
        e.stopPropagation();
        if (getActiveTipTarget() === helpBtn && !$('tip-host').hidden) {
          hideTip(true);
        } else {
          showTip(helpBtn, true);
        }
        return;
      }

      if (getActiveTipTarget() && !e.target.closest('[data-tip]')) {
        hideTip(true);
      }

      const copyBtn = e.target.closest('button[data-copy-text]');
      if (copyBtn) {
        e.stopPropagation();
        const ok = await copyText(copyBtn.dataset.copyText, copyBtn.dataset.copyLabel || '内容');
        if (ok) {
          if (!copyBtn.dataset.origLabel) {
            copyBtn.dataset.origLabel = copyBtn.textContent;
          }
          clearTimeout(copyBtn._copyTimer);
          copyBtn.textContent = '已复制';
          copyBtn._copyTimer = setTimeout(() => {
            if (copyBtn.isConnected && copyBtn.dataset.origLabel) {
              copyBtn.textContent = copyBtn.dataset.origLabel;
            }
          }, 1600);
        }
        return;
      }

      if (e.target.closest('button[data-open-create]')) {
        openCreateModal();
        return;
      }

      const sw = e.target.closest('button[role="switch"]');
      if (sw) {
        const next = sw.getAttribute('aria-checked') !== 'true';
        sw.setAttribute('aria-checked', next ? 'true' : 'false');
        return;
      }

      const fieldBtn = e.target.closest('button.field[data-select]');
      if (fieldBtn) {
        e.stopPropagation();
        openPop(fieldBtn);
        return;
      }

      const bindMenuBtn = e.target.closest('button[data-colab-act="bind-menu"]');
      if (bindMenuBtn) {
        e.stopPropagation();
        openColabBindPop(bindMenuBtn);
        return;
      }

      if (!e.target.closest('#pop-host')) {
        closePop();
      }

      // 详情点击委托（账单调用行、上下文卡片、会话命中行、CDP 目标行）
      const callRow = e.target.closest('tr[data-call-idx]');
      if (callRow && !e.target.closest('button')) {
        const rc = state.telemetry?.report?.recentCalls?.[Number(callRow.dataset.callIdx)];
        showCallDetailModal(rc);
        return;
      }

      const ctxCard = e.target.closest('[data-ctx-idx]');
      if (ctxCard && !e.target.closest('button')) {
        const entry = state.sessions?.contexts?.[Number(ctxCard.dataset.ctxIdx)];
        showContextDetailModal(entry);
        return;
      }

      const hitCheck = e.target.closest('input[data-hit-check]');
      if (hitCheck) {
        const h = state.sessions?.hits?.[Number(hitCheck.dataset.hitCheck)];
        if (h) {
          const key = sessionHitKey(h);
          if (hitCheck.checked) state.sessionSelected.add(key);
          else state.sessionSelected.delete(key);
          renderSessions();
        }
        return;
      }

      const selectAll = e.target.closest('#session-select-all');
      if (selectAll) {
        const hits = state.sessions?.hits || [];
        for (const h of hits) {
          const key = sessionHitKey(h);
          if (selectAll.checked) state.sessionSelected.add(key);
          else state.sessionSelected.delete(key);
        }
        renderSessions();
        return;
      }

      const handoffBtn = e.target.closest('button[data-hit-handoff]');
      if (handoffBtn) {
        const h = state.sessions?.hits?.[Number(handoffBtn.dataset.hitHandoff)];
        if (h) await copySessionHandoff(h);
        return;
      }

      const hitRow = e.target.closest('[data-hit-idx]');
      if (hitRow && !e.target.closest('button, input')) {
        const h = state.sessions?.hits?.[Number(hitRow.dataset.hitIdx)];
        showSessionHitDetailModal(h);
        return;
      }

      const cdpTrigger = e.target.closest('[data-cdp-idx]');
      if (cdpTrigger) {
        const t = state.overview?.cdpTargets?.[Number(cdpTrigger.dataset.cdpIdx)];
        showCDPTargetDetailModal(t);
        return;
      }

      // 推荐切换条快捷操作（复制交接简报）
      const recBtn = e.target.closest('button[data-rec-act]');
      if (recBtn) {
        if (recBtn.dataset.recAct === 'handoff') {
          await copyLatestHandoff(recBtn);
        }
        return;
      }

      // Colab 云算力操作
      const colabBtn = e.target.closest('button[data-colab-act]');
      if (colabBtn) {
        const cact = colabBtn.dataset.colabAct;
        const email = colabBtn.dataset.email || '';
        if (cact === 'workbench') {
          switchView('colab');
          return;
        }
        if (cact === 'relogin') {
          colabBtn.disabled = true;
          try {
            await triggerColabLogin(email);
          } finally {
            colabBtn.disabled = false;
          }
          return;
        }
        if (cact === 'refresh') {
          colabBtn.disabled = true;
          try {
            const snap = await api('/api/colab?refresh=1');
            if (state.overview) {
              state.overview.colab = snap;
              state.overview.colabAccounts = snap.accounts || [];
              renderOverview();
            } else {
              await loadOverview(false);
            }
            showStatus('云算力状态已更新', 'ok');
          } catch (err) {
            showStatus('巡检失败：' + humanizeError(err), 'err');
          } finally {
            colabBtn.disabled = false;
          }
          return;
        }
        if (cact === 'nuke') {
          const activeCnt = Number(colabBtn.dataset.active || 0);
          const orphanCnt = Number(colabBtn.dataset.orphan || 0);
          const isAll = !email;
          openConfirmModal({
            title: isAll ? '全池清场' : '终止云端实例',
            sub: isAll ? '全部已绑定账号' : email,
            desc: '将终止所有运行中与孤儿虚拟机，未保存的内存数据将丢失。',
            tone: 'danger',
            danger: true,
            okLabel: '确认清场',
            busyLabel: '清场中…',
            meta: [
              { k: '范围', v: isAll ? '全部账号' : email },
              { k: '运行中', v: `${activeCnt} 台`, cls: activeCnt > 0 ? 'warn' : '' },
              { k: '孤儿', v: `${orphanCnt} 台`, cls: orphanCnt > 0 ? 'danger' : '' },
            ],
            onConfirm: async () => {
              const res = await api('/api/colab/nuke', { method: 'POST', body: JSON.stringify({ account: email }) });
              if (state.overview && res.colab) {
                state.overview.colab = res.colab;
                state.overview.colabAccounts = res.colab.accounts || [];
                renderOverview();
              } else {
                await loadOverview(false);
              }
              showStatus(`已终止 ${res.nuke?.terminatedCount || 0} 台虚拟机`, 'ok');
            },
          });
          return;
        }
        if (cact === 'remove') {
          const isKeychain = colabBtn.dataset.source === 'colab-safe';
          openConfirmModal({
            title: isKeychain ? '隐藏账号' : '解绑账号',
            sub: email,
            desc: isKeychain ? '隐藏该钥匙串账号的 Colab 卡片。' : '移除本地授权凭据，后续可重新绑定。',
            tone: isKeychain ? 'warn' : 'danger',
            danger: !isKeychain,
            okLabel: isKeychain ? '隐藏' : '解绑',
            busyLabel: '处理中…',
            meta: [
              { k: '账号', v: email },
              { k: '来源', v: isKeychain ? '钥匙串' : '网页授权' },
            ],
            onConfirm: async () => {
              const res = await api('/api/colab/accounts/remove', { method: 'POST', body: JSON.stringify({ email }) });
              if (state.overview && res.colab) {
                state.overview.colab = res.colab;
                state.overview.colabAccounts = res.colab.accounts || [];
                renderOverview();
              } else {
                await loadOverview(false);
              }
              showStatus(`${res.removed ? '已解绑' : '已隐藏'} ${email}`, 'ok');
            },
          });
          return;
        }
      }

      // 客户端自动更新后的实例收敛操作
      const vBtn = e.target.closest('button[data-version-act]');
      if (vBtn) {
        const vact = vBtn.dataset.versionAct;
        const vu = state.overview?.versionUpdate || {};
        if (vact === 'ack') {
          try {
            await api('/api/instances/version-ack', { method: 'POST', body: '{}' });
            showStatus('已关闭更新提示', 'ok');
            await loadOverview(false);
          } catch (err) {
            showStatus('操作失败：' + humanizeError(err), 'err');
          }
          return;
        }
        if (vact === 'resume') {
          const resumeCount = Array.isArray(vu.resumeCandidates) ? vu.resumeCandidates.length : 0;
          openConfirmModal({
            title: '恢复更新前窗口',
            sub: `${resumeCount} 个实例将在更新后重新打开`,
            desc: '自动更新会关闭所有隔离窗口。恢复会按间隔依次启动这些窗口，不会影响主客户端与登录态。',
            tone: 'accent',
            danger: false,
            okLabel: '恢复窗口',
            busyLabel: '恢复中…',
            meta: [
              { k: '待恢复', v: `${resumeCount} 个实例` },
              { k: '客户端版本', v: state.overview?.appVersion || '未知' },
            ],
            onConfirm: async () => {
              const res = await api('/api/instances/resume', { method: 'POST', body: '{}' });
              const started = res?.started || [];
              const errs = res?.errors || [];
              showStatus(`已恢复 ${started.length} 个窗口${errs.length ? `，${errs.length} 个失败` : ''}`, errs.length ? 'err' : 'ok', 6000);
              scheduleDeferredOverview(1800);
              scheduleDeferredOverview(5000);
            },
          });
          return;
        }
        if (vact === 'sync' || vact === 'sync-restart') {
          const restart = vact === 'sync-restart';
          const run = async () => {
            vBtn.disabled = true;
            try {
              const res = await api('/api/instances/sync', {
                method: 'POST',
                body: JSON.stringify({ restart }),
              });
              const rep = res?.report || {};
              const failed = (rep.errors || []).length;
              showStatus(
                `实例同步完成：已同步 ${rep.synced || 0} 个${rep.restarted ? `，重启 ${rep.restarted} 个` : ''}${failed ? `，失败 ${failed} 个` : ''}`,
                failed ? 'err' : 'ok',
                6000,
              );
              scheduleDeferredOverview(1200);
              if (restart) scheduleDeferredOverview(5000);
            } catch (err) {
              showStatus('同步失败：' + humanizeError(err), 'err');
            } finally {
              vBtn.disabled = false;
            }
          };
          if (restart) {
            openConfirmModal({
              title: '同步并重启运行中窗口',
              sub: '按当前客户端版本收敛所有隔离实例',
              desc: '已停止实例会清理旧版本缓存并记录新版本；运行中窗口会依次优雅重启以加载新版本。不会影响主客户端与登录态。',
              tone: 'warn',
              danger: false,
              okLabel: '同步并重启',
              busyLabel: '处理中…',
              meta: [
                { k: '客户端版本', v: state.overview?.appVersion || '未知' },
                { k: '待重启', v: `${(state.overview?.pendingRestart || []).length} 个窗口` },
              ],
              onConfirm: run,
            });
            return;
          }
          await run();
          return;
        }
      }

      // 客户端实例生命周期操作
      const btn = e.target.closest('button[data-act]');
      if (!btn) return;
      const act = btn.dataset.act;
      const id = btn.dataset.id;
      const card = btn.closest('.subscription-card');
      const instObj = (state.overview?.instances || []).find((it) => it.id === id);
      const instLabel = instObj?.label ? `${instObj.label} (${id})` : id;

      if (act === 'stop') {
        const hasBusy = instObj && (instObj.liveState === 'running' || instObj.liveState === 'waiting_approval');
        openConfirmModal({
          title: '停止实例',
          sub: instLabel,
          desc: hasBusy ? '当前仍有活跃任务，停止将直接关闭窗口。' : '关闭该隔离窗口，可随时重启。',
          tone: hasBusy ? 'danger' : 'warn',
          danger: true,
          okLabel: '停止',
          busyLabel: '停止中…',
          meta: [
            { k: '实例', v: instLabel },
            { k: '状态', v: hasBusy ? '任务运行中' : '空闲', cls: hasBusy ? 'danger' : '' },
          ],
          onConfirm: async () => {
            await api(`/api/instances/${encodeURIComponent(id)}/stop`, { method: 'POST', body: '{}' });
            showStatus(`已停止 ${id}`, 'ok');
            flashEl(card);
            scheduleDeferredOverview(600);
          },
        });
        return;
      }

      if (act === 'relaunch-cdp') {
        const hasBusy = instObj && (instObj.liveState === 'running' || instObj.liveState === 'waiting_approval');
        openConfirmModal({
          title: '重启并开启浮窗',
          sub: instLabel,
          desc: hasBusy
            ? '当前仍有活跃任务，优雅重启会先关闭该窗口再重新打开（不会影响其他实例窗口与登录态）。'
            : '将优雅退出并重新打开该窗口以启用窗口悬浮窗，不会影响其他实例窗口与登录态。',
          tone: hasBusy ? 'danger' : 'warn',
          danger: hasBusy,
          okLabel: '重启开启浮窗',
          busyLabel: '重启中…',
          meta: [
            { k: '实例', v: instLabel },
            { k: '状态', v: hasBusy ? '任务运行中' : '空闲', cls: hasBusy ? 'danger' : '' },
          ],
          onConfirm: async () => {
            await api(`/api/instances/${encodeURIComponent(id)}/launch`, {
              method: 'POST',
              body: JSON.stringify({ restartForCdp: true }),
            });
            showStatus(`正在重启并开启浮窗：${id}`, 'ok');
            flashEl(card);
            scheduleDeferredOverview(1600);
            scheduleDeferredOverview(4200);
          },
        });
        return;
      }

      if (act === 'restart-update') {
        const hasBusy = instObj && (instObj.liveState === 'running' || instObj.liveState === 'waiting_approval');
        openConfirmModal({
          title: '重启并加载新版本',
          sub: instLabel,
          desc: hasBusy
            ? '当前仍有活跃任务。优雅重启会先关闭该窗口再重新打开以加载新版本（不会影响其他实例窗口与登录态）。'
            : '将优雅重启该窗口以加载新版本，并在重启前清理旧版本缓存。',
          tone: hasBusy ? 'danger' : 'warn',
          danger: hasBusy,
          okLabel: '重启更新',
          busyLabel: '重启中…',
          meta: [
            { k: '实例', v: instLabel },
            { k: '客户端版本', v: instObj?.appVersion || '未知' },
            { k: '当前内核', v: instObj?.runtimeVersion || instObj?.recordedAppVersion || '旧版' },
          ],
          onConfirm: async () => {
            await api(`/api/instances/${encodeURIComponent(id)}/restart`, { method: 'POST', body: '{}' });
            showStatus(`正在重启并加载新版本：${id}`, 'ok');
            flashEl(card);
            scheduleDeferredOverview(1600);
            scheduleDeferredOverview(4500);
          },
        });
        return;
      }

      if (act === 'delete') {
        openConfirmModal({
          title: '删除实例',
          sub: instLabel,
          desc: '将移除该隔离实例的配置与目录，此操作不可撤销。',
          tone: 'danger',
          danger: true,
          okLabel: '删除',
          busyLabel: '删除中…',
          meta: [
            { k: '标识', v: id },
            ...(instObj?.account ? [{ k: '账号', v: instObj.account }] : []),
          ],
          onConfirm: async () => {
            await api(`/api/instances/${encodeURIComponent(id)}/delete`, { method: 'POST', body: '{}' });
            showStatus(`已删除 ${id}`, 'ok');
            scheduleDeferredOverview(300);
          },
        });
        return;
      }

      btn.disabled = true;
      try {
        if (act === 'focus') {
          await api(`/api/instances/${encodeURIComponent(id)}/focus`, { method: 'POST', body: '{}' });
          showStatus(`已将窗口置于前台：${id}`, 'ok');
        } else if (act === 'launch') {
          const res = await api(`/api/instances/${encodeURIComponent(id)}/launch`, { method: 'POST', body: '{}' });
          if (res?.oauthHint) {
            showStatus(res.oauthHint, 'ok', 6000);
          } else {
            showStatus(`正在启动实例：${id}`, 'ok');
          }
          flashEl(card);
          scheduleDeferredOverview(1200);
        } else if (act === 'heal') {
          await api(`/api/instances/${encodeURIComponent(id)}/heal`, { method: 'POST', body: '{}' });
          showStatus(`实例 ${id} 自愈修复完成`, 'ok');
          flashEl(card);
          scheduleDeferredOverview(400);
        }
      } catch (err) {
        showStatus('操作失败：' + humanizeError(err), 'err');
      } finally {
        btn.disabled = false;
      }
    });

    // 全局键盘导航：⌘K 快速跳转、下拉菜单方向键、Escape 关闭、模态框焦点陷阱
    document.addEventListener('keydown', (e) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        const qfModal = $('quick-find-modal');
        if (qfModal && !qfModal.hidden) {
          closeModal(qfModal);
        } else if (modalStack.length === 0) {
          openQuickFind();
        }
        return;
      }

      const qfModal = $('quick-find-modal');
      if (qfModal && !qfModal.hidden) {
        if (e.key === 'ArrowDown' && qfItems.length > 0) {
          e.preventDefault();
          qfFocusIdx = (qfFocusIdx + 1) % qfItems.length;
          updateQuickFindFocus();
          return;
        }
        if (e.key === 'ArrowUp' && qfItems.length > 0) {
          e.preventDefault();
          qfFocusIdx = (qfFocusIdx - 1 + qfItems.length) % qfItems.length;
          updateQuickFindFocus();
          return;
        }
        if (e.key === 'Enter' && !e.isComposing && e.keyCode !== 229 && qfFocusIdx >= 0 && qfFocusIdx < qfItems.length) {
          e.preventDefault();
          const picked = qfItems[qfFocusIdx];
          closeModal(qfModal, true);
          if (picked && typeof picked.run === 'function') picked.run();
          return;
        }
      }

      if (e.key === 'Escape' && $('tip-host') && !$('tip-host').hidden) {
        hideTip(true);
      }
      if (handlePopKeydown(e)) return;

      if (modalStack.length > 0) {
        const topModal = modalStack[modalStack.length - 1].el;
        if (e.key === 'Escape') {
          e.preventDefault();
          if (!isModalBusy()) closeModal(topModal);
          return;
        }
        if (e.key === 'Tab') {
          const focusables = getFocusableElements(topModal);
          if (focusables.length === 0) {
            e.preventDefault();
            return;
          }
          const first = focusables[0];
          const last = focusables[focusables.length - 1];
          if (e.shiftKey && document.activeElement === first) {
            e.preventDefault();
            last.focus();
          } else if (!e.shiftKey && document.activeElement === last) {
            e.preventDefault();
            first.focus();
          }
        }
        return;
      }

      // 安全单键快捷操作（仅在无弹窗、无输入焦点、无 IME 组字、无修饰键时生效）
      if (e.metaKey || e.ctrlKey || e.altKey || e.isComposing || e.keyCode === 229) return;
      const activeTag = (document.activeElement?.tagName || '').toUpperCase();
      if (activeTag === 'INPUT' || activeTag === 'TEXTAREA' || activeTag === 'SELECT' || document.activeElement?.isContentEditable) return;
      if (e.key === '/') {
        e.preventDefault();
        if (state.view === 'sessions' && $('session-search-input')) {
          $('session-search-input').focus();
        } else {
          openQuickFind();
        }
        return;
      }
      if (e.key === 'r' || e.key === 'R') {
        e.preventDefault();
        loadOverview(true);
        if (state.view === 'telemetry') loadTelemetry();
        else if (state.view === 'sessions') loadSessions();
        else if (state.view === 'doctor') loadDoctor();
        else if (state.view === 'storage') loadCache();
        return;
      }
      const viewShortcutOrder = ['overview', 'telemetry', 'sessions', 'dock', 'colab', 'perks', 'doctor', 'storage', 'settings'];
      if (e.key >= '1' && e.key <= '9') {
        const targetView = viewShortcutOrder[Number(e.key) - 1];
        if (targetView) {
          e.preventDefault();
          switchView(targetView);
        }
      }
    });

    // 账单区间切换与 CSV 导出
    $('telemetry-presets').addEventListener('click', (e) => {
      const b = e.target.closest('button[data-preset]');
      if (!b) return;
      state.preset = b.dataset.preset;
      document.querySelectorAll('#telemetry-presets .opt').forEach((t) => t.classList.toggle('on', t === b));
      syncSegThumb($('telemetry-presets'), false);
      loadTelemetry();
    });

    $('tel-source-filter')?.addEventListener('click', (e) => {
      const b = e.target.closest('button[data-source]');
      if (!b) return;
      state.telSource = b.dataset.source || 'all';
      document.querySelectorAll('#tel-source-filter .opt').forEach((t) => t.classList.toggle('on', t === b));
      syncSegThumb($('tel-source-filter'), false);
      loadTelemetry();
    });

    $('btn-export-csv').addEventListener('click', async () => {
      const btn = $('btn-export-csv');
      btn.disabled = true;
      try {
        const payload = {
          preset: state.preset,
          mode: state.mode,
          instance: state.telInst,
          workspace: state.telWs || 'all',
        };
        if (state.telSource && state.telSource !== 'all') {
          payload.source = state.telSource;
        }
        const res = await api('/api/telemetry/save-csv', {
          method: 'POST',
          body: JSON.stringify(payload),
        });
        showStatus(`账单已导出至 ${res.path}`, 'ok', 4200);
      } catch (e) {
        showStatus('导出账单失败：' + humanizeError(e), 'err');
      } finally {
        btn.disabled = false;
      }
    });

    // 项目账单点击下钻 / 跳转该项目会话
    $('tel-ws-list')?.addEventListener('click', (e) => {
      const sessBtn = e.target.closest('button[data-ws-sessions]');
      if (sessBtn) {
        e.stopPropagation();
        state.searchWs = sessBtn.dataset.wsSessions || 'all';
        syncFieldLabel('session-search-ws');
        switchView('sessions');
        return;
      }
      const row = e.target.closest('.row[data-ws-filter]');
      if (!row) return;
      const val = row.dataset.wsFilter || 'all';
      state.telWs = state.telWs === val ? 'all' : val;
      syncFieldLabel('tel-ws-filter');
      syncHashRoute();
      loadTelemetry();
    });
    $('tel-ws-head-acts')?.addEventListener('click', (e) => {
      if (!e.target.closest('[data-ws-clear]')) return;
      state.telWs = 'all';
      syncFieldLabel('tel-ws-filter');
      syncHashRoute();
      loadTelemetry();
    });

    // 会话详情法医轮次筛选 & Markdown/交接简报导出
    $('dtl-body')?.addEventListener('click', async (e) => {
      const pill = e.target.closest('button[data-turn-filter]');
      if (pill) {
        const bar = pill.closest('.turn-filter-bar');
        const mode = pill.dataset.turnFilter || 'all';
        bar?.querySelectorAll('.turn-pill').forEach((b) => b.classList.toggle('on', b === pill));
        const list = bar?.nextElementSibling;
        if (list && list.classList.contains('turn-acc-list')) {
          list.querySelectorAll('.turn-acc').forEach((item) => {
            if (mode === 'all') item.hidden = false;
            else if (mode === 'spike') item.hidden = item.dataset.tSpike !== '1';
            else if (mode === 'bust') item.hidden = item.dataset.tBust !== '1';
            else if (mode === 'compact') item.hidden = item.dataset.tCompact !== '1';
          });
        }
        return;
      }
      const expBtn = e.target.closest('button[data-exp-act]');
      if (expBtn) {
        const toolbar = expBtn.closest('.export-toolbar');
        expBtn.disabled = true;
        try {
          await triggerConversationExport(toolbar, expBtn.dataset.expAct);
        } finally {
          expBtn.disabled = false;
        }
      }
    });


    $('btn-share-recap')?.addEventListener('click', () => {
      state.recapTheme = document.documentElement.classList.contains('dark') ? 'dark' : 'light';
      document.querySelectorAll('#recap-theme-seg .opt').forEach((b) => b.classList.toggle('on', b.dataset.recapTheme === state.recapTheme));
      const chk = $('recap-redact-chk');
      if (chk) chk.checked = !!state.recapRedact;
      renderRecapPreview();
      openModal($('recap-modal'), $('recap-copy-png'));
      requestAnimationFrame(() => syncSegThumb($('recap-theme-seg'), true));
    });
    $('recap-close-btn')?.addEventListener('click', () => closeModal($('recap-modal')));
    $('recap-theme-seg')?.addEventListener('click', (e) => {
      const b = e.target.closest('.opt[data-recap-theme]');
      if (!b) return;
      state.recapTheme = b.dataset.recapTheme;
      document.querySelectorAll('#recap-theme-seg .opt').forEach((t) => t.classList.toggle('on', t === b));
      syncSegThumb($('recap-theme-seg'), false);
      renderRecapPreview();
    });
    $('recap-redact-chk')?.addEventListener('change', (e) => {
      state.recapRedact = !!e.target.checked;
      renderRecapPreview();
    });
    $('recap-dl-svg')?.addEventListener('click', () => {
      const svg = buildRecapSVG();
      const blob = new Blob([svg], { type: 'image/svg+xml;charset=utf-8' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `agymate-recap-${state.preset}.svg`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
      showStatus('SVG 复盘卡片已下载', 'ok');
    });
    $('recap-dl-png')?.addEventListener('click', async () => {
      try {
        const blob = await svgToPngBlob(buildRecapSVG());
        const url = URL.createObjectURL(blob);
        const a = document.createElement('a');
        a.href = url;
        a.download = `agymate-recap-${state.preset}.png`;
        document.body.appendChild(a);
        a.click();
        a.remove();
        setTimeout(() => URL.revokeObjectURL(url), 1000);
        showStatus('PNG 复盘卡片已下载', 'ok');
      } catch (e) {
        showStatus('生成 PNG 失败：' + humanizeError(e), 'err');
      }
    });
    $('recap-copy-png')?.addEventListener('click', async () => {
      try {
        const blob = await svgToPngBlob(buildRecapSVG());
        if (navigator.clipboard && typeof ClipboardItem !== 'undefined') {
          await navigator.clipboard.write([new ClipboardItem({ 'image/png': blob })]);
          showStatus('复盘卡片已复制到剪贴板', 'ok');
        } else {
          const url = URL.createObjectURL(blob);
          const a = document.createElement('a');
          a.href = url;
          a.download = `agymate-recap-${state.preset}.png`;
          document.body.appendChild(a);
          a.click();
          a.remove();
          setTimeout(() => URL.revokeObjectURL(url), 1000);
          showStatus('当前浏览器不支持直接复制图片，已改为下载 PNG', 'ok');
        }
      } catch (e) {
        showStatus('复制图片失败：' + humanizeError(e), 'err');
      }
    });

    window.addEventListener('hashchange', () => {
      const parsed = parseHashRoute();
      if (!parsed) return;
      if (parsed.view === 'telemetry') {
        state.telWs = parsed.workspace || 'all';
        syncFieldLabel('tel-ws-filter');
      } else if (parsed.view === 'sessions') {
        state.searchWs = parsed.workspace || 'all';
        syncFieldLabel('session-search-ws');
      }
      switchView(parsed.view, { fromHash: true });
    });

    // 总览页单账号快捷复制交接简报
    $('btn-overview-handoff')?.addEventListener('click', (e) => {
      copyLatestHandoff(e.currentTarget);
    });

    // 会话检索提交（防中文 IME 组字误提交）
    let sessionSearchComposing = false;
    const sessionSearchInput = $('session-search-input');
    sessionSearchInput?.addEventListener('compositionstart', () => { sessionSearchComposing = true; });
    sessionSearchInput?.addEventListener('compositionend', () => { sessionSearchComposing = false; });
    sessionSearchInput?.addEventListener('keydown', (e) => {
      if (e.key === 'Enter' && (sessionSearchComposing || e.isComposing || e.keyCode === 229)) {
        e.preventDefault();
      }
    });
    $('session-search-form').addEventListener('submit', (e) => {
      e.preventDefault();
      if (sessionSearchComposing) return;
      loadSessions(true);
    });
    $('session-load-more')?.addEventListener('click', () => loadSessions(false));
    $('session-export-digest')?.addEventListener('click', () => exportSelectedSessions('digest'));
    $('session-export-handoff')?.addEventListener('click', () => exportSelectedSessions('handoff'));

    // 体检页操作
    $('btn-doctor-rescan')?.addEventListener('click', async () => {
      const btn = $('btn-doctor-rescan');
      if (btn) btn.disabled = true;
      showStatus('正在重新执行环境体检…', 'busy');
      try {
        await loadDoctor(true);
      } finally {
        if (btn) btn.disabled = false;
      }
    });

    $('btn-doctor-fix')?.addEventListener('click', async () => {
      const btn = $('btn-doctor-fix');
      if (btn) btn.disabled = true;
      showStatus('正在执行安全修复…', 'busy');
      try {
        const res = await api('/api/doctor/fix', { method: 'POST', body: '{}' });
        state.doctor = res.doctor;
        renderDoctor();
        const fixedList = res.fix?.fixed || [];
        showStatus(fixedList.length ? `修复完成：${fixedList.join('、')}` : '环境检查无异常，无需变更', 'ok');
      } catch (e) {
        showStatus('修复失败：' + humanizeError(e), 'err');
      } finally {
        if (btn) btn.disabled = false;
      }
    });

    $('btn-doctor-cdp')?.addEventListener('click', async () => {
      const btn = $('btn-doctor-cdp');
      if (btn) btn.disabled = true;
      try {
        const res = await syncCDPNow();
        if (state.overview) state.overview.cdpTargets = res.targets;
        renderDoctor();
        showStatus(`窗口浮窗重注完成（共 ${(res.targets || []).length} 个窗口）`, 'ok');
      } catch (e) {
        showStatus('重注浮窗失败：' + humanizeError(e), 'err');
      } finally {
        if (btn) btn.disabled = false;
      }
    });

    // 本地缓存扫描与中文确认清理弹窗
    $('btn-cache-scan').addEventListener('click', async () => {
      await loadCache();
      showStatus('缓存目录扫描完成', 'ok');
    });

    $('btn-cache-clean').addEventListener('click', async () => {
      const keepCount = Math.max(1, Number($('cache-keep-input').value || 20));
      if (!state.cache || state.cache.keepCount !== keepCount) {
        await loadCache();
      }
      const sum = state.cache;
      const filtered = getFilteredCacheItems(sum?.items || []);
      const reclaimable = filtered.filter((it) => !it.protected);
      if (reclaimable.length === 0) {
        showStatus('暂无可清理的缓存', 'ok', 3000);
        return;
      }
      const estBytes = reclaimable.reduce((acc, it) => acc + Number(it.totalBytes || 0), 0);
      const scopeOpt = SELECT_DEFS['cache-inst-filter'].options.find((o) => o.value === state.cacheInst);
      const scopeLabel = (scopeOpt?.label || '全部账号').trim();

      openConfirmModal({
        title: '清理历史缓存',
        sub: scopeLabel,
        desc: '保留活跃及最近会话，仅移除早期闲置缓存，清理后不可恢复。',
        tone: 'danger',
        danger: true,
        okLabel: '清理',
        busyLabel: '清理中…',
        meta: [
          { k: '范围', v: scopeLabel },
          { k: '保留', v: `最近 ${keepCount} 条` },
          { k: '将清理', v: `${reclaimable.length} 条`, cls: 'warn' },
          { k: '释放空间', v: fmtBytes(estBytes), cls: 'danger' },
        ],
        onConfirm: async () => {
          const res = await api('/api/cache/clean', {
            method: 'POST',
            body: JSON.stringify({ keepCount, instance: state.cacheInst }),
          });
          state.cache = res.scan;
          renderCache();
          showStatus(`清理完成 · 已移除 ${res.cleaned?.deletedCount || 0} 条缓存，释放 ${fmtBytes(res.cleaned?.freedBytes || 0)}`, 'ok', 4000);
        },
      });
    });

    // 系统设置页测试推送与保存
    $('btn-tg-test').addEventListener('click', async () => {
      const btn = $('btn-tg-test');
      btn.disabled = true;
      try {
        await api('/api/notify/test', {
          method: 'POST',
          body: JSON.stringify({
            channel: 'telegram',
            botToken: $('cfg-tg-token').value.trim(),
            chatId: $('cfg-tg-chatid').value.trim(),
          }),
        });
        showStatus('测试通知已发送，请检查接收会话', 'ok');
      } catch (e) {
        showStatus('发送测试通知失败：' + humanizeError(e), 'err');
      } finally {
        btn.disabled = false;
      }
    });

    $('btn-wh-test')?.addEventListener('click', async () => {
      const btn = $('btn-wh-test');
      btn.disabled = true;
      try {
        await api('/api/notify/test', {
          method: 'POST',
          body: JSON.stringify({
            channel: 'webhook',
            webhookUrl: $('cfg-wh-url').value.trim(),
            webhookFormat: state.cfgWhFormat || 'auto',
            webhookSecret: $('cfg-wh-secret').value.trim(),
          }),
        });
        showStatus('Webhook 测试推送已发送', 'ok');
      } catch (e) {
        showStatus('Webhook 测试失败：' + humanizeError(e), 'err');
      } finally {
        btn.disabled = false;
      }
    });

    $('btn-cfg-reset')?.addEventListener('click', () => loadConfig(true));

    $('settings-form').addEventListener('submit', async (e) => {
      e.preventDefault();
      const saveBtn = $('btn-cfg-save');
      setBtnBusy(saveBtn, true, '保存中…');
      const base = state.config || {};
      const next = {
        ...base,
        language: state.cfgLang || 'auto',
        contextWarnPct: numOr('cfg-warn-ctx', 80),
        quotaWarnPct: numOr('cfg-warn-quota', 20),
        cdp: {
          enabled: getSwitch('cfg-cdp-enabled'),
          windowHud: getSwitch('cfg-cdp-hud'),
          hudPosition: state.cdpPos || 'top-right',
          hudInstances: $('cfg-cdp-insts').value.split(',').map((s) => s.trim()).filter(Boolean),
        },
        telegram: {
          enabled: getSwitch('cfg-tg-enabled'),
          botToken: $('cfg-tg-token').value.trim(),
          chatId: $('cfg-tg-chatid').value.trim(),
          notifyOnStop: getSwitch('cfg-tg-stop'),
          notifyOnError: getSwitch('cfg-tg-err'),
          notifyMinDurationSec: numOr('cfg-tg-mindur', 60),
          notifyOnStuckSec: numOr('cfg-tg-stuck', 45),
          notifyLowQuota: getSwitch('cfg-tg-lowq'),
          notifyQuotaRefill: getSwitch('cfg-tg-refill'),
        },
        webhook: {
          enabled: getSwitch('cfg-wh-enabled'),
          url: $('cfg-wh-url')?.value.trim() || '',
          format: state.cfgWhFormat || 'auto',
          secret: $('cfg-wh-secret')?.value.trim() || '',
        },
        pricing: {
          mode: state.cfgPriceMode,
          currency: state.cfgPriceCur,
          usdToCny: numOr('cfg-price-rate', 7.20),
          ultraMonthlyUsd: $('cfg-price-sub').value.trim() === '' ? 0 : Math.max(0, Number($('cfg-price-sub').value)),
        },
        paths: base.paths || {},
        colab: {
          enabled: getSwitch('cfg-colab-enabled'),
          cliPath: $('cfg-colab-cli').value.trim(),
          pollIntervalSec: numOr('cfg-colab-poll', 60),
          monthlyAllowance: numOr('cfg-colab-allowance', 2000),
          warnActiveMinutes: numOr('cfg-colab-warnmin', 30),
          lowBalanceCcu: numOr('cfg-colab-lowccu', 200),
        },
        dock: {
          enabled: getSwitch('cfg-dock-enabled'),
          stateDir: $('cfg-dock-statedir')?.value.trim() || '',
          parentRoots: base.dock?.parentRoots || [],
          maxIdlePerMount: numOr('cfg-dock-maxidle', 3),
          defaultTimeoutMin: numOr('cfg-dock-timeout', 15),
          autoRestart: getSwitch('cfg-dock-autorestart'),
          notifyOnDone: getSwitch('cfg-dock-ndone'),
          notifyOnAttention: getSwitch('cfg-dock-nattn'),
          notifyOnFailure: getSwitch('cfg-dock-nfail'),
        },
      };
      try {
        state.config = await api('/api/config', { method: 'PUT', body: JSON.stringify(next) });
        if (window.AgyI18n) {
          window.AgyI18n.setPreference(next.language || 'auto', { persist: true });
        }
        showStatus('系统设置已保存生效', 'ok');
        document.querySelectorAll('#view-settings .list').forEach(flashEl);
        loadOverview(false);
      } catch (err) {
        showStatus('保存设置失败：' + humanizeError(err), 'err');
      } finally {
        setBtnBusy(saveBtn, false);
      }
    });

    // 子代理（GeminiDock）操作事件绑定
    $('dock-radar-host')?.addEventListener('click', async (e) => {
      const btn = e.target.closest('button[data-dock-radar-act]');
      if (!btn) return;
      const act = btn.dataset.dockRadarAct;
      if (act === 'open') {
        switchView('dock');
      } else if (act === 'resume') {
        setBtnBusy(btn, true, '恢复中…');
        try {
          await api('/api/dock/resume', { method: 'POST' });
          showStatus('已解除子代理停工熔断', 'ok');
          loadOverview(false);
        } catch (err) {
          showStatus('恢复失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      }
    });
    $('geminidock-fleet-host')?.addEventListener('click', (e) => {
      const btn = e.target.closest('button[data-fleet-act]');
      if (!btn) return;
      if (btn.dataset.fleetAct === 'open') {
        switchView('dock');
      }
    });
    $('dock-fleet-meta')?.addEventListener('click', (e) => {
      const btn = e.target.closest('button[data-fleet-act]');
      if (!btn) return;
      if (btn.dataset.fleetAct === 'refresh') {
        loadGeminiDockFleet(true);
      }
    });
    $('dock-cp-tabs')?.addEventListener('click', (e) => {
      const tabBtn = e.target.closest('button[data-dcptab]');
      if (!tabBtn) return;
      setDockCpTab(tabBtn.dataset.dcptab);
    });
    $('btn-dock-cp-refresh')?.addEventListener('click', () => {
      loadGeminiDockFleet(true);
      loadDockControlPlane(true);
    });
    $('dock-cp-guardian')?.addEventListener('click', async (e) => {
      const btn = e.target.closest('button[data-guardian-act]');
      if (!btn) return;
      const act = btn.dataset.guardianAct;
      if (act === 'install') {
        setBtnBusy(btn, true, '安装中…');
        try {
          await api('/api/geminidock/guardian/install', { method: 'POST', body: '{}' });
          showStatus('Guardian 已安装并启动', 'ok');
          await Promise.all([loadDockGuardian(true), loadGeminiDockFleet(true)]);
        } catch (err) {
          showStatus('安装 Guardian 失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      } else if (act === 'uninstall') {
        openConfirmModal({
          title: '卸载 Guardian 守护进程',
          desc: '将停止并移除 Guardian 后台审批守护进程，之后所有卡片需手动审批。',
          danger: true,
          okLabel: '确认卸载',
          onConfirm: async () => {
            setBtnBusy(btn, true, '卸载中…');
            try {
              await api('/api/geminidock/guardian/uninstall', { method: 'POST', body: '{}' });
              showStatus('Guardian 已卸载', 'ok');
              await Promise.all([loadDockGuardian(true), loadGeminiDockFleet(true)]);
            } finally {
              setBtnBusy(btn, false);
            }
          },
        });
      } else if (act === 'mode') {
        const nextMode = btn.dataset.mode;
        if (!nextMode) return;
        btn.disabled = true;
        try {
          await api('/api/geminidock/guardian/mode', {
            method: 'POST',
            body: JSON.stringify({ mode: nextMode }),
          });
          showStatus(`Guardian 模式已切换为 ${nextMode}`, 'ok');
          await Promise.all([loadDockGuardian(true), loadGeminiDockFleet(true)]);
        } catch (err) {
          showStatus('切换 Guardian 模式失败：' + humanizeError(err), 'err');
        } finally {
          btn.disabled = false;
        }
      } else if (act === 'approve-all') {
        setBtnBusy(btn, true, '审批中…');
        try {
          const res = await api('/api/geminidock/guardian/approve-all', {
            method: 'POST',
            body: JSON.stringify({ dryRun: false }),
          });
          const cnt = Number(res?.approved ?? res?.count ?? 0);
          showStatus(cnt > 0 ? `已审批当前 ${cnt} 张卡片` : '已执行当前卡片审批', 'ok');
          await Promise.all([loadDockGuardian(true), loadGeminiDockFleet(true)]);
        } catch (err) {
          showStatus('审批当前卡片失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      } else if (act === 'gc-preview') {
        setBtnBusy(btn, true, '预览中…');
        try {
          const res = await api('/api/geminidock/gc', {
            method: 'POST',
            body: JSON.stringify({ maxAgeHours: 6, keep: 15, dryRun: true }),
          });
          state.dockGcResult = Object.assign({ _dryRun: true }, res || {});
          renderDockGuardianPane();
          showStatus('已生成 GC 清理预览', 'ok');
        } catch (err) {
          showStatus('GC 预览失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      } else if (act === 'gc-exec') {
        openConfirmModal({
          title: '执行 GeminiDock 归档 GC',
          desc: '将按默认策略（保留最近 15 条，清理超过 6 小时的旧归档）执行真实清理。',
          danger: true,
          okLabel: '执行清理',
          onConfirm: async () => {
            setBtnBusy(btn, true, '清理中…');
            try {
              const res = await api('/api/geminidock/gc', {
                method: 'POST',
                body: JSON.stringify({ maxAgeHours: 6, keep: 15, dryRun: false }),
              });
              state.dockGcResult = Object.assign({ _dryRun: false }, res || {});
              renderDockGuardianPane();
              showStatus('GC 清理已完成', 'ok');
              loadDockConversations(true);
              loadGeminiDockFleet(true);
            } finally {
              setBtnBusy(btn, false);
            }
          },
        });
      }
    });
    $('dock-cp-conversations')?.addEventListener('click', (e) => {
      const btn = e.target.closest('button[data-conv-act]');
      if (!btn) return;
      const act = btn.dataset.convAct;
      if (act === 'filter') {
        state.dockConvFilter = btn.dataset.filter || 'all';
        renderDockConversationsPane();
      } else if (act === 'refresh') {
        loadDockConversations(true);
      } else if (act === 'toggle-preview') {
        const key = btn.dataset.key || '';
        if (!key) return;
        state.dockConvExpanded[key] = !state.dockConvExpanded[key];
        renderDockConversationsPane();
      } else if (act === 'cancel') {
        const id = btn.dataset.id || '';
        if (!id) return;
        openConfirmModal({
          title: '取消活跃任务',
          sub: id,
          desc: '将向 GeminiDock 发送取消指令以中止该活跃任务。',
          danger: true,
          okLabel: '确认取消',
          onConfirm: async () => {
            await api(`/api/geminidock/tasks/${encodeURIComponent(id)}/cancel`, { method: 'POST', body: '{}' });
            showStatus(`已取消任务 (${id})`, 'ok');
            loadDockConversations(true);
            loadGeminiDockFleet(true);
          },
        });
      } else if (act === 'steer') {
        const id = btn.dataset.id || '';
        if (!id) return;
        openDetailModal({
          title: '运行中纠偏指令',
          sub: `任务 ${id}`,
          bodyHtml: `
            <div class="dock-brief-block" style="border-top:none;padding:0">
              <label class="label" for="dock-cp-steer-input">输入新的纠偏或补充指令</label>
              <textarea id="dock-cp-steer-input" class="dock-textarea" rows="5" placeholder="例如：聚焦修复测试失败，忽略无关文件。"></textarea>
            </div>
          `,
          actions: [
            {
              label: '发送纠偏',
              cls: 'primary',
              closeOnDone: true,
              onClick: async () => {
                const msg = $('dock-cp-steer-input')?.value.trim() || '';
                if (!msg) {
                  showStatus('纠偏内容不能为空', 'warn');
                  $('dock-cp-steer-input')?.focus();
                  return false;
                }
                await api(`/api/geminidock/tasks/${encodeURIComponent(id)}/steer`, {
                  method: 'POST',
                  body: JSON.stringify({ message: msg }),
                });
                showStatus('已发送纠偏指令', 'ok');
                loadDockConversations(true);
                loadGeminiDockFleet(true);
              },
            },
          ],
        });
      }
    });
    $('dock-cp-skills')?.addEventListener('input', (e) => {
      if (e.target && e.target.id === 'dock-skills-search' && !e.isComposing) {
        state.dockSkillsQuery = e.target.value || '';
        renderDockSkillsListOnly();
      }
    });
    $('dock-cp-skills')?.addEventListener('compositionend', (e) => {
      if (e.target && e.target.id === 'dock-skills-search') {
        state.dockSkillsQuery = e.target.value || '';
        renderDockSkillsListOnly();
      }
    });
    $('dock-cp-skills')?.addEventListener('click', (e) => {
      const filterBtn = e.target.closest('button[data-skill-filter]');
      if (filterBtn) {
        state.dockSkillsFilter = filterBtn.dataset.skillFilter || 'all';
        renderDockSkillsPane();
        return;
      }
      const actBtn = e.target.closest('button[data-skill-act]');
      if (actBtn && actBtn.dataset.skillAct === 'refresh') {
        loadDockSkills(true);
        return;
      }
      const copyBtn = e.target.closest('button[data-skill-copy]');
      if (copyBtn) {
        const p = copyBtn.dataset.skillCopy || '';
        if (p) copyText(p, 'Skill 路径');
      }
    });
    $('btn-dock-check')?.addEventListener('click', () => loadDock(true));
    $('btn-dock-dispatch')?.addEventListener('click', () => openDockDispatchModal());
    $('btn-dock-prepare')?.addEventListener('click', () => openDockPrepareModal());

    $('btn-dock-connect')?.addEventListener('click', async () => {
      const dir = $('dock-connect-dir')?.value.trim();
      if (!dir) {
        showStatus('请输入要关联的父目录路径', 'warn');
        return;
      }
      const btn = $('btn-dock-connect');
      setBtnBusy(btn, true, '关联中…');
      try {
        const res = await api('/api/dock/connect-folder', { method: 'POST', body: JSON.stringify({ dir }) });
        state.dock = res.dock || state.dock;
        $('dock-connect-dir').value = '';
        renderDock();
        showStatus('父目录已关联就绪', 'ok');
      } catch (err) {
        showStatus('关联目录失败：' + humanizeError(err), 'err');
      } finally {
        setBtnBusy(btn, false);
      }
    });

    $('dock-alert-banner')?.addEventListener('click', async (e) => {
      const btn = e.target.closest('button[data-dock-banner]');
      if (!btn) return;
      const act = btn.dataset.dockBanner;
      if (act === 'recheck') {
        loadDock(true);
      } else if (act === 'resume') {
        setBtnBusy(btn, true, '恢复中…');
        try {
          const res = await api('/api/dock/resume', { method: 'POST' });
          state.dock = res.dock || state.dock;
          renderDock();
          showStatus('已解除停工熔断', 'ok');
        } catch (err) {
          showStatus('恢复失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      } else if (act === 'build-helper') {
        setBtnBusy(btn, true, '编译中…');
        try {
          const res = await api('/api/dock/build-helper', { method: 'POST' });
          state.dock = res.dock || state.dock;
          renderDock();
          showStatus('内置 Swift 助手编译完成', 'ok');
        } catch (err) {
          showStatus('编译失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      }
    });

    $('dock-folders-list')?.addEventListener('click', (e) => {
      const btn = e.target.closest('button[data-dock-folder-act]');
      if (!btn) return;
      const act = btn.dataset.dockFolderAct;
      const dir = btn.dataset.dir || '';
      if (act === 'prepare') openDockPrepareModal(dir);
      else if (act === 'dispatch') openDockDispatchModal({ dir });
    });

    $('dock-pool-list')?.addEventListener('click', async (e) => {
      const btn = e.target.closest('button[data-dock-slot-act]');
      if (!btn) return;
      const act = btn.dataset.dockSlotAct;
      const cid = btn.dataset.cid || '';
      const dir = btn.dataset.dir || '';
      if (act === 'followup') {
        openDockDispatchModal({ dir, convId: cid });
      } else if (act === 'reset') {
        setBtnBusy(btn, true, '释放中…');
        try {
          const res = await api(`/api/dock/pool/${encodeURIComponent(cid)}/reset`, { method: 'POST' });
          state.dock = res.dock || state.dock;
          renderDock();
          showStatus(`槽位 ${cid} 已释放回池`, 'ok');
        } catch (err) {
          showStatus('释放失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      } else if (act === 'remove') {
        setBtnBusy(btn, true, '移除中…');
        try {
          const res = await api(`/api/dock/pool/${encodeURIComponent(cid)}/remove`, { method: 'POST' });
          state.dock = res.dock || state.dock;
          renderDock();
          showStatus(`槽位 ${cid} 已移出复用池`, 'ok');
        } catch (err) {
          showStatus('移除失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      }
    });

    $('dock-tasks-list')?.addEventListener('click', (e) => {
      const btn = e.target.closest('button[data-dock-task-act]');
      if (!btn) return;
      const act = btn.dataset.dockTaskAct;
      const tid = btn.dataset.tid || '';
      const cid = btn.dataset.cid || '';
      const dir = btn.dataset.dir || '';
      if (act === 'view') {
        openDockTaskResult(tid);
      } else if (act === 'followup') {
        openDockDispatchModal({ dir, convId: cid });
      } else if (act === 'stop') {
        openConfirmModal({
          title: '停止子代理任务',
          sub: tid,
          desc: '将向 Gemini.app 发送停止指令并释放对应会话槽位，已落盘的中间结果会保留在 .gemini-task 目录中。',
          danger: true,
          okLabel: '确认停止',
          onConfirm: async () => {
            const res = await api(`/api/dock/tasks/${encodeURIComponent(tid)}/stop`, {
              method: 'POST',
              body: JSON.stringify({ convId: cid }),
            });
            state.dock = res.dock || state.dock;
            renderDock();
            showStatus(`已发送停止指令 (${tid})`, 'ok');
          },
        });
      } else if (act === 'steer') {
        openDetailModal({
          title: '运行中插话改派',
          sub: `任务 ${tid}`,
          bodyHtml: `
            <div class="dock-brief-block" style="border-top:none;padding:0">
              <label class="label" for="dock-steer-input">输入新的修正或改派指令</label>
              <textarea id="dock-steer-input" class="dock-textarea" rows="5" placeholder="例如：跳过文档修改，优先补齐单元测试并跑通 go test。"></textarea>
            </div>
          `,
          actions: [
            {
              label: '发送插话指令',
              cls: 'primary',
              closeOnDone: true,
              onClick: async () => {
                const msg = $('dock-steer-input')?.value.trim() || '';
                if (!msg) {
                  showStatus('插话内容不能为空', 'warn');
                  $('dock-steer-input')?.focus();
                  return false;
                }
                await api(`/api/dock/tasks/${encodeURIComponent(tid)}/steer`, {
                  method: 'POST',
                  body: JSON.stringify({ convId: cid, message: msg }),
                });
                showStatus('已下发中途插话指令', 'ok');
                loadDock(false);
              },
            },
          ],
        });
      }
    });

    // 派发模态框事件
    $('dd-close-btn')?.addEventListener('click', () => closeModal($('dock-dispatch-modal')));
    $('dd-cancel-btn')?.addEventListener('click', () => closeModal($('dock-dispatch-modal')));
    $('dd-check-mount')?.addEventListener('click', async () => {
      const dir = $('dd-dir')?.value.trim();
      if (!dir) return;
      const hint = $('dd-mount-hint');
      hint.hidden = false;
      hint.textContent = '校验挂载中…';
      try {
        const res = await api('/api/dock/resolve-mount', { method: 'POST', body: JSON.stringify({ dir }) });
        const r = res.result || {};
        if (r.folder_mode === 'exact' || r.folder_mode === 'parent') {
          hint.textContent = `✓ 已命中（${r.folder_mode}）→ ${r.mount_dir}`;
        } else {
          hint.textContent = '⚠ 未在当前账号的已连接父目录内，请先关联父目录';
        }
      } catch (err) {
        hint.textContent = '校验失败：' + humanizeError(err);
      }
    });
    $('dock-dispatch-form')?.addEventListener('submit', async (e) => {
      e.preventDefault();
      const errBox = $('dd-error');
      const submitBtn = $('dd-submit-btn');
      errBox.hidden = true;
      const body = {
        dir: $('dd-dir').value.trim(),
        briefText: $('dd-brief').value,
        convId: $('dd-conv-id').value.trim(),
        convTitle: $('dd-conv-title').value.trim(),
        timeoutMin: Number($('dd-timeout').value || 15),
        qualityGate: getSwitch('dd-quality-gate'),
        allowFolderMenu: getSwitch('dd-allow-menu'),
      };
      setBtnBusy(submitBtn, true, '派发中…');
      try {
        const res = await api('/api/dock/dispatch', { method: 'POST', body: JSON.stringify(body) });
        state.dock = res.dock || state.dock;
        closeModal($('dock-dispatch-modal'));
        renderDock();
        showStatus(`后台任务已入队 (${res.taskId || 'ok'})`, 'ok');
      } catch (err) {
        errBox.textContent = humanizeError(err);
        errBox.hidden = false;
      } finally {
        setBtnBusy(submitBtn, false);
      }
    });

    // 预建槽位模态框事件
    $('dp-close-btn')?.addEventListener('click', () => closeModal($('dock-prepare-modal')));
    $('dp-cancel-btn')?.addEventListener('click', () => closeModal($('dock-prepare-modal')));
    $('dock-prepare-form')?.addEventListener('submit', async (e) => {
      e.preventDefault();
      const errBox = $('dp-error');
      const submitBtn = $('dp-submit-btn');
      errBox.hidden = true;
      setBtnBusy(submitBtn, true, '预建中…');
      try {
        const res = await api('/api/dock/pool/prepare', {
          method: 'POST',
          body: JSON.stringify({
            dir: $('dp-dir').value.trim(),
            count: Number($('dp-count').value || 2),
          }),
        });
        state.dock = res.dock || state.dock;
        closeModal($('dock-prepare-modal'));
        renderDock();
        showStatus(`已预建 ${(res.created || []).length} 个复用槽位`, 'ok');
      } catch (err) {
        errBox.textContent = humanizeError(err);
        errBox.hidden = false;
      } finally {
        setBtnBusy(submitBtn, false);
      }
    });

    // ---- Colab 云算力工作台事件 ----
    $('btn-colab-wb-check')?.addEventListener('click', () => loadColabWorkbench(true));
    $('btn-colab-wb-login')?.addEventListener('click', (e) => openColabBindPop(e.currentTarget));
    $('btn-colab-vm-start')?.addEventListener('click', () => openColabStartModal());
    $('btn-colab-wb-nuke')?.addEventListener('click', () => {
      openConfirmModal({
        title: '一键强制清场所有活跃 Colab VM？',
        desc: '将立即销毁所有绑定账号下正在运行的云端 Colab GPU 实例（含孤儿实例），停止 CCU 计费。',
        okLabel: '确认清场',
        danger: true,
        onConfirm: async () => {
          await api('/api/colab/nuke', { method: 'POST', body: '{}' });
          showStatus('Colab 云端实例已全部清场', 'ok');
          loadColabWorkbench(true);
          loadOverview(true);
        },
      });
    });

    $('btn-cw-inspect')?.addEventListener('click', async () => {
      const repo = $('cw-repo')?.value.trim() || '';
      if (!repo) {
        showStatus('请先输入 Hugging Face 仓库名（如 unsloth/Qwen3-30B-A3B-GGUF）', 'warn');
        return;
      }
      const btn = $('btn-cw-inspect');
      setBtnBusy(btn, true, '检测中…');
      try {
        const headers = {};
        const tok = $('cw-hftoken')?.value.trim();
        if (tok) headers['X-HF-Token'] = tok;
        const res = await api(`/api/colab/hf/inspect?repo=${encodeURIComponent(repo)}`, { headers });
        state.colabInspect = res.inspection || null;
        renderColabInspectBox();
        showStatus(`已解析 ${res.inspection?.variants?.length || 0} 个 GGUF 量化档位`, 'ok');
      } catch (err) {
        showStatus('检测仓库失败：' + humanizeError(err), 'err');
      } finally {
        setBtnBusy(btn, false);
      }
    });

    $('colab-deploy-form')?.addEventListener('submit', async (e) => {
      e.preventDefault();
      const btn = $('btn-cw-deploy');
      setBtnBusy(btn, true, '提交中…');
      try {
        const body = {
          repo: $('cw-repo').value.trim(),
          gpu: state.cwGpu || 'L4',
          quant: $('cw-quant').value.trim() || 'auto',
          minVramGib: Number($('cw-min-vram').value || 0),
          localPort: Number($('cw-local-port').value || 0),
          maxHours: Number($('cw-max-hours').value || 4),
          idleTimeoutMin: Number($('cw-idle-min').value || 30),
          spendingCapCcu: Number($('cw-spend-cap').value || 0),
          ctx: Number($('cw-ctx')?.value || 0),
          alias: $('cw-alias')?.value.trim() || '',
          session: $('cw-session')?.value.trim() || '',
          apiKey: $('cw-apikey')?.value.trim() || '',
          hfToken: $('cw-hftoken')?.value.trim() || '',
        };
        const res = await api('/api/colab/deploy', { method: 'POST', body: JSON.stringify(body) });
        state.colabWB = res.workbench || state.colabWB;
        renderColabWorkbench();
        showStatus(`已提交云端模型部署 (${res.deployment?.id || 'ok'})，进度将实时推送`, 'ok');
      } catch (err) {
        showStatus('提交部署失败：' + humanizeError(err), 'err');
      } finally {
        setBtnBusy(btn, false);
      }
    });

    $('colab-tunnel-form')?.addEventListener('submit', async (e) => {
      e.preventDefault();
      const btn = $('btn-ct-start');
      setBtnBusy(btn, true, '开启中…');
      try {
        const res = await api('/api/colab/tunnels/start', {
          method: 'POST',
          body: JSON.stringify({
            session: $('ct-session').value.trim(),
            remotePort: Number($('ct-remote').value || 8000),
            localPort: Number($('ct-local').value || 0),
          }),
        });
        state.colabWB = res.workbench || state.colabWB;
        renderColabWorkbench();
        showStatus(`回环隧道已开启：${res.tunnel?.localUrl || 'ok'}`, 'ok');
      } catch (err) {
        showStatus('开启转发失败：' + humanizeError(err), 'err');
      } finally {
        setBtnBusy(btn, false);
      }
    });

    $('colab-notebook-form')?.addEventListener('submit', async (e) => {
      e.preventDefault();
      const btn = $('btn-nb-run');
      setBtnBusy(btn, true, '提交中…');
      try {
        const res = await api('/api/colab/notebook/run', {
          method: 'POST',
          body: JSON.stringify({
            notebookUrl: $('nb-url').value.trim(),
            parametersJson: $('nb-params').value.trim(),
            gpu: state.nbGpu || 'T4',
          }),
        });
        state.colabWB = res.workbench || state.colabWB;
        renderColabWorkbench();
        showStatus(`离线 Notebook 作业已提交 (${res.deployment?.id || 'ok'})`, 'ok');
      } catch (err) {
        showStatus('提交 Notebook 失败：' + humanizeError(err), 'err');
      } finally {
        setBtnBusy(btn, false);
      }
    });

    $('view-colab')?.addEventListener('click', async (e) => {
      if (e.target.closest('[data-cw-recheck]')) {
        loadColabWorkbench(true);
        return;
      }
      const presetBtn = e.target.closest('[data-cw-preset-repo]');
      if (presetBtn) {
        $('cw-repo').value = presetBtn.dataset.cwPresetRepo || '';
        if (presetBtn.dataset.cwPresetGpu) {
          state.cwGpu = presetBtn.dataset.cwPresetGpu;
          syncFieldLabel('cw-gpu');
        }
        if ($('cw-min-vram')) $('cw-min-vram').value = presetBtn.dataset.cwPresetVram || '0';
        if ($('cw-ctx')) $('cw-ctx').value = presetBtn.dataset.cwPresetCtx || '0';
        showStatus(`已填充预置模型 ${presetBtn.dataset.cwPresetRepo}`, 'ok');
        return;
      }
      const extBtn = e.target.closest('[data-open-ext]');
      if (extBtn) {
        openExternalLink(extBtn.dataset.openExt);
        return;
      }
      const depStop = e.target.closest('[data-cw-dep-stop]');
      if (depStop) {
        const depId = depStop.dataset.cwDepStop;
        openConfirmModal({
          title: '停止部署并释放云端 GPU？',
          desc: `将先关闭本地 SSH 隧道，再释放部署 ${depId} 关联的 Colab VM 停止计费。`,
          okLabel: '确认停止',
          danger: true,
          onConfirm: async () => {
            const res = await api(`/api/colab/deploy/${encodeURIComponent(depId)}/stop`, {
              method: 'POST',
              body: JSON.stringify({ stopSession: true }),
            });
            state.colabWB = res.workbench || state.colabWB;
            renderColabWorkbench();
            showStatus('部署与关联 VM 已释放', 'ok');
          },
        });
        return;
      }
      const extSess = e.target.closest('[data-cw-sess-extend]');
      if (extSess) {
        const name = extSess.dataset.cwSessExtend;
        setBtnBusy(extSess, true, '续时中…');
        try {
          const res = await api(`/api/colab/sessions/${encodeURIComponent(name)}/extend`, {
            method: 'POST',
            body: JSON.stringify({ addHours: 2 }),
          });
          state.colabWB = res.workbench || state.colabWB;
          renderColabWorkbench();
          showStatus(`已为 ${name} 延长看门狗 +2h`, 'ok');
        } catch (err) {
          showStatus('续时失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(extSess, false);
        }
        return;
      }
      const fwdSess = e.target.closest('[data-cw-sess-fwd]');
      if (fwdSess) {
        const name = fwdSess.dataset.cwSessFwd;
        if ($('ct-session')) {
          $('ct-session').value = name;
          $('ct-session').focus();
        }
        return;
      }
      const stopSess = e.target.closest('[data-cw-sess-stop]');
      if (stopSess) {
        const name = stopSess.dataset.cwSessStop;
        openConfirmModal({
          title: `释放 Colab VM「${name}」？`,
          desc: '将先关闭所有关联回环隧道，再释放云端运行时停止计费。',
          okLabel: '立即释放',
          danger: true,
          onConfirm: async () => {
            const res = await api(`/api/colab/sessions/${encodeURIComponent(name)}/stop`, { method: 'POST', body: '{}' });
            state.colabWB = res.workbench || state.colabWB;
            renderColabWorkbench();
            showStatus(`VM ${name} 已停止计费`, 'ok');
          },
        });
        return;
      }
      const tunStop = e.target.closest('[data-cw-tun-stop]');
      if (tunStop) {
        const tid = tunStop.dataset.cwTunStop;
        setBtnBusy(tunStop, true, '关闭中…');
        try {
          const res = await api(`/api/colab/tunnels/${encodeURIComponent(tid)}/stop`, { method: 'POST', body: '{}' });
          state.colabWB = res.workbench || state.colabWB;
          renderColabWorkbench();
          showStatus('本地回环隧道已关闭', 'ok');
        } catch (err) {
          showStatus('关闭隧道失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(tunStop, false);
        }
      }
    });

    $('cs-close-btn')?.addEventListener('click', () => closeModal($('colab-start-modal')));
    $('cs-cancel-btn')?.addEventListener('click', () => closeModal($('colab-start-modal')));
    $('colab-start-form')?.addEventListener('submit', async (e) => {
      e.preventDefault();
      const errBox = $('cs-error');
      const submitBtn = $('cs-submit-btn');
      errBox.hidden = true;
      setBtnBusy(submitBtn, true, '分配 GPU 中…');
      try {
        const res = await api('/api/colab/sessions/start', {
          method: 'POST',
          body: JSON.stringify({
            name: $('cs-name').value.trim(),
            gpu: state.csGpu || 'L4',
            minVramGib: Number($('cs-min-vram').value || 0),
            highMem: getSwitch('cs-highmem'),
            maxHours: Number($('cs-max-hours').value || 4),
            idleTimeoutMin: Number($('cs-idle-min').value || 30),
            spendingCapCcu: Number($('cs-spend-cap').value || 0),
            balanceFloorCcu: Number($('cs-bal-floor').value || 0),
          }),
        });
        state.colabWB = res.workbench || state.colabWB;
        closeModal($('colab-start-modal'));
        renderColabWorkbench();
        showStatus(`GPU 会话 ${res.session?.name || ''} 已就绪`, 'ok');
      } catch (err) {
        errBox.textContent = humanizeError(err);
        errBox.hidden = false;
      } finally {
        setBtnBusy(submitBtn, false);
      }
    });

    // ---- Ultra 权益宝库事件 ----
    $('btn-perks-probe')?.addEventListener('click', async () => {
      const btn = $('btn-perks-probe');
      setBtnBusy(btn, true, '体检中…');
      try {
        const res = await api('/api/perks/probe', { method: 'POST', body: '{}' });
        state.perks = res.perks || state.perks;
        renderPerks();
        showStatus('已完成本机 gcloud 预算护栏、API Key 与第三方代理体检', 'ok');
      } catch (err) {
        showStatus('权益体检失败：' + humanizeError(err), 'err');
      } finally {
        setBtnBusy(btn, false);
      }
    });

    $('perks-apikey-form')?.addEventListener('submit', async (e) => {
      e.preventDefault();
      const raw = $('perks-apikey-input')?.value.trim() || '';
      if (!raw) {
        showStatus('请粘贴 GEMINI_API_KEY 后再保存', 'warn');
        return;
      }
      const btn = $('btn-perks-key-save');
      setBtnBusy(btn, true, '验活中…');
      try {
        const res = await api('/api/perks/apikey', {
          method: 'POST',
          body: JSON.stringify({ action: 'save', apiKey: raw, verifyNow: true }),
        });
        $('perks-apikey-input').value = '';
        state.perks = res.perks || state.perks;
        renderPerks();
        if (res.apiKey?.verified) {
          showStatus(`密钥已加密落盘 (0600) 且验活通过（${res.apiKey.modelCount} 个模型）`, 'ok');
        } else {
          showStatus('密钥已保存，但验活未通过：' + (res.apiKey?.error || '请检查 Key'), 'warn');
        }
      } catch (err) {
        showStatus('保存密钥失败：' + humanizeError(err), 'err');
      } finally {
        setBtnBusy(btn, false);
      }
    });

    $('btn-perks-key-verify')?.addEventListener('click', async () => {
      const btn = $('btn-perks-key-verify');
      setBtnBusy(btn, true, '验活中…');
      try {
        const res = await api('/api/perks/apikey/verify', { method: 'POST', body: '{}' });
        state.perks = res.perks || state.perks;
        renderPerks();
        if (res.ok) {
          showStatus(`GEMINI_API_KEY 验活通过 (${res.apiKey?.latencyMs || 0}ms)`, 'ok');
        } else {
          showStatus('验活未通过：' + (res.apiKey?.error || ''), 'warn');
        }
      } catch (err) {
        showStatus('验活失败：' + humanizeError(err), 'err');
      } finally {
        setBtnBusy(btn, false);
      }
    });

    $('btn-perks-key-clear')?.addEventListener('click', () => {
      openConfirmModal({
        title: '清除本地保存的 GEMINI_API_KEY？',
        desc: '将删除 ~/.config/agymate/gemini_api_key 文件（不会影响系统环境变量）。',
        okLabel: '确认清除',
        danger: true,
        onConfirm: async () => {
          const res = await api('/api/perks/apikey', { method: 'POST', body: JSON.stringify({ action: 'clear' }) });
          state.perks = res.perks || state.perks;
          renderPerks();
          showStatus('已清除本地保存的 GEMINI_API_KEY', 'ok');
        },
      });
    });

    $('view-perks')?.addEventListener('click', async (e) => {
      if (e.target.closest('#btn-perks-create-budget')) {
        const gc = state.perks?.gcloud || {};
        const targetBilling = gc.projectBillingAccount || gc.primaryBillingId || '';
        const amt = Math.round(gc.recommendedBudgetUsd || 95);
        openConfirmModal({
          title: `创建 $${amt} 防反薅预算告警？`,
          desc: `将调用本机 gcloud 在结算账号 ${targetBilling} 上创建 $${amt} USD 预算（50%/80%/95%/100% 触发告警，不限制服务但第一时间邮件预警）。`,
          okLabel: '立即创建',
          danger: false,
          onConfirm: async () => {
            const res = await api('/api/perks/budget-create', {
              method: 'POST',
              body: JSON.stringify({
                billingAccountId: targetBilling,
                projectId: gc.activeProject || '',
                amountUsd: amt,
              }),
            });
            state.perks = res.perks || state.perks;
            renderPerks();
            showStatus(`已在 GCP 创建 $${amt} 预算告警护栏`, 'ok');
          },
        });
        return;
      }
      const navBtn = e.target.closest('[data-perk-view]');
      if (navBtn) {
        switchView(navBtn.dataset.perkView);
        return;
      }
      const extBtn = e.target.closest('[data-open-ext]');
      if (extBtn) {
        openExternalLink(extBtn.dataset.openExt);
        return;
      }
      const chkBtn = e.target.closest('[data-perk-check]');
      if (chkBtn) {
        const key = chkBtn.dataset.perkCheck;
        const val = chkBtn.dataset.perkVal === '1';
        let body = {};
        if (key === 'gcp_current_month') body = { claimCurrentMonth: val };
        else if (key === 'auto_apply') body = { autoApplyEnabled: val };
        else if (key === 'prepay_activated') body = { prepayActivated: val };
        else body = { manualChecks: { [key]: val } };
        try {
          const res = await api('/api/perks/checkin', { method: 'POST', body: JSON.stringify(body) });
          state.perks = res.perks || state.perks;
          renderPerks();
          showStatus(val ? '已更新打卡状态' : '已取消标记', 'ok');
        } catch (err) {
          showStatus('更新状态失败：' + humanizeError(err), 'err');
        }
      }
    });

    // 新建隔离实例模态框提交（带防重复提交与内联中文错误反馈）
    $('create-profile-form').addEventListener('submit', async (e) => {
      e.preventDefault();
      if (isModalBusy()) return;
      const errBox = $('cp-error');
      const submitBtn = $('cp-submit-btn');
      const cancelBtn = $('cp-cancel-btn');
      const closeBtn = $('cp-close-btn');
      errBox.hidden = true;

      const nameVal = $('cp-name').value.trim();
      if (!/^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/.test(nameVal)) {
        errBox.textContent = '实例标识须以字母或数字开头，仅限字母、数字、点、下划线与连字符（最长 64 位）';
        errBox.hidden = false;
        $('cp-name').focus();
        return;
      }

      const body = {
        name: nameVal,
        description: $('cp-desc').value.trim(),
        linksPolicy: state.cpLinks,
        inheritFrom: state.cpInherit,
        inheritMcp: getSwitch('cp-mcp'),
        launch: getSwitch('cp-launch'),
      };

      setModalBusy(true);
      cancelBtn.disabled = true;
      closeBtn.disabled = true;
      setBtnBusy(submitBtn, true, '正在创建…');
      try {
        await api('/api/profiles/create', { method: 'POST', body: JSON.stringify(body) });
        setModalBusy(false);
        cancelBtn.disabled = false;
        closeBtn.disabled = false;
        setBtnBusy(submitBtn, false);
        closeCreateModal();
        $('create-profile-form').reset();
        setSwitch('cp-mcp', true);
        setSwitch('cp-launch', false);
        state.cpLinks = 'minimal';
        state.cpInherit = 'host';
        syncAllSelectLabels();
        showStatus(`隔离实例「${body.name}」已创建${body.launch ? '并正在启动' : ''}`, 'ok');
        loadOverview(true);
      } catch (err) {
        setModalBusy(false);
        cancelBtn.disabled = false;
        closeBtn.disabled = false;
        setBtnBusy(submitBtn, false);
        errBox.textContent = humanizeError(err);
        errBox.hidden = false;
      }
    });

    if (typeof ResizeObserver !== 'undefined') {
      const ro = new ResizeObserver(() => syncAllSegs(true));
      document.querySelectorAll('.segs').forEach((s) => ro.observe(s));
    }
  }

  function parseSSEKind(raw) {
    if (!raw) return 'overview';
    try {
      const parsed = JSON.parse(raw);
      return typeof parsed === 'string' ? parsed : 'overview';
    } catch {
      return String(raw).replace(/^"|"$/g, '').trim() || 'overview';
    }
  }

  function connectSSE() {
    const pill = $('sse-pill');
    const es = new EventSource('/api/events');
    es.addEventListener('connected', () => {
      pill.className = 'sse-dot-btn ok';
      syncSSEPillTooltip();
    });
    es.addEventListener('update', (ev) => {
      scheduleLiveRefresh(parseSSEKind(ev?.data));
    });
    es.onerror = () => {
      pill.className = 'sse-dot-btn err';
      syncSSEPillTooltip();
    };

    document.addEventListener('visibilitychange', () => {
      if (document.hidden) {
        clearDelayedOverviewTimers();
        if (sseRefreshTimer) {
          clearTimeout(sseRefreshTimer);
          sseRefreshTimer = null;
        }
        return;
      }
      flushPendingOnVisible(false);
    });
  }

  initThemeAndBridge();
  syncAllSelectLabels();
  wireEvents();
  requestAnimationFrame(() => syncAllSegs(true));
  connectSSE();
  loadOverview(false);
  if (qs.get('panel') !== '1') {
    api('/api/perks').then((p) => { state.perks = p; syncPerksNavBadge(p); }).catch(() => {});
  }
  const applyRouteFromHash = () => {
    const route = parseHashRoute();
    if (!route) return false;
    if (route.view === 'telemetry' && route.workspace) {
      state.telWs = route.workspace;
      syncFieldLabel('tel-ws-filter');
    } else if (route.view === 'sessions' && route.workspace) {
      state.searchWs = route.workspace;
      syncFieldLabel('session-search-ws');
    }
    switchView(route.view, { fromHash: true });
    if (route.action === 'create') {
      openCreateModal();
      syncHashRoute();
    }
    return true;
  };
  window.addEventListener('hashchange', applyRouteFromHash);
  if (!applyRouteFromHash() && qs.get('mode') === 'sidecar' && qs.get('conversationId')) {
    switchView('sessions');
  }
})();
