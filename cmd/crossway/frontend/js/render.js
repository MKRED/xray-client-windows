// Перерисовка: боковое меню и текущий экран
import {home} from './screens/home.js';
import {fillLog, logs, logsHead} from './screens/logs.js';
import {servers} from './screens/servers.js';
import {settings} from './screens/settings.js';
import {sources} from './screens/sources.js';
import {fitChips} from './screens/routes.js';
import {fillStats, stats} from './screens/stats.js';
import {S} from './state.js';
import {$, ic, tabs} from './ui.js';

export const screens = {home, servers, sources, stats, logs, settings};
export function render(force){
  // Идёт обновление программы — служебный экран на всё окно
  // Скачанное обновление — точка на «Настройках»
  const u = S.st?.update, dot = u?.state==='ready' && !u.dismissed;
  $('rail').innerHTML = tabs.map(([k,t,i])=>`<button data-tab="${k}" aria-current="${S.tab===k}"><i>${ic(i)}${k==='settings'&&dot?'<b class="bd" title="Скачано обновление"></b>':''}</i>${t}</button>`).join('');
  // не перерисовывать экран, пока человек печатает (force — перерисовка по его же действию)
  const a = document.activeElement;
  if (!force && a && /INPUT|TEXTAREA|SELECT/.test(a.tagName) && $('main').contains(a)) return;
  // Логи: экран уже на месте — меняем только кнопки и дописываем строки
  if (S.tab==='logs' && $('main').className==='tab-logs' && $('log')){ $('loghd').innerHTML = logsHead(); fillLog($('log')); return; }
  // Статистика: тоже на месте — меняются только карточки с новыми цифрами
  if (S.tab==='stats' && $('main').className==='tab-stats' && $('stats')){ fillStats($('stats')); return; }
  $('main').className = 'tab-' + S.tab;  // корень для @scope в стилях экрана
  const before = flipRects();
  keepDrafts();
  $('main').innerHTML = screens[S.tab]();
  for (const el of $('main').querySelectorAll('[data-draft]')) el.value = S.drafts[el.id] ?? '';
  fitChips($('main'));
  flipPlay(before);
  if ($('log')) fillLog($('log'));
  if ($('stats')) fillStats($('stats'));
}

// Плавный сдвиг элементов с data-flip, которые после перерисовки оказались на новом месте (порядок блоков).
// Экран уже новый, анимация только показывает, откуда элемент приехал. Если элемент ещё едет после
// прошлого клика, его текущее положение берётся с учётом сдвига, поэтому быстрые клики не дёргаются.
const still = matchMedia('(prefers-reduced-motion: reduce)');
function flipRects(){
  const m = new Map();
  for (const el of $('main').querySelectorAll('[data-flip]')) m.set(el.dataset.flip, el.getBoundingClientRect().top);
  return m;
}
function flipPlay(before){
  if (!before.size || still.matches) return;
  for (const el of $('main').querySelectorAll('[data-flip]')){
    const top = before.get(el.dataset.flip); if (top===undefined) continue;
    const dy = top - el.getBoundingClientRect().top;
    if (Math.abs(dy) > 1) el.animate([{transform:`translateY(${dy}px)`}, {transform:'none'}], {duration:220, easing:'cubic-bezier(.2,0,0,1)'});
  }
}

// Поля, где человек набирает, что добавить (программа в «Программы через VPN», в маршрут):
// перерисовка по опросу статуса не должна стирать недописанное, когда фокус ушёл из поля
// (щелчок в пустое место, выбор из списка). Текст живёт в S.drafts, пока его не добавят.
function keepDrafts(){
  for (const el of $('main').querySelectorAll('[data-draft]')) S.drafts[el.id] = el.value;
}
