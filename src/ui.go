package main

const indexHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="UTF-8" />
<meta name="viewport" content="width=device-width, initial-scale=1.0" />
<title>Clash 订阅解密中转工具</title>
<link rel="icon" type="image/svg+xml" href="/favicon.svg?v=14" />
<link rel="icon" href="/favicon.ico?v=14" sizes="any" />
<style>
  :root {
    --bg: #f4f6f9;
    --card: #ffffff;
    --text: #1f2937;
    --muted: #6b7280;
    --border: #d1d5db;
    --primary: #0f766e;
    --primary-hover: #115e59;
    --danger: #dc2626;
    --ok-bg: #ecfdf5;
    --ok-text: #065f46;
    --err-bg: #fef2f2;
    --err-text: #991b1b;
  }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    padding: 24px 16px 40px;
    font-family: "Segoe UI", "Microsoft YaHei", system-ui, sans-serif;
    background: var(--bg);
    color: var(--text);
  }
  .wrap { max-width: 720px; margin: 0 auto; }
  .card {
    background: var(--card);
    border-radius: 12px;
    padding: 20px 24px;
    box-shadow: 0 2px 12px rgba(0,0,0,0.06);
    margin-bottom: 16px;
  }
  h1 { margin: 0 0 6px; font-size: 20px; display: flex; align-items: center; gap: 10px; }
  .title-icon { width: 24px; height: 24px; flex-shrink: 0; }
  .badge { font-size: 12px; font-weight: 600; background: #ccfbf1; color: #0f766e; padding: 2px 8px; border-radius: 999px; }
  .sub { margin: 0; color: var(--muted); font-size: 13px; }
  .sub-box {
    display: flex; gap: 8px; align-items: center; margin-top: 12px;
    background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 8px; padding: 10px 12px;
  }
  .sub-box code { flex: 1; font-family: Consolas, monospace; font-size: 14px; color: #0f766e; word-break: break-all; }
  .sub-tag { font-size: 11px; font-weight: 600; background: #e2e8f0; color: #334155; padding: 2px 6px; border-radius: 4px; white-space: nowrap; }
  .sub-tag.primary { background: #ccfbf1; color: #0f766e; }
  .lan-box { display: none; margin-top: 10px; }
  .lan-box.show { display: block; }
  label { display: block; font-size: 13px; font-weight: 600; margin: 14px 0 6px; }
  input[type="text"], input[type="password"], input[type="number"] {
    width: 100%; padding: 9px 12px; border: 1px solid var(--border); border-radius: 8px;
    font-size: 14px; font-family: Consolas, "Microsoft YaHei", monospace; outline: none;
  }
  .pw-wrap { display: flex; gap: 8px; align-items: center; }
  .pw-wrap input { flex: 1; }
  .pw-wrap button { white-space: nowrap; }
  input:focus { border-color: var(--primary); box-shadow: 0 0 0 3px rgba(15,118,110,0.12); }
  .row { display: grid; grid-template-columns: 140px 1fr; gap: 12px; }
  .check-row { display: flex; gap: 20px; flex-wrap: wrap; margin-top: 14px; font-size: 13px; }
  .check-row label { display: flex; align-items: center; gap: 6px; margin: 0; font-weight: 500; cursor: pointer; }
  .actions { display: flex; gap: 10px; flex-wrap: wrap; margin-top: 18px; align-items: center; }
  .actions-right { display: flex; gap: 10px; margin-left: auto; }
  button {
    border: none; border-radius: 8px; padding: 9px 16px; font-size: 14px; font-weight: 600;
    cursor: pointer; transition: background 0.15s;
  }
  .btn-primary { background: var(--primary); color: #fff; }
  .btn-primary:hover { background: var(--primary-hover); }
  .btn-secondary { background: #e5e7eb; color: #111827; }
  .btn-secondary:hover { background: #d1d5db; }
  .btn-danger { background: #fee2e2; color: var(--danger); }
  .btn-danger:hover { background: #fecaca; }
  .status {
    margin-top: 14px; padding: 10px 12px; border-radius: 8px; font-size: 13px;
    display: none; white-space: pre-wrap; line-height: 1.5;
  }
  .status.ok { display: block; background: var(--ok-bg); color: var(--ok-text); }
  .status.err { display: block; background: var(--err-bg); color: var(--err-text); }
  .log-head { display: flex; justify-content: space-between; align-items: center; margin-bottom: 8px; }
  .log-head h2 { margin: 0; font-size: 15px; }
  pre.logs {
    margin: 0; background: #111827; color: #e5e7eb; padding: 12px; border-radius: 8px;
    font-size: 12px; font-family: Consolas, monospace; max-height: 220px; overflow: auto;
    white-space: pre-wrap; word-break: break-all;
  }
  .hint { font-size: 12px; color: var(--muted); margin-top: 6px; }
</style>
</head>
<body>
<div class="wrap">
  <div class="card">
    <h1><img class="title-icon" src="/favicon.svg?v=14" alt="" />Clash 订阅解密中转工具 <span class="badge">Go 托盘轻量版</span></h1>
    <p class="sub">无黑框运行，设置页面仅限本机访问；开启局域网访问后，同网段设备可通过局域网地址拉取 /sub 订阅。</p>
    <div class="sub-box">
      <span class="sub-tag">本机</span>
      <code id="localSubUrl">http://127.0.0.1:18080/sub</code>
      <button class="btn-secondary" onclick="copyText(document.getElementById('localSubUrl').textContent)">复制地址</button>
    </div>
    <div id="lanBox" class="lan-box"></div>
  </div>

  <div class="card">
    <label for="subUrl">远程订阅链接</label>
    <input type="text" id="subUrl" placeholder="https://..." autocomplete="off" />

    <label for="password">订阅解密密码</label>
    <div class="pw-wrap">
      <input type="password" id="password" placeholder="输入订阅解密密码（明文订阅可留空）" autocomplete="off" />
      <button type="button" id="pwToggleBtn" class="btn-secondary" onclick="togglePasswordVisible()">显示</button>
    </div>

    <div class="row">
      <div>
        <label for="port">本地端口</label>
        <input type="number" id="port" min="1024" max="65535" value="18080" />
      </div>
      <div>
        <label for="fallbackProxy">备用代理地址（直连失败时自动回退）</label>
        <input type="text" id="fallbackProxy" placeholder="http://127.0.0.1:7897" autocomplete="off" />
      </div>
    </div>

    <div class="check-row">
      <label><input type="checkbox" id="preferProxy" /> 优先通过代理拉取上游</label>
      <label><input type="checkbox" id="allowLAN" onchange="toggleAllowLAN()" /> 允许局域网访问</label>
      <label><input type="checkbox" id="autoStart" onchange="toggleAutoStart()" /> 开机自动启动</label>
    </div>
    <div class="hint">托盘隐藏后：再次双击 Clash订阅解密.exe 会立即恢复显示托盘图标并打开本页（开机自启仍会保持隐藏状态）。开启局域网访问后仅开放 /sub 接口，本设置页与密码管理仍仅限本机访问。</div>

    <div class="actions">
      <button class="btn-primary" onclick="saveConfig(false)">保存配置</button>
      <button class="btn-secondary" onclick="saveConfig(true)">保存并测试解密</button>
      <div class="actions-right">
        <button id="trayBtn" class="btn-secondary" onclick="toggleHideTray()">隐藏托盘图标</button>
        <button class="btn-danger" onclick="quitApp()">退出后台程序</button>
      </div>
    </div>

    <div id="status" class="status"></div>
  </div>

  <div class="card">
    <div class="log-head">
      <h2>运行日志</h2>
      <button class="btn-secondary" style="padding:5px 10px;font-size:12px;" onclick="loadLogs()">刷新日志</button>
    </div>
    <pre id="logs" class="logs">加载中...</pre>
  </div>
</div>

<script>
let trayHidden = false;

function updateTrayBtn() {
  const btn = document.getElementById('trayBtn');
  btn.textContent = trayHidden ? '显示托盘图标' : '隐藏托盘图标';
}

function togglePasswordVisible() {
  const input = document.getElementById('password');
  const btn = document.getElementById('pwToggleBtn');
  const show = input.type === 'password';
  input.type = show ? 'text' : 'password';
  btn.textContent = show ? '隐藏' : '显示';
}

function formatBytes(n) {
  if (!isFinite(n) || n < 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let idx = 0;
  let val = n;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return (idx === 0 ? val.toFixed(0) : val.toFixed(2)) + ' ' + units[idx];
}

function formatUserInfo(raw) {
  if (!raw) return '';
  const kv = {};
  raw.split(';').forEach((part) => {
    const seg = part.trim();
    const eq = seg.indexOf('=');
    if (eq > 0) {
      kv[seg.slice(0, eq).trim().toLowerCase()] = Number(seg.slice(eq + 1).trim());
    }
  });
  const parts = [];
  if (isFinite(kv.total) && kv.total > 0) {
    const used = (isFinite(kv.upload) ? kv.upload : 0) + (isFinite(kv.download) ? kv.download : 0);
    const remain = Math.max(0, kv.total - used);
    const pct = ((remain / kv.total) * 100).toFixed(1);
    parts.push('已用 ' + formatBytes(used) + ' / 总计 ' + formatBytes(kv.total) + '（剩余 ' + formatBytes(remain) + '，' + pct + '%）');
  }
  if (isFinite(kv.expire) && kv.expire > 0) {
    const d = new Date(kv.expire * 1000);
    if (!isNaN(d.getTime())) {
      const pad = (v) => String(v).padStart(2, '0');
      parts.push('到期 ' + d.getFullYear() + '-' + pad(d.getMonth() + 1) + '-' + pad(d.getDate()));
    }
  }
  return parts.length ? parts.join(' · ') : raw;
}

function showStatus(msg, ok) {
  const el = document.getElementById('status');
  el.textContent = msg;
  el.className = 'status ' + (ok ? 'ok' : 'err');
}

function renderLANUrls(enabled, items, fallbackUrls) {
  const box = document.getElementById('lanBox');
  box.innerHTML = '';
  if (!enabled) {
    box.className = 'lan-box';
    return;
  }
  box.className = 'lan-box show';
  const list = (items && items.length)
    ? items
    : (fallbackUrls || []).map((u) => ({ name: '', url: u, primary: false }));
  if (list.length === 0) {
    box.innerHTML = '<div class="hint">已开启局域网访问（监听 0.0.0.0），但未检测到可用的局域网 IPv4 地址。</div>';
    return;
  }
  list.forEach((it) => {
    const row = document.createElement('div');
    row.className = 'sub-box';
    const tag = document.createElement('span');
    tag.className = 'sub-tag' + (it.primary ? ' primary' : '');
    if (it.primary) {
      tag.textContent = it.name ? ('推荐 · ' + it.name) : '局域网';
    } else {
      tag.textContent = it.name ? it.name : '局域网';
    }
    const code = document.createElement('code');
    code.textContent = it.url;
    const btn = document.createElement('button');
    btn.className = 'btn-secondary';
    btn.textContent = '复制地址';
    btn.onclick = () => copyText(it.url);
    row.appendChild(tag);
    row.appendChild(code);
    row.appendChild(btn);
    box.appendChild(row);
  });
}

async function loadConfig() {
  const res = await fetch('/api/config');
  const data = await res.json();
  document.getElementById('subUrl').value = data.config.subscription_url || '';
  document.getElementById('password').value = data.config.login_password || '';
  document.getElementById('port').value = data.config.port || 18080;
  document.getElementById('fallbackProxy').value = data.config.fallback_proxy || '';
  document.getElementById('preferProxy').checked = !!data.config.prefer_proxy;
  document.getElementById('allowLAN').checked = !!data.config.allow_lan;
  renderLANUrls(!!data.config.allow_lan, data.lan_items || [], data.lan_urls || []);
  trayHidden = !!data.config.hide_tray;
  updateTrayBtn();
  document.getElementById('autoStart').checked = !!data.auto_start;
  document.getElementById('localSubUrl').textContent = 'http://127.0.0.1:' + (data.running_port || 18080) + '/sub';
}

async function saveConfig(andTest) {
  const payload = {
    subscription_url: document.getElementById('subUrl').value.trim(),
    login_password: document.getElementById('password').value,
    port: parseInt(document.getElementById('port').value, 10) || 18080,
    fallback_proxy: document.getElementById('fallbackProxy').value.trim(),
    prefer_proxy: document.getElementById('preferProxy').checked,
    hide_tray: trayHidden
  };
  try {
    const res = await fetch('/api/config', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload)
    });
    const data = await res.json();
    if (!res.ok) {
      showStatus('保存失败: ' + (data.error || res.status), false);
      return;
    }
    if (!andTest) {
      showStatus(data.message || '配置已保存到 config.json', true);
      loadLogs();
      return;
    }
    showStatus('配置已保存，正在拉取并测试解密，请稍候...', true);
    const tres = await fetch('/api/test', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: '{}'
    });
    const tdata = await tres.json();
    if (!tres.ok || !tdata.ok) {
      showStatus('测试失败: ' + (tdata.error || tres.status), false);
    } else {
      let msg = '测试成功！耗时 ' + tdata.elapsed_ms + ' ms，配置大小 ' + tdata.bytes + ' 字节（' + (tdata.encrypted ? '已本地 AES 解密' : '上游明文透传') + '）';
      if (tdata.userinfo) msg += '\n套餐流量: ' + formatUserInfo(tdata.userinfo);
      showStatus(msg, true);
    }
    loadLogs();
  } catch (e) {
    showStatus('请求失败: ' + e.message, false);
  }
}

async function toggleAutoStart() {
  const enable = document.getElementById('autoStart').checked;
  const res = await fetch('/api/autostart', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ enable })
  });
  const data = await res.json();
  if (!res.ok) {
    showStatus('设置开机自启失败: ' + (data.error || res.status), false);
    document.getElementById('autoStart').checked = !enable;
  } else {
    showStatus(enable ? '已开启开机自动启动' : '已关闭开机自动启动', true);
    loadLogs();
  }
}

async function toggleHideTray() {
  const hide = !trayHidden;
  const res = await fetch('/api/tray', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ hide })
  });
  const data = await res.json();
  if (!res.ok) {
    showStatus('切换托盘状态失败: ' + (data.error || res.status), false);
  } else {
    trayHidden = hide;
    updateTrayBtn();
    showStatus(hide ? '已隐藏系统托盘图标（并记住设置），随时可再次双击程序或点击按钮恢复' : '已恢复显示系统托盘图标', true);
    loadLogs();
  }
}

async function toggleAllowLAN() {
  const enable = document.getElementById('allowLAN').checked;
  try {
    const res = await fetch('/api/lan', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ enable })
    });
    const data = await res.json();
    if (!res.ok) {
      showStatus('切换局域网访问失败: ' + (data.error || res.status), false);
      document.getElementById('allowLAN').checked = !enable;
      return;
    }
    renderLANUrls(enable, data.lan_items || [], data.lan_urls || []);
    showStatus(enable ? '已开启局域网访问（监听 0.0.0.0，仅开放 /sub 接口；若其他设备无法访问请放行防火墙端口）' : '已关闭局域网访问（恢复仅监听 127.0.0.1）', true);
    setTimeout(() => {
      syncMetaState();
      loadLogs();
    }, 350);
  } catch (e) {
    showStatus('切换局域网访问失败: ' + e.message, false);
    document.getElementById('allowLAN').checked = !enable;
  }
}

async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text);
    showStatus('已复制订阅地址: ' + text, true);
  } catch {
    showStatus('请手动复制: ' + text, true);
  }
}

async function loadLogs() {
  try {
    const res = await fetch('/api/logs');
    const data = await res.json();
    document.getElementById('logs').textContent = (data.logs && data.logs.length) ? data.logs.join('\n') : '暂无日志';
  } catch {}
}

async function quitApp() {
  if (!confirm('确定要退出 Clash 订阅解密中转工具 吗？')) return;
  try {
    await fetch('/api/quit', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: '{}'
    });
  } catch {}
  showStatus('程序已退出，可以关闭此页面。', true);
}

async function syncMetaState() {
  try {
    const res = await fetch('/api/config');
    const data = await res.json();
    trayHidden = !!data.config.hide_tray;
    updateTrayBtn();
    document.getElementById('autoStart').checked = !!data.auto_start;
    document.getElementById('allowLAN').checked = !!data.config.allow_lan;
    renderLANUrls(!!data.config.allow_lan, data.lan_items || [], data.lan_urls || []);
  } catch {}
}

window.addEventListener('focus', () => {
  syncMetaState();
  loadLogs();
});

loadConfig();
loadLogs();
</script>
</body>
</html>`
