// Серверы: режим выбора, список серверов или блоков
import {blockList, blockView} from './blocks.js';
import {routeView, routesList} from './routes.js';
import {S} from '../state.js';
import {esc, isQ, metric, modeNames, proto, qSub, size} from '../ui.js';

export function servers(){
  if (S.blk) return blockView(S.st, S.blk);
  if (S.route) return routeView();
  const st = S.st, on = st?.state==='on';
  const list = (st?.servers || []).filter(x=>!x.off);
  const mode = st?.settings?.mode || 'fastest', manual = mode==='manual', checking = st?.checking || S.busy==='ping', q = isQ(st);
  const hint = mode==='routes' ? 'У каждой группы программ свои блоки серверов: первый блок с рабочим сервером, внутри — лучший. Программа определяется по процессу, который открыл соединение.' : manual ? 'Нажмите на сервер, чтобы выбрать.'
    : mode==='priority' ? (st.settings.blocks.length
      ? `${q?'Лучший':'Самый быстрый'} сервер из первого доступного блока.`
      : 'Без блоков сразу действует выбранный вариант.')
    : q ? `Выбирается сервер с лучшим качеством. Текущий проверяется каждые ${st.settings.checkSec||30} с, все серверы раз в 3 минуты. Переключение, только если другой лучше на 10 баллов, или текущий не отвечает.`
    : `Выбирается самый быстрый. Текущий проверяется каждые ${st.settings.checkSec||30} с, все серверы раз в 3 минуты. Переключение, только если другой быстрее на 30% и больше чем на 50 мс, или текущий не отвечает.`;
  return `<div class="scr"><div class="hd"><h1>Режим</h1><button class="lnk" data-act="ping" ${!on||checking?'disabled':''}>${checking?'Проверяю…':'Проверить'}</button></div>
  <div class="seg" style="max-width:520px">${Object.entries(modeNames).map(([k,t])=>`<button data-mode="${k}" aria-pressed="${mode===k}">${k==='fastest'&&q?'Лучший':t}</button>`).join('')}</div>
  <div class="mt">${hint}</div>
  ${mode==='routes'||mode==='priority'?'':`<div class="mt dim">${on ? 'Смена сервера не трогает TUN: открытые соединения, в том числе PuTTY, продолжают работать.' : 'Пинг проверяется через ядро, поэтому сначала подключитесь.'}</div>`}
  ${mode==='routes' ? routesList() : mode==='priority' ? blockList(st) : list.length ? `<div class="card list">${list.map(s=>`<div class="it ${manual?'pick':''} ${s.id===st.current?'sel':''}" ${manual?`data-srv="${esc(s.id)}"`:''}>${manual?'<span class="rad"></span>':''}<div class="grow"><div class="nm">${esc(s.name)}</div><div class="mt">${q ? qSub(s) : esc(proto(s))}${on && (s.up||s.down) ? ` · ↑ ${size(s.up)} ↓ ${size(s.down)}` : ''}</div></div>${metric(st, s)}</div>`).join('')}</div>`
   : `<div class="card empty">Рабочих серверов нет. Добавьте подписку или включите серверы на вкладке «Источники».</div>`}
  </div>`;
}
