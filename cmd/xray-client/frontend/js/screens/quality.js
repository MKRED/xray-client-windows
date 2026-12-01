// «Качество»: оценка серверов, тест скорости, автопроверка и история замеров, как в Android-версии.
// Экран строится один раз; дальше меняются только части с новым содержимым (fillQuality),
// а строки серверов переставляются на месте: прокрутка, раскрытая строка и наведение не сбрасываются.
import {serviceCard} from '../cards.js';
import {S} from '../state.js';
import {agoMs, esc, ic, isQ, mbps, pc, plural, pt, qCls, qLabel, qPill, qWord, sw} from '../ui.js';
import {bytes, chart} from './stats.js';

export function quality(){
  return `<div class="scr" id="quality">
  <div class="hd" data-part="head"></div>
  <div data-part="svc"></div>
  <div data-part="run"></div>
  <div data-part="auto"></div>
  <div data-part="cur"></div>
  <div data-part="title"></div>
  <div class="card list" id="qrows"></div>
  <div data-part="hint"></div>
  </div>`;
}

const parts = {head, svc:()=>S.noService ? serviceCard() : '', run, auto, cur, title, hint};
export function fillQuality(root){
  for (const el of root.querySelectorAll('[data-part]')){
    const html = parts[el.dataset.part]();
    if (el._html !== html){ el.innerHTML = html; el._html = html; }
  }
  fillRows(root.querySelector('#qrows'));
}

// Строки серверов: каждая обновляется сама, порядок меняется перестановкой узлов
function fillRows(box){
  const list = rows();
  box.hidden = !list.length;
  const have = new Map([...box.children].map(el=>[el.dataset.row, el]));
  list.forEach((s, i) => {
    let el = have.get(s.id);
    if (!el){ el = document.createElement('div'); el.dataset.row = s.id; }
    have.delete(s.id);
    const html = row(s);
    if (el._html !== html){ el.innerHTML = html; el._html = html; }
    el.className = 'qr' + (S.qOpen===s.id ? ' open' : '');
    if (box.children[i] !== el) box.insertBefore(el, box.children[i] || null);
  });
  for (const el of have.values()) el.remove();
}

// Серверы по оценке: в «Качестве» — по баллам, в «Задержке» — по пингу. Недоступные внизу.
function rows(){
  const st = S.st; if (!st) return [];
  const list = st.servers.filter(x=>!x.off), q = isQ(st);
  const key = s => s.pingMs<0 ? -1e9 : q ? s.q.score*10 + (s.q.complete?5:0) : s.pingMs>0 ? -s.pingMs : -1e8;
  return list.map((s,i)=>[s,i]).sort((a,z)=>key(z[0])-key(a[0]) || a[1]-z[1]).map(x=>x[0]);
}

const running = () => !!S.st?.speed;
const on = () => S.st?.state==='on';

function head(){
  const r = S.st?.speed;
  return `<h1>Качество</h1>` + (r ? `<button class="btn o" data-act="stopSpeed">Остановить</button>`
    : `<button class="btn" data-act="speedAll" ${!on()||S.noService?'disabled':''} title="${on()?'Проверить скорость всех включённых серверов':'Сначала подключитесь'}">${ic('bolt')}Проверить все</button>`);
}

function run(){
  const r = S.st?.speed; if (!r) return '';
  const done = r.done + r.bytes, pct = r.planned ? Math.min(100, done*100/r.planned) : 0;
  const name = S.st.servers.find(x=>x.id===r.current)?.name || '';
  return `<div class="card run"><div class="row"><div class="grow" style="min-width:0">
    <div class="n2 g">${esc(r.title)}${r.ids.length>1 ? ` · ${r.index+1} из ${r.ids.length}` : ''}</div>
    <div class="mt ell">${esc(name)}${r.live>0 ? ' · '+mbps(r.live) : ' · подключаюсь…'} · скачано ${bytes(done)} из ≈${bytes(r.planned)}</div></div>
    ${r.sweep ? '<span class="pill">по расписанию</span>' : ''}</div>
    <div class="bar"><i style="width:${pct.toFixed(1)}%"></i></div>
    <div class="mt dim" style="margin-top:8px">Серверы проверяются по одному, отдельным соединением. Текущий сервер и открытые соединения не трогаются.</div></div>`;
}

