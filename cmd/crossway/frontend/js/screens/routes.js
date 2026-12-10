// Режим «Маршруты»: список на вкладке «Режим», редактор маршрута и список на главной.
// Каждое действие сразу меняет экран (act), служба применяет его без переподключения.
import {blkFoot} from './blocks.js';
import {render} from '../render.js';
import {S, act, call} from '../state.js';
import {$, blockStatus, blockTypes, esc, ic, pc, plural, pt, toast} from '../ui.js';

export const routeColors = ['#3DDC84','#6EA8FE','#F5B971','#C792EA','#FF8A80','#4DD0E1'];
const DIRECT = 'direct';
const routes = () => S.st?.settings?.routes || [];
const stateOf = id => (S.st?.routes || []).find(x=>x.id===id);
const srv = id => S.st?.servers?.find(x=>x.id===id);
const live = () => S.st?.state==='on' && S.st?.settings?.mode==='routes';
const proxyRoute = s => s.proxyRoute || s.routes[0]?.id || DIRECT;
const isDir = a => /[\\/]$/.test(a);
const appLabel = a => isDir(a) ? a.split(/[\\/]/).filter(Boolean).pop() : a.replace(/\.exe$/i,'');
const newId = () => [...crypto.getRandomValues(new Uint8Array(4))].map(b=>b.toString(16).padStart(2,'0')).join('');

// Справа: пинг сервера маршрута или запасной вариант
function nowRight(r){
  if (!live()) return '';
  const rs = stateOf(r.id), c = srv(rs?.current);
  if (c) return `<span class="ping ${pc(c.pingMs)}">${pt(c.pingMs)}</span>`;
  if (rs?.fallback) return `<span class="${r.fallback==='direct'?'y':'r'}" style="font-size:var(--t13);white-space:nowrap">${r.fallback==='direct'?'напрямую':'нет серверов'}</span>`;
  return '';
}
// Справа сверху в списке маршрутов: «сервер · пинг», как на телефоне
function topRight(r){
  if (!live()) return '';
  const rs = stateOf(r.id), c = srv(rs?.current);
  if (c) return `<span class="rnow ${pc(c.pingMs)}"><span class="ell">${esc(c.name)}</span><span>&nbsp;· ${pt(c.pingMs)}</span></span>`;
  if (rs?.fallback) return `<span class="rnow ${r.fallback==='direct'?'y':'r'}">${r.fallback==='direct'?'напрямую':'нет серверов'}</span>`;
  return '<span class="rnow mt">выбираю…</span>';
}
// К «N блоков»: какой из них сейчас работает, если не первый
function blockNote(r){
  if (!live()) return '';
  const i = stateOf(r.id)?.blocks?.findIndex(b=>b.status==='active') ?? -1;
  return i > 0 ? ` · работает блок ${i+1}` : '';
}
// Программы в одну строку: прячет не влезшие с конца и пишет «+N»
export function fitChips(root){
  for (const el of root.querySelectorAll('.fit')){
    const tags = [...el.children].filter(x=>!x.classList.contains('more')), more = el.querySelector('.more');
    tags.forEach(t=>t.hidden = false); more.hidden = true;
    let n = 0;
    while (el.scrollWidth > el.clientWidth + 1 && n < tags.length - 1){
      tags[tags.length - 1 - n].hidden = true; n++;
      more.textContent = '+' + n; more.hidden = false;
    }
  }
}
addEventListener('resize', () => fitChips(document));

function nowLine(r){
  const rs = stateOf(r.id), c = srv(rs?.current), i = rs?.blocks?.findIndex(b=>b.status==='active') ?? -1;
  if (!live()) return plural(r.blocks.length,'блок','блока','блоков',1);
  if (c) return esc(c.name) + (i>=0 ? ` · блок ${i+1} из ${r.blocks.length}` : '');
  if (rs?.fallback) return r.fallback==='direct' ? 'Рабочих серверов нет, идёт напрямую' : 'Рабочих серверов нет, без интернета';
  return 'Выбираю сервер…';
}
const restName = s => s.restRoute===DIRECT ? 'напрямую' : 'как «' + (routes().find(x=>x.id===s.restRoute)?.name||'') + '»';

