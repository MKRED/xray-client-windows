// Серверы: режим выбора, список серверов или блоков
import {blockList, blockView} from './blocks.js';
import {S} from '../state.js';
import {esc, ic, modeNames, pc, proto, pt, size, switchLine} from '../ui.js';

export function servers(){
  if (S.blk) return blockView(S.st, S.blk);
  const st = S.st, on = st?.state==='on';
  const list = (st?.servers || []).filter(x=>!x.off);
  const mode = st?.settings?.mode || 'fastest', manual = mode==='manual', checking = st?.checking || S.busy==='ping';
  const hint = manual ? 'Нажмите на сервер, чтобы выбрать.'
    : mode==='priority' ? 'Первый блок с рабочим сервером, внутри — самый быстрый. Если текущий не отвечает, служба сразу уходит ниже, а на блок выше возвращается после 2 успешных проверок подряд.'
    : `Выбирается самый быстрый. Текущий проверяется каждые ${st.settings.checkSec||30} с, все серверы раз в 3 минуты. Переключение, только если другой быстрее на 30% и больше чем на 50 мс, или текущий не отвечает.`;
  return `<div class="scr"><div class="hd"><h1>Серверы</h1><button class="btn o" data-act="ping" ${!on||checking?'disabled':''}>${checking?'Проверяю…':'Проверить пинг'}</button></div>
  <div class="seg" style="max-width:420px">${Object.entries(modeNames).map(([k,t])=>`<button data-mode="${k}" aria-pressed="${mode===k}">${t}</button>`).join('')}</div>
  <div class="mt">${hint}</div>
  ${on && !manual && st.switch ? `<div class="card row">${ic('refresh')}<div class="grow"><div class="n2">Последнее переключение</div><div class="mt">${switchLine(st.switch)}</div></div></div>` : ''}
  <div class="mt dim">${on ? 'Смена сервера не трогает TUN: открытые соединения, в том числе PuTTY, продолжают работать.' : 'Пинг проверяется через ядро, поэтому сначала подключитесь.'}</div>
  ${mode==='priority' ? blockList(st) : list.length ? `<div class="card list">${list.map(s=>`<div class="it ${manual?'pick':''} ${s.id===st.current?'sel':''}" ${manual?`data-srv="${esc(s.id)}"`:''}>${manual?'<span class="rad"></span>':''}<div class="grow"><div class="nm">${esc(s.name)}</div><div class="mt">${esc(proto(s))}${on && (s.up||s.down) ? ` · ↑ ${size(s.up)} ↓ ${size(s.down)}` : ''}</div></div><span class="ping ${pc(s.pingMs)}">${pt(s.pingMs)}</span></div>`).join('')}</div>`
   : `<div class="card empty">Рабочих серверов нет. Добавьте подписку или включите серверы на вкладке «Источники».</div>`}
  </div>`;
}
