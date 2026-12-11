const views = {
  chat: {
    title: '智能对话',
    description: '统一承载对话、分析过程与排障结论。',
  },
  observability: {
    title: '可观测性',
    description: '在同一视图中关联指标、日志与调用链。',
  },
  knowledge: {
    title: '知识库',
    description: '沉淀排障经验并为 Agent 提供可追溯依据。',
  },
};

const navItems = [...document.querySelectorAll('[data-view]')];
const panels = [...document.querySelectorAll('[data-panel]')];
const pageTitle = document.querySelector('#pageTitle');
const pageDescription = document.querySelector('#pageDescription');
const serviceStatus = document.querySelector('#serviceStatus');
const refreshHealth = document.querySelector('#refreshHealth');
const chatForm = document.querySelector('#chatForm');
const chatInput = document.querySelector('#chatInput');
const chatMessages = document.querySelector('#chatMessages');
const sendMessage = document.querySelector('#sendMessage');
const sessionMeta = document.querySelector('#sessionMeta');
const loadHistoryButton = document.querySelector('#loadHistory');
const clearHistoryButton = document.querySelector('#clearHistory');
const knowledgeForm = document.querySelector('#knowledgeForm');
const knowledgeTitle = document.querySelector('#knowledgeTitle');
const knowledgeSource = document.querySelector('#knowledgeSource');
const knowledgeContent = document.querySelector('#knowledgeContent');
const saveKnowledge = document.querySelector('#saveKnowledge');
const knowledgeSearchForm = document.querySelector('#knowledgeSearchForm');
const knowledgeQuery = document.querySelector('#knowledgeQuery');
const knowledgeNotice = document.querySelector('#knowledgeNotice');
const knowledgeResults = document.querySelector('#knowledgeResults');
const httpRequestCount = document.querySelector('#httpRequestCount');
const chatRequestCount = document.querySelector('#chatRequestCount');
const metricsNotice = document.querySelector('#metricsNotice');
const logSearchForm = document.querySelector('#logSearchForm');
const logQuery = document.querySelector('#logQuery');
const logLevel = document.querySelector('#logLevel');
const logNotice = document.querySelector('#logNotice');
const logResults = document.querySelector('#logResults');

function getOrCreateID(key, prefix) {
  const existing = window.localStorage.getItem(key);
  if (existing) return existing;
  const randomPart = window.crypto?.randomUUID?.() || `${Date.now()}-${Math.random().toString(16).slice(2)}`;
  const value = `${prefix}-${randomPart}`;
  window.localStorage.setItem(key, value);
  return value;
}

const userID = getOrCreateID('pilot.user_id', 'user');
const sessionID = getOrCreateID('pilot.session_id', 'session');
sessionMeta.textContent = `会话 ${sessionID.slice(-8)}`;

function showView(name) {
  const view = views[name] || views.chat;
  navItems.forEach((item) => {
    const active = item.dataset.view === name;
    item.classList.toggle('is-active', active);
    if (active) item.setAttribute('aria-current', 'page');
    else item.removeAttribute('aria-current');
  });
  panels.forEach((panel) => {
    panel.hidden = panel.dataset.panel !== name;
  });
  pageTitle.textContent = view.title;
  pageDescription.textContent = view.description;
  window.history.replaceState(null, '', `#${name}`);
  if (name === 'observability') {
    loadMetrics();
    loadLogs();
  }
}

function sumMetric(text, metricName) {
  return text.split('\n')
    .filter((line) => line.startsWith(metricName) && !line.startsWith('#'))
    .reduce((sum, line) => sum + (Number(line.trim().split(/\s+/).at(-1)) || 0), 0);
}

async function loadMetrics() {
  metricsNotice.textContent = '正在读取 /metrics…';
  try {
    const response = await fetch('/metrics', { headers: { Accept: 'text/plain' } });
    if (!response.ok) throw new Error('指标读取失败');
    const text = await response.text();
    httpRequestCount.textContent = String(Math.round(sumMetric(text, 'pilot_http_requests_total')));
    chatRequestCount.textContent = String(Math.round(sumMetric(text, 'pilot_chat_requests_total')));
    metricsNotice.textContent = '数据来自当前 Pilot 进程，刷新或重新进入本页可更新。';
  } catch (error) {
    metricsNotice.textContent = error instanceof Error ? error.message : '指标读取失败';
  }
}