// Главная: маршруты вместо карточки текущего сервера
export function homeRoutes(){
  const s = S.st.settings;
  return `<div class="card list rlist">${routes().map(r=>{ const c = srv(stateOf(r.id)?.current);
    return `<div class="it pick" data-ropen="${esc(r.id)}"><i class="bar2" style="background:${esc(r.color)}"></i><div class="grow" style="min-width:0"><div class="nm">${esc(r.name)}</div>
    <div class="mt ell">${plural(r.apps.length,'программа','программы','программ',1)} · ${c&&live() ? esc(c.name) : '—'}</div></div>${nowRight(r)}</div>`; }).join('')}
    <div class="it pick" data-tab="servers"><i class="bar2" style="background:#3A3F4A"></i><div class="grow"><div class="nm mu">Остальные программы</div><div class="mt">${esc(restName(s))}</div></div>${ic('chevron')}</div></div>`;
}

// Выбор «Напрямую или маршрут»: «Напрямую» отдельной кнопкой, маршруты — с цветной точкой
const pickSeg = (attr, cur) => `<div class="seg rseg"><button class="dir" ${attr}="${DIRECT}" aria-pressed="${cur===DIRECT}">${ic('arrow')}Напрямую, без VPN</button>${routes().length?'<span class="sep"></span>':''}${routes().map(r=>`<button ${attr}="${esc(r.id)}" aria-pressed="${cur===r.id}"><i style="background:${esc(r.color)}"></i>${esc(r.name)}</button>`).join('')}</div>`;

// «Режим» → «Маршруты»
export function routesList(){
  const s = S.st.settings;
  // Как на телефоне: название и сервер с пингом сверху, ниже число блоков и программы в одну
  // строку; что не влезло — «+N» (fitChips после отрисовки)
  return routes().map(r=>`<div class="card rc pick" data-ropen="${esc(r.id)}"><i class="bar2" style="background:${esc(r.color)}"></i><div class="rcb">
      <div class="rtop"><div class="rnm ell">${esc(r.name)}</div>${topRight(r)}</div>
      <div class="mt">${plural(r.blocks.length,'блок','блока','блоков',1)}${blockNote(r)}</div>
      ${r.apps.length ? `<div class="chips2 fit">${r.apps.map(a=>`<span class="tag">${isDir(a)?'📁 ':iconOf(a)?`<img class="aic" src="${iconOf(a)}" alt="">`:''}${esc(appLabel(a))}</span>`).join('')}<span class="tag more" hidden></span></div>` : '<div class="mt">Добавьте программы</div>'}</div></div>`).join('')
  + `<button class="btn o" data-ract="add" style="justify-content:center">${ic('plus')} Новый маршрут</button>
  <h2>ОСТАЛЬНЫЕ</h2>
  <div class="card col"><div class="n2">Остальные программы</div><div class="mt">Всё, что не попало ни в один маршрут, в том числе службы Windows</div>${pickSeg('data-rrest', s.restRoute)}</div>
  ${s.proxyOff ? '' : `<div class="card col"><div class="n2">Локальный прокси 127.0.0.1:${s.proxyPort}</div><div class="mt">Программа из маршрута и через прокси идёт своим маршрутом. Остальные клиенты прокси:</div>${pickSeg('data-rproxy', proxyRoute(s))}</div>`}
  <div class="mt dim">Правки маршрутов применяются сразу и не трогают TUN: открытые соединения, в том числе PuTTY, продолжают работать на прежнем сервере.</div>`;
}

