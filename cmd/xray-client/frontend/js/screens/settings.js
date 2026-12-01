// Настройки
import {serviceCard, updateCard} from '../cards.js';
import {S} from '../state.js';
import {ago, esc, ic, isSet, splitNames, sw} from '../ui.js';
import {speedSettings} from './speedset.js';

export function settings(){
  const st = S.st, s = st?.settings;
  if (!s) return `<div class="scr"><div class="hd"><h1>Настройки</h1></div>${S.noService?serviceCard():''}</div>`;
  const opts = S.procs.filter(p => !s.apps.includes(p));
  return `<div class="scr"><div class="hd"><h1>Настройки</h1></div>
  <h2>Раздельное туннелирование</h2>
  <div class="card col">
   <div class="seg">${Object.entries(splitNames).map(([k,t])=>`<button data-split="${k}" aria-pressed="${s.split===k}">${t}</button>`).join('')}</div>
   <div class="mt">${s.split==='all'?'Через VPN идёт весь трафик из TUN.':s.split==='only'?'Через VPN идут только эти программы, остальные напрямую, но тоже через TUN.':'Эти программы идут напрямую, остальные через VPN.'} Применяется без переподключения.</div>
   ${s.split==='all' ? '' : `<div class="list" style="margin:0 -16px">${s.apps.length ? s.apps.map(a=>`<div class="it"><div class="grow n2">${esc(a)}</div><button class="x" data-rmapp="${esc(a)}" title="Убрать">${ic('x')}</button></div>`).join('') : '<div class="it mt">Список пуст</div>'}</div>
   <div class="row"><input class="f" id="appIn" list="procs" placeholder="program.exe или выберите из запущенных" spellcheck="false"><datalist id="procs">${opts.map(p=>`<option value="${esc(p)}">`).join('')}</datalist><button class="btn o" data-act="addApp">Добавить</button></div>`}
  </div>
  <h2>Подключение</h2>
  <div class="card list">
   <div class="it"><div class="grow"><div class="n2">TUN</div><div class="mt">Нужен для выбора программ. Без него работает только локальный прокси</div></div>${sw('tun',s.tun,'TUN')}</div>
   <div class="it"><div class="grow"><div class="n2">Локальная сеть мимо VPN</div><div class="mt">Адреса 192.168.*, 10.*, 172.16–31.* и 169.254.* идут прямо в сеть, минуя TUN: устройства отвечают сами, а не VPN. Применяется без переподключения</div></div>${sw('lanDirect',s.lanDirect,'Локальная сеть мимо VPN')}</div>
   <div class="it"><div class="grow"><div class="n2">Локальный прокси</div><div class="mt">socks и http на 127.0.0.1, без пароля</div></div><input class="f" id="port" value="${s.proxyPort}" inputmode="numeric" style="flex:none;width:84px;text-align:center" aria-label="Порт"></div>
   <div class="it"><div class="grow"><div class="n2">Российские сайты напрямую</div><div class="mt">Сайты в .ru и .рф, российские сервисы и адреса идут мимо VPN, заблокированные в РФ всё равно через VPN. ${geoLine(st)}</div></div>${st.geo?.busy?'<span class="spin"></span>':sw('bypassRu',s.bypassRu,'Российские сайты напрямую')}</div>
   <div class="it"><div class="grow"><div class="n2">Блокировать QUIC</div><div class="mt">Браузеры переходят на TCP, так стабильнее через VPN</div></div>${sw('blockQuic',s.blockQuic,'QUIC')}</div>
   <div class="it"><div class="grow"><div class="n2">Подключаться при запуске</div><div class="mt">Служба подключится сама после включения компьютера</div></div>${sw('autoConnect',s.autoConnect,'Автоподключение')}</div>
  </div>
  ${speedSettings(st)}
  <h2>Прочее</h2>
  <div class="card list">
   <div class="it"><div class="grow"><div class="n2">Значок в трее при входе в Windows</div><div class="mt">Окно запускается свёрнутым</div></div>${sw('autostart',S.autostart,'Автозапуск')}</div>
   <div class="it"><div class="grow"><div class="n2">Подробный лог</div><div class="mt">Каждое соединение ядра, включая адреса сайтов</div></div>${sw('verbose',s.verbose,'Подробный лог')}</div>
  </div>
  <h2>Обновления</h2>
  ${S.updating || ['installing','downloading'].includes(st.update.state) ? updateCard(st) : ''}
  <div class="card row" style="flex-wrap:wrap"><div class="grow"><div class="n2">Версия ${esc(st.version)} · Xray-core 26.11.9</div>
    <div class="mt">${updLine(st.update)}</div></div>
    ${['installing','downloading'].includes(st.update.state)||S.updating ? '' : st.update.state==='ready' ? `<button class="btn" data-act="applyUpdate" ${S.busy||S.updating?'disabled':''}>Обновить до v${esc(st.update.version)}</button>`
      : `<button class="btn o" data-act="checkUpdate" ${S.busy||st.update.state==='checking'?'disabled':''}>${S.busy==='checkUpdate'||st.update.state==='checking'?'Проверяю…':'Проверить'}</button>`}
  </div>
  </div>`;
}
export function geoLine(st){
  const g = st.geo || {}, at = st.settings.geoUpdatedAt;
  if (g.busy) return 'Скачиваю базы…';
  if (g.error) return `<span class="r">Базы не скачались: ${esc(g.error)}</span>`;
  if (isSet(at)) return 'Базы обновлены ' + ago(at) + ', обновляются раз в 3 дня.';
  return 'Базы скачаются при включении.';
}
export function updLine(u){
  if (u.failed && u.state==='idle') return `<span class="y">${esc(u.failed)}</span>`;
  if (u.state==='error') return (u.version ? 'Не удалось скачать v' + esc(u.version) + ': ' : 'Не удалось проверить: ') + esc(u.error);
  if (u.state==='ready') return 'Скачана версия ' + esc(u.version) + ', установится по кнопке';
  if (u.state==='downloading') return 'Скачиваю v' + esc(u.version) + '…';
  if (u.state==='checking') return 'Проверяю…';
  if (u.state==='installing') return 'Устанавливаю v' + esc(u.version) + '…';
  return (u.checkedAt && !u.checkedAt.startsWith('0001') ? 'Установлена последняя версия, проверено ' + ago(u.checkedAt) : 'Проверка при запуске и раз в 6 часов');
}
