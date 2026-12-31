// Источники: подписки, свои серверы, карточки подписки и сервера
import {serviceCard} from '../cards.js';
import {S} from '../state.js';
import {history, qualityCard, runPanel} from './qparts.js';
import {agoMs, back, badge, esc, hm, ic, isQ, loaded, maskUrl, mbps, metric, mono, offText, pc, plural, proto, pt, qSub, size, tile, updated} from '../ui.js';

export function sources(){
  const st = S.st, s = st?.settings;
  if (!s) return `<div class="scr"><div class="hd"><h1>Источники</h1></div>${S.noService?serviceCard():''}</div>`;
  if (S.src?.srv) return srvView(st, S.src.srv);
  if (S.src?.sub) return subView(st, S.src.sub);
  const all = st.servers, manual = all.filter(x=>!x.source), subs = s.subscriptions;
  const nSrc = subs.length + (manual.length?1:0);
  const hours = [0,1,3,6,12,24];
  return `<div class="scr"><div class="hd"><h1>Источники</h1>
    <button class="sq" data-act="refreshAll" title="Обновить все" ${!subs.length||S.busy?'disabled':''}>${S.busy==='refreshAll'?'<span class="spin"></span>':ic('refresh')}</button>
    <span style="position:relative"><button class="sq f" data-act="menu" title="Добавить">${ic('plus')}</button>
    ${S.menu?`<div class="menu"><button data-act="addSub">Подписка</button><button data-act="addLink">Сервер по ссылке</button><button data-act="paste">Вставить из буфера</button></div>`:''}</span></div>
  <div class="tiles">${tile(all.filter(x=>!x.off).length,'в работе','g')}${tile(all.length,'всего серверов')}${tile(nSrc, plural(nSrc,'источник','источника','источников'))}</div>
  <h2>ПОДПИСКИ</h2>
  ${subs.length ? `<div class="card list">${subs.map(b=>{
    const mine = all.filter(x=>x.source===b.id), act = mine.filter(x=>!x.off).length, inf = b.info?.total>0 ? b.info : null;
    const sub2 = b.error ? `<div class="mt r ell">ошибка: ${esc(b.error)}</div>`
      : inf ? `<div class="row" style="gap:8px"><div class="bar sm grow"><i style="width:${Math.min(100,(inf.upload+inf.download)/inf.total*100)}%"></i></div><span class="mt" style="font-size:var(--t12)">${size(inf.upload+inf.download)} / ${size(inf.total)}</span></div>`
      : `<div class="mt">${b.enabled?`${act} из ${mine.length}`:plural(mine.length,'сервер','сервера','серверов',1)} · ${updated(b.updatedAt)}</div>`;
    return `<div class="it pick" data-opensub="${esc(b.id)}">${mono(b.name,b.enabled,true)}<div class="grow" style="min-width:0"><div class="nm ${b.enabled?'':'mu'}">${esc(b.name)}</div>${sub2}</div>${b.enabled?'':'<span class="pill">выкл</span>'}${ic('chevron')}</div>`;
  }).join('')}</div>` : `<div class="mt">Подписок пока нет. Нажмите «+», чтобы добавить ссылку на подписку от провайдера или своей панели.</div>`}
  <h2>МОИ СЕРВЕРЫ</h2>
  ${manual.length ? `<div class="card list">${manual.map(p=>`<div class="it pick" data-opensrv="${esc(p.id)}">${badge(p)}<div class="grow" style="min-width:0"><div class="nm ${p.off?'mu':''}">${esc(p.name)}</div><div class="mt">${esc(proto(p))} · ${pt(p.pingMs)}</div></div>${p.off?'<span class="pill">выкл</span>':''}${ic('chevron')}</div>`).join('')}</div>`
    : `<div class="mt">Здесь будут серверы, добавленные по ссылке vless://, vmess://, trojan://, ss://, hy2:// или hysteria2://.</div>`}
  <div class="card row" style="flex-wrap:wrap"><div class="grow"><div class="n2">Автообновление подписок</div><div class="mt">Соединения сохраняются, пока выбранный сервер остаётся прежним.</div></div>
    <select class="f" id="subHours" style="padding:5px 8px">${hours.map(h=>`<option value="${h}" ${s.subUpdateHours===h?'selected':''}>${h?'каждые '+h+' ч':'выключено'}</option>`).join('')}</select></div>
  <div class="mt dim">«+» вверху — добавить подписку или сервер. Нажмите на строку — откроются серверы, исключения, трафик и действия.</div>
  </div>`;
}
export function subView(st, id){
  const b = st.settings.subscriptions.find(x=>x.id===id);
  if (!b) { S.src = null; return sources(); }
  const on = st.state==='on', mine = st.servers.filter(x=>x.source===id), act = mine.filter(x=>!x.off);
  const best = Math.min(...act.map(x=>x.pingMs).filter(x=>x>0));
  const inf = b.info, used = inf ? inf.upload+inf.download : 0;
  const expiry = inf?.expire>0 ? new Date(inf.expire*1000) : null;
  const showInfo = inf && (inf.total>0 || used>0 || expiry || inf.announce);
  return `<div class="scr">${back('Подписка')}
  <div class="row">${mono(b.name,b.enabled,false,true)}<div class="grow" style="min-width:0"><div class="nm" style="font-size:var(--t20)">${esc(b.name)}</div><div class="mt ell">${esc(maskUrl(b.url))}</div></div>
    <button class="sw" role="switch" data-subon="${esc(id)}" aria-checked="${b.enabled}" aria-label="Подписка включена"></button></div>
  ${b.enabled?'':`<div class="mt y">Подписка выключена: её серверы обновляются, но не используются для подключения.</div>`}
  <div class="tiles">${tile(act.length,'в работе','g','/'+mine.length)}${tile(isFinite(best)?best:'—','лучший пинг','',isFinite(best)?' мс':'')}${tile(loaded(b.updatedAt)?hm(b.updatedAt):'—','обновлена')}</div>
  ${showInfo?`<div class="card">
    ${inf.total>0||used>0?`<div class="row"><div class="grow n2">Трафик</div><div class="mt">${size(used)} / ${inf.total>0?size(inf.total):'∞'}</div></div>`:''}
    ${inf.total>0?`<div class="bar"><i style="width:${Math.min(100,used/inf.total*100)}%"></i></div>`:''}
    ${expiry?`<div class="mt">${expiry<Date.now()?'Срок истёк':'Активна до'} ${expiry.toLocaleString('ru-RU',{day:'numeric',month:'long',year:'numeric',hour:'2-digit',minute:'2-digit'})}</div>`:''}
    ${inf.announce?`<div class="mt" style="overflow-wrap:anywhere">${esc(inf.announce)}</div>`:''}
  </div>`:''}
  ${b.error?`<div class="mt r">Последнее обновление не удалось: ${esc(b.error)}</div>`:''}
  <div class="acts"><button class="act" data-act="refreshOne" ${S.busy?'disabled':''}>${S.busy==='refreshOne'?'<span class="spin"></span>':ic('refresh')}Обновить</button>
    <button class="act" data-act="editSub">${ic('pencil')}Изменить</button>
    <button class="act" data-act="copySub">${ic('copy')}Копировать ссылку</button></div>
  <div class="card row"><div class="grow"><div class="n2">Тест скорости</div><div class="mt">${b.noSpeedTest ? 'Запрещён: серверы этой подписки не качают тест ни вручную, ни автоматически. Для тарифов с лимитом трафика' : 'Разрешён: скорость серверов меряется вручную и автоматически (≈ '+st.settings.speedTestMb+' МБ за замер)'}</div></div>
    <button class="sw" role="switch" data-nospeed="${esc(id)}" aria-checked="${!b.noSpeedTest}" aria-label="Тест скорости разрешён"></button></div>
  <h2>ИСКЛЮЧАТЬ ПО СЛОВАМ</h2>
  <div class="wchips">${b.exclude.map(w=>`<button class="wchip" data-rmword="${esc(w)}" title="Убрать">${esc(w)} ×</button>`).join('')}<button class="wchip add" data-act="addWord">+ слово</button></div>
  <div class="row"><h2 class="grow" style="margin:6px 0 -4px">СЕРВЕРЫ · ${mine.length}</h2><button class="btn o s" data-act="ping" ${!on||S.busy||mine.some(x=>x.checking)?'disabled':''} title="${on?'':'Сначала подключитесь'}">${mine.some(x=>x.checking)?'Проверяю…':'Пинг'}</button>
    <button class="btn o s" data-act="speedSub" ${!on||st.speed||b.noSpeedTest||!act.length?'disabled':''} title="${b.noSpeedTest?'Тест скорости запрещён для этой подписки':on?'Проверить скорость серверов подписки по одному':'Сначала подключитесь'}">Скорость</button></div>
  ${runPanel(mine.map(x=>x.id))}
  ${mine.length?`<div class="card list">${mine.map(p=>{ const r = st.speed, now = r?.current===p.id, queued = r && !now && r.ids.indexOf(p.id) > r.index;
    return `<div class="it pick" data-opensrv="${esc(p.id)}"><div class="grow" style="min-width:0"><div class="nm ${p.off?'mu':''}" style="font-size:var(--t14);font-weight:500;${p.jsonNodes?'white-space:normal;overflow-wrap:anywhere':''}">${esc(p.name)}</div><div class="mt">${p.off?offText(p):now?`<span class="g">качаю… ${r.live>0?mbps(r.live):''}</span>`:queued?'в очереди · '+pt(p.pingMs):isQ(st)?qSub(p):esc(proto(p))}</div></div>${p.off?'':now?'<span class="spin g"></span>':metric(st, p)}${ic('chevron')}</div>`; }).join('')}</div>`
    : `<div class="mt">Серверов нет. Обновите подписку.</div>`}
  <button class="btn d" data-act="delSub" style="align-self:flex-start">Удалить подписку</button>
  </div>`;
}

export function srvView(st, id){
  const p = st.servers.find(x=>x.id===id);
  if (!p) { S.src = S.src.from ? {sub:S.src.from} : null; return sources(); }
  const b = st.settings.subscriptions.find(x=>x.id===p.source), own = !p.source;
  const on = st.state==='on', cur = st.current===id;
  const kv = [['Протокол', (({vless:'VLESS',vmess:'VMess',trojan:'Trojan',shadowsocks:'Shadowsocks',hysteria:'Hysteria 2'})[p.protocol]||p.protocol)+(p.flow?' · '+p.flow:'')], ['Адрес', p.address+':'+p.port]];
  if (p.protocol!=='shadowsocks') kv.push(['Транспорт', p.protocol==='hysteria'?'QUIC':p.network]);
  kv.push(['Безопасность', ({reality:'Reality',tls:'TLS',none:'нет'})[p.security]||p.security]);
  if (p.sni) kv.push(['SNI', p.sni]);
  if (p.fingerprint) kv.push(['Отпечаток', p.fingerprint]);
  if (p.path) kv.push(['Путь', p.path]);
  if (p.protocol==='shadowsocks' && p.method) kv.push(['Шифрование', p.method]);
  kv.push([p.protocol==='vless'||p.protocol==='vmess'?'UUID':'Пароль', p.secret]);
  return `<div class="scr">${back('Сервер')}
  <div class="row">${badge(p)}<div class="grow" style="min-width:0"><div class="nm" style="font-size:var(--t20)">${esc(p.name)}</div><div class="mt">${own?'Мои серверы · добавлен по ссылке':'Подписка «'+esc(b?.name||'?')+'»'}</div></div>
    <button class="sw" role="switch" data-srvon="${esc(id)}" aria-checked="${p.off!=='manual'}" aria-label="Сервер включён"></button></div>
  ${p.off && p.off!=='manual' ? `<div class="mt y">${p.off==='sub'?'Подписка выключена — сервер сейчас не используется.':'Скрыт словом «'+esc(p.off.slice(5))+'» в настройках подписки.'}</div>`:''}
  ${cur && on ? `<div class="card row" style="background:var(--abg);border-color:#2b4a36"><span class="dot g"></span><div class="n2 g grow">Сейчас подключено через этот сервер</div></div>`:''}
  ${isQ(st) ? qualityCard(p) : `<div class="tiles">${tile(p.pingMs<0?'нет':p.pingMs||'—','пинг сейчас',pc(p.pingMs),p.pingMs>0?' мс':'')}${tile(p.q.uptime>=0?p.q.uptime:'—','доступен, 24 ч','',p.q.uptime>=0?'%':'')}${tile(p.q.mbps?mbps(p.q.mbps).replace(' Мбит/с',''):'—', p.q.mbps?'Мбит/с · '+agoMs(p.q.at):'скорость')}</div>`}
  <div class="row"><button class="btn grow" data-act="useSrv" ${cur||p.off?'disabled':''}>${cur?(on?'Подключено':'Выбран'):'Подключиться через него'}</button>
    <button class="btn o grow" data-act="ping" ${!on||S.busy||p.checking?'disabled':''} title="${on?'':'Сначала подключитесь'}">${p.checking?'Проверяю…':'Проверить пинг'}</button></div>
  ${st.speed?.ids.includes(id) ? runPanel([id]) : `<div class="col" style="gap:6px"><button class="btn o" data-speed="${esc(id)}" ${!on||st.speed||p.off||p.noSpeed?'disabled':''}>${ic('bolt')}Проверить скорость</button>
    <div class="mt dim" style="text-align:center">${p.noSpeed?'Тест скорости запрещён в настройках подписки':!on?'Скорость меряется через ядро — сначала подключитесь':st.speed?'Идёт другая проверка скорости':'≈ '+st.settings.speedTestMb+' МБ трафика · 5–15 секунд. VPN и открытые соединения не прерываются'}</div></div>`}
  ${history(p)}
  ${p.jsonNodes?`<h2>ПРОФИЛЬ XRAY JSON</h2><div class="mt">Узлов в профиле — ${p.jsonNodes}. Пинг и скорость измеряются через профиль.</div><h2>ПАРАМЕТРЫ ПЕРВОГО УЗЛА</h2>`:'<h2>ПАРАМЕТРЫ</h2>'}
  <div class="card list">${kv.map(([k,v])=>`<div class="it"><span class="mt grow">${k}</span><span class="kvv">${esc(v)}</span></div>`).join('')}</div>
  <div class="acts">${own?`<button class="act" data-act="renameSrv">${ic('pencil')}Переименовать</button>`:''}<button class="act" data-act="copySrv">${ic('copy')}Копировать ссылку</button></div>
  ${own?`<button class="btn d" data-act="delSrv" style="align-self:flex-start">Удалить сервер</button>`
    :`<div class="mt dim">Сервер из подписки нельзя удалить или переименовать — он вернётся при обновлении. Его можно выключить переключателем вверху.</div>`}
  </div>`;
}