// Редактор маршрута
export function routeView(){
  const r = routes().find(x=>x.id===S.route);
  if (!r) { S.route = null; return ''; }
  const rs = stateOf(r.id), on = live();
  return `<div class="scr"><div class="hd"><button class="ib" data-ract="back" aria-label="Назад">${ic('back')}</button>
    <div class="grow" style="min-width:0"><div class="lbl ttl-l" style="color:${esc(r.color)}">МАРШРУТ</div><input class="f ttl" id="rName" value="${esc(r.name)}" spellcheck="false" aria-label="Название маршрута"></div></div>
  <div class="row" style="gap:10px;flex-wrap:wrap">${routeColors.map(c=>`<button class="dotc ${c===r.color?'on':''}" data-rcolor="${c}" style="background:${c}" aria-label="Цвет"></button>`).join('')}</div>
  <h2>ПРОГРАММЫ · ${r.apps.length}</h2>
  <div class="card list">${r.apps.map(a=>`<div class="it"><span class="pico">${appIcon(a)}</span><div class="grow" style="min-width:0"><div class="n2 ell">${esc(isDir(a)?'Папка '+a:a)}</div>${isDir(a)?'<div class="mt">все программы из этой папки и вложенных</div>':''}</div><button class="x" data-rrm="${esc(a)}" title="Убрать">${ic('x')}</button></div>`).join('') || '<div class="it mt">Пока пусто: добавьте программы ниже</div>'}</div>
  <div class="card col"><div class="row"><div class="grow"><div class="n2">Добавить из запущенных</div><div class="mt">Программа может быть только в одном маршруте</div></div></div>
    <input class="f" id="rFind" placeholder="Поиск: telegram, docker…" value="${esc(S.rFind||'')}" spellcheck="false" autocomplete="off">
    <div id="rProcs" class="col" style="gap:10px">${procsHtml(r)}</div></div>
  <div class="row"><input class="f" id="rIn" data-draft placeholder="Или вручную: program.exe или папка C:\\Games\\" spellcheck="false"><button class="btn o" data-ract="addIn">Добавить</button></div>
  <h2>СЕРВЕРЫ · БЛОКИ ПО ПОРЯДКУ</h2>
  ${r.blocks.map((b,i)=>{ const bs = rs?.blocks?.[i], [sl,sc] = blockStatus[bs?.status]||['',''], act = bs?.status==='active' && on, cur = srv(rs?.current);
    return `<div class="card blk pick ${act?'on':''}" data-rblk="${i}" data-flip="rb-${esc(b.id)}"><div class="top"><span class="num">${i+1}</span><div class="grow" style="min-width:0"><div class="lbl ${act?'g':sc}">${esc(blockTypes[b.type]?.[0].toUpperCase()||'')}${on&&sl?' · '+sl:''}</div><div class="nm">${esc(bs?.title||'')}</div></div>
    <button class="ib2" data-rmv="${i}" data-dir="-1" title="Выше" ${i?'':'disabled'}>${ic('up')}</button><button class="ib2" data-rmv="${i}" data-dir="1" title="Ниже" ${i<r.blocks.length-1?'':'disabled'}>${ic('down')}</button></div>
    ${blkFoot({cur:act ? cur : null, best:on ? srv(bs?.working?.[0]) : null, servers:bs?.servers.length||0, working:bs?.working.length||0, status:on ? bs?.status : '', maxPing:b.maxPingMs})}</div>`; }).join('') || '<div class="card mt">Блоков нет: маршрут сразу идёт по запасному варианту ниже.</div>'}
  <button class="btn o" data-ract="blk" style="justify-content:center">${ic('plus')} Добавить блок</button>
  <h2>ЕСЛИ НИ ОДИН СЕРВЕР НЕ РАБОТАЕТ</h2>
  <div class="seg">${[['block','Без интернета'],['direct','Напрямую']].map(([k,t])=>`<button data-rfb="${k}" aria-pressed="${r.fallback===k}">${t}</button>`).join('')}</div>
  <div class="mt">${r.fallback==='block' ? 'Программы маршрута ничего не отправят мимо VPN.' : 'Программы маршрута пойдут без VPN, пока не появится рабочий сервер.'}</div>
  <button class="btn d" data-ract="del" style="align-self:flex-start">Удалить маршрут</button></div>`;
}

// Запущенные программы для маршрута. По умолчанию — только программы пользователя (без
// служб и системных процессов Windows), поиск идёт по всем процессам.
function procsHtml(r){
  const others = new Map(routes().filter(x=>x!==r).flatMap(x=>x.apps.map(a=>[a.toLowerCase(), x.name])));
  return procChips({added:r.apps, q:S.rFind, add:'data-radd', more:'data-ract="allprocs"', note:p=>others.has(p) ? ` из «${esc(others.get(p))}»` : '', empty:'Все запущенные программы уже в маршруте'});
}
// Кнопки «+ программа» из запущенных — общие для маршрута и «Программ через VPN».
// added — что уже в списке (без учёта регистра), add — атрибут кнопки добавления, more — переключателя «системные и службы».
export function procChips({added, q, add, more, note = () => '', empty}){
  const has = new Set(added.map(a=>a.toLowerCase()));
  q = (q||'').trim().toLowerCase();
  const apps = S.userApps || S.procs, mine = new Set(apps.map(p=>p.toLowerCase()));
  const fit = p => !has.has(p.toLowerCase()) && (!q || appLabel(p).toLowerCase().includes(q)); // поиск без «.exe»
  // Программы пользователя и системные со службами — отдельными группами, не вперемешку
  const user = apps.filter(fit), sys = S.procs.filter(p=>!mine.has(p.toLowerCase()) && fit(p));
  const chips = list => `<div class="chips2">${list.map(p=>{ const n = note(p.toLowerCase()); return `<button class="tag add" ${add}="${esc(p)}" title="Добавить ${esc(p)}">${chipIcon(p)}${esc(appLabel(p))}${n?`<small>${n}</small>`:''}</button>`; }).join('')}</div>`;
  const showSys = sys.length && (q || S.allProcs);
  const top = user.length ? chips(user)
    : `<div class="mt">${q ? (showSys ? 'Среди программ не нашёл' : 'Не нашёл среди запущенных. Можно добавить вручную ниже.') : S.procs.length ? empty : 'Загружаю список…'}</div>`;
  const sysPart = showSys ? `<div class="psys"><div class="mt">Системные и службы · ${sys.length}</div>${chips(sys)}</div>` : '';
  const btn = !q && sys.length ? `<button class="lnk" ${more} style="align-self:flex-start;margin:-4px -10px">${S.allProcs ? 'Скрыть системные и службы' : 'Показать системные и службы · ' + sys.length}</button>` : '';
  return top + sysPart + btn;
}
const iconOf = a => S.icons[a.toLowerCase()];
// Значок программы в списке: настоящий из exe, а если его нет — первая буква
export const appIcon = a => isDir(a) ? '📁' : iconOf(a) ? `<img src="${iconOf(a)}" alt="">` : esc(appLabel(a)[0]?.toUpperCase()||'?');
const chipIcon = p => ic('plus') + (iconOf(p) ? `<img class="aic" src="${iconOf(p)}" alt="">` : '');

