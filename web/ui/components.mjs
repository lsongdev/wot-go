import { createElement } from 'https://lsong.org/scripts/dom/nodes.js';
import { $, $$ } from 'https://lsong.org/scripts/dom/query.js';

export { $$ };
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

export function pageHeader(title, subtitle, actions = [], back = false) {
  return createElement('header', { className: back ? 'page-header page-header-with-back' : 'page-header' }, [
    box('page-title', el('h1', title), el('p', subtitle, 'page-subtitle')),
    actions.length ? box('page-actions', ...actions) : null,
    back ? link('‹ 设备', '#/', 'page-back') : null,
  ]);
}
