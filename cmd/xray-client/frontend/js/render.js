// Перерисовка: боковое меню и текущий экран
import {home} from './screens/home.js';
import {logs} from './screens/logs.js';
import {servers} from './screens/servers.js';
import {settings} from './screens/settings.js';
import {sources} from './screens/sources.js';
import {S} from './state.js';
import {$, ic, tabs} from './ui.js';

export const screens = {home, servers, sources, logs, settings};
export function render(force){
  $('rail').innerHTML = tabs.map(([k,t,i])=>`<button data-tab="${k}" aria-current="${S.tab===k}"><i>${ic(i)}</i>${t}</button>`).join('');
  // не перерисовывать экран, пока человек печатает (force — перерисовка по его же действию)
  const a = document.activeElement;
  if (!force && a && /INPUT|TEXTAREA|SELECT/.test(a.tagName) && $('main').contains(a)) return;
  const log = $('log'), atBottom = !log || log.scrollTop + log.clientHeight >= log.scrollHeight - 20;
  $('main').className = 'tab-' + S.tab;  // корень для @scope в стилях экрана
  $('main').innerHTML = screens[S.tab]();
  const nl = $('log'); if (nl && atBottom) nl.scrollTop = nl.scrollHeight;
}
