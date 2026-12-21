// Главная: кнопка подключения, состояние, текущий сервер
import {serviceCard} from '../cards.js';
import {S} from '../state.js';
import {homeRoutes} from './routes.js';
import {esc, ic, isQ, metric, modeNames, proto, qSub, size, splitNames, uptime} from '../ui.js';

export function home(){
  const st = S.st, s = st?.settings;
  const cur = st?.servers?.find(x=>x.id===st.current);
  const state = st?.state || 'off';
  const cls = state==='on'?'on':state==='connecting'?'wait':'';
  const fallback = state==='on' && s?.mode==='priority' && st.priorityFallback;
  const title = fallback ? (fallback==='direct' ? 'Напрямую без VPN' : 'Без интернета') : {on:'Подключено', connecting:'Подключение…', error:'Ошибка', off:'Отключено'}[state];
  const subline = state==='on' ? `${fallback?'Сеанс':'В сети'} ${uptime(st.uptimeSec)} · ↑ ${size(st.up)} ↓ ${size(st.down)}` : state==='connecting' ? 'Загружаю подписку и запускаю ядро' : 'Нажмите, чтобы подключиться';
  const noServers = st && !st.servers?.some(x=>!x.off);
  return `<div class="scr ${cls}">
  <div class="hd"><h1>CrossWay</h1><button class="ib" title="Обновить подписки" data-act="refreshAll">${ic('refresh')}</button></div>
  ${S.noService ? serviceCard() : ''}
  ${state==='error' && st.error ? `<div class="card err row">${ic('alert')}<div class="grow"><div class="n2">Не удалось подключиться</div><div class="mt">${esc(st.error)}</div></div></div>` : ''}
  ${s?.tun && !st.elevated ? `<div class="card warn row">${ic('alert')}<div class="grow mt">Служба запущена без прав администратора, TUN не заработает. Переустановите службу.</div></div>` : ''}
  <div class="center">
    <div><div class="st ${fallback?'fallback':''}">${title}</div><div class="sub">${subline}</div></div>
    <button class="pw" data-act="power" ${S.noService||!st||state==='connecting'||S.busy?'disabled':''} aria-label="${state==='on'?'Отключить':'Подключить'}"><div>${ic('power')}${state==='on'?'Отключить':'Подключить'}</div></button>
    ${s && s.mode==='routes' ? '' : s ? `<div class="chips"><span class="chip" data-setpage="apps"><span class="dot"></span>${splitNames[s.split]}${s.split!=='all'?': '+s.apps.length:''}</span>
    <span class="chip" data-setpage="apps">${s.tun?'TUN':'Без TUN'} · ${s.proxyOff ? 'без прокси' : 'прокси 127.0.0.1:' + s.proxyPort}</span></div>` : ''}
  </div>
  ${s?.mode==='routes' ? homeRoutes() : fallback ? `<div class="card row" style="cursor:pointer" data-tab="servers"><div class="grow"><div class="nm">В блоках нет рабочих серверов</div><div class="mt">Открыть блоки приоритета</div></div>${ic('chevron')}</div>` : cur ? `<div class="card row" style="cursor:pointer" data-tab="servers"><div class="grow"><div class="nm">${esc(cur.name)}</div><div class="mt">${s.mode==='fastest'&&isQ(st)?'Лучший':modeNames[s.mode]||''} · ${isQ(st) ? qSub(cur) : esc(proto(cur))}</div>${autoLine(st)}</div>${metric(st, cur, true)}${ic('chevron')}</div>`
   : noServers && !S.noService ? `<div class="card row" style="cursor:pointer" data-tab="sources"><div class="grow"><div class="n2">Нет серверов</div><div class="mt">Добавьте подписку или ссылку на сервер</div></div>${ic('chevron')}</div>` : ''}
  </div>`;
}
// Строка автопроверки под текущим сервером: «Скорость в норме · 74 Мбит/с»
function autoLine(st){
  const a = st.auto; if (!a || st.state!=='on' || !isQ(st) || !st.settings.autoCheck) return '';
  const c = a.kind==='ok' ? 'g' : 'y';
  return `<div class="mt ${c}" style="margin-top:2px">● ${esc(a.text)}</div>`;
}
