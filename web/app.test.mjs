import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import vm from 'node:vm';

class Element {
  children = [];
  listeners = {};
  value = '';
  disabled = false;
  textContent = '';
  classList = { toggle() {} };
  style = {};
  append(...nodes) { this.children.push(...nodes); }
  replaceChildren(...nodes) { this.children = nodes; }
  addEventListener(name, listener) { this.listeners[name] = listener; }
  setAttribute() {}
  removeAttribute() {}
  scrollIntoView() {}
  focus() { this.focused = true; }
  remove() { this.removed = true; }
  reset() {}
}

function app(fetcher) {
  const nodes = new Map();
  const context = vm.createContext({
    document: {
      querySelector: (id) => {
        if (!nodes.has(id)) nodes.set(id, new Element());
        return nodes.get(id);
      },
      querySelectorAll: () => [],
      createElement: () => new Element(),
      createElementNS: () => new Element(),
      createTextNode: (textContent) => ({ textContent }),
    },
    window: {
      localStorage: { getItem: () => null, setItem() {} },
      crypto: { randomUUID: () => 'fixture-id' },
      history: { replaceState() {} }, location: { hash: '' },
    },
    URLSearchParams,
    AbortSignal,
    fetch: fetcher || (async () => ({ ok: true, json: async () => ({ success: true, data: { ready: true } }) })),
  });
  vm.runInContext(readFileSync(new URL('./app.js', import.meta.url), 'utf8'), context);
  return { nodes, run: (source) => vm.runInContext(source, context) };
}

test('knowledge results render untrusted text and delete the logical document', async () => {
  const calls = [];
  const { nodes, run } = app(async (url, options) => {
    calls.push({ url, options });
    return { ok: true, json: async () => ({ success: true, data: { ready: true } }) };
  });
  run('renderKnowledgeResults([{document:{id:"runbook-1",title:"<img onerror=alert(1)>",content:"<script>bad()</script>"},score:0.5}])');
  const card = nodes.get('#knowledgeResults').children[0];
  assert.equal(card.children[0].children[0].textContent, '<img onerror=alert(1)>');
  assert.equal(card.children[2].textContent, '<script>bad()</script>');
  await card.children[3].listeners.click();
  assert.equal(calls.at(-1).url, '/api/v1/knowledge/documents/runbook-1');
  assert.equal(calls.at(-1).options.method, 'DELETE');
  assert.equal(card.removed, true);
});

test('failed deletion keeps the result available for retry', async () => {
  const { nodes, run } = app(async () => ({ ok: false, json: async () => ({ success: false, message: '删除失败' }) }));
  run('renderKnowledgeResults([{document:{id:"keep"}}])');
  const card = nodes.get('#knowledgeResults').children[0];
  await card.children[3].listeners.click();
  assert.equal(card.removed, undefined);
  assert.equal(card.children[3].disabled, false);
});

test('chat failure restores composer and preserves a visible error', async () => {
  const { nodes } = app(async () => ({ ok: false, json: async () => ({ success: false, message: '服务暂不可用' }) }));
  nodes.get('#chatInput').value = '排查延迟';
  await nodes.get('#chatForm').listeners.submit({ preventDefault() {} });
  assert.equal(nodes.get('#chatInput').disabled, false);
  assert.equal(nodes.get('#sendMessage').disabled, false);
  assert.equal(nodes.get('#chatInput').focused, true);
  assert.equal(nodes.get('#chatMessages').children.length, 2);
});

test('metric parsing only sums the requested family', () => {
  const { run } = app();
  const metrics = 'x_total{status="200"} 3\nx_total_extra 99\nx_total{status="500"} 2';
  assert.equal(run(`sumMetric(${JSON.stringify(metrics)}, "x_total")`), 5);
});

test('overview renders source limitations and labels from actual data', async () => {
  const { nodes } = app(async (url) => ({ ok: true, json: async () => ({ success: true, data: url.includes('overview') ? {
    alerts: [{ name: 'PilotUnavailable', state: 'firing', annotations: { description: '<unsafe>' } }], metrics: [],
    limitations: ['logs unavailable'], degraded: true,
  } : { ready: true } }) }));
  await nodes.get('#observationForm').listeners.submit({ preventDefault() {} });
  assert.match(nodes.get('#observationNotice').textContent, /logs unavailable/);
  assert.equal(nodes.get('#alertResults').children[0].children[1].textContent, '<unsafe>');
});

test('empty knowledge results still expose retrieval degradation', async () => {
  const { nodes } = app(async (url) => ({ ok: true, json: async () => ({ success: true, data: url.includes('search/detailed') ? {
    items: [], method: 'bm25', degraded: true, limitations: ['vector unavailable'],
  } : { ready: true } }) }));
  nodes.get('#knowledgeQuery').value = 'missing';
  await nodes.get('#knowledgeSearchForm').listeners.submit({ preventDefault() {} });
  assert.match(nodes.get('#knowledgeNotice').textContent, /vector unavailable/);
  assert.equal(nodes.get('#knowledgeResults').children.length, 0);
});
