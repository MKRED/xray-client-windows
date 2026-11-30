// Главная: кнопка подключения, состояние, текущий сервер
import {serviceCard, updateCard} from '../cards.js';
import {S} from '../state.js';
import {esc, ic, modeNames, pc, proto, pt, size, splitNames, switchLine, uptime} from '../ui.js';

export function home(){
  const st = S.st, s = st?.settings;
  const cur = st?.servers?.find(x=>x.id===st.current);
  const state = st?.state || 'off';
  const cls = state==='on'?'on':state==='connecting'?'wait':'';
  const title = {on:'Подключено', connecting:'Подключение…', error:'Ошибка', off:'Отключено'}[state];
  const subline = state==='on' ? `В сети ${uptime(st.uptimeSec)} · ↑ ${size(st.up)} ↓ ${size(st.down)}` : state==='connecting' ? 'Загружаю подписку и запускаю ядро' : 'Нажмите, чтобы подключиться';
  const noServers = st && !st.servers?.some(x=>!x.off);
  return `<div class="scr ${cls}">
  <div class="hd"><h1>Xray VPN</h1><button class="ib" title="Обновить подписки" data-act="refreshAll">${ic('refresh')}</button></div>
  ${S.noService ? serviceCard() : ''}
  ${updateCard(st)}
  ${state==='error' && st.error ? `<div class="card err row">${ic('alert')}<div class="grow"><div class="n2">Не удалось подключиться</div><div class="mt">${esc(st.error)}</div></div></div>` : ''}
  ${s?.tun && !st.elevated ? `<div class="card warn row">${ic('alert')}<div class="grow mt">Служба запущена без прав администратора, TUN не заработает. Переустановите службу.</div></div>` : ''}
  <div class="center">
    <div><div class="st">${title}</div><div class="sub">${subline}</div></div>
    <button class="pw" data-act="power" ${S.noService||!st||state==='connecting'||S.busy?'disabled':''} aria-label="${state==='on'?'Отключить':'Подключить'}"><div>${ic('power')}${state==='on'?'Отключить':'Подключить'}</div></button>
    ${s ? `<div class="chips"><span class="chip" data-tab="settings"><span class="dot"></span>${splitNames[s.split]}${s.split!=='all'?': '+s.apps.length:''}</span>
    <span class="chip" data-tab="settings">${s.tun?'TUN':'Без TUN'} · прокси 127.0.0.1:${s.proxyPort}</span></div>` : ''}
  </div>
  ${cur ? `<div class="card row" style="cursor:pointer" data-tab="servers"><div class="grow"><div class="nm">${esc(cur.name)}</div><div class="mt">${modeNames[s.mode]||''} · ${esc(proto(cur))}</div>${state==='on' && s.mode!=='manual' && st.switch ? `<div class="mt dim">Переключено в ${switchLine(st.switch)}</div>` : ''}</div><span class="ping ${pc(cur.pingMs)}" style="font-size:18px">${pt(cur.pingMs)}</span>${ic('chevron')}</div>`
   : noServers && !S.noService ? `<div class="card row" style="cursor:pointer" data-tab="sources"><div class="grow"><div class="n2">Нет серверов</div><div class="mt">Добавьте подписку или ссылку на сервер</div></div>${ic('chevron')}</div>` : ''}
  </div>`;
}
