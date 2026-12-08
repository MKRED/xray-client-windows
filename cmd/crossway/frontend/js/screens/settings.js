// Настройки
import {serviceCard, updateCard} from '../cards.js';
import {S} from '../state.js';
import {ago, agoMs, back, esc, ic, isSet, splitNames, sw} from '../ui.js';
import {metricPage, metricSub, speedPage, speedSub} from './speedset.js';

// Список разделов, как на телефоне: группы строк, из строки — экран раздела или переключатель
// row — строка списка: значок, название, пояснение; справа переключатель или стрелка
const row = ({icon, badge, t, sub, page, swKey, swOn, extra, dot}) => `<div class="it srow${page?' pick':''}"${page?` data-setpage="${page}"`:''}${swKey?` data-rowsw="${swKey}"`:''}>
  <span class="sic ${icon?.[1]||'n'}">${badge ? `<b>${badge}</b>` : ic(icon[0])}</span>
  <div class="grow"><div class="n2">${t}</div><div class="mt">${sub}</div></div>
  ${dot ? '<span class="new">новое</span>' : ''}${extra ?? (swKey ? sw(swKey, swOn, t) : page ? `<span class="chev">${ic('chevron')}</span>` : '')}</div>`;

const pages = {
  metric:['Оценка серверов', st => metricPage(st)],
  speed:['Тест и автопроверка скорости', st => speedPage(st)],
  apps:['Программы через VPN', st => appsPage(st)],
  proxy:['Локальный прокси', st => proxyPage(st)],
  ru:['Российские сайты напрямую', st => ruPage(st)],
  service:['Служба CrossWay', st => servicePage(st)],
  about:['О программе и обновления', st => aboutPage(st)],
};

export function settings(){
  const st = S.st, s = st?.settings;
  if (!s) return `<div class="scr"><div class="hd"><h1>Настройки</h1></div>${S.noService?serviceCard():''}</div>`;
  const pg = pages[S.set];
  if (pg) return `<div class="scr">${back(pg[0])}${pg[1](st)}</div>`;
  const u = st.update, upd = u.state==='ready';
  return `<div class="scr"><div class="hd"><h1>Настройки</h1></div>
  <h2>Выбор сервера</h2>
  <div class="card list">
   ${row({icon:['gauge','g'], t:'Оценка серверов', sub:metricSub(st), page:'metric'})}
   ${row({icon:['bolt','g'], t:'Тест и автопроверка скорости', sub:speedSub(st), page:'speed'})}
  </div>
  <h2>Подключение</h2>
  <div class="card list">
   ${row({icon:['apps','b'], t:'Программы через VPN', sub:s.mode==='routes' ? 'В режиме «Маршруты» не действует' : splitNames[s.split] + (s.split==='all' ? '' : ' · ' + s.apps.length), page:'apps'})}
   ${row({badge:'RU', icon:[null,'b'], t:'Российские сайты напрямую', sub:(s.bypassRu ? 'Включено' : 'Выключено') + ' · ' + geoShort(st), page:'ru'})}
   ${row({icon:['home','b'], t:'Локальная сеть мимо VPN', sub:s.lanDirect ? 'Роутер, принтер, NAS и ТВ — напрямую' : 'Выключено: всё идёт через VPN', swKey:'lanDirect', swOn:s.lanDirect})}
   ${row({icon:['bolt','b'], t:'Блокировать QUIC', sub:s.blockQuic ? 'Браузеры идут по TCP, так ровнее через VPN' : 'QUIC разрешён', swKey:'blockQuic', swOn:s.blockQuic})}
   ${row({icon:['shield','b'], t:'TUN', sub:s.tun ? 'Весь трафик компьютера, нужен для выбора программ' : 'Выключен: работает только локальный прокси', swKey:'tun', swOn:s.tun})}
   ${row({icon:['plug','b'], t:'Локальный прокси', sub:proxySub(s), page:'proxy'})}
  </div>
  <h2>Система</h2>
  <div class="card list">
   ${row({icon:['servers','n'], t:'Служба CrossWay', sub:serviceSub(st), page:'service'})}
   ${row({icon:['power','n'], t:'Включать VPN при запуске Windows', sub:s.autoConnect ? 'VPN включается сразу после загрузки, без окна и кнопок' : 'Выключено: VPN включается кнопкой на главной или в трее', swKey:'autoConnect', swOn:s.autoConnect})}
   ${row({icon:['tray','n'], t:'Значок в трее при входе в Windows', sub:'Окно запускается свёрнутым', swKey:'autostart', swOn:S.autostart})}
   ${row({icon:['lines','n'], t:'Подробный лог', sub:s.verbose ? 'Пишутся все соединения, включая адреса сайтов' : 'Только подключения и ошибки', swKey:'verbose', swOn:s.verbose})}
   ${row({icon:['info','n'], t:'О программе и обновления', sub:'Версия ' + esc(st.version) + ' · ' + (upd ? 'скачана v' + esc(u.version) : u.state==='checking' ? 'проверяю…' : 'последняя версия'), page:'about', dot:upd})}
  </div>
  </div>`;
}

