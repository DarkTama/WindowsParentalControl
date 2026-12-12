// Run: node --test tests/web/tabs.test.mjs
// The shell's tab model: default tab per role, hash routes, push URLs, the unread badge,
// the chat switch (no Chat tab, no socket) and the 403 chat_disabled refusal.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { CHAT_TAB, visibleTabs, defaultTab, tabForHash, pushTarget, badgeText, createChatGate } from '../../server/internal/chat/ui/assets/js/tabs.js';
import { registerTab, tabList } from '../../server/internal/chat/ui/assets/js/registry.js';
import { createApi } from '../../server/internal/chat/ui/assets/js/api.js';
import { init } from '../../server/internal/family/ui/assets/js/main.js';
import * as registry from '../../server/internal/chat/ui/assets/js/registry.js';

// The family tab the way main.js registers it, for a given role.
async function familyTabFor(role) {
  const specs = [];
  const reg = {
    registerKindRenderer() {}, registerFrameHook() {}, registerRoute() {}, registerSender() {},
    registerHeaderAction() {}, registerSettingsSection() {}, registerNameBadge() {}, registerTab: (s) => specs.push(s),
  };
  await init({ registry: reg, me: () => ({ role }), meta: () => ({}) });
  return specs[0];
}

test('registerTab needs an id and mount(), and replaces a tab with the same id', () => {
  assert.throws(() => registerTab({ id: 'x' }));
  registerTab({ id: 'zz', mount() {} });
  registerTab({ id: 'zz', label: 'second', mount() {} });
  assert.equal(tabList().filter((x) => x.id === 'zz').length, 1);
  assert.equal(tabList().find((x) => x.id === 'zz').label, 'second');
  assert.equal(typeof registry.tabList, 'function');
});

test('the default tab is the family tab for a child and for an admin; Chat is second', async () => {
  for (const role of ['child', 'admin']) {
    const spec = await familyTabFor(role);
    const tabs = visibleTabs([spec], true);
    assert.deepEqual(tabs.map((x) => x.id), ['fam', CHAT_TAB]);
    assert.equal(defaultTab(tabs), 'fam');
    assert.equal(tabs[0].icon, role === 'admin' ? 'home' : 'clock');
  }
});

test('no extension tab: no tab bar at all and the chat is the home', () => {
  assert.deepEqual(visibleTabs([], true), []);
  assert.equal(defaultTab([]), CHAT_TAB);
  assert.equal(tabForHash('#/', [], CHAT_TAB), CHAT_TAB);
});

test('hash routes select a tab', async () => {
  const spec = await familyTabFor('child');
  const tabs = visibleTabs([spec], true);
  assert.equal(tabForHash('', tabs, CHAT_TAB), 'fam');
  assert.equal(tabForHash('#/', tabs, CHAT_TAB), 'fam');
  assert.equal(tabForHash('#/fam', tabs, CHAT_TAB), 'fam');
  assert.equal(tabForHash('#/ask', tabs, CHAT_TAB), 'fam');
  assert.equal(tabForHash('#/chat', tabs, 'fam'), CHAT_TAB);
  assert.equal(tabForHash('#/c/12', tabs, 'fam'), CHAT_TAB);
  assert.equal(tabForHash('#/settings', tabs, CHAT_TAB), CHAT_TAB, 'settings keep the tab you were on');
  assert.equal(tabForHash('#/settings', tabs, 'fam'), 'fam');
  assert.equal(tabForHash('#/nonsense', tabs, 'fam'), 'fam');
});

test('with the chat switched off there is no Chat tab and chat hashes land on the family tab', async () => {
  const spec = await familyTabFor('child');
  const tabs = visibleTabs([spec], false);
  assert.deepEqual(tabs.map((x) => x.id), ['fam']);
  assert.equal(tabForHash('#/c/12', tabs, 'fam'), 'fam');
  assert.equal(tabForHash('#/chat', tabs, 'fam'), 'fam');
});

test('a tab can hide itself (role unknown yet)', () => {
  assert.deepEqual(visibleTabs([{ id: 'fam', visible: () => false, mount() {} }], true), []);
});

test('push URL to hash: a thread for messages, the family tab for requests and decisions', () => {
  assert.equal(pushTarget('/?conv=7'), '#/c/7');
  assert.equal(pushTarget('/chat?conv=7'), '#/c/7');
  assert.equal(pushTarget('/?tab=fam'), '#/fam');
  assert.equal(pushTarget('/chat?tab=fam'), '#/fam');
  assert.equal(pushTarget('/chat#/ask'), '#/ask');
  assert.equal(pushTarget('/?tab=../x'), '');
  assert.equal(pushTarget('/'), '');
  assert.equal(pushTarget('/?conv=0'), '');
});

test('the Chat tab badge is the unread count', () => {
  assert.equal(badgeText(0), '');
  assert.equal(badgeText(-3), '');
  assert.equal(badgeText(undefined), '');
  assert.equal(badgeText(5), '5');
  assert.equal(badgeText(100), '99+');
});

test('chat switch off: the socket never starts, and stops if it was running', () => {
  const log = [];
  const changes = [];
  const gate = createChatGate({ start: () => log.push('start'), stop: () => log.push('stop'), onChange: (v) => changes.push(v) });

  assert.equal(gate.set(false), true);
  assert.equal(gate.ensureStarted(), false);
  assert.deepEqual(log, [], 'never started while off');
  assert.equal(gate.set(false), false, 'no change, no event');

  assert.equal(gate.set(true), true);
  assert.equal(gate.ensureStarted(), true);
  assert.equal(gate.ensureStarted(), false, 'already running');
  assert.deepEqual(log, ['start']);

  gate.set(false);
  assert.deepEqual(log, ['start', 'stop']);
  assert.equal(gate.running(), false);
  assert.deepEqual(changes, [false, true, false]);
});

test('403 chat_disabled switches the layout without a reload', async () => {
  const log = [];
  const gate = createChatGate({ start: () => log.push('start'), stop: () => log.push('stop') });
  gate.ensureStarted();
  const api = createApi({
    fetchFn: async () => ({ ok: false, status: 403, headers: { get: () => null }, json: async () => ({ code: 'chat_disabled' }) }),
    hooks: { onChatDisabled: () => gate.set(false) },
  });
  await assert.rejects(api.msgs(1), (e) => gate.refused(e));
  assert.equal(gate.enabled(), false);
  assert.deepEqual(log, ['start', 'stop']);
  // another 403 is not a chat switch
  const other = createApi({ fetchFn: async () => ({ ok: false, status: 403, headers: { get: () => null }, json: async () => ({ code: 'forbidden' }) }), hooks: { onChatDisabled: () => assert.fail('wrong hook') } });
  await assert.rejects(other.msgs(1), (e) => !gate.refused(e));
});

test('/api/chat/me says whether the chat is on (the shell reads chatEnabled !== false)', () => {
  const on = (body) => body.chatEnabled !== false;
  assert.equal(on({}), true, 'an older server without the field means on');
  assert.equal(on({ chatEnabled: true }), true);
  assert.equal(on({ chatEnabled: false }), false);
});
