// Блоки приоритета: список на вкладке «Серверы» и редактор блока
import {S} from '../state.js';
import {blockStatus, blockTypes, esc, ic, pc, plural, pt, sw} from '../ui.js';

// Нижняя строка блока: у всех блоков одна и та же высота при любом состоянии, чтобы при
// перестановке карточки не прыгали. Слева — что в блоке, справа — главное число.
// cur — сервер, через который блок работает сейчас (только у активного).
export function blkFoot({cur, best, serverIds = [], srv, working, status, maxPing}){
  const servers = serverIds.length;
  const overLimit = status==='noWorking' && maxPing && serverIds.some(id=>srv(id)?.pingMs>0);
  const cond = maxPing && !overLimit ? ` · пинг < ${maxPing} мс` : '';
  const count = plural(servers,'сервер','сервера','серверов',1) + (servers ? ' · рабочих ' + working : '');
  let left, right = '', cls = '';
  if (cur){ left = `<b>${esc(cur.name)}</b>${working>1 ? ` · ещё ${working-1}` : ''}${cond}`; right = `<span class="g">${pt(cur.pingMs)}</span>`; cls = 'cur'; }
  else if (!servers){ left = 'Ни один сервер не подходит' + cond; }
  else { left = count + cond;
    right = status==='noWorking' ? `<span class="r">${overLimit ? 'пинг ≥ '+maxPing+' мс' : 'не отвечают'}</span>` : best ? `лучший ${pt(best.pingMs)}` : status==='notTested' ? 'не проверен' : ''; }
  return `<div class="foot ${cls}"><span class="ell">${left}</span>${right ? `<span class="rt">${right}</span>` : ''}</div>`;
}

