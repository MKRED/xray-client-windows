// Статистика, как на телефоне: скорость, трафик, топ серверов, пинг, доступность, переключения.
// Экран строится один раз, а каждую секунду меняются только те карточки, у которых изменилось
// содержимое (fillStats): прокрутка, выделение текста и наведение не сбрасываются.
import {serviceCard} from '../cards.js';
import {S} from '../state.js';
import {esc, plural} from '../ui.js';

export function stats(){
  return `<div class="scr" id="stats">
  <div class="hd" data-part="head"></div>
  <div data-part="svc"></div>
  <div class="card col" data-part="speed"></div>
  <div class="card col" data-part="traffic"></div>
  <div class="card col" data-part="top"></div>
  <div class="card col" data-part="ping"></div>
  <div class="card col" data-part="servers"></div>
  <div class="card col" data-part="switches"></div>
  <div data-part="foot"></div>
  </div>`;
}

const parts = {head, svc:()=>S.noService ? serviceCard() : '', speed, traffic, top, ping, servers, switches, foot};
export function fillStats(root){
  for (const el of root.querySelectorAll('[data-part]')){
    const html = parts[el.dataset.part]();
    if (el._html !== html){ el.innerHTML = html; el._html = html; }
  }
}

// ---- форматирование, как в Android-версии ----
export function bytes(b){
  b = Math.max(0, b||0);
  const f = (v, d) => v.toFixed(d).replace('.', ',');
  return b<1024 ? b+' Б' : b<1048576 ? f(b/1024,0)+' КБ' : b<1073741824 ? f(b/1048576,1)+' МБ' : f(b/1073741824,2)+' ГБ';
}
const speedT = b => bytes(b)+'/с';
function dur(sec){ const h = Math.floor(sec/3600), m = Math.floor(sec%3600/60); return h ? `${h} ч ${m} мин` : m ? `${m} мин` : `${sec} с`; }
const p2 = n => String(n).padStart(2,'0');
const dayKey = d => `${d.getFullYear()}-${p2(d.getMonth()+1)}-${p2(d.getDate())}`;
function when(iso){
  const d = new Date(iso);
  return dayKey(d)===dayKey(new Date()) ? `${p2(d.getHours())}:${p2(d.getMinutes())}` : `${p2(d.getDate())}.${p2(d.getMonth()+1)}`;
}
const periodName = () => S.statsPeriod==='168' ? '7 дней' : '24 ч';
const cardHead = (title, hint) => `<div class="ch"><b>${esc(title)}</b>${hint?`<span>${esc(hint)}</span>`:''}</div>`;
const val = (v, label, cls='') => `<div class="v"><b class="${cls}">${esc(v)}</b><span>${esc(label)}</span></div>`;
const loading = () => `<div class="mt">Загружаю…</div>`;

// Линейный график: values — массив (null — разрыв), cap — сколько точек помещается.
// Последняя точка всегда у правого края, как на телефоне.
export function chart(series, cap, h, fails=[], maxLabel){
  const W = 600, top = 8, use = h - top - 3;
  const max = Math.max(1, ...series.flatMap(s=>s.values.filter(v=>v!=null)));
  const x = (i, n) => (cap - n + i) * W / (cap - 1);
  const y = v => top + use * (1 - v / max);
  const lines = series.map(s => {
    let d = '', area = '', run = [];
    const flush = () => { if (run.length > 1 && s.fill) area += `M${run[0][0]},${h} ${run.map(([a,b])=>`L${a},${b}`).join(' ')} L${run.at(-1)[0]},${h}Z`; run = []; };
    s.values.forEach((v, i) => {
      if (v == null){ flush(); return; }
      const px = x(i, s.values.length).toFixed(1), py = y(v).toFixed(1);
      d += (run.length ? 'L' : 'M') + px + ',' + py; run.push([px, py]);
    });
    flush();
    return (area ? `<path d="${area}" fill="${s.color}" opacity=".12"/>` : '') + `<path d="${d}" fill="none" stroke="${s.color}" stroke-width="2" stroke-linejoin="round" stroke-linecap="round" vector-effect="non-scaling-stroke"/>`;
  }).join('');
  // точки сбоев — отдельными элементами, иначе растянутый viewBox сделал бы их овалами
  const n0 = series[0]?.values.length || 0;
  const dots = fails.map(i => `<i class="fail" style="left:${(x(i, n0) / W * 100).toFixed(2)}%"></i>`).join('');
  return `<div class="chart" style="height:${h}px">${maxLabel ? `<span class="ax">${esc(maxLabel(max))}</span>` : ''}
    <svg viewBox="0 0 ${W} ${h}" preserveAspectRatio="none" aria-hidden="true">
    <line x1="0" x2="${W}" y1="${h/2}" y2="${h/2}" stroke="#1F232B" stroke-dasharray="6 8" vector-effect="non-scaling-stroke"/>
    <line x1="0" x2="${W}" y1="${h-.5}" y2="${h-.5}" stroke="var(--b)" vector-effect="non-scaling-stroke"/>
    ${lines}</svg>${dots}</div>`;
}