function renderLogs(entries) {
  logResults.replaceChildren();
  entries.forEach((entry) => {
    const article = document.createElement('article');
    const heading = document.createElement('div');
    const level = document.createElement('strong');
    const timestamp = document.createElement('time');
    const message = document.createElement('p');
    const trace = document.createElement('small');
    level.textContent = entry.level || 'INFO';
    level.className = `log-level is-${(entry.level || 'info').toLowerCase()}`;
    timestamp.textContent = entry.timestamp ? new Date(entry.timestamp).toLocaleString() : '';
    message.textContent = entry.message || '';
    trace.textContent = entry.trace_id ? `Trace ${entry.trace_id}` : 'No trace context';
    heading.append(level, timestamp);
    article.append(heading, message, trace);
    logResults.append(article);
  });
}

async function loadLogs(event) {
  event?.preventDefault();
  logNotice.textContent = '正在查询 Elasticsearch…';
  try {
    const params = new URLSearchParams({ limit: '50' });
    if (logQuery.value.trim()) params.set('q', logQuery.value.trim());
    if (logLevel.value) params.set('level', logLevel.value);
    const response = await fetch(`/api/v1/observability/logs?${params}`, { headers: { Accept: 'application/json' } });
    const payload = await response.json();
    if (!response.ok || !payload.success || !Array.isArray(payload.data)) {
      throw new Error(payload.message || '日志查询失败');
    }
    renderLogs(payload.data);
    logNotice.textContent = payload.data.length ? `返回最近 ${payload.data.length} 条日志。` : '没有匹配的运行日志。';
  } catch (error) {
    logNotice.textContent = error instanceof Error ? error.message : '日志查询失败';
  }
}

function setServiceStatus(state, label) {
  serviceStatus.className = `status-chip is-${state}`;
  serviceStatus.innerHTML = '<span class="status-dot"></span>';
  serviceStatus.append(document.createTextNode(label));
}

async function loadHealth() {
  setServiceStatus('checking', '正在检查服务');
  refreshHealth.disabled = true;
  try {
    const response = await fetch('/api/v1/health', { headers: { Accept: 'application/json' } });
    const payload = await response.json();
    if (!response.ok || !payload.success || !payload.data?.ready) {
      setServiceStatus('warning', '服务尚未就绪');
      return;
    }
    setServiceStatus('online', '服务在线');
  } catch {
    setServiceStatus('offline', '服务不可用');
  } finally {
    refreshHealth.disabled = false;
  }
}

function appendMessage(role, content) {
  const article = document.createElement('article');
  article.className = `message is-${role}`;

  const avatar = document.createElement('span');
  avatar.className = 'message-avatar';
  avatar.textContent = role === 'user' ? 'YOU' : role === 'assistant' ? 'AI' : 'SYS';

  const body = document.createElement('div');
  const label = document.createElement('small');
  label.textContent = role === 'user' ? '你' : role === 'assistant' ? 'Pilot AI' : '系统';
  const text = document.createElement('p');
  text.textContent = content;
  body.append(label, text);
  article.append(avatar, body);
  chatMessages.append(article);
  article.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
}

function resetMessages() {
  chatMessages.replaceChildren();
  appendMessage('system', '同步 ReAct Agent 已接入知识检索、运行日志与依赖健康检查工具，并保留 Redis/MySQL 会话记忆。');
}

function renderKnowledgeResults(results) {
  knowledgeResults.replaceChildren();
  results.forEach((result) => {
    const article = document.createElement('article');
    const heading = document.createElement('div');
    const title = document.createElement('h3');
    const score = document.createElement('span');
    const source = document.createElement('small');
    const content = document.createElement('p');
    const remove = document.createElement('button');
    const document = result.document || {};
    title.textContent = document.title || '未命名文档';
    score.textContent = `相关度 ${Number(result.score || 0).toFixed(2)}`;
    source.textContent = document.source || document.id || '知识库';
    content.textContent = document.content || '';
    remove.type = 'button';
    remove.className = 'text-button is-danger';
    remove.textContent = '删除';
    remove.addEventListener('click', async () => {
      if (!document.id) return;
      remove.disabled = true;
      try {
        const response = await fetch(`/api/v1/knowledge/documents/${encodeURIComponent(document.id)}`, { method: 'DELETE' });
        const payload = await response.json();
        if (!response.ok || !payload.success) throw new Error(payload.message || '删除失败');
        article.remove();
        knowledgeNotice.textContent = '文档已从索引删除。';
      } catch (error) {
        knowledgeNotice.textContent = error instanceof Error ? error.message : '删除失败';
        remove.disabled = false;
      }
    });
    heading.append(title, score);
    article.append(heading, source, content, remove);
    knowledgeResults.append(article);
  });
}

