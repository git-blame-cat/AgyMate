'use strict';

// ============================================================
// AgyMate Colab 云算力工作台与 Ultra 权益宝库模块
// 通过 window.__agymate 与 app.js 共享契约；不在顶层解构 app.js 后挂载符号
// ============================================================

(function () {
  const NS = (window.__agymate = window.__agymate || {});
  const {
    $,
    esc,
    humanizeError,
    getSwitch,
    localizeColabState,
    showStatus,
    copyText,
    openModal,
    closeModal,
    setBtnBusy,
    openConfirmModal,
    openDetailModal,
    openPopoverHost,
    renderColabInspectBox,
    renderColabWorkbench,
    renderPerks,
  } = NS;

  const getState = () => NS.state || {};
  const api = (...args) => NS.api(...args);
  const switchView = (...args) => NS.switchView(...args);
  const loadOverview = (...args) => NS.loadOverview(...args);
  const renderOverview = (...args) => NS.renderOverview(...args);
  const openExternalLink = (...args) => NS.openExternalLink(...args);
  const syncFieldLabel = (...args) => NS.syncFieldLabel(...args);

  let colabInFlight = null;
  let perksInFlight = null;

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
    const ov = getState().overview || {};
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

  async function loadColabWorkbench(refresh = false) {
    if (!refresh && colabInFlight) return colabInFlight;
    const run = (async () => {
      try {
        const data = await api(`/api/colab/workbench${refresh ? '?refresh=1' : ''}`);
        getState().colabWB = data;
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
        getState().perks = data;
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

  async function handleColabRadarAction(colabBtn) {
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
        if (getState().overview) {
          getState().overview.colab = snap;
          getState().overview.colabAccounts = snap.accounts || [];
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
          if (getState().overview && res.colab) {
            getState().overview.colab = res.colab;
            getState().overview.colabAccounts = res.colab.accounts || [];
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
          if (getState().overview && res.colab) {
            getState().overview.colab = res.colab;
            getState().overview.colabAccounts = res.colab.accounts || [];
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

  function wireColabPerksEvents(ctx) {
    const _api = (ctx && ctx.api) || api;
    const _switchView = (ctx && ctx.switchView) || switchView;
    const _loadOverview = (ctx && ctx.loadOverview) || loadOverview;
    void _api;
    void _switchView;
    void _loadOverview;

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
        getState().colabInspect = res.inspection || null;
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
          gpu: getState().cwGpu || 'L4',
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
        getState().colabWB = res.workbench || getState().colabWB;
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
        getState().colabWB = res.workbench || getState().colabWB;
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
            gpu: getState().nbGpu || 'T4',
          }),
        });
        getState().colabWB = res.workbench || getState().colabWB;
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
          getState().cwGpu = presetBtn.dataset.cwPresetGpu;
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
            getState().colabWB = res.workbench || getState().colabWB;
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
          getState().colabWB = res.workbench || getState().colabWB;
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
            getState().colabWB = res.workbench || getState().colabWB;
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
          getState().colabWB = res.workbench || getState().colabWB;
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
            gpu: getState().csGpu || 'L4',
            minVramGib: Number($('cs-min-vram').value || 0),
            highMem: getSwitch('cs-highmem'),
            maxHours: Number($('cs-max-hours').value || 4),
            idleTimeoutMin: Number($('cs-idle-min').value || 30),
            spendingCapCcu: Number($('cs-spend-cap').value || 0),
            balanceFloorCcu: Number($('cs-bal-floor').value || 0),
          }),
        });
        getState().colabWB = res.workbench || getState().colabWB;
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
        getState().perks = res.perks || getState().perks;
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
        getState().perks = res.perks || getState().perks;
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
        getState().perks = res.perks || getState().perks;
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
          getState().perks = res.perks || getState().perks;
          renderPerks();
          showStatus('已清除本地保存的 GEMINI_API_KEY', 'ok');
        },
      });
    });

    $('view-perks')?.addEventListener('click', async (e) => {
      if (e.target.closest('#btn-perks-create-budget')) {
        const gc = getState().perks?.gcloud || {};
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
            getState().perks = res.perks || getState().perks;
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
          getState().perks = res.perks || getState().perks;
          renderPerks();
          showStatus(val ? '已更新打卡状态' : '已取消标记', 'ok');
        } catch (err) {
          showStatus('更新状态失败：' + humanizeError(err), 'err');
        }
      }
    });
  }

  Object.assign(NS, {
    triggerColabLogin,
    openColabBindPop,
    loadColabWorkbench,
    openColabStartModal,
    loadPerks,
    handleColabRadarAction,
    wireColabPerksEvents,
  });
})();
