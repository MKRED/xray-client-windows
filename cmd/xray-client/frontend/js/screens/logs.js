// Логи. Экран строится один раз, а строки потом дописываются в #log по одной (fillLog):
// перерисовка раз в 1,5 с не сбивает прокрутку, выделение текста и горизонтальное положение.
import {S} from '../state.js';
import {esc} from '../ui.js';

export function logs(){
  return `<div class="scr"><div class="hd" id="loghd">${logsHead()}</div>
  <div class="log" id="log" role="log" aria-live="off"></div>
  <div class="mt cap">%ProgramData%\\XrayClient\\logs · по 5 МБ, 5 файлов · ссылки, UUID и пути подписок скрыты</div></div>`;
}

// Верх экрана: кнопки и фильтр. Меняется без пересоздания самого лога.
export function logsHead(){
  return `<h1>Логи</h1><button class="btn o" data-act="copyLogs">Копировать</button><button class="btn o" data-act="saveLogs" ${S.busy==='saveLogs'?'disabled':''}>${S.busy==='saveLogs'?'Собираю…':'Сохранить zip'}</button><button class="btn o" data-act="openLogs">Папка</button>
  <div class="seg lvl"><button data-lvl="all" aria-pressed="${S.lvl==='all'}">Все</button><button data-lvl="warn" aria-pressed="${S.lvl==='warn'}">Предупреждения и ошибки</button></div>`;
}

const RE = /^(\d{4}-\d\d-\d\d) (\S+) (\S+)\s+(\S+)\s+(.*)$/;
function lineEl(l){
  const d = document.createElement('div'), m = l.match(RE);
  d.className = 'ln';
  if (!m){ d.classList.add('raw'); d.textContent = l; return d; }
  const lv = {WARN:'wn', ERROR:'er', DEBUG:'db'}[m[3]] || '';
  if (lv) d.classList.add(lv);
  d.dataset.day = m[1];
  // время без даты: дата — разделителем, когда меняется день
  d.innerHTML = `<span class="tm" title="${esc(m[1]+' '+m[2])}">${esc(m[2])}</span><span class="lv">${esc(m[3])}</span><span class="${m[4]==='core'?'c':'s'}">${esc(m[4])}</span><span class="msg">${esc(m[5])}</span>`;
  return d;
}
function dayEl(day){ const d = document.createElement('div'); d.className = 'day'; d.textContent = day; return d; }

// fillLog приводит #log к списку строк. Если новые строки — продолжение старых (в начале
// могли уйти самые старые), убирает ушедшие сверху и дописывает новые снизу, не трогая остальное.
export function fillLog(el){
  const lines = S.logs.filter(l => S.lvl==='all' || / (WARN|ERROR) /.test(l));
  const old = el._lines || [], atBottom = el.scrollTop + el.clientHeight >= el.scrollHeight - 24;
  if (el._lines && el._lvl===S.lvl && el._loaded===S.logsLoaded && lines.length===old.length && lines.every((l,i)=>l===old[i])) return;
  let cut = -1;
  if (old.length && el._lvl===S.lvl && el._loaded && lines.length){
    // ищем, с какого места старого списка начинается новый
    for (let k = 0; k < old.length; k++){
      let ok = true;
      for (let i = k; i < old.length; i++) if (old[i] !== lines[i-k]){ ok = false; break; }
      if (ok){ cut = k; break; }
    }
  }
  if (cut < 0){
    el.textContent = '';
    if (!lines.length){ el.innerHTML = `<div class="empty">${S.logsLoaded ? (S.lvl==='all' ? 'Лог пуст' : 'Предупреждений и ошибок нет') : 'Загружаю…'}</div>`; }
    let day = '';
    for (const l of lines){ const n = lineEl(l); if (n.dataset.day && n.dataset.day!==day){ if (day) el.append(dayEl(n.dataset.day)); day = n.dataset.day; } el.append(n); }
    el._day = day;
    el.scrollTop = el.scrollHeight;
  } else {
    // убрать сверху cut строк (и разделители дат перед ними), сохранив видимое место
    const h0 = el.scrollHeight;
    for (let i = 0; i < cut; ){ const c = el.firstElementChild; if (!c) break; if (c.classList.contains('ln')) i++; c.remove(); }
    while (el.firstElementChild?.classList.contains('day')) el.firstElementChild.remove();
    if (!atBottom) el.scrollTop -= h0 - el.scrollHeight;
    for (const l of lines.slice(old.length - cut)){ const n = lineEl(l); if (n.dataset.day && n.dataset.day!==el._day){ if (el._day) el.append(dayEl(n.dataset.day)); el._day = n.dataset.day; } el.append(n); }
    if (atBottom) el.scrollTop = el.scrollHeight;
  }
  el._lines = lines; el._lvl = S.lvl; el._loaded = S.logsLoaded;
}