// Сохранить маршрут: экран меняется сразу, служба применяет без переподключения
export function saveRoute(r, apply, msg){
  return act(apply, async ()=>{ await call('saveRoute', structuredClone(r)); if (msg) toast(msg); });
}
// Блоки маршрута редактируются тем же редактором, что и в «Приоритете» (blocks.js)
export function saveRouteBlock(rid, b, isNew){
  const r = routes().find(x=>x.id===rid); if (!r) return;
  return saveRoute(r, ()=>{ if (isNew) { b.id ||= newId(); r.blocks.push(b); } else r.blocks = r.blocks.map(x=>x.id===b.id?b:x); }, isNew?'Блок добавлен':'Блок сохранён');
}
// Вызывается из диалога, который сам уже стоит в очереди действий (dialog.js → act).
// Поэтому здесь не act: вложенное действие ждало бы конца внешнего, а внешнее — его,
// и очередь окна вставала навсегда.
export async function deleteRouteBlock(rid, id){
  const r = routes().find(x=>x.id===rid); if (!r) return;
  const i = r.blocks.findIndex(x=>x.id===id); if (i < 0) return;
  r.blocks.splice(i,1); stateOf(rid)?.blocks?.splice(i,1);
  render(true);
  await call('saveRoute', structuredClone(r)); toast('Блок удалён');
}

function addApps(r, names, msg){
  return saveRoute(r, ()=>{
    for (const n of names){
      // одна программа — один маршрут
      routes().forEach(x=>{ if (x!==r) x.apps = x.apps.filter(a=>a.toLowerCase()!==n.toLowerCase()); });
      if (!r.apps.some(a=>a.toLowerCase()===n.toLowerCase())) r.apps.push(n);
    }
  }, msg);
}