function auto(){
  const st = S.st, s = st?.settings; if (!st || !isQ(st) || !s.autoCheck || !on()) return '';
  const a = st.auto, k = a?.kind || 'ok';
  const text = a?.text || 'Слежу за скоростью текущего сервера';
  const hint = s.mode==='manual' ? 'В режиме «Вручную» автопроверка не переключает' : `медленно — ниже ${s.slowMbps} Мбит/с`;
  return `<div class="auto ${k}">${k==='searching' ? '<span class="spin"></span>' : `<span class="dot"></span>`}<div class="grow" style="min-width:0"><div class="n2">${esc(text)}</div><div class="mt">Автопроверка · ${hint}${a ? ' · '+agoMs(new Date(a.at).getTime()) : ''}</div></div></div>`;
}

// Текущий сервер: кольцо качества и разбивка
function cur(){
  const st = S.st; if (!st || !isQ(st)) return '';
  const s = st.servers.find(x=>x.id===st.current); if (!s) return '';
  return `<div class="card col"><div class="ch"><b>${on() ? 'Сейчас' : 'Выбран'} · ${esc(s.name)}</b></div>${card(s)}</div>`;
}

function card(s){
  const q = s.q, dead = s.pingMs<0, sc = dead ? 0 : q.score, cls = qCls(dead ? null : q), C = 2*Math.PI*42;
  const ring = `<div class="ring ${cls}"><svg viewBox="0 0 100 100"><circle cx="50" cy="50" r="42"/><circle class="v" cx="50" cy="50" r="42" stroke-dasharray="${(C*sc/100).toFixed(1)} ${C.toFixed(1)}"/></svg>
    <div><b>${dead ? '0' : qLabel(q)}</b><span>${q.complete ? 'из 100' : 'из 50'}</span></div></div>`;
  const when = !q.at ? 'Скорость ещё не измерялась — оценка по пингу и стабильности'
    : !q.mbps ? `Последний замер ${agoMs(q.at)} не удался`
    : !q.complete ? `Скорость измерена ${agoMs(q.at)} — устарела, оценка по пингу и стабильности`
    : `Скорость измерена ${agoMs(q.at)} пакетом ${q.sizeMb} МБ`;
  const part = (label, v, pts, max, cls, frac) => `<div class="qpart"><div class="r1"><span class="grow">${label}</span><b>${v}</b><span class="mt">${pts} / ${max}</span></div><div class="bar sm ${cls}"><i style="width:${Math.max(0,Math.min(100,frac*100)).toFixed(0)}%"></i></div></div>`;
  const max = S.st.settings.qSpeedMax || 50;
  return `<div class="row qtop">${ring}<div class="grow" style="min-width:0"><div class="qw ${cls}">${dead ? 'Недоступен' : qWord(q)}</div><div class="mt">${when}</div></div></div>
    ${part('Скорость', q.mbps ? mbps(q.mbps) : '—', q.speedPts, 50, '', q.complete ? q.mbps/max : 0)}
    ${part('Пинг', pt(s.pingMs), q.pingPts, 30, 'bl', q.pingPts/30)}
    ${part('Стабильность', q.uptime>=0 ? q.uptime+'%' : '—', q.stabPts, 20, 'pu', q.stabPts/20)}`;
}

function title(){
  const st = S.st; if (!st) return '';
  const n = st.servers.filter(x=>!x.off).length;
  return n ? `<h2>СЕРВЕРЫ · ${n} · ${isQ(st) ? 'по качеству' : 'по пингу'}</h2>` : `<div class="card empty">Рабочих серверов нет. Добавьте подписку или включите серверы на вкладке «Источники».</div>`;
}

// Мини-график замеров скорости в строке
function spark(pts){
  if (!pts?.length) return '<span class="spk"></span>';
  const W = 72, H = 22, max = Math.max(1, ...pts.map(p=>p.mbps)), n = Math.max(pts.length, 2);
  const x = i => (W - 3) * (pts.length===1 ? 1 : i/(n-1)) + 1.5, y = v => H - 2 - (H-4) * v/max;
  let d = '';
  pts.forEach((p,i)=>{ if (p.mbps>0) d += (d && pts[i-1]?.mbps>0 ? 'L' : 'M') + x(i).toFixed(1) + ',' + y(p.mbps).toFixed(1); });
  const dots = pts.map((p,i)=> p.mbps>0 ? (i===pts.length-1 ? `<circle cx="${x(i).toFixed(1)}" cy="${y(p.mbps).toFixed(1)}" r="2.2" fill="var(--a)"/>` : '') : `<circle cx="${x(i).toFixed(1)}" cy="${H-2}" r="2" fill="var(--e)"/>`).join('');
  return `<svg class="spk" viewBox="0 0 ${W} ${H}" aria-hidden="true"><path d="${d}" fill="none" stroke="var(--a)" stroke-width="1.6" stroke-linejoin="round" stroke-linecap="round"/>${dots}</svg>`;
}

