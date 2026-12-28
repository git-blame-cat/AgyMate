'use strict';

(function () {
  const NS = (window.__agymate = window.__agymate || {});
  const {
    $,
    esc,
    shellQuote,
    activeLocale,
    isEnglishUI,
    fmtTokens,
    fmtBytes,
    fmtMsShort,
    fmtMoney,
    fmtResetShort,
    fmtResetLeft,
    fmtDurationZh,
    fmtDockSec,
    fmtFleetDir,
    fmtDeadlineCountdown,
    fmtCpTime,
    localizeColabState,
    localizeUpdaterIssue,
    renderEmptyState,
    RING_C,
    renderRingItem,
    fleetModelBadge,
    fleetStatusBadge,
    renderFleetModelSplit,
  } = NS;
  const getState = () => NS.state || {};
  const getRenderFp = () => NS.renderFp || {};

function renderColabRadar(colab) {
  const idleHost = $('colab-radar-host');
  const urgentHost = $('colab-radar-urgent-host');
  if (!idleHost && !urgentHost) return;
  if (!colab || !colab.enabled) {
    if (getRenderFp().colabRadar !== 'off') {
      getRenderFp().colabRadar = 'off';
      if (idleHost) idleHost.innerHTML = '';
      if (urgentHost) urgentHost.innerHTML = '';
    }
    return;
  }

  const cards = Array.isArray(colab.accounts) && colab.accounts.length > 0
    ? colab.accounts
    : (colab.status === 'empty' || (!colab.ok && colab.status === 'missing_cli'))
      ? []
      : [colab];

  const poolBal = Number(colab.currentBalance || 0);
  const poolRate = Number(colab.consumptionRateHourly || 0);
  const poolBurning = Number(colab.assignmentsCount || 0) > 0 || poolRate > 0.01;
  const poolOrphan = Number(colab.orphanCount || 0) > 0;
  const isUrgent = poolBurning || poolOrphan;

  const colabFp = JSON.stringify([
    isUrgent ? 1 : 0,
    Math.round(poolBal * 10),
    Math.round(poolRate * 100),
    colab.assignmentsCount || 0,
    colab.orphanCount || 0,
    colab.status || '',
    colab.ok ? 1 : 0,
    cards.map((c) => [c.account, c.ok ? 1 : 0, c.status, Math.round((c.currentBalance || 0) * 10), c.assignmentsCount || 0, c.orphanCount || 0, c.activeMinutes || 0]),
  ]);
  if (getRenderFp().colabRadar === colabFp) return;
  getRenderFp().colabRadar = colabFp;

  // Essential First (Tone UI P0-03): When Colab is idle or needs re-auth, collapse into a quiet
  // 38px hairline bar below accounts so quota rings stay above the fold.
  if (!isUrgent) {
    if (urgentHost) urgentHost.innerHTML = '';
    if (!idleHost) return;
    const needReauth = cards.find((c) => !c.ok && (c.status === 'unauthenticated' || c.source === 'oauth'));
    const anyOk = cards.some((c) => c.ok);
    const statusBadge = needReauth
      ? '<span class="badge pill warn">需重连</span>'
      : anyOk
        ? `<span class="badge pill ok"><i class="b-dot"></i>空闲</span>`
        : '<span class="badge pill">未绑定</span>';
    const metaText = anyOk
      ? `${poolBal.toFixed(1)} CCU · ${cards.length} 账号`
      : (needReauth ? (needReauth.account || '需重新授权') : '未绑定 Colab 账号');
    const primaryAct = needReauth
      ? `<button type="button" class="text ghost" data-colab-act="relogin" data-email="${esc(needReauth.account || '')}">重连</button>`
      : `<button type="button" class="text ghost" data-colab-act="bind-menu" id="btn-colab-bind">+ 绑定</button>`;
    idleHost.innerHTML = `
      <div class="colab-idle-bar">
        <div class="colab-idle-main">
          <span class="colab-idle-title">Colab 算力</span>
          ${statusBadge}
          <span class="colab-idle-meta">${esc(metaText)}</span>
        </div>
        <div class="acts">
          <button type="button" class="text ghost" data-colab-act="workbench">工作台</button>
          <button type="button" class="text ghost" data-colab-act="refresh">巡检</button>
          ${primaryAct}
        </div>
      </div>
    `;
    return;
  }

  if (idleHost) idleHost.innerHTML = '';
  const host = urgentHost || idleHost;
  const poolMetaHtml = cards.length
    ? `<span class="badge mono" data-tip="${poolBurning ? `${poolRate.toFixed(2)} CCU/h` : '当前空闲'}">${poolBal.toFixed(1)} CCU</span>`
    : '';

  const renderColabCard = (ca) => {
    const bal = Number(ca.currentBalance || 0);
    const allowance = Number(ca.monthlyAllowance || colab.monthlyAllowance || 2000);
    const rate = Number(ca.consumptionRateHourly || 0);
    const activeCount = Number(ca.assignmentsCount || 0);
    const orphanCount = Number(ca.orphanCount || 0);
    const burning = activeCount > 0 || rate > 0.01;
    const hasOrphan = orphanCount > 0;
    const email = ca.account || '';

    const checkedTime = ca.checkedAt ? new Date(ca.checkedAt * 1000).toLocaleTimeString(activeLocale(), { hour12: false }) : '--';
    const subMsg = ca.ok ? `${checkedTime} · 运行 ${activeCount} 台` : (ca.lastError || '需重新授权');

    let statusBadge = `<span class="badge pill ok" data-tip="${esc(subMsg)}"><i class="b-dot"></i>空闲</span>`;
    if (!ca.ok) {
      const label = ca.status === 'unauthenticated' ? '需重连' : ca.status === 'missing_cli' ? '待配置' : '异常';
      statusBadge = `<span class="badge pill ${ca.status === 'unauthenticated' ? 'warn' : 'err'}" data-tip="${esc(subMsg)}">${label}</span>`;
    } else if (hasOrphan) {
      statusBadge = `<span class="badge pill err" data-tip="${esc(subMsg)}"><i class="b-dot"></i>孤儿 ${orphanCount}</span>`;
    } else if (burning) {
      statusBadge = `<span class="badge pill warn" data-tip="${esc(subMsg)}"><i class="b-dot"></i>运行 ${activeCount || 1} · ${ca.activeMinutes || 0}m</span>`;
    }

    const pct = allowance > 0 ? Math.max(0, Math.min(100, (bal / allowance) * 100)) : 0;
    const fillCls = ca.ok ? (pct <= 10 ? 'danger' : pct <= 25 ? 'warn' : '') : '';

    const gpuPills = (ca.eligibleGpus || []).map((g) => `<span class="badge accent">${esc(g)}</span>`).join('');
    const tpuPills = (ca.eligibleTpus || []).map((t) => `<span class="badge">TPU ${esc(t)}</span>`).join('');

    const sessions = ca.sessions || [];
    const sessHTML = sessions.length
      ? `<div class="colab-sess">${sessions.map((s) => `
          <div class="colab-sess-item">
            <span><b>${s.orphan ? '孤儿实例' : esc(s.name || '节点')}</b> <span class="badge ${s.orphan ? 'err' : 'warn'}">${esc(s.accelerator || 'GPU')}</span></span>
            <span class="mono muted-text">${esc(s.endpoint)}</span>
          </div>`).join('')}</div>`
      : '';

    const reloginBtn = (ca.source === 'oauth' || ca.status === 'unauthenticated')
      ? `<button type="button" class="text ghost" data-colab-act="relogin" data-email="${esc(email)}">重连</button>`
      : '';
    const nukeBtn = ca.ok
      ? `<button type="button" class="text ${burning || hasOrphan ? 'danger' : 'ghost'}" data-colab-act="nuke" data-email="${esc(email)}" data-active="${activeCount}" data-orphan="${orphanCount}">清场</button>`
      : '';
    const removeBtn = (ca.removable && email)
      ? `<button type="button" class="text ghost" data-colab-act="remove" data-email="${esc(email)}" data-source="${esc(ca.source || '')}">${ca.source === 'colab-safe' ? '隐藏' : '解绑'}</button>`
      : '';
    const hasActs = Boolean(reloginBtn || nukeBtn || removeBtn);
    const balTip = ca.ok ? `估值 ${fmtMoney(ca.estimatedValueUsd)} / 基准 ${Math.round(allowance)}` : '';
    const rateTip = !ca.ok ? '' : burning ? `${fmtMoney(ca.burnUsdPerHour)}/h${ca.hoursUntilEmpty > 0 ? ` · 约 ${ca.hoursUntilEmpty.toFixed(1)}h` : ''}` : '空闲';

    return `
      <article class="subscription-card is-online${hasOrphan ? ' orphan' : burning ? ' burning' : ''}">
        <div class="subscription-head">
          <b data-tip="${esc(email || 'Colab')}">${esc(email || 'Colab')}</b>
          <div class="subscription-head-right">
            ${statusBadge}
          </div>
        </div>
        <div class="colab-cols">
          <div class="colab-col"${balTip ? ` data-tip="${esc(balTip)}"` : ''}>
            <span class="k">余额</span>
            <span class="v">${ca.ok ? `${bal.toFixed(1)}` : '--'}</span>
            <div class="quota-track"><i class="${fillCls}" style="width:${pct}%"></i></div>
          </div>
          <div class="colab-col"${rateTip ? ` data-tip="${esc(rateTip)}"` : ''}>
            <span class="k">速率</span>
            <span class="v${burning ? ' warn-text' : ''}">${ca.ok ? `${rate.toFixed(2)}/h` : '--'}</span>
          </div>
          <div class="colab-col">
            <span class="k">算力</span>
            <div class="colab-chips">${gpuPills || tpuPills || '<span class="mono muted-text">--</span>'}</div>
          </div>
        </div>
        ${sessHTML}
        ${hasActs ? `<div class="subscription-foot"><span></span><div class="acts">${reloginBtn}${nukeBtn}${removeBtn}</div></div>` : ''}
      </article>`;
  };

  const bodyHTML = cards.length > 0
    ? cards.map(renderColabCard).join('')
    : `<div class="list">${renderEmptyState(
        '未绑定 Colab 账号',
        '',
        '<button type="button" class="text primary" data-colab-act="bind-menu">+ 绑定</button>',
      )}</div>`;

  host.innerHTML = `
    <div class="section-block">
      <div class="row-head">
        <div class="head-with-tip">
          <span class="label">Colab 算力</span>
          ${poolMetaHtml}
        </div>
        <div class="acts colab-head-tools">
          <button type="button" class="text ghost" data-colab-act="workbench">工作台</button>
          <button type="button" class="text ghost" data-colab-act="refresh">巡检</button>
          <button type="button" class="text" data-colab-act="bind-menu" id="btn-colab-bind">+ 绑定</button>
          ${(poolBurning || poolOrphan) ? `<button type="button" class="text danger-outline" data-colab-act="nuke" data-email="" data-active="${colab.assignmentsCount || 0}" data-orphan="${colab.orphanCount || 0}">清场</button>` : ''}
        </div>
      </div>
      <div class="subscription-usage${cards.length <= 1 ? ' single' : ''}">
        ${bodyHTML}
      </div>
    </div>
  `;
}

// ---- 视图 2：账单与趋势 ----
NS.telReqSeq = NS.telReqSeq || 0;

function buildUpdaterCardHtml(mode) {
  const u = getState().updater;
  const isSettings = mode === 'settings';
  if (!u) {
    if (!isSettings || !getState().updaterError) return '';
    return `
      <div class="updater-card is-ok">
        <div class="updater-head">
          <div class="updater-head-left">
            <b>AGY 更新助手</b>
            <span class="badge">暂不可用</span>
            <span class="updater-meta">${esc(getState().updaterError)}</span>
          </div>
          <div class="updater-acts">
            <button type="button" class="text ghost" data-updater-act="refresh">重新检测</button>
          </div>
        </div>
      </div>
    `;
  }
  if (u.supported === false) {
    if (!isSettings) return '';
    return `
      <div class="updater-card is-ok">
        <div class="updater-head">
          <div class="updater-head-left">
            <b>AGY 更新助手</b>
            <span class="badge">当前环境不支持</span>
          </div>
          <div class="updater-acts">
            <button type="button" class="text ghost" data-updater-act="refresh">重新检测</button>
          </div>
        </div>
      </div>
    `;
  }

  const issues = Array.isArray(u.issues) ? u.issues : [];
  const hasMismatch = !!u.ownershipMismatch;
  const hasUpdate = !!u.updateAvailable && u.sha512Valid && u.state !== 'corrupted_pending';
  const actionableIssues = issues.filter((it) => {
    if (!it) return false;
    const sev = String(it.severity || '').toLowerCase();
    if (sev === 'info' && !hasUpdate && !hasMismatch) return false;
    return true;
  });
  const hasErrorIssue = actionableIssues.some((it) => it.severity === 'error' || it.severity === 'critical');
  const needsAttention = hasMismatch || hasUpdate || actionableIssues.length > 0;
  if (!isSettings && !needsAttention) return '';
  const toneCls = (hasMismatch || hasErrorIssue) ? 'is-err' : (needsAttention ? 'is-warn' : 'is-ok');

  let statusBadge = '<span class="badge ok">已是最新</span>';
  if (hasMismatch) statusBadge = '<span class="badge err">目录属主异常</span>';
  else if (hasUpdate) statusBadge = '<span class="badge warn">发现新版本</span>';
  else if (actionableIssues.length > 0) statusBadge = `<span class="badge warn">待处理 (${actionableIssues.length})</span>`;

  const verParts = [];
  if (u.installedVersion) verParts.push(`当前 v${u.installedVersion}`);
  else if (u.appExists === false) verParts.push('未检测到 Antigravity.app');
  if (u.pendingExists && u.pendingVersion) {
    const sizeTxt = Number(u.pendingSizeBytes || 0) > 0 ? ` (${fmtBytes(u.pendingSizeBytes)})` : '';
    verParts.push(`待装 v${u.pendingVersion}${sizeTxt}`);
  }
  if (u.ownerName) {
    verParts.push(hasMismatch && u.currentUser ? `属主 ${u.ownerName} ≠ ${u.currentUser}` : `属主 ${u.ownerName}`);
  }
  const shaBadge = u.pendingExists
    ? (u.sha512Valid === false
      ? '<span class="badge err">校验失败</span>'
      : (u.sha512Valid === true ? '<span class="badge ok">SHA-512 已校验</span>' : ''))
    : '';

  const issueItems = [];
  if (hasMismatch) {
    const ownerTxt = u.ownerName || 'root:wheel';
    const userTxt = u.currentUser || '当前用户';
    issueItems.push(`
      <div class="updater-issue-item">
        <strong>应用归属 ${esc(ownerTxt)}，可能影响自动更新</strong>
        <span>可直接更新或单独修复属主为 ${esc(userTxt)}，原应用将保留备份。</span>
      </div>
    `);
  }
  actionableIssues.forEach((it) => {
    const loc = localizeUpdaterIssue(it);
    if (!loc.summary && !loc.hint) return;
    issueItems.push(`
      <div class="updater-issue-item">
        ${loc.summary ? `<strong>${esc(loc.summary)}</strong>` : ''}
        ${loc.hint ? `<span>${esc(loc.hint)}</span>` : ''}
      </div>
    `);
  });

  const cmdHtml = (needsAttention && u.fixCommand)
    ? `<div class="updater-cmd-row">
        <pre class="dock-alert-cmd mono" data-no-i18n><code>${esc(u.fixCommand)}</code></pre>
        <button type="button" class="text ghost" data-updater-act="copy-cmd">复制命令</button>
      </div>`
    : '';

  const acts = [];
  if (hasMismatch) {
    acts.push(`<button type="button" class="text ${hasUpdate ? '' : 'primary'}" data-updater-act="fix-permissions">修复目录权限</button>`);
  }
  if (hasUpdate) {
    acts.push('<button type="button" class="text primary" data-updater-act="apply">一键安全更新</button>');
  }
  acts.push('<button type="button" class="text ghost" data-updater-act="refresh">重新检测</button>');

  return `
    <div class="updater-card ${toneCls}">
      <div class="updater-head">
        <div class="updater-head-left">
          <b>AGY 更新助手</b>
          ${statusBadge}
          ${shaBadge}
          ${verParts.length ? `<span class="updater-meta mono" data-no-i18n>${esc(verParts.join(' · '))}</span>` : ''}
        </div>
        <div class="updater-acts">${acts.join('')}</div>
      </div>
      ${issueItems.length ? `<div class="updater-issues">${issueItems.join('')}</div>` : ''}
      ${cmdHtml}
    </div>
  `;
}


function renderDockRadar(dockSnap, accounts, fleetSnap) {
  if (typeof NS.syncDockNavBadge === 'function') NS.syncDockNavBadge(dockSnap);
  const host = $('dock-radar-host');
  if (!host) return;
  const fl = fleetSnap || getState().fleet || null;
  const fleetActive = Number(fl?.activeCount || 0);
  const fleetRuns24 = Number(fl?.totalRuns24h || 0);
  const hasFleetSignal = Boolean(fl && fl.available && (fleetActive > 0 || fleetRuns24 > 0));
  if ((!dockSnap || !dockSnap.platform?.supported) && !hasFleetSignal) {
    host.innerHTML = '';
    return;
  }
  const running = Math.max((dockSnap?.runningTasks || []).length, fleetActive);
  const queued = (dockSnap?.queuedTasks || []).length;
  const attn = (dockSnap?.runningTasks || []).filter((t) => t.app_state === 'needs_attention').length;
  const paused = !!dockSnap?.health?.paused;
  const idleSlots = Number(dockSnap?.pool?.idle || 0);
  const totalSlots = Number(dockSnap?.pool?.total || 0);
  const warnPct = Number(getState().config?.quotaWarnPct || 20);
  let hasLowQuota = false;
  for (const a of accounts || []) {
    for (const b of a.buckets || []) {
      if (!b.disabled && Number(b.remainingPct) <= warnPct) {
        hasLowQuota = true;
        break;
      }
    }
    if (hasLowQuota) break;
  }

  if (!paused && running === 0 && queued === 0 && !hasFleetSignal && !(hasLowQuota && idleSlots > 0)) {
    if (getRenderFp().dockRadar !== 'off') {
      getRenderFp().dockRadar = 'off';
      host.innerHTML = '';
    }
    return;
  }

  const fleetRate = fleetRuns24 > 0 ? `${Number(fl.successRate || 0).toFixed(0)}%` : '';
  const fleetLat = Number(fl?.avgLatencySec || 0) > 0 ? fmtDockSec(fl.avgLatencySec) : '';
  const dockFp = [paused ? 1 : 0, running, queued, attn, idleSlots, totalSlots, hasLowQuota ? 1 : 0, dockSnap?.health?.pause?.reason || '', fleetRuns24, fleetRate, fleetLat].join('|');
  if (getRenderFp().dockRadar === dockFp) return;
  getRenderFp().dockRadar = dockFp;

  let cls = '';
  let pill = `<span class="badge pill ok"><i class="b-dot"></i>空闲 ${idleSlots} 槽</span>`;
  let msg = `主配额偏低，可将单测/文档/局部修改卸载至 Gemini.app 后台执行`;
  if (paused) {
    cls = ' err';
    pill = `<span class="badge pill err"><i class="b-dot"></i>停工熔断</span>`;
    msg = `连续同类失败触发保护（${dockSnap.health?.pause?.reason || '已暂停'}）`;
  } else if (attn > 0) {
    cls = ' warn';
    pill = `<span class="badge pill warn"><i class="b-dot"></i>等待确认 ${attn}</span>`;
    msg = `有 ${attn} 个后台任务正等待人工确认，请检查 Gemini.app`;
  } else if (running > 0 || queued > 0 || hasFleetSignal) {
    pill = running > 0
      ? `<span class="badge pill ok"><i class="b-dot"></i>运行 ${running}${queued ? ` · 排队 ${queued}` : ''}</span>`
      : `<span class="badge pill ok"><i class="b-dot"></i>空闲</span>`;
    const parts = [];
    if (totalSlots > 0) parts.push(`槽位空闲 ${idleSlots}/${totalSlots}`);
    if (fleetRuns24 > 0) parts.push(`24h ${fleetRuns24} 次${fleetRate ? ` (${fleetRate})` : ''}`);
    if (fleetLat) parts.push(`均值 ${fleetLat}`);
    msg = parts.join(' · ') || '子代理就绪';
  }

  host.innerHTML = `
    <div class="dock-radar-card${cls}">
      <div class="dock-radar-left">
        <b>子代理</b>
        ${pill}
        <span class="dock-radar-meta">${esc(msg)}</span>
      </div>
      <div class="acts">
        ${paused ? '<button type="button" class="text" data-dock-radar-act="resume">恢复派发</button>' : ''}
        <button type="button" class="text ghost" data-dock-radar-act="open">进入子代理</button>
      </div>
    </div>
  `;
}


function renderDockFleet() {
  const fl = getState().fleet || getState().overview?.geminiDockFleet;
  const metaHost = $('dock-fleet-meta');
  const summaryHost = $('dock-fleet-summary');
  const tasksHost = $('dock-fleet-tasks');
  if (!summaryHost || !tasksHost) return;

  if (!fl || !fl.available) {
    if (metaHost) {
      metaHost.innerHTML = `<span class="badge">空闲</span>${fl?.stateDir ? `<span class="badge mono" data-no-i18n>${esc(fl.stateDir)}</span>` : ''}<button type="button" class="text ghost" data-fleet-act="refresh">刷新遥测</button>`;
    }
    summaryHost.innerHTML = '';
    tasksHost.innerHTML = renderEmptyState('暂无 Dock 任务记录');
    return;
  }

  const active = Number(fl.activeCount || 0);
  const runs24 = Number(fl.totalRuns24h || 0);
  const runs7d = Number(fl.totalRuns7d || 0);
  const rate = runs24 > 0 ? `${Number(fl.successRate || 0).toFixed(1)}%` : '--';
  const lat = Number(fl.avgLatencySec || 0) > 0 ? fmtDockSec(fl.avgLatencySec) : '--';
  const fb = Number(fl.fallbackCount || 0);
  const dist = runs24 > 0 ? fl.modelDistribution : (fl.window7d?.modelDistribution || fl.modelDistribution || {});
  const profDist = runs24 > 0 ? (fl.window24h?.profileDistribution || fl.profileDistribution) : (fl.window7d?.profileDistribution || fl.profileDistribution);
  const splitLabel = runs24 > 0 ? '模型分布 (24h)' : '模型分布 (7d)';

  if (metaHost) {
    const pill = active > 0
      ? `<span class="badge pill accent"${fl.stateDir ? ` data-tip="${esc(fl.stateDir)}"` : ''}><i class="b-dot"></i>运行 ${active}</span>`
      : `<span class="badge pill ok"${fl.stateDir ? ` data-tip="${esc(fl.stateDir)}"` : ''}><i class="b-dot"></i>空闲</span>`;
    metaHost.innerHTML = `${pill}<button type="button" class="text ghost" data-fleet-act="refresh">刷新遥测</button>`;
  }

  const fmtShortBatchId = (rawId, prefix = '') => {
    const s = String(rawId || '').trim();
    if (!s) return prefix || 'batch';
    const norm = prefix && !s.toLowerCase().startsWith(`${prefix.toLowerCase()}-`) && !s.toLowerCase().startsWith(`${prefix.toLowerCase()}:`)
      ? `${prefix}-${s}`
      : s;
    const m = norm.match(/^([a-zA-Z]+)[-_:]\d{8}[-_](\d{2})(\d{2})\d{2}(?:[-_].*)?$/);
    if (m) return `${m[1]} ${m[2]}:${m[3]}`;
    const m2 = norm.match(/^([a-zA-Z]+)[-_:](\d{4})(\d{2})(\d{2})[-_](.+)$/);
    if (m2) return `${m2[1]} ${m2[3]}-${m2[4]}`;
    const m3 = norm.match(/^([a-zA-Z]+)[-_:](\S+)$/);
    if (m3 && norm.length > 18) return `${m3[1]} ${m3[2].slice(0, 6)}…${m3[2].slice(-4)}`;
    if (norm.length > 18) return `${norm.slice(0, 8)}…${norm.slice(-4)}`;
    return norm;
  };

  const activeBatches = fl.activeBatches || [];
  const recentBatches = (fl.recentBatches || []).slice(0, 3);
  const activeSwarms = (fl.activeSwarms || []).filter((sw) => sw.activeNodes > 0 || sw.status === 'running');
  const activeGroupCount = activeBatches.length + activeSwarms.length;
  const batchesHtml = (activeBatches.length > 0 || activeSwarms.length > 0 || recentBatches.length > 0)
    ? `<div class="fleet-batches-bar">
        ${activeBatches.map((b) => {
          const fullId = String(b.batchId || 'batch');
          return `<span class="badge accent mono" data-no-i18n title="${esc(fullId)}" data-tip="${esc(fullId)}">${esc(fmtShortBatchId(fullId))} · ${b.done}/${b.total}</span>`;
        }).join('')}
        ${activeSwarms.map((sw) => {
          const fullId = `swarm:${sw.runId || ''}`;
          return `<span class="badge accent mono" data-no-i18n title="${esc(fullId)}" data-tip="${esc(fullId)}">${esc(fmtShortBatchId(sw.runId, 'swarm'))} · ${sw.doneNodes}/${sw.totalNodes}</span>`;
        }).join('')}
        ${activeBatches.length === 0 ? recentBatches.map((b) => {
          const fullId = String(b.batchId || b.id || 'batch');
          return `<span class="badge mono" data-no-i18n title="${esc(fullId)}" data-tip="${esc(fullId)}">${esc(fmtShortBatchId(fullId))} · ${b.done ?? b.completed ?? 0}/${b.total ?? 0}</span>`;
        }).join('') : ''}
      </div>`
    : '';

  summaryHost.innerHTML = `
    <div class="fleet-summary-panel">
      <div class="fleet-metrics">
        <div class="fleet-metric">
          <span class="fleet-metric-label">并行批次</span>
          <span class="fleet-metric-val">${activeGroupCount}</span>
          <span class="fleet-metric-sub">${active > 0 ? `运行 ${active} 节点` : '当前空闲'}</span>
        </div>
        <div class="fleet-metric">
          <span class="fleet-metric-label">24h 运行</span>
          <span class="fleet-metric-val">${runs24}</span>
          <span class="fleet-metric-sub">7d 累计 ${runs7d}</span>
        </div>
        <div class="fleet-metric">
          <span class="fleet-metric-label">成功率</span>
          <span class="fleet-metric-val">${rate}</span>
          <span class="fleet-metric-sub">完成 ${fl.window24h?.doneCount || 0} / 失败 ${fl.window24h?.failedCount || 0}</span>
        </div>
        <div class="fleet-metric">
          <span class="fleet-metric-label">平均耗时</span>
          <span class="fleet-metric-val">${lat}</span>
          <span class="fleet-metric-sub">${fb > 0 ? `模型回退 ${fb} 次` : '无降级回退'}</span>
        </div>
      </div>
      ${renderFleetModelSplit(dist, splitLabel, profDist)}
      ${batchesHtml}
    </div>
  `;

  const recent = fl.recentTasks || [];
  if (recent.length === 0) {
    tasksHost.innerHTML = renderEmptyState('暂无 Dock 任务记录');
    return;
  }

  tasksHost.innerHTML = recent.map((t) => {
    const tsTxt = t.timestamp ? new Date(t.timestamp * 1000).toLocaleTimeString(activeLocale(), { hour12: false }) : '';
    const subParts = [];
    if (t.dir) subParts.push(`<span data-no-i18n>${esc(t.dir)}</span>`);
    subParts.push(`<span>耗时 ${esc(fmtDockSec(t.elapsedSec))}</span>`);
    if (t.profile) subParts.push(`<span data-no-i18n>${esc(t.profile)}</span>`);
    if (t.batchId) subParts.push(`<span data-no-i18n title="${esc(t.batchId)}" data-tip="${esc(t.batchId)}">${esc(fmtShortBatchId(t.batchId))}</span>`);
    if (tsTxt) subParts.push(`<span data-no-i18n>${esc(tsTxt)}</span>`);
    if (t.error) subParts.push(`<span data-no-i18n>${esc(t.error)}</span>`);

    return `
      <div class="row">
        <div class="who">
          <div class="name" data-no-i18n>${esc(fmtFleetDir(t.dir))} <span class="mono dock-task-id">${esc(t.taskId)}</span></div>
          <div class="sub mono">${subParts.join(' · ')}</div>
        </div>
        <div class="acts">
          ${t.fallbackFrom ? `<span class="badge warn" data-no-i18n>← ${esc(t.fallbackFrom)}</span>` : ''}
          ${fleetModelBadge(t.actualModel)}
          ${fleetStatusBadge(t.status, t.exitCode)}
        </div>
      </div>
    `;
  }).join('');
}

// ---- Dock 深度控制平面 (Guardian / 对话台账 / Skills 清单) ----

function syncColabNavBadge(wbSnap) {
  const badge = $('badge-colab');
  if (!badge) return;
  if (!wbSnap) {
    badge.hidden = true;
    return;
  }
  const activeDeps = (wbSnap.deployments || []).filter((d) => ['provisioning', 'running', 'ready'].includes(d.state)).length;
  const activeVMs = Number(wbSnap.pool?.assignmentsCount || 0) || (wbSnap.sessions || []).filter((s) => s.status === 'ready').length;
  const n = Math.max(activeDeps, activeVMs);
  if (n > 0) {
    badge.textContent = String(n);
    badge.className = 'opt-badge';
    badge.hidden = false;
  } else {
    badge.hidden = true;
  }
}


function renderColabInspectBox() {
  const box = $('cw-inspect-result');
  if (!box) return;
  const insp = getState().colabInspect;
  if (!insp) {
    box.hidden = true;
    box.innerHTML = '';
    return;
  }
  box.hidden = false;
  const previews = (insp.previews || []).map((p) => {
    if (p.fits && p.choice) {
      const c = p.choice;
      return `<div class="cw-fit-pill ok">
        <div><b>${esc(p.profile)}</b> <span class="badge ok mono">${esc(c.quant)}</span></div>
        <div class="sub mono">Ctx ${c.ctx} · KV ${esc(c.kv)} · ~${(c.estimateMib / 1024).toFixed(1)} GiB</div>
      </div>`;
    }
    return `<div class="cw-fit-pill no">
      <div><b>${esc(p.profile)}</b> <span class="badge">显存不足</span></div>
      <div class="sub">建议换更大显存卡</div>
    </div>`;
  }).join('');
  const mmNote = (insp.mmproj || []).length ? ` · 含视觉编码器 (${esc(insp.mmproj[0].path)})` : '';
  box.innerHTML = `
    <div><b>${esc(insp.repo)}</b> · 发现 ${(insp.variants || []).length} 个 GGUF 量化档位${mmNote}</div>
    <div class="cw-inspect-grid">${previews}</div>`;
}

function renderColabWorkbench() {
  const wb = getState().colabWB;
  if (!wb) return;
  syncColabNavBadge(wb);

  const cli = wb.cli || {};
  const pool = wb.pool || {};
  const sessions = wb.sessions || [];
  const deps = wb.deployments || [];
  const tunnels = wb.tunnels || [];
  const presets = wb.presets || [];

  const cliPill = $('colab-wb-cli-pill');
  if (cliPill) {
    if (cli.ready) {
      cliPill.textContent = `colab ${cli.colabVersion || 'ok'} · SSH 就绪`;
      cliPill.className = 'badge ok mono';
    } else {
      cliPill.textContent = cli.colabInstalled ? `colab ${cli.colabVersion || '?'} 待升级` : '未装 google-colab-cli';
      cliPill.className = 'badge warn mono';
    }
  }

  const banner = $('colab-cli-banner');
  if (banner) {
    if (!cli.ready) {
      const hint = cli.installHint || "uv tool install 'google-colab-cli>=0.8.1'";
      const rawErr = cli.error || '安装后执行 colab login 即可挂载云端模型。';
      const cleanErr = rawErr.replace(/\s*[（(]运行\s*`[^`]+`[）)]\s*$/, '').trim();
      const hintHashIdx = hint.indexOf(' # ');
      const hintCmd = hintHashIdx >= 0 ? hint.slice(0, hintHashIdx) : hint;
      const hintComment = hintHashIdx >= 0 ? hint.slice(hintHashIdx + 1) : '';
      banner.hidden = false;
      banner.innerHTML = `<div class="dock-alert warn">
        <div class="dock-alert-text">
          <b>需安装 google-colab-cli (&gt;=0.8.1) 与 SSH 客户端</b>
          <span>${esc(cleanErr)}</span>
          <span class="mono dock-alert-cmd"><code data-no-i18n>${esc(hintCmd)}</code>${hintComment ? ` <span>${esc(hintComment)}</span>` : ''}</span>
        </div>
        <div class="dock-alert-acts">
          <button type="button" class="text" data-copy-text="${esc(hint)}" data-copy-label="安装命令">复制安装命令</button>
          <button type="button" class="text" data-cw-recheck="1">重新检测</button>
        </div>
      </div>`;
    } else {
      banner.hidden = true;
      banner.innerHTML = '';
    }
  }

  const activeVMs = Number(pool.assignmentsCount || 0);
  const activeTunnels = tunnels.filter((t) => t.state === 'open' || t.state === 'starting').length;
  const readyDeps = deps.filter((d) => d.state === 'ready' || d.state === 'done').length;
  const kpiHost = $('colab-wb-kpis');
  if (kpiHost) {
    const balText = pool.ok ? `${Number(pool.currentBalance || 0).toFixed(1)} CCU` : '--';
    const valSub = pool.ok ? `约 ${fmtMoney(pool.estimatedValueUsd || 0)} · 月基 ${Math.round(pool.monthlyAllowance || 2000)} CCU` : '未绑定账号';
    const rateText = pool.ok ? `${Number(pool.consumptionRateHourly || 0).toFixed(2)}/h` : '--';
    const rateSub = pool.hoursUntilEmpty > 0 ? `预计续航 ${pool.hoursUntilEmpty.toFixed(1)}h` : '当前空闲';
    kpiHost.innerHTML = `
      <div class="kpi"><div class="kpi-head"><span class="kpi-label">总 CCU 余额</span></div><div class="kpi-val"><b>${esc(balText)}</b></div><span class="kpi-sub">${esc(valSub)}</span></div>
      <div class="kpi"><div class="kpi-head"><span class="kpi-label">实时燃速</span></div><div class="kpi-val"><b>${esc(rateText)}</b></div><span class="kpi-sub">${esc(rateSub)}</span></div>
      <div class="kpi"><div class="kpi-head"><span class="kpi-label">活跃云端 GPU</span></div><div class="kpi-val"><b>${activeVMs}</b><span class="u">台</span></div><span class="kpi-sub">受管 ${sessions.filter((s) => s.status === 'ready').length} 台 · 孤儿 ${Number(pool.orphanCount || 0)} 台</span></div>
      <div class="kpi"><div class="kpi-head"><span class="kpi-label">本地挂载端点</span></div><div class="kpi-val"><b>${activeTunnels}</b><span class="u">条</span></div><span class="kpi-sub">就绪部署 ${readyDeps} 个 · 127.0.0.1</span></div>`;
  }

  const presetBar = $('colab-presets-bar');
  if (presetBar) {
    presetBar.innerHTML = presets.map((p) => `
      <button type="button" class="cw-preset-chip"
        data-cw-preset-repo="${esc(p.repo)}"
        data-cw-preset-gpu="${esc(p.recommendedGpu)}"
        data-cw-preset-vram="${Number(p.minVramGib || 0)}"
        data-cw-preset-ctx="${Number(p.defaultCtx || 0)}"
        data-tip="${esc(p.description)}">
        <span>${esc(p.name)}</span>
        <span class="tag">${esc(p.recommendedGpu)} · ${esc(p.tag)}</span>
      </button>`).join('');
  }

  renderColabInspectBox();

  const depMeta = $('colab-deployments-meta');
  if (depMeta) depMeta.innerHTML = `<span class="badge mono">${deps.length} 条记录</span>`;
  const depList = $('colab-deployments-list');
  if (depList) {
    if (!deps.length) {
      depList.innerHTML = renderEmptyState('暂无模型部署');
    } else {
      depList.innerHTML = deps.map((d) => {
        const isReady = d.state === 'ready' || d.state === 'done';
        const isFail = d.state === 'failed';
        const isStop = d.state === 'stopped';
        const cls = isReady ? 'ok' : isFail ? 'err' : isStop ? '' : 'warn';
        const pct = Math.max(4, Math.min(100, Math.round(Number(d.progress || 0) * 100)));
        const title = d.kind === 'notebook-job' ? (d.notebookUrl || d.id) : (d.repo || d.id);
        const payloadJSON = JSON.stringify({ model: d.alias || 'colab-gguf', messages: [{ role: 'user', content: 'Hello' }] });
        const curlSnippet = d.openaiBaseUrl
          ? `curl ${shellQuote(d.openaiBaseUrl + '/chat/completions')} -H 'Content-Type: application/json' -d ${shellQuote(payloadJSON)}`
          : '';
        const envSnippet = d.openaiBaseUrl
          ? `export OPENAI_BASE_URL=${shellQuote(d.openaiBaseUrl)}\nexport OPENAI_API_KEY=${shellQuote(d.hasApiKey ? 'YOUR_KEY' : 'colab-local')}`
          : '';
        const endpointHtml = isReady ? `
          <div class="cw-endpoint-bar">
            ${d.openaiBaseUrl ? `<span class="cw-endpoint-code">${esc(d.openaiBaseUrl)}</span>
              <button type="button" class="text" data-copy-text="${esc(d.openaiBaseUrl)}" data-copy-label="OpenAI Base URL">复制 Base URL</button>
              <button type="button" class="text" data-copy-text="${esc(envSnippet)}" data-copy-label="接入环境变量">复制配置</button>
              <button type="button" class="text ghost" data-copy-text="${esc(curlSnippet)}" data-copy-label="curl 测试命令">复制 curl</button>` : ''}
            ${d.webUiUrl ? `<button type="button" class="text ghost" data-open-ext="${esc(d.webUiUrl)}">${d.kind === 'notebook-job' ? '打开产物目录' : '打开 Web 对话'}</button>` : ''}
          </div>` : '';
        const stopBtn = (!isStop && !isFail)
          ? `<button type="button" class="text danger-outline" data-cw-dep-stop="${esc(d.id)}">停止并释放 VM</button>`
          : '';
        const depSubParts = [
          `<span data-no-i18n>${esc(d.gpu || 'GPU')}</span>`,
          d.quant ? `<span data-no-i18n>${esc(d.quant)}</span>` : '',
          d.stage ? `<span data-no-i18n>${esc(d.stage)}</span>` : '',
          d.session ? `<span>会话</span> <span data-no-i18n>${esc(d.session)}</span>` : '',
          (d.message || d.lastError) ? `<span data-no-i18n>${esc(d.message || d.lastError)}</span>` : '',
        ].filter(Boolean);
        return `<div class="row">
          <div class="who">
            <div class="name">
              <span class="badge pill ${cls}">${esc(localizeColabState(d.state))}</span>
              <span class="mono" data-no-i18n>${esc(title)}</span>
            </div>
            <div class="sub mono">${depSubParts.join(' · ')}</div>
            ${!isStop ? `<div class="cw-prog-track"><div class="cw-prog-fill ${cls}" style="width:${pct}%"></div></div>` : ''}
            ${endpointHtml}
          </div>
          <div class="acts">${stopBtn}</div>
        </div>`;
      }).join('');
    }
  }

  const sessMeta = $('colab-sessions-meta');
  const unmanaged = (pool.sessions || []).filter((ps) => !sessions.some((ms) => ms.name === ps.name && ms.status === 'ready'));
  if (sessMeta) {
    sessMeta.innerHTML = `<span class="badge mono">受管 ${sessions.filter((s) => s.status === 'ready').length} · 外部/孤儿 ${unmanaged.length}</span>`;
  }
  const sessList = $('colab-sessions-list');
  if (sessList) {
    const rows = [];
    for (const s of sessions) {
      const cls = s.status === 'ready' ? 'ok' : s.status === 'failed' ? 'err' : s.status === 'stopped' ? '' : 'warn';
      const gpuLabel = s.actualGpu || s.requestedGpu || 'GPU';
      const vramTxt = s.vramGib > 0 ? `${s.vramGib.toFixed(0)} GiB` : '';
      const guardParts = [
        `<span data-no-i18n>${esc(gpuLabel + (vramTxt ? ` ${vramTxt}` : ''))}</span>`,
        s.region ? `<span data-no-i18n>${esc(s.region)}</span>` : '',
        s.deadlineEpoch ? `<span>看门狗余 ${esc(fmtDeadlineCountdown(s.deadlineEpoch))}</span>` : '',
        s.idleTimeoutMin ? `<span>空闲 ${esc(s.idleTimeoutMin)}m 释放</span>` : '',
        s.spendingCapCcu > 0 ? `<span>上限 ${esc(s.spendingCapCcu)} CCU</span>` : '',
        s.balanceFloorCcu > 0 ? `<span>底线 ${esc(s.balanceFloorCcu)} CCU</span>` : '',
      ].filter(Boolean);
      const sessSubHtml = guardParts.length
        ? guardParts.join(' · ')
        : (s.lastError ? `<span data-no-i18n>${esc(s.lastError)}</span>` : '<span>受管会话</span>');
      rows.push(`<div class="row">
        <div class="who">
          <div class="name">
            <span class="badge pill ${cls}">${esc(localizeColabState(s.status))}</span>
            <span class="mono" data-no-i18n>${esc(s.name)}</span>
          </div>
          <div class="sub">${sessSubHtml}</div>
        </div>
        <div class="acts">
          ${s.status === 'ready' ? `
            <button type="button" class="text" data-cw-sess-extend="${esc(s.name)}">+2h 续时</button>
            <button type="button" class="text" data-cw-sess-fwd="${esc(s.name)}">填转发</button>
            <button type="button" class="text danger-outline" data-cw-sess-stop="${esc(s.name)}">停止计费</button>` : ''}
        </div>
      </div>`);
    }
    for (const ps of unmanaged) {
      const extParts = [
        `<span data-no-i18n>${esc(ps.accelerator || 'GPU')}</span>`,
        ps.account ? `<span data-no-i18n>${esc(ps.account)}</span>` : '',
        '<span>非工作台托管实例 · 消耗 CCU 中</span>',
      ].filter(Boolean);
      rows.push(`<div class="row">
        <div class="who">
          <div class="name">
            <span class="badge pill ${ps.orphan ? 'err' : 'warn'}">${ps.orphan ? '孤儿 VM' : '外部运行中'}</span>
            <span class="mono" data-no-i18n>${esc(ps.name || ps.endpoint)}</span>
          </div>
          <div class="sub">${extParts.join(' · ')}</div>
        </div>
      </div>`);
    }
    sessList.innerHTML = rows.length ? rows.join('') : renderEmptyState('暂无运行中的 GPU');
  }

  const tunList = $('colab-tunnels-list');
  if (tunList) {
    if (!tunnels.length) {
      tunList.innerHTML = renderEmptyState('暂无端口转发');
    } else {
      tunList.innerHTML = tunnels.map((t) => {
        const cls = t.state === 'open' ? (t.healthy ? 'ok' : 'warn') : t.state === 'failed' ? 'err' : 'warn';
        const tunSubParts = [
          t.label ? `<span data-no-i18n>${esc(t.label)}</span>` : '<span>SSH 回环转发</span>',
          t.reconnects > 0 ? `<span>重连 ${t.reconnects} 次</span>` : '',
          t.lastError ? `<span data-no-i18n>${esc(t.lastError)}</span>` : '',
        ].filter(Boolean);
        return `<div class="row">
          <div class="who">
            <div class="name">
              <span class="badge pill ${cls}">${esc(localizeColabState(t.state))}${t.healthy ? ' · 健康' : ''}</span>
              <span class="mono" data-no-i18n>${esc(t.localUrl)} → ${esc(t.session)}:${t.remotePort}</span>
            </div>
            <div class="sub">${tunSubParts.join(' · ')}</div>
          </div>
          <div class="acts">
            <button type="button" class="text" data-copy-text="${esc(t.localUrl)}" data-copy-label="本地地址">复制地址</button>
            <button type="button" class="text ghost" data-open-ext="${esc(t.localUrl)}">打开</button>
            <button type="button" class="text danger-outline" data-cw-tun-stop="${esc(t.id)}">关闭隧道</button>
          </div>
        </div>`;
      }).join('');
    }
  }
}


function syncPerksNavBadge(snap) {
  const badge = $('badge-perks');
  if (!badge) return;
  if (!snap || !snap.roi) {
    badge.hidden = true;
    return;
  }
  let todo = 0;
  if (!snap.roi.gcpClaimedThisMonth) todo++;
  if (!snap.gcloud?.hasBudgetGuard) todo++;
  if (todo > 0) {
    badge.textContent = String(todo);
    badge.className = 'opt-badge warn';
    badge.hidden = false;
  } else {
    badge.hidden = true;
  }
}


function renderPerks() {
  const snap = getState().perks;
  if (!snap) return;
  syncPerksNavBadge(snap);
  $('btn-perks-key-save')?.classList.remove('primary');

  const roi = snap.roi || {};
  const gc = snap.gcloud || {};
  const ak = snap.apiKey || {};

  getState().perksTier = roi.configuredTier || 'auto';
  NS.syncFieldLabel?.('perks-tier-select');

  // 1. Combined ROI Hero Card
  const hero = $('perks-roi-hero');
  if (hero) {
    const total = Math.max(0.01, Number(roi.totalExtractedUsd || 0));
    const agW = Math.round((Number(roi.antigravityMonthUsd || 0) / total) * 100);
    const colabW = Math.round((Number(roi.colabUsedValueUsd || 0) / total) * 100);
    const gcpW = Math.round((Number(roi.gcpCreditClaimedUsd || 0) / total) * 100);
    const dockW = Math.max(0, 100 - agW - colabW - gcpW);
    const mult = Number(roi.roiMultiple || 0);
    const multCls = mult >= 1.0 ? '' : 'warn';
    const surplus = Number(roi.netSurplusUsd || 0);
    const surplusTxt = surplus >= 0
      ? `净赚 ${fmtMoney(surplus)} 超额回报`
      : `距回本还差 ${fmtMoney(Math.abs(surplus))}`;

    hero.innerHTML = `
      <div class="perks-hero-top">
        <div>
          <div class="label">${esc(roi.monthKey || '本月')} 已用价值 · 余 ${Number(roi.monthDaysLeft || 0)} 天</div>
          <div class="perks-hero-val">${esc(fmtMoney(roi.totalExtractedUsd || 0))} <span class="perks-hero-denom">/ ${esc(fmtMoney(roi.planMonthlyUsd || 0))}</span></div>
        </div>
        <div class="perks-hero-mult ${multCls}" data-tip="${esc(surplusTxt)}">${mult.toFixed(2)}x 回本</div>
      </div>
      <div class="perks-stack-bar" title="各独立权益池贡献占比">
        ${agW > 0 ? `<div class="perks-seg-ag" style="width:${agW}%"></div>` : ''}
        ${colabW > 0 ? `<div class="perks-seg-colab" style="width:${colabW}%"></div>` : ''}
        ${gcpW > 0 ? `<div class="perks-seg-gcp" style="width:${gcpW}%"></div>` : ''}
        ${dockW > 0 && Number(roi.dockEstimatedValueUsd || 0) > 0 ? `<div class="perks-seg-dock" style="width:${dockW}%"></div>` : ''}
      </div>
      <div class="perks-breakdown">
        <div class="perks-bk-item">
          <span class="k"><i class="perks-dot perks-seg-ag"></i>Antigravity 主力等值</span>
          <span class="v">${esc(fmtMoney(roi.antigravityMonthUsd || 0))}</span>
        </div>
        <div class="perks-bk-item">
          <span class="k"><i class="perks-dot perks-seg-colab"></i>Colab 云算力消耗</span>
          <span class="v">${esc(fmtMoney(roi.colabUsedValueUsd || 0))} <span class="sub">余 ${Math.round(roi.colabBalanceCcu || 0)} CCU</span></span>
        </div>
        <div class="perks-bk-item">
          <span class="k"><i class="perks-dot perks-seg-gcp"></i>GCP/API 月度赠金</span>
          <span class="v">${esc(fmtMoney(roi.gcpCreditClaimedUsd || 0))} <span class="sub">/ ${esc(fmtMoney(roi.gcpCreditPotentialUsd || 0))}</span></span>
        </div>
        <div class="perks-bk-item">
          <span class="k"><i class="perks-dot perks-seg-dock"></i>GeminiDock 后台分流</span>
          <span class="v">${esc(fmtMoney(roi.dockEstimatedValueUsd || 0))} <span class="sub">${Number(roi.dockCompletedTasks || 0)} 次任务</span></span>
        </div>
      </div>`;
  }

  // 2. 7 Independent Quota Pools Matrix
  const matrix = $('perks-matrix');
  if (matrix) {
    const statusLabel = { active: '已激活', action_needed: '待操作', partial: '待加护栏', available: '可启用' };
    const statusCls = { active: 'ok', action_needed: 'warn', partial: 'warn', available: '' };
    matrix.innerHTML = (snap.perks || []).map((p) => {
      const cleanTitle = String(p.title || '').replace(/^\d+\.\s*/, '');
      const navBtn = p.actionView
        ? `<button type="button" class="text" data-perk-view="${esc(p.actionView)}">${esc(p.actionLabel || '前往')}</button>`
        : (p.actionUrl ? `<button type="button" class="text" data-open-ext="${esc(p.actionUrl)}">${esc(p.actionLabel || '打开')}</button>` : '');
      const checkBtn = p.checkKey
        ? `<button type="button" class="text${p.checked ? ' ghost' : ''}" data-perk-check="${esc(p.checkKey)}" data-perk-val="${p.checked ? '0' : '1'}">${p.checked ? '✓ 已打卡' : (p.checkKey === 'gcp_current_month' ? '打卡本月已领' : '标记已用')}</button>`
        : '';
      return `<div class="perk-card ${esc(p.status)}"${p.summary ? ` data-tip="${esc(p.summary)}"` : ''}>
        <div>
          <div class="perk-card-head">
            <div class="perk-card-title">${esc(cleanTitle)}</div>
            <span class="badge pill ${statusCls[p.status] || ''}">${esc(statusLabel[p.status] || p.status)}</span>
          </div>
          <div class="perk-card-metric perks-card-metric-gap">${esc(p.metricText)}</div>
          ${p.expiresNote ? `<div class="sub perks-card-note-gap">${esc(p.expiresNote)}</div>` : ''}
        </div>
        <div class="perk-card-foot">
          <span></span>
          <div class="acts">${checkBtn}${navBtn}</div>
        </div>
      </div>`;
    }).join('');
  }

  // 3. 4-Step GCP Claim & Anti-Overcharge Checklist + gcloud Audit
  const gcpMeta = $('perks-gcp-meta');
  if (gcpMeta) {
    gcpMeta.innerHTML = `<span class="badge ${gc.hasBudgetGuard ? 'ok' : 'warn'}">${gc.hasBudgetGuard ? '预算护栏已生效' : `建议设 $${Math.round(gc.recommendedBudgetUsd || 95)} 预算护栏`}</span>`;
  }
  const stepsHost = $('perks-claim-steps');
  if (stepsHost) {
    stepsHost.innerHTML = (snap.claimSteps || []).map((st) => {
      const canToggle = st.checkKey === 'auto_apply' || st.checkKey === 'prepay_activated';
      const toggleBtn = canToggle
        ? `<button type="button" class="text ${st.done ? 'ghost' : ''}" data-perk-check="${esc(st.checkKey)}" data-perk-val="${st.done ? '0' : '1'}">${st.done ? '✓ 已确认' : '标记完成'}</button>`
        : '';
      const linkBtn = st.actionUrl
        ? `<button type="button" class="text" data-open-ext="${esc(st.actionUrl)}">${esc(st.actionLabel || '打开')}</button>`
        : '';
      return `<div class="row"${st.description ? ` data-tip="${esc(st.description)}"` : ''}>
        <div class="who">
          <div class="name">
            <span class="badge pill ${st.done ? 'ok' : 'warn'}">${st.done ? '✓ ' : ''}#${st.step}</span>
            <span>${esc(st.title)}</span>
          </div>
        </div>
        <div class="acts">${toggleBtn}${linkBtn}</div>
      </div>`;
    }).join('');
  }

  const gcCard = $('perks-gcloud-card');
  if (gcCard) {
    const targetBilling = gc.projectBillingAccount || gc.primaryBillingId || '';
    const budgetsHtml = (gc.budgets || []).length
      ? (gc.budgets || []).map((b) => `<span class="badge ok mono">${esc(b.displayName || 'Budget')} · $${Number(b.amountUsd || 0).toFixed(0)}</span>`).join(' ')
      : '<span class="badge warn">暂未检测到低水位预算告警</span>';
    const canCreate = gc.installed && targetBilling;
    gcCard.innerHTML = `
      <div class="row-head perks-meta-row">
        <span class="label">本机 gcloud 预算体检</span>
        <div class="acts">
          <button type="button" class="text" data-copy-text="${esc(gc.budgetCreateCmd || '')}" data-copy-label="预算创建命令">复制命令</button>
          ${canCreate ? `<button type="button" class="text" id="btn-perks-create-budget">创建 $${Math.round(gc.recommendedBudgetUsd || 95)} 预算护栏</button>` : ''}
          <button type="button" class="text ghost" data-open-ext="${esc(gc.budgetSetupUrl || 'https://console.cloud.google.com/billing/budgets')}">打开 Console</button>
        </div>
      </div>
      <div class="sub perks-meta-row">
        CLI: ${gc.installed ? `<code class="mono" data-no-i18n>${esc(gc.binaryPath)}</code>` : '<span class="mono">未安装</span>'} ·
        账号: ${gc.activeAccount ? `<code class="mono" data-no-i18n>${esc(gc.activeAccount)}</code>` : '<span class="mono">未登录</span>'} ·
        项目: ${gc.activeProject ? `<code class="mono" data-no-i18n>${esc(gc.activeProject)}</code>` : '<span class="mono">未设置</span>'} ·
        结算: <b>${gc.projectBillingLinked ? '已绑定 (' + esc(gc.projectBillingAccount) + ')' : (targetBilling ? '开放号 ' + esc(targetBilling) : '未检测到')}</b>
      </div>
      <div class="perks-meta-row">${budgetsHtml}</div>
      ${gc.error ? `<div class="sub warn-text perks-key-row" data-no-i18n>${esc(gc.error)}</div>` : ''}
      <pre class="dock-pre perks-gcloud-pre">${esc(gc.budgetCreateCmd || '')}</pre>`;
  }

  // 4. GEMINI_API_KEY verification & export snippets
  const keyMeta = $('perks-key-meta');
  if (keyMeta) {
    if (ak.verified) {
      keyMeta.innerHTML = `<span class="badge ok mono">验活通过 · ${ak.modelCount} 模型 · ${ak.latencyMs}ms</span>`;
    } else if (ak.configured) {
      keyMeta.innerHTML = `<span class="badge warn mono">${esc(ak.masked || '已配置')} · 待验活</span>`;
    } else {
      keyMeta.innerHTML = '<span class="badge">未配置</span>';
    }
  }
  const keyStatusHost = $('perks-apikey-status');
  if (keyStatusHost) {
    const modelsTxt = (ak.sampleModels || []).join(' · ');
    const srcTxt = ak.source === 'env' ? `环境变量 ${ak.envVarName || 'GEMINI_API_KEY'}` : ak.source === 'file' ? '本地 0600 密钥文件' : '未配置';
    keyStatusHost.innerHTML = `
      <div class="sub perks-key-row">
        当前密钥: ${ak.masked ? `<code class="mono" data-no-i18n>${esc(ak.masked)}</code>` : '<span class="mono">未设置</span>'} · 来源: ${esc(srcTxt)}
        ${ak.error ? ` · <span class="danger-text" data-no-i18n>${esc(ak.error)}</span>` : ''}
      </div>
      ${modelsTxt ? `<div class="perks-models-line" data-no-i18n>${esc(modelsTxt)}</div>` : ''}`;
  }

  const snipsHost = $('perks-snippets-list');
  if (snipsHost) {
    snipsHost.innerHTML = (snap.exportSnippets || []).map((sn) => `
      <div class="perks-snip">
        <div class="perks-snip-head">
          <b>${esc(sn.label)}</b>
          <button type="button" class="text" data-copy-text="${esc(sn.content)}" data-copy-label="${esc(sn.label)}">复制</button>
        </div>
        <pre>${esc(sn.content)}</pre>
      </div>`).join('');
  }

  // 5. Third-party coding agents pilot scanner
  const pilotMeta = $('perks-pilot-meta');
  if (pilotMeta) {
    if (snap.pilotEndsDate) {
      pilotMeta.textContent = `试点至 ${snap.pilotEndsDate}`;
      pilotMeta.hidden = false;
    } else {
      pilotMeta.hidden = true;
    }
  }
  const agentsHost = $('perks-agents-list');
  if (agentsHost) {
    agentsHost.innerHTML = (snap.thirdPartyAgents || []).map((ag) => `
      <div class="row">
        <div class="who">
          <div class="name">
            <span class="badge pill ${ag.installed ? 'ok' : ''}">${ag.installed ? '已安装' : '未安装'}</span>
            <span data-no-i18n>${esc(ag.name)}</span>
          </div>
          <div class="sub" data-no-i18n>${esc([ag.command, ag.note, ag.path].filter(Boolean).join(' · '))}</div>
        </div>
      </div>`).join('');
  }
}


  Object.assign(NS, {
    renderColabRadar,
    buildUpdaterCardHtml,
    renderDockRadar,
    renderDockFleet,
    syncColabNavBadge,
    renderColabInspectBox,
    renderColabWorkbench,
    syncPerksNavBadge,
    renderPerks,
  });
})();