async function submitKnowledge(event) {
  event.preventDefault();
  saveKnowledge.disabled = true;
  try {
    const response = await fetch('/api/v1/knowledge/documents', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
      body: JSON.stringify({
        title: knowledgeTitle.value.trim(),
        source: knowledgeSource.value.trim(),
        content: knowledgeContent.value.trim(),
      }),
    });
    const payload = await response.json();
    if (!response.ok || !payload.success) throw new Error(payload.message || '写入失败');
    knowledgeNotice.textContent = `已写入：${payload.data.title}`;
    knowledgeForm.reset();
  } catch (error) {
    knowledgeNotice.textContent = error instanceof Error ? error.message : '写入失败';
  } finally {
    saveKnowledge.disabled = false;
  }
}

async function searchKnowledge(event) {
  event.preventDefault();
  const query = knowledgeQuery.value.trim();
  if (!query) return;
  knowledgeNotice.textContent = '正在检索…';
  try {
    const params = new URLSearchParams({ q: query, limit: '10' });
    const response = await fetch(`/api/v1/knowledge/search?${params}`, { headers: { Accept: 'application/json' } });
    const payload = await response.json();
    if (!response.ok || !payload.success || !Array.isArray(payload.data)) {
      throw new Error(payload.message || '检索失败');
    }
    renderKnowledgeResults(payload.data);
    knowledgeNotice.textContent = payload.data.length ? `找到 ${payload.data.length} 条结果。` : '没有找到相关文档。';
  } catch (error) {
    knowledgeNotice.textContent = error instanceof Error ? error.message : '检索失败';
  }
}

async function loadHistory() {
  loadHistoryButton.disabled = true;
  try {
    const query = new URLSearchParams({ user_id: userID, session_id: sessionID });
    const response = await fetch(`/api/v1/chat/history?${query}`, { headers: { Accept: 'application/json' } });
    const payload = await response.json();
    if (!response.ok || !payload.success || !Array.isArray(payload.data)) {
      throw new Error(payload.message || '历史加载失败');
    }
    resetMessages();
    payload.data.forEach((message) => {
      if (message.role === 'user' || message.role === 'assistant') {
        appendMessage(message.role, message.content || '');
      }
    });
  } catch (error) {
    appendMessage('system', error instanceof Error ? error.message : '历史加载失败');
  } finally {
    loadHistoryButton.disabled = false;
  }
}

async function clearHistory() {
  clearHistoryButton.disabled = true;
  try {
    const query = new URLSearchParams({ user_id: userID, session_id: sessionID });
    const response = await fetch(`/api/v1/chat/history?${query}`, {
      method: 'DELETE',
      headers: { Accept: 'application/json' },
    });
    const payload = await response.json();
    if (!response.ok || !payload.success) {
      throw new Error(payload.message || '会话清理失败');
    }
    resetMessages();
  } catch (error) {
    appendMessage('system', error instanceof Error ? error.message : '会话清理失败');
  } finally {
    clearHistoryButton.disabled = false;
  }
}

async function submitChat(event) {
  event.preventDefault();
  const query = chatInput.value.trim();
  if (!query || sendMessage.disabled) return;

  appendMessage('user', query);
  chatInput.value = '';
  chatInput.disabled = true;
  sendMessage.disabled = true;
  sendMessage.textContent = '思考中…';

  try {
    const response = await fetch('/api/v1/chat', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
      body: JSON.stringify({ user_id: userID, session_id: sessionID, query }),
    });
    const payload = await response.json();
    if (!response.ok || !payload.success || typeof payload.data !== 'string') {
      throw new Error(payload.message || '对话请求失败');
    }
    appendMessage('assistant', payload.data);
  } catch (error) {
    appendMessage('system', error instanceof Error ? error.message : '对话请求失败');
  } finally {
    chatInput.disabled = false;
    sendMessage.disabled = false;
    sendMessage.textContent = '发送';
    chatInput.focus();
  }
}

navItems.forEach((item) => item.addEventListener('click', () => showView(item.dataset.view)));
refreshHealth.addEventListener('click', loadHealth);
chatForm.addEventListener('submit', submitChat);
loadHistoryButton.addEventListener('click', loadHistory);
clearHistoryButton.addEventListener('click', clearHistory);
knowledgeForm.addEventListener('submit', submitKnowledge);
knowledgeSearchForm.addEventListener('submit', searchKnowledge);
logSearchForm.addEventListener('submit', loadLogs);
chatInput.addEventListener('keydown', (event) => {
  if (event.key === 'Enter' && !event.shiftKey) {
    event.preventDefault();
    chatForm.requestSubmit();
  }
});

const initialView = window.location.hash.slice(1);
showView(views[initialView] ? initialView : 'chat');
loadHealth();