export function blockList(st){
  const blocks = st.blocks || [], n = st.settings.blocks.length, srv = id => st.servers.find(x=>x.id===id);
  const direct = st.settings.priorityFallback==='direct';
  return blocks.map((b,i)=>{
    const def = st.settings.blocks.find(x=>x.id===b.id), [sl,sc] = blockStatus[b.status]||['',''];
    const best = srv(b.working[0]), on = b.status==='active', live = st.state==='on';
    const cur = on && live && b.working.includes(st.current) ? srv(st.current) : null;
    // Только что перемещённый блок на секунду подсвечен; отрицательная задержка продолжает подсветку после перерисовки
    const moved = S.moved?.id===b.id ? Date.now()-S.moved.at : -1, flash = moved>=0 && moved<1200;
    return `<div class="card blk ${on?'on':''} pick ${flash?'moved':''}" data-flip="${esc(b.id)}" ${flash?`style="--ago:-${moved}ms"`:''} data-openblk="${esc(b.id)}">
      <div class="top"><span class="num">${i+1}</span><div class="grow" style="min-width:0"><div class="lbl ${sc}">${esc(blockTypes[def?.type]?.[0].toUpperCase()||'')} · ${sl}</div><div class="nm">${esc(b.title)}</div></div>
      <button class="ib2" data-mvblk="${esc(b.id)}" data-dir="-1" title="Выше" ${i===0?'disabled':''}>${ic('up')}</button><button class="ib2" data-mvblk="${esc(b.id)}" data-dir="1" title="Ниже" ${i>=n-1?'disabled':''}>${ic('down')}</button></div>
      ${blkFoot({cur, best, serverIds:b.servers, srv, working:b.working.length, status:b.status, maxPing:def?.maxPingMs})}</div>`;
  }).join('') + `<button class="btn o" data-act="addBlock" data-flip="add" style="justify-content:center">${ic('plus')} Добавить блок</button>
  <h2>ЕСЛИ НИ ОДИН СЕРВЕР НЕ РАБОТАЕТ</h2>
  <div class="seg"><button data-pfb="block" aria-pressed="${!direct}">Без интернета</button><button data-pfb="direct" aria-pressed="${direct}">Пустить напрямую</button></div>
  <div class="mt">${direct ? 'Программы будут работать без VPN.' : 'По умолчанию. Ничего не уйдёт мимо VPN.'}</div>
  ${n ? `<div class="mt dim" data-flip="addhint">Нажмите на блок, чтобы изменить или удалить его.${n>1?' На блок выше возвращаемся при первой успешной проверке.':''}</div>` : ''}`;
}
// Слова блока плашками, как «Исключать по словам»; «+ слово» открывает окно ввода
export const kwOf = b => (b.keywords||[]).map(w=>w.trim()).filter(Boolean);
export const kwChips = b => (b.keywords||[]).map((w,i)=>`<button class="kwc" data-rmkw="${i}" title="Убрать слово">${esc(w)} ×</button>`).join('') + `<button class="kwc add" data-addkw>+ слово</button>`;
// Какие серверы подходят под черновик блока (для превью в редакторе; служба считает так же)
export function blockPreview(st, b){
  const on = st.servers.filter(x=>!x.off), kw = kwOf(b).map(w=>w.toLowerCase()), has = p => kw.some(w=>p.name.toLowerCase().includes(w));
  switch(b.type){
    case 'subKeywords': return on.filter(p=>p.source===b.sub && has(p));
    case 'subscription': return on.filter(p=>p.source===b.sub);
    case 'server': return on.filter(p=>p.id===b.server);
    case 'allKeywords': return on.filter(has);
    case 'manual': return on.filter(p=>!p.source);
    case 'mostStable': return st.stable ? st.stable.slice(0, b.topN).map(id=>on.find(p=>p.id===id)).filter(Boolean) : null;
  }
  return [];
}
// Список «Подходят» — отдельно, чтобы обновлять его на лету, пока человек печатает слова
export function blockPrevHtml(st, b){
  const prev = blockPreview(st, b);
  if (b.type==='server') return '';
  const kw = ['subKeywords','allKeywords'].includes(b.type);
  // для блоков по словам показываем и остальные серверы: видно, из чего выбирать и какие слова писать
  const pool = kw ? st.servers.filter(x=>!x.off && (b.type==='allKeywords' || x.source===b.sub)) : null;
  const rest = pool ? pool.filter(p=>!prev.includes(p)) : [];
  const words = kwOf(b).map(w=>w.toLowerCase());
  const mark = name => { const low = name.toLowerCase(); let i = -1, w = '';
    for (const x of words){ const j = low.indexOf(x); if (j>=0 && (i<0 || j<i)) { i = j; w = x; } }
    return i<0 ? esc(name) : esc(name.slice(0,i))+'<span class="g">'+esc(name.slice(i,i+w.length))+'</span>'+esc(name.slice(i+w.length)); };
  const row = p => { const over = b.maxPingMs && p.pingMs>0 && p.pingMs>=b.maxPingMs;
    return `<div class="it"><div class="grow nm ${over?'mu':''}" style="font-size:var(--t14);font-weight:500">${kw?mark(p.name):esc(p.name)}</div><span class="ping ${over?'mu':pc(p.pingMs)}">${over?p.pingMs+' мс > порога':pt(p.pingMs)}</span></div>`; };
  const title = prev===null ? 'ПОДХОДЯТ: после сохранения' : 'ПОДХОДЯТ: '+plural(prev.length,'сервер','сервера','серверов',1).toUpperCase()+(pool?' ИЗ '+pool.length:'');
  return `<div class="row"><h2 class="grow" style="margin:6px 0 -4px">${title}</h2></div>
  ${prev?.length ? `<div class="card list">${prev.slice(0,30).map(row).join('')}${prev.length>30?`<div class="it mt">ещё ${prev.length-30}</div>`:''}</div>` : prev ? `<div class="mt">${kw && !words.length ? 'Добавьте слово или нажмите на сервер ниже' : 'Ни один сервер не подходит'}</div>` : ''}
  ${rest.length ? `<h2 style="margin:6px 0 -4px">НЕ ПОДХОДЯТ · ${rest.length}</h2>
  <div class="card list">${rest.slice(0,50).map(p=>`<div class="it pick" data-addword="${esc(p.name)}" title="Добавить название в слова"><div class="grow nm mu" style="font-size:var(--t14);font-weight:500">${esc(p.name)}</div><span class="mt dim">+ в слова</span></div>`).join('')}${rest.length>50?`<div class="it mt">ещё ${rest.length-50}</div>`:''}</div>` : ''}`;
}
export function blockValid(b){
  const needSub = ['subKeywords','subscription','server'].includes(b.type);
  return (!needSub || b.sub) && (b.type!=='server' || b.server) && (!['subKeywords','allKeywords'].includes(b.type) || kwOf(b).length>0);
}
export function blockView(st, v){
  if (v.pick) return `<div class="scr"><div class="hd"><button class="ib" data-act="blkBack" aria-label="Назад">${ic('back')}</button><h1 class="grow">Новый блок</h1></div>
    <div class="mt">${v.route ? 'Добавится в конец маршрута' : 'Добавится в конец списка'}. Потом его можно переместить.</div>
    <div class="card list types">${Object.entries(blockTypes).map(([k,[t,d]])=>`<div class="it pick" data-newblk="${k}"><div class="grow"><div class="n2">${t}</div><div class="mt">${d}</div></div>${ic('chevron')}</div>`).join('')}</div></div>`;
  const b = v.draft, subs = st.settings.subscriptions, needSub = ['subKeywords','subscription','server'].includes(b.type);
  const valid = blockValid(b);
  const subServers = st.servers.filter(p=>p.source===b.sub);
  return `<div class="scr"><div class="hd"><button class="ib" data-act="blkBack" aria-label="Назад">${ic('back')}</button>
    <div class="grow"><div class="lbl g">${esc(blockTypes[b.type][0].toUpperCase())}</div><h1 style="margin:0">${v.isNew?'Новый блок':'Настройка блока'}</h1></div>
    <button class="btn" id="blkSave" data-act="saveBlk" ${valid&&!S.busy?'':'disabled'}>Сохранить</button></div>
  ${needSub ? `<div class="card col"><div class="n2">Подписка</div><select class="f" id="blkSub">${subs.length?'':'<option value="">Подписок нет</option>'}${subs.map(x=>`<option value="${esc(x.id)}" ${x.id===b.sub?'selected':''}>${esc(x.name)}</option>`).join('')}</select></div>` : ''}
  ${['subKeywords','allKeywords'].includes(b.type) ? `<div class="card col"><div class="n2">В названии есть любое из слов</div><div class="kwl" id="blkChips">${kwChips(b)}</div><div class="mt">Регистр не важен, × убирает слово. Выключенные серверы сюда не попадут.</div></div>` : ''}
  ${b.type==='mostStable' ? `<div class="card col"><div class="n2">Сколько серверов брать</div><div class="seg">${[3,5,10].map(n=>`<button data-topn="${n}" aria-pressed="${b.topN===n}">Топ-${n}</button>`).join('')}</div><div class="mt">Нужно хотя бы 3 проверки сервера за сутки: служба проверяет серверы в фоне, пока VPN включён.</div></div>` : ''}
  ${b.type==='server' ? `<h2>СЕРВЕР</h2>${subServers.length ? `<div class="card list">${subServers.map(p=>`<div class="it pick ${p.id===b.server?'sel':''}" data-blksrv="${esc(p.id)}"><span class="rad"></span><div class="grow" style="min-width:0"><div class="nm ${p.off?'mu':''}">${esc(p.name)}</div>${p.off?'<div class="mt y">выключен — в блоке не будет работать</div>':''}</div><span class="ping ${pc(p.pingMs)}">${pt(p.pingMs)}</span></div>`).join('')}</div>` : '<div class="mt y">В подписке нет серверов</div>'}` : ''}
  <div id="blkPrev" style="display:contents">${blockPrevHtml(st, b)}</div>
  <h2>УСЛОВИЯ БЛОКА</h2>
  <div class="card col"><div class="row"><div class="grow"><div class="n2">Только если пинг ниже порога</div><div class="mt">Серверы медленнее порога не считаются рабочими</div></div>${sw('blkPing',!!b.maxPingMs,'Порог пинга')}</div>
    ${b.maxPingMs ? `<div class="seg">${[100,150,200,300].map(ms=>`<button data-maxping="${ms}" aria-pressed="${b.maxPingMs===ms}">${ms} мс</button>`).join('')}</div>` : ''}</div>
  ${v.isNew ? '' : `<button class="btn o" data-act="delBlk" style="align-self:flex-start;color:var(--e)">Удалить блок</button>`}
  </div>`;
}