// Локальный прокси: socks5 и http на одном порту (inbound mixed)
const proxyOn = s => s.proxyOn ?? s.proxyPort > 0;
const proxyHost = s => s.proxyLan ? (S.st.lanIp || '192.168.1.23') : '127.0.0.1';
function proxySub(s){
  if (!proxyOn(s)) return 'Выключен';
  return 'socks5 и http · ' + esc(proxyHost(s)) + ':' + s.proxyPort + (s.proxyLan ? ' · из локальной сети' + (s.proxyAuth ? ', с паролем' : ', <span class="y">без пароля</span>') : '');
}
export const proxyPorts = [[10808,'как v2rayN'],[1080,'стандарт socks'],[7890,'как Clash'],[2080,'как NekoBox']];
function portPicker(p){
  const custom = !proxyPorts.some(([n])=>n===p);
  return `<div class="it col" style="align-items:stretch;gap:10px"><div><div class="n2">Порт</div><div class="mt">Меняется без переподключения</div></div>
   <div class="seg pports">${proxyPorts.map(([n,t])=>`<button data-pport="${n}" aria-pressed="${p===n}"><b>${n}</b><small>${t}</small></button>`).join('')}
    <label class="own" aria-pressed="${custom}"><small>Свой</small><input class="f port" id="port" value="${custom ? p : ''}" placeholder="${custom ? '' : 'порт'}" inputmode="numeric" aria-label="Свой порт"></label></div></div>`;
}
function proxyPage(st){
  const s = st.settings, on = proxyOn(s), host = proxyHost(s);
  return `<div class="card list">
   ${row({icon:['plug','b'], t:'Локальный прокси', sub:on ? 'socks5 и http на одном порту' : 'Выключен: программы, настроенные на прокси, не подключатся', swKey:'proxyOn', swOn:on})}
   ${on ? portPicker(s.proxyPort) : ''}
  </div>
  ${on ? `<h2>Адрес для программ</h2>
  <div class="card list"><div class="it"><div class="grow"><div class="n2" style="font-family:ui-monospace,Consolas,monospace">${esc(host)}:${s.proxyPort}</div>
   <div class="mt">Один порт для socks5 и http: в программе выберите любой тип. Для Telegram лучше socks5.</div></div>
   <button class="btn o" data-act="copyProxy">Копировать</button></div></div>
  <h2>Доступ</h2>
  <div class="card list">
   ${row({icon:['home','b'], t:'Доступ из локальной сети', sub:s.proxyLan ? 'Телефон или другой компьютер в этой сети: ' + esc(host) + ':' + s.proxyPort : 'Только этот компьютер (127.0.0.1)', swKey:'proxyLan', swOn:!!s.proxyLan})}
   ${s.proxyLan ? row({icon:['shield','b'], t:'Логин и пароль', sub:s.proxyAuth ? 'Без них прокси не пустит' : '<span class="y">Выключено: прокси может пользоваться любой в этой сети</span>', swKey:'proxyAuth', swOn:!!s.proxyAuth}) : ''}
   ${s.proxyLan && s.proxyAuth ? `<div class="it"><div class="row grow" style="gap:8px"><input class="f grow" value="${esc(s.proxyUser||'mikhail')}" placeholder="Логин" spellcheck="false"><input class="f grow" type="password" value="secret" placeholder="Пароль"></div></div>` : ''}
  </div>
  <div class="mt">Всё, что идёт через прокси, идёт через VPN${s.mode==='routes' ? ', в режиме «Маршруты» — по маршруту для прокси' : ''}. «Программы через VPN» к прокси не относятся: их выбирает TUN.</div>` : ''}`;
}