function row(s){
  const st = S.st, q = isQ(st), r = st.speed, open = S.qOpen===s.id;
  const now = r?.current===s.id, queued = r && !now && r.ids.indexOf(s.id) > r.index;
  const curMark = s.id===st.current && on() ? '<span class="cur">сейчас</span>' : '';
  const sub = now ? `<span class="g">качаю… ${r.live>0 ? mbps(r.live) : ''}</span>` : queued ? 'в очереди · ' + pt(s.pingMs)
    : (s.q.mbps ? mbps(s.q.mbps) : 'скорость не измерялась') + ' · ' + pt(s.pingMs) + (s.q.uptime>=0 ? ` · доступен ${s.q.uptime}%` : '');
  const right = now ? '<span class="spin g"></span>' : q ? qPill(s) : `<span class="ping ${pc(s.pingMs)}">${pt(s.pingMs)}</span>`;
  const head = `<div class="it pick" data-q="${esc(s.id)}" aria-expanded="${open}">${right}<div class="grow" style="min-width:0"><div class="nm">${esc(s.name)}${curMark}</div><div class="mt ell">${sub}</div></div>${spark(S.qh?.speeds?.[s.id])}<i class="chev">${ic('chevron')}</i></div>`;
  return head + (open ? detail(s) : '');
}

function detail(s){
  const st = S.st, sp = S.qh?.speeds?.[s.id] || [], pg = S.qh?.pings?.[s.id] || [], r = st.speed;
  const ok = sp.filter(p=>p.mbps>0), okp = pg.filter(v=>v>0);
  const speedCard = sp.length ? `<div class="sub"><div class="ch"><b>Замеры скорости</b><span>${ok.length ? 'ср. '+mbps(ok.reduce((a,p)=>a+p.mbps,0)/ok.length)+' · ' : ''}последний ${agoMs(sp.at(-1).at)}</span></div>
      ${chart([{values:sp.map(p=>p.mbps>0?p.mbps:null), color:'var(--a)', fill:true}], 30, 64, sp.map((p,i)=>p.mbps>0?-1:i).filter(i=>i>=0), m=>'до '+mbps(m))}</div>`
    : `<div class="sub mt">Скорость ещё не измерялась.</div>`;
  const pingCard = pg.length ? `<div class="sub"><div class="ch"><b>Пинг за последние проверки</b><span>${okp.length ? 'ср. '+Math.round(okp.reduce((a,b)=>a+b,0)/okp.length)+' · макс '+Math.max(...okp) : 'не отвечал'}</span></div>
      ${chart([{values:pg.map(v=>v>0?v:null), color:'var(--at)'}], 30, 56, pg.map((v,i)=>v>0?-1:i).filter(i=>i>=0), m=>m+' мс')}</div>` : '';
  const can = on() && !r && !s.noSpeed;
  const why = s.noSpeed ? 'Тест скорости запрещён в настройках подписки' : !on() ? 'Скорость меряется через ядро — сначала подключитесь' : `≈ ${st.settings.speedTestMb} МБ трафика · 5–15 секунд`;
  return `<div class="det">${isQ(st) ? card(s) : ''}${speedCard}${pingCard}
    <div class="row"><button class="btn s" data-speed="${esc(s.id)}" ${can?'':'disabled'}>${ic('bolt')}Проверить скорость</button><span class="mt">${why}</span></div></div>`;
}

function hint(){
  const st = S.st; if (!st) return '';
  const s = st.settings, how = isQ(st) ? 'по качеству' : 'по пингу';
  const set = `Оценка серверов — ${how}${isQ(st) && s.autoCheck ? ', автопроверка включена' : ''}. <button class="lnk in" data-tab="settings">Изменить в настройках</button>`;
  return `<div class="mt dim">${set}</div><div class="mt dim">${on() ? 'Нажмите на сервер — история замеров и тест скорости. Тесты идут отдельным соединением через нужный сервер: TUN и PuTTY не трогаются, трафик теста не попадает в «Статистику».' : 'Тест скорости идёт через ядро, поэтому сначала подключитесь.'}</div>`;
}

export const qualityDefaults = {qSpeedMax:50, qPingFull:50, qPingZero:500};
export const speedPlanned = (st, n) => n * st.settings.speedTestMb * 1e6;
export const serversWord = n => plural(n, 'сервер', 'сервера', 'серверов', 1);