document.addEventListener('click', async e => {
  const t = e.target.closest('[data-ropen],[data-ract],[data-rrest],[data-rproxy],[data-rcolor],[data-rrm],[data-radd],[data-rmv],[data-rfb],[data-rblk]');
  if (!t || t.disabled) return;
  const d = t.dataset, s = S.st.settings, r = routes().find(x=>x.id===S.route);
  if (d.ropen){ S.tab = 'servers'; S.blk = null; S.route = d.ropen; S.rFind = ''; S.allProcs = false; delete S.drafts.rIn; render(true); $('main').scrollTop = 0; loadProcs(); return; }
  if (d.rrest){ if (d.rrest===s.restRoute) return; return act(()=>{ s.restRoute = d.rrest; }, async ()=>{ await call('setRestRoutes', {rest:d.rrest}); toast('Остальные программы: ' + restName(s) + ', без переподключения'); }); }
  if (d.rproxy){ if (d.rproxy===proxyRoute(s)) return; return act(()=>{ s.proxyRoute = d.rproxy; }, ()=>call('setRestRoutes', {proxy:d.rproxy})); }
  if (d.rblk){ if (e.target.closest('[data-rmv]')) return; const b = r.blocks[+d.rblk]; S.blk = {draft:structuredClone(b), isNew:false, route:r.id}; render(true); $('main').scrollTop = 0; return; }
  if (!r && !d.ract) return;
  if (d.rcolor) return saveRoute(r, ()=>{ r.color = d.rcolor; });
  if (d.rrm) return saveRoute(r, ()=>{ r.apps = r.apps.filter(a=>a!==d.rrm); }, 'Убрано, открытые соединения не тронуты');
  if (d.radd) return addApps(r, [d.radd], 'Добавлено без переподключения');
  if (d.rmv){ e.stopPropagation(); const i = +d.rmv, j = i + +d.dir;
    return saveRoute(r, ()=>{ S.moved = {id:'rb-'+r.blocks[i].id, at:Date.now()}; [r.blocks[i], r.blocks[j]] = [r.blocks[j], r.blocks[i]]; const bs = stateOf(r.id)?.blocks; if (bs?.[j]) [bs[i], bs[j]] = [bs[j], bs[i]]; }); }
  if (d.rfb){ if (d.rfb===r.fallback) return; return saveRoute(r, ()=>{ r.fallback = d.rfb; }); }
  switch(d.ract){
    case 'back': S.route = null; render(true); return;
    case 'add': {
      // Без готовых блоков: человек сам добавляет нужные, а не удаляет лишние
      const nr = {id:newId(), name:'Новый маршрут', color:routeColors[routes().length % routeColors.length], apps:[], fallback:'block', blocks:[]};
      S.route = nr.id; loadProcs();
      await saveRoute(nr, ()=>{ s.routes = [...routes(), nr]; S.st.routes = [...(S.st.routes||[]), {id:nr.id, current:'', fallback:false, blocks:[]}]; }, 'Маршрут добавлен');
      setTimeout(()=>{ const n = $('rName'); n?.focus(); n?.select(); }, 0);
      return;
    }
    case 'addIn': { let v = $('rIn').value.trim(); if (!v) return;
      if (!isDir(v) && !/[\\/]/.test(v) && !/\.exe$/i.test(v)) v += '.exe';
      $('rIn').value = ''; return addApps(r, [v], 'Добавлено без переподключения'); }
    case 'allprocs': S.allProcs = !S.allProcs; $('rProcs').innerHTML = procsHtml(r); return;
    case 'blk': S.blk = {pick:true, route:r.id}; render(true); $('main').scrollTop = 0; return;
    case 'del': {
      const {dialog} = await import('../dialog.js');
      return dialog({title:`Удалить «${r.name}»?`, text:`Его программы перейдут к остальным: ${restName(s)}.`, ok:'Удалить', danger:true}, async ()=>{
        S.route = null; s.routes = routes().filter(x=>x!==r); S.st.routes = (S.st.routes||[]).filter(x=>x.id!==r.id);
        if (s.restRoute===r.id) s.restRoute = DIRECT; if (s.proxyRoute===r.id) s.proxyRoute = DIRECT;
        render(true); await call('deleteRoute', {id:r.id}); toast('Маршрут удалён');
      });
    }
  }
});
// Название: сохраняется по Enter или при уходе из поля, экран не перерисовывается на каждую букву
document.addEventListener('change', e => {
  if (e.target.id!=='rName') return;
  const r = routes().find(x=>x.id===S.route), v = e.target.value.trim();
  if (r && v && v!==r.name) saveRoute(r, ()=>{ r.name = v; });
});
// Поиск по запущенным: меняется только список, поле ввода не перерисовывается
document.addEventListener('input', e => {
  if (e.target.id!=='rFind') return;
  const r = routes().find(x=>x.id===S.route); S.rFind = e.target.value;
  if (r) $('rProcs').innerHTML = procsHtml(r);
});
document.addEventListener('keydown', e => {
  // Enter в поиске: если найдена одна программа — сразу добавить её
  if (e.key==='Enter' && e.target.id==='rFind'){ const b = $('rProcs').querySelectorAll('[data-radd]'); if (b.length===1) b[0].click(); }
  if (e.key==='Enter' && e.target.id==='rIn') document.querySelector('[data-ract=addIn]')?.click();
  if (e.key==='Enter' && e.target.id==='rName') e.target.blur();
});
// Запущенные программы и их значки. Значки запоминаются (localStorage), чтобы у добавленной
// программы он остался и после того, как её закрыли.
export async function loadProcs(){
  const {backend} = await import('../backend.js');
  try { const [all, apps] = await Promise.all([backend.processes(), backend.apps?.().catch(()=>null)]); S.procs = all || []; S.userApps = apps || null; } catch {}
  redrawProcs();
  try {
    const got = await backend.appIcons?.(S.procs.filter(p=>!(p.toLowerCase() in S.icons)));
    if (got && Object.keys(got).length){ Object.assign(S.icons, got); localStorage.setItem('appIcons', JSON.stringify(S.icons)); redrawProcs(); }
  } catch {}
}
// Список меняется на месте, даже если человек сейчас печатает в поиске
function redrawProcs(){
  const r = routes().find(x=>x.id===S.route);
  if (r && $('rProcs')) $('rProcs').innerHTML = procsHtml(r);
  render();
}
