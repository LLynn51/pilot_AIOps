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

navItems.forEach((item) => item.addEventListener('click', () => showView(item.dataset.view)));
refreshHealth.addEventListener('click', loadHealth);

const initialView = window.location.hash.slice(1);
showView(views[initialView] ? initialView : 'chat');
loadHealth();