// Российские сайты: переключатель и базы адресов
function ruPage(st){
  const s = st.settings, busy = st.geo?.busy;
  return `<div class="card list">
   ${row({badge:'RU', icon:[null,'b'], t:'Российские сайты напрямую', sub:s.bypassRu ? 'Сайты и адреса из России идут мимо VPN' : 'Выключено: всё идёт по обычным правилам', swKey:'bypassRu', swOn:s.bypassRu})}
  </div>
  <div class="card col"><div class="n2">Базы сайтов и адресов</div>
   <div class="mt">${geoLine(st)}</div>
   <button class="btn o" data-act="updateGeo" style="align-self:flex-start" ${busy||S.busy?'disabled':''}>${busy ? 'Обновляю…' : 'Обновить базы'}</button></div>`;
}

// Служба: окно её видит — значит, работает. Не отвечает — на экране вместо настроек карточка serviceCard.
const started = st => { const t = Date.parse(st.service?.startedAt || ''); return t > 0 ? t : 0; };
function serviceSub(st){
  const t = started(st);
  return '<span class="g">Работает</span>' + (t ? ' · запущена ' + agoMs(t) : '') + (st.elevated ? '' : ' · <span class="y">без прав администратора</span>');
}
function when(t){
  const d = new Date(t), today = new Date().toDateString() === d.toDateString();
  const hm = d.toLocaleTimeString('ru-RU', {hour:'2-digit', minute:'2-digit'});
  return today ? 'сегодня в ' + hm : d.toLocaleDateString('ru-RU', {day:'numeric', month:'long'}) + ' в ' + hm;
}
function servicePage(st){
  const t = started(st), ui = S.uiVersion, diff = ui && st.version && ui !== st.version;
  const line = (k, v) => `<div class="it"><div class="grow mt">${k}</div><div class="n2" style="text-align:right">${v}</div></div>`;
  return `<div class="card list">
   ${line('Состояние', '<span class="g">● Работает</span>')}
   ${t ? line('Запущена', esc(when(t)) + ' · ' + agoMs(t)) : ''}
   ${line('Версия службы', esc(st.version) + (diff ? ` <span class="y">· окно ${esc(ui)}</span>` : ''))}
   ${line('Права', st.elevated ? 'Система (нужны для TUN)' : '<span class="y">Без прав администратора: TUN не включится</span>')}
   ${st.service?.dataDir ? line('Настройки и логи', esc(st.service.dataDir)) : ''}
  </div>
  <div class="card col"><div class="mt">VPN держит фоновая служба Windows «CrossWay»: она запускается вместе с Windows и работает, даже когда окно закрыто. Если служба ведёт себя странно, её можно восстановить: установщик Windows переустановит и перезапустит её, окно останется открытым. Windows попросит права администратора.</div>
   <button class="btn o" data-act="install" style="align-self:flex-start" ${S.busy?'disabled':''}>${S.busy==='install'?'Восстанавливаю…':'Восстановить службу'}</button></div>`;
}