// ---- карточки ----
function head(){
  const p = S.statsPeriod;
  return `<h1>Статистика</h1><div class="seg per"><button data-period="24" aria-pressed="${p!=='168'}">24 ч</button><button data-period="168" aria-pressed="${p==='168'}">7 дней</button></div>`;
}

function speed(){
  const d = S.stats; if (!d) return cardHead('Скорость сейчас') + loading();
  const last = d.on ? d.speed.at(-1) : null;
  return cardHead('Скорость сейчас', d.on ? 'последние 60 с' : 'VPN выключен') +
    `<div class="vals big">${val(speedT(last?.[0]), '↓ загрузка', 'dn')}${val(speedT(last?.[1]), '↑ отдача', 'upc')}</div>` +
    chart([{values:d.speed.map(s=>s[0]), color:'var(--a)', fill:true}, {values:d.speed.map(s=>s[1]), color:'var(--bl)'}], 60, 96, [], m => 'до '+speedT(m));
}

function traffic(){
  const d = S.stats; if (!d) return cardHead('Трафик через VPN') + loading();
  const today = dayKey(new Date()), month = today.slice(0,7), tot = t => (t?.[0]||0) + (t?.[1]||0);
  const monthSum = Object.entries(d.daily).filter(([k])=>k.startsWith(month)).reduce((a,[,t])=>a+tot(t), 0);
  const days = [...Array(7)].map((_, i) => { const x = new Date(); x.setDate(x.getDate() - 6 + i); return x; });
  const vals = days.map(x => d.daily[dayKey(x)]);
  const max = Math.max(1, ...vals.map(tot));
  const bars = days.map((x, i) => { const k = dayKey(x), t = vals[i], now = k===today;
    return `<div class="bc${now?' now':''}" title="${esc(x.toLocaleDateString('ru-RU',{day:'numeric',month:'long'}))}: ↓ ${bytes(t?.[0])} ↑ ${bytes(t?.[1])}">
      <i style="height:${Math.max(2, Math.round(70*tot(t)/max))}px"></i><span>${x.toLocaleDateString('ru-RU',{weekday:'short'}).slice(0,2)}</span></div>`; }).join('');
  return cardHead('Трафик через VPN') +
    `<div class="vals">${val(bytes(tot(d.session)), 'Сессия')}${val(bytes(tot(d.daily[today])), 'Сегодня')}${val(bytes(monthSum), 'Месяц')}</div>
    <div class="bars">${bars}</div>`;
}

function top(){
  const d = S.stats; if (!d) return cardHead('Топ серверов за ' + periodName()) + loading();
  const p = d.periods[S.statsPeriod] || {top:[], totalSec:0}, total = Math.max(1, p.totalSec);
  return cardHead('Топ серверов за ' + periodName(), d.pings ? 'время с трафиком · трафик' : 'время · трафик') + (p.top.length ? p.top.map((s, i) => {
    const share = Math.floor(s.seconds * 100 / total);
    return `<div class="tp${i===0?' first':''}"><span class="rk">${i+1}</span><div class="grow col2">
      <div class="r1"><span class="ell">${esc(s.name)}</span><span class="mt">${share}%</span></div>
      <div class="bar sm"><i style="width:${share}%"></i></div>
      <div class="mt">${dur(s.seconds)} · ↓ ${bytes(s.down)} ↑ ${bytes(s.up)}</div></div></div>`; }).join('')
    : `<div class="mt">Пока не было подключений за этот период.</div>`);
}

// В «Маршрутах» у каждого маршрута свой сервер: строка на маршрут, график — выбранного
function routePings(d){
  const hint = `проверки каждые ${d.checkSec || 30} с`;
  if (!d.pings.length) return cardHead('Пинг по маршрутам', hint) + `<div class="mt">${d.on ? 'Маршрутов пока нет.' : 'Подключитесь — здесь появится пинг сервера каждого маршрута.'}</div>`;
  const sel = d.pings.find(p=>p.routeId===S.statsRoute && p.id) || d.pings.find(p=>p.id && p.points.length) || d.pings.find(p=>p.id);
  const avgOf = pts => { const ok = pts.filter(v=>v>0); return ok.length ? Math.round(ok.reduce((a,b)=>a+b, 0) / ok.length) : null; };
  const rows = d.pings.map(p => {
    const a = avgOf(p.points), last = p.points[p.points.length-1];
    const right = !p.id ? `<span class="mt">${p.fallback==='direct' ? 'напрямую' : 'без интернета'}</span>`
      : a==null ? `<span class="mt">${p.points.length ? 'не отвечает' : 'ещё не проверялся'}</span>` : `<b class="${last<0?'y':''}">${a} мс</b>`;
    return `<button class="rp${p===sel?' on':''}" ${p.id?`data-sroute="${esc(p.routeId)}"`:'disabled'} aria-pressed="${p===sel}">
      <i style="background:${esc(p.color||'var(--a)')}"></i><span class="col2 grow"><span class="ell">${esc(p.route)}</span><span class="mt ell">${p.id ? esc(p.name) : 'нет рабочих серверов'}</span></span>${right}</button>`;
  }).join('');
  if (!sel) return cardHead('Пинг по маршрутам', hint) + `<div class="rps">${rows}</div>`;
  const pts = sel.points, ok = pts.filter(v=>v>0), loss = pts.length ? Math.floor((pts.length - ok.length) * 100 / pts.length) : 0;
  return cardHead('Пинг по маршрутам', hint) + `<div class="rps">${rows}</div>` +
    (pts.length ? `<div class="mt">${esc(sel.route)} · ${esc(sel.name)}</div>
    <div class="vals">${val(avgOf(pts) ?? '—', 'средний, мс', 'dn')}${val(ok.length ? Math.min(...ok) : '—', 'мин')}${val(ok.length ? Math.max(...ok) : '—', 'макс')}${val(loss+'%', 'потери', loss ? 'y' : '')}</div>` +
    chart([{values:pts.map(v=>v>0?v:null), color:'var(--at)'}], 60, 80, pts.map((v,i)=>v>0?-1:i).filter(i=>i>=0), m => m+' мс')
    : `<div class="mt">Данные по «${esc(sel.route)}» появятся после первой проверки.</div>`);
}

