// «Качество» на карточках «Источников», как в Android-версии (SourcesScreen.kt):
// карточка качества, плашка теста скорости, графики замеров.
import {S} from '../state.js';
import {agoMs, esc, mbps, pt, qCls, qLabel, qWord} from '../ui.js';
import {bytes, chart} from './stats.js';

// Плашка идущего теста скорости. ids — показывать, только если тест касается этих серверов
export function runPanel(ids){
  const r = S.st?.speed; if (!r || ids && !r.ids.some(id=>ids.includes(id))) return '';
  const done = r.done + r.bytes, pct = r.planned ? Math.min(100, done*100/r.planned) : 0;
  const name = S.st.servers.find(x=>x.id===r.current)?.name || '';
  return `<div class="card run"><div class="row"><div class="grow" style="min-width:0">
    <div class="n2 g">${esc(r.title)}${r.ids.length>1 ? ` · ${r.index+1} из ${r.ids.length}` : ''}</div>
    <div class="mt ell">${esc(name)}${r.live>0 ? ' · '+mbps(r.live) : ' · подключаюсь…'} · скачано ${bytes(done)} из ≈${bytes(r.planned)}</div></div>
    ${r.sweep ? '<span class="pill">по расписанию</span>' : ''}<button class="btn o s" data-act="stopSpeed">Остановить</button></div>
    <div class="bar"><i style="width:${pct.toFixed(1)}%"></i></div>
    <div class="mt dim" style="margin-top:8px">Серверы проверяются по одному, отдельным соединением. Текущий сервер и открытые соединения не трогаются.</div></div>`;
}

// Карточка качества: кольцо и разбивка на скорость, пинг и стабильность (QualityCard)
export function qualityCard(s){
  const q = s.q, dead = s.pingMs<0, sc = dead ? 0 : q.score, cls = qCls(dead ? null : q), C = 2*Math.PI*42;
  const ring = `<div class="ring ${cls}"><svg viewBox="0 0 100 100"><circle cx="50" cy="50" r="42"/><circle class="v" cx="50" cy="50" r="42" stroke-dasharray="${(C*sc/100).toFixed(1)} ${C.toFixed(1)}"/></svg>
    <div><b>${dead ? '0' : qLabel(q)}</b><span>${q.complete ? 'из 100' : 'из 50'}</span></div></div>`;
  const when = !q.at ? 'Скорость ещё не измерялась — оценка по пингу и стабильности'
    : !q.mbps ? `Последний замер ${agoMs(q.at)} не удался`
    : !q.complete ? `Скорость измерена ${agoMs(q.at)} — устарела, оценка по пингу и стабильности`
    : `Скорость измерена ${agoMs(q.at)} пакетом ${q.sizeMb} МБ`;
  const part = (label, v, pts, max, cls, frac) => `<div class="qpart"><div class="r1"><span class="grow">${label}</span><b>${v}</b><span class="mt">${pts} / ${max}</span></div><div class="bar sm ${cls}"><i style="width:${Math.max(0,Math.min(100,frac*100)).toFixed(0)}%"></i></div></div>`;
  const max = S.st.settings.qSpeedMax || 50;
  return `<div class="card col qcard"><div class="row qtop">${ring}<div class="grow" style="min-width:0"><div class="qw ${cls}">${dead ? 'Недоступен' : qWord(q)}</div><div class="mt">${when}</div></div></div>
    ${part('Скорость', q.mbps ? mbps(q.mbps) : '—', q.speedPts, 50, '', q.complete ? q.mbps/max : 0)}
    ${part('Пинг', pt(s.pingMs), q.pingPts, 30, 'bl', q.pingPts/30)}
    ${part('Стабильность', q.uptime>=0 ? q.uptime+'%' : '—', q.stabPts, 20, 'pu', q.stabPts/20)}</div>`;
}

// Графики замеров скорости и пинга сервера
export function history(s){
  const st = S.st, sp = S.qh?.speeds?.[s.id] || [], pg = S.qh?.pings?.[s.id] || [], r = st.speed;
  const ok = sp.filter(p=>p.mbps>0), okp = pg.filter(v=>v>0);
  const speedCard = sp.length ? `<div class="card col sub"><div class="ch"><b>Замеры скорости</b><span>${ok.length ? 'ср. '+mbps(ok.reduce((a,p)=>a+p.mbps,0)/ok.length)+' · ' : ''}последний ${agoMs(sp.at(-1).at)}</span></div>
      ${chart([{values:sp.map(p=>p.mbps>0?p.mbps:null), color:'var(--a)', fill:true}], 30, 64, sp.map((p,i)=>p.mbps>0?-1:i).filter(i=>i>=0), m=>'до '+mbps(m))}</div>`
    : `''`;
  const pingCard = pg.length ? `<div class="card col sub"><div class="ch"><b>Пинг за последние проверки</b><span>${okp.length ? 'ср. '+Math.round(okp.reduce((a,b)=>a+b,0)/okp.length)+' · макс '+Math.max(...okp) : 'не отвечал'}</span></div>
      ${chart([{values:pg.map(v=>v>0?v:null), color:'var(--at)'}], 30, 56, pg.map((v,i)=>v>0?-1:i).filter(i=>i>=0), m=>m+' мс')}</div>` : '';
  return speedCard + pingCard;
}