function appsPage(st){
  const s = st.settings, opts = S.procs.filter(p => !s.apps.includes(p));
  return `<div class="card col">
   <div class="seg">${Object.entries(splitNames).map(([k,t])=>`<button data-split="${k}" aria-pressed="${s.split===k}">${t}</button>`).join('')}</div>
   <div class="mt">${s.split==='all'?'Через VPN идёт весь трафик из TUN.':s.split==='only'?'Через VPN идут только эти программы, остальные напрямую, но тоже через TUN.':'Эти программы идут напрямую, остальные через VPN.'} Применяется без переподключения.</div>
   ${s.split==='all' ? '' : `<div class="list" style="margin:0 -16px">${s.apps.length ? s.apps.map(a=>`<div class="it"><div class="grow n2">${esc(a)}</div><button class="x" data-rmapp="${esc(a)}" title="Убрать">${ic('x')}</button></div>`).join('') : '<div class="it mt">Список пуст</div>'}</div>
   <div class="row"><input class="f" id="appIn" list="procs" placeholder="program.exe или выберите из запущенных" spellcheck="false"><datalist id="procs">${opts.map(p=>`<option value="${esc(p)}">`).join('')}</datalist><button class="btn o" data-act="addApp">Добавить</button></div>`}
  </div>
  ${s.tun ? '' : '<div class="mt">TUN выключен: выбор программ заработает, когда его включить.</div>'}
  ${s.mode==='routes' ? '<div class="mt y">Сейчас режим «Маршруты»: программы выбираются в маршрутах на вкладке «Режим». Этот список действует в остальных режимах.</div>' : ''}`;
}

function aboutPage(st){
  const u = st.update;
  return `${u.state==='downloading' ? updateCard(st) : ''}
  <div class="card row" style="flex-wrap:wrap"><div class="grow"><div class="n2">Версия ${esc(st.version)} · Xray-core 26.11.9</div>
    <div class="mt">${updLine(u)}</div></div>
    ${['installing','downloading'].includes(u.state)||S.updating ? '' : u.state==='ready' ? `${u.dismissed ? '' : `<button class="btn o" data-act="dismissUpdate" ${S.busy?'disabled':''}>Отменить</button>`}<button class="btn" data-act="applyUpdate" ${S.busy||S.updating?'disabled':''}>Обновить до v${esc(u.version)}</button>`
      : `<button class="btn o" data-act="checkUpdate" ${S.busy||u.state==='checking'?'disabled':''}>${S.busy==='checkUpdate'||u.state==='checking'?'Проверяю…':'Проверить'}</button>`}
  </div>
  <div class="card list">
   ${row({icon:['shield','b'], t:'Скачивать обновления через VPN', sub:st.settings.updateViaVpn ? 'Через текущий сервер, когда VPN включён' : 'Напрямую, мимо VPN', swKey:'updateViaVpn', swOn:st.settings.updateViaVpn})}
  </div>
  <div class="mt">Обновления проверяются при запуске и раз в 6 часов, скачиваются сами, а ставятся только по кнопке. Когда VPN выключен, скачиваются напрямую.</div>`;
}

// Короткая строка о базах для списка
function geoShort(st){
  const g = st.geo || {}, at = st.settings.geoUpdatedAt;
  if (g.busy) return 'Скачиваю базы…';
  if (g.error) return `<span class="r">Базы не скачались</span>`;
  return isSet(at) ? 'Базы обновлены ' + ago(at) : 'Базы скачаются при включении';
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
  if (u.state==='cancelled') return 'Скачивание v' + esc(u.version) + ' отменено. Нажмите «Проверить», чтобы скачать снова';
  if (u.state==='installing') return 'Устанавливаю v' + esc(u.version) + '…';
  return (u.checkedAt && !u.checkedAt.startsWith('0001') ? 'Установлена последняя версия, проверено ' + ago(u.checkedAt) : 'Проверка при запуске и раз в 6 часов');
}