function ping(){
  const d = S.stats, cur = d?.ping;
  if (d?.pings) return routePings(d);
  const title = 'Пинг' + (cur ? ' · ' + cur.name : '');
  if (!d) return cardHead('Пинг') + loading();
  const hint = `проверки каждые ${d.checkSec || 30} с`;
  const pts = cur?.points || [];
  if (!cur || !pts.length) return cardHead(title, hint) + `<div class="mt">${!cur ? 'Подключитесь — здесь появится пинг текущего сервера.' : d.on ? 'Данные появятся после первой проверки.' : 'Проверок этого сервера пока не было. Они идут, пока VPN включён.'}</div>`;
  const ok = pts.filter(v=>v>0), loss = Math.floor((pts.length - ok.length) * 100 / pts.length);
  const avg = ok.length ? Math.round(ok.reduce((a,b)=>a+b, 0) / ok.length) : null;
  return cardHead(title, hint) +
    `<div class="vals">${val(avg ?? '—', 'средний, мс', 'dn')}${val(ok.length ? Math.min(...ok) : '—', 'мин')}${val(ok.length ? Math.max(...ok) : '—', 'макс')}${val(loss+'%', 'потери', loss ? 'y' : '')}</div>` +
    chart([{values:pts.map(v=>v>0?v:null), color:'var(--at)'}], 60, 80, pts.map((v,i)=>v>0?-1:i).filter(i=>i>=0), m => m+' мс');
}

function servers(){
  const d = S.stats; if (!d) return cardHead('Серверы за ' + periodName()) + loading();
  const rows = d.periods[S.statsPeriod]?.servers || [], all = S.statsAll?.srv;
  return cardHead('Серверы за ' + periodName(), 'доступность · средний пинг') + (rows.length ? (all ? rows : rows.slice(0, 8)).map(s => {
    const c = s.uptime >= 90 ? '' : s.uptime >= 50 ? 'mid' : 'low', u = Math.max(0, Math.min(100, s.uptime));
    return `<div class="up ${c}" title="${s.checks} ${plural(s.checks,'проверка','проверки','проверок')}"><div class="r1"><span class="ell">${esc(s.name)}</span><span class="${c==='low'?'r':'mt'}">${u}% · ${s.avgMs > 0 ? s.avgMs + ' мс' : '—'}</span></div>
      <div class="bar sm"><i style="width:${u}%"></i></div></div>`; }).join('') +
    (rows.length > 8 ? `<button class="lnk more" data-statsall="srv">${all ? 'Свернуть' : `Показать все (${rows.length})`}</button>` : '')
    : `<div class="mt">Пока нет проверок за этот период.</div>`);
}

const kindCls = {fail:'r', slow:'r', freeze:'r', network:'y', faster:'g', priority:'g', settings:'', manual:'', connect:''};
function switches(){
  const d = S.stats; if (!d) return cardHead('Переключения') + loading();
  const list = d.switches, all = S.statsAll?.sw;
  const changes = list.filter(e => e.kind !== 'network' && e.kind !== 'connect').length;
  return cardHead('Переключения', list.length ? 'смен · ' + changes : '') + (list.length ? (all ? list : list.slice(0, 5)).map(e =>
    `<div class="sw-it"><span class="tm">${when(e.at)}</span><div class="grow col2"><div>${e.kind==='connect' ? 'Подключение · ' + esc(e.to) : e.kind==='network' ? esc(e.to) : `${esc(e.from || '—')} → ${esc(e.to)}`}</div>
      <span class="why ${kindCls[e.kind] ?? ''}">${esc(e.reason)}</span></div></div>`).join('') +
    (list.length > 5 ? `<button class="lnk more" data-statsall="sw">${all ? 'Свернуть' : `Показать все (${list.length})`}</button>` : '')
    : `<div class="mt">Пока не было.</div>`);
}

function foot(){
  return `<button class="lnk mu clr" data-act="clearStats" ${!S.stats || S.noService ? 'disabled' : ''}>Очистить статистику</button>`;
}
