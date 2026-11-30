// Логи
import {S} from '../state.js';
import {esc} from '../ui.js';

export function logs(){
  const L = S.logs.filter(l => S.lvl==='all' || / (WARN|ERROR) /.test(l));
  const line = l => {
    const m = l.match(/^(\S+ \S+) (\S+)\s+(\S+)\s+(.*)$/);
    if (!m) return esc(l);
    const lv = {WARN:'wn', ERROR:'er', DEBUG:'db'}[m[2]] || '';
    return `<span class="tm">${esc(m[1])}</span> <span class="${lv}">${m[2].padEnd(5)}</span> <span class="${m[3]==='core'?'c':'s'}">${m[3].padEnd(4)}</span> ${esc(m[4])}`;
  };
  return `<div class="scr"><div class="hd"><h1>Логи</h1><button class="btn o" data-act="copyLogs">Копировать</button><button class="btn o" data-act="saveLogs" ${S.busy==='saveLogs'?'disabled':''}>${S.busy==='saveLogs'?'Собираю…':'Сохранить zip'}</button><button class="btn o" data-act="openLogs">Папка</button></div>
  <div class="seg" style="max-width:340px"><button data-lvl="all" aria-pressed="${S.lvl==='all'}">Все</button><button data-lvl="warn" aria-pressed="${S.lvl==='warn'}">Предупреждения и ошибки</button></div>
  <div class="log" id="log">${L.length ? L.map(line).join('\n') : '<span class="tm">Пусто</span>'}</div>
  <div class="mt">%ProgramData%\\XrayClient\\logs · по 5 МБ, 5 файлов · ссылки, UUID и пути подписок скрыты</div></div>`;
}
