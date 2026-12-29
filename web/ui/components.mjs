import { createElement } from 'https://lsong.org/scripts/dom/nodes.js';
import { $ } from 'https://lsong.org/scripts/dom/query.js';

import {
  Alert, Button, Field, Form, Fragment, Input, Navbar, PageHeader,
  Switch, Toaster, h, render, toast,
} from 'https://lsong.org/scripts/react/index.js';
export const byID = id => $('#' + id);
export const el = (tag, text = '', className = '') => createElement(tag, { className, textContent: text });
export const box = (className, ...children) => createElement('div', { className }, children);
export const button = (text, run, variant = '') => {
  const node = el('button', text, variant ? `button button-${variant}` : 'button');
  node.type = 'button';
  node.addEventListener('click', run);
  return node;
};
export const link = (text, href, className = 'link') => createElement('a', { className, href, textContent: text });
export const badge = (text, variant = '') => el('span', text, variant ? `badge badge-${variant}` : 'badge');
export const empty = text => el('div', text, 'empty');
export function msg(node, text, error = false) {
  node.textContent = text;
  node.hidden = !text;
  node.classList.toggle('error', error);
}

const navItems = [
  { section: 'devices', href: '#/', title: '设备' },
  { section: 'sources', href: '#/sources', title: '来源' },
  { section: 'registry', href: '#/registry', title: '目录' },
];

export function showNavigation(section, logout) {
  render(h(Navbar, {
    className: 'container',
    brand: 'WoT Gateway',
    mark: '◆',
    label: '主导航',
    items: navItems.map(item => ({ ...item, active: item.section === section })),
  }, logout && h(Button, { size: 'small', variant: 'ghost', onClick: logout }, '退出')), byID('panel-navbar'));
}

export function pageHeader(title, subtitle, actions, back = false) {
  render(h(PageHeader, {
    title,
    subtitle,
    actions,
    back: back ? { href: '#/', label: '设备' } : undefined,
  }), byID('page-heading'));
}

export function pageAction(text, onClick, props = {}) {
  return h(Button, { key: text, onClick, ...props }, text);
}

export function mountSession() {
  render(h(Fragment, null,
    h('div', { id: 'session-check', className: 'sign-in-layout', hidden: true },
      h('main', { className: 'card sign-in-card stack' },
        h('p', { className: 'eyebrow' }, 'WoT Gateway'),
        h('p', { id: 'session-message', role: 'status' }),
        h(Button, { id: 'session-retry', hidden: true }, '重试连接'))),
    h('div', { id: 'login', className: 'sign-in-layout', hidden: true },
      h('main', { className: 'card sign-in-card stack' },
        h('p', { className: 'eyebrow' }, 'WoT Gateway'),
        h('h1', null, '管理面板登录'),
        h('div', { id: 'login-message' }),
        h(Form, { id: 'login-form', className: 'stack', autoComplete: 'off' },
          h(Field, { label: '管理令牌' },
            h(Input, { id: 'token', type: 'password', autoComplete: 'off', autoCapitalize: 'off', spellCheck: false, required: true })),
          h(Button, { id: 'login-submit', type: 'submit' }, '登录'))))), byID('session'));
  render(h(Toaster, { duration: 6000, dangerDuration: 6000, closeLabel: '关闭通知' }), byID('device-notifications'));
}

export function panelAlert(id, text, error = false) {
  render(h(Alert, { variant: error ? 'danger' : 'info' }, text), byID(id));
}

let feedback;
export function deviceFeedback(text, danger = false) {
  feedback?.abort();
  if (!text) return;
  feedback = new AbortController();
  toast(text, { variant: danger ? 'danger' : 'info', signal: feedback.signal });
}

export function powerSwitch(label, run, signal) {
  const view = el('span', '', 'power-control');
  const click = event => {
    // Leave the switch on the confirmed value until the device updates it.
    event.preventDefault();
    run();
  };
  signal.addEventListener('abort', () => render(null, view), { once: true });
  return {
    view,
    update(value, disabled, busy = false) {
      if (signal.aborted) return;
      const known = typeof value === 'boolean';
      render(h(Switch, {
        className: 'power-toggle',
        checked: value === true,
        disabled: disabled || busy || !known,
        'aria-label': label,
        'aria-busy': String(busy),
        'aria-description': busy ? '正在写入…' : undefined,
        label: !known && !busy ? h('span', { className: 'muted', role: 'status' }, '状态未知') : undefined,
        onClick: click,
      }), view);
    },
  };
}
