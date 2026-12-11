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
  appendMessage('system', '同步对话已接入 Eino，并使用 Redis 上下文和 MySQL 历史。工具、RAG 与可观测性数据源尚未接入。');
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
chatInput.addEventListener('keydown', (event) => {
  if (event.key === 'Enter' && !event.shiftKey) {
    event.preventDefault();
    chatForm.requestSubmit();
  }
});

const initialView = window.location.hash.slice(1);
showView(views[initialView] ? initialView : 'chat');
loadHealth();

