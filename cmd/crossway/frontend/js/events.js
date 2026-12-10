// Обработчики кликов, ввода и клавиш
import {actions, curSub} from './actions.js';
import {backend} from './backend.js';
import {closeDlg, dlgSubmit} from './dialog.js';
import {render} from './render.js';
import {blockPrevHtml, blockValid, kwChips} from './screens/blocks.js';
import {loadProcs} from './screens/routes.js';
import {appsChips, credOK} from './screens/settings.js';
import {S, act, call, loadQh, markOff, saveSettings} from './state.js';
import {$, isSet, toast} from './ui.js';

document.addEventListener('click', async e => {
  // поле слов не <label>: иначе наведение на любую плашку подсвечивает первую (label переносит :hover на свой первый элемент)
  if (e.target.id==='blkKw') { $('blkWords')?.focus(); return; }
  if (e.target.id==='ov') return closeDlg();
  const t = e.target.closest('[data-tab],[data-srv],[data-split],[data-sw],[data-lvl],[data-act],[data-rmapp],[data-dlg],[data-opensub],[data-opensrv],[data-subon],[data-srvon],[data-rmword],[data-mode],[data-openblk],[data-mvblk],[data-newblk],[data-topn],[data-maxping],[data-blksrv],[data-addword],[data-rmkw],[data-period],[data-sroute],[data-statsall],[data-speed],[data-metric],[data-qset],[data-nospeed],[data-setpage],[data-rowsw],[data-pport],[data-aadd]');
  if (S.menu && t?.dataset.act!=='menu' && !t?.closest('.menu')) { S.menu = false; render(); }
  if (!t || t.disabled) return;
  const d = t.dataset;
  if (d.dlg) return d.dlg==='1' ? dlgSubmit() : closeDlg();
  if (d.mvblk){ e.stopPropagation(); const dir = +d.dir;
    const mv = a => { const i = a.findIndex(x=>x.id===d.mvblk), j = i+dir; if (i>=0 && j>=0 && j<a.length && a[j].id!=='any') [a[i],a[j]] = [a[j],a[i]]; };
    return act(()=>{ S.moved = {id:d.mvblk, at:Date.now()}; mv(S.st.settings.blocks); if (S.st.blocks) { mv(S.st.blocks); reactivate(S.st); } }, ()=>call('moveBlock', {id:d.mvblk, dir})); }
  if (d.openblk){ const b = S.st.settings.blocks.find(x=>x.id===d.openblk); if (b){ S.blk = {draft:structuredClone(b), isNew:false}; render(); $('main').scrollTop = 0; } return; }
  if (d.newblk){ S.blk = {route:S.blk?.route, draft:{id:'', type:d.newblk, sub:S.st.settings.subscriptions[0]?.id||'', keywords:[], server:'', topN:5, maxPingMs:0}, isNew:true}; render(); return; }
  if (d.topn){ S.blk.draft.topN = +d.topn; render(); return; }
  if (d.maxping){ S.blk.draft.maxPingMs = +d.maxping; render(); return; }
  if (d.blksrv){ S.blk.draft.server = d.blksrv; render(); return; }
  // «+ в слова» у неподходящего сервера: его название целиком дописывается в поле слов
  // «+ в слова» у неподходящего сервера: его название целиком становится плашкой
  if (d.addword && S.blk){ addKw([d.addword]); return; }
  if (d.rmkw!=null && S.blk){ S.blk.draft.keywords.splice(+d.rmkw, 1); kwRefresh(); $('blkWords')?.focus(); return; }
  if (d.setpage){ const tab = S.tab; S.set = d.setpage; S.tab = 'settings'; render(true); $('main').scrollTop = 0; if (tab!=='settings') onTab(); else if (d.setpage==='apps') loadProcs(); return; }
  if (d.rowsw){ t.querySelector('.sw')?.click(); return; }
  if (d.pport){ const p = +d.pport; if (p!==S.st.settings.proxyPort) saveSettings({proxyPort:p}); return; }
  if (d.tab){ if (d.tab==='settings') S.set = null; if (d.tab!==S.tab || d.tab==='sources') S.src = null; if (d.tab!==S.tab) S.blk = null; if (d.tab!=='servers' || d.tab===S.tab) S.route = null; S.tab = d.tab; render(); onTab(); return; }
  if (d.opensub){ S.src = {sub:d.opensub}; render(); $('main').scrollTop = 0; return; }
  if (d.opensrv){ S.src = {srv:d.opensrv, from:S.src?.sub}; render(); $('main').scrollTop = 0; loadQh(); return; }
  if (d.subon){ const en = t.getAttribute('aria-checked')!=='true';
    return act(()=>{ const b = S.st.settings.subscriptions.find(x=>x.id===d.subon); if (b) b.enabled = en; markOff(S.st); }, ()=>call('updateSubscription', {id:d.subon, enabled:en})); }
  if (d.srvon){ const en = t.getAttribute('aria-checked')!=='true', ex = S.st.settings.excluded;
    return act(()=>{ S.st.settings.excluded = en ? ex.filter(x=>x!==d.srvon) : [...ex, d.srvon]; markOff(S.st); }, ()=>call('updateServer', {id:d.srvon, enabled:en})); }
  if (d.rmword){ const b = curSub(), ex = b.exclude.filter(w=>w!==d.rmword); return act(()=>{ b.exclude = ex; }, ()=>call('updateSubscription', {id:b.id, exclude:ex})); }
  if (d.act) return actions[d.act]?.();
  if (d.speed) return actions.speedOne(d.speed);
  if (d.metric){ if (d.metric===S.st.settings.metric) return; return saveSettings({metric:d.metric}, d.metric==='quality' ? 'Серверы оцениваются по качеству' : 'Серверы оцениваются по пингу'); }
  if (d.qset){ const [k, v] = d.qset.split(':'); return saveSettings({[k]: +v}); }
  if (d.nospeed){ const allow = t.getAttribute('aria-checked')!=='true';
    return act(()=>{ const b = S.st.settings.subscriptions.find(x=>x.id===d.nospeed); if (b) b.noSpeedTest = !allow; S.st.servers.forEach(x=>{ if (x.source===d.nospeed) x.noSpeed = !allow; }); }, ()=>call('updateSubscription', {id:d.nospeed, noSpeedTest:!allow})); }
  if (d.lvl){ S.lvl = d.lvl; render(); return; }
  if (d.period){ S.statsPeriod = d.period; render(true); return; }
  if (d.sroute){ S.statsRoute = d.sroute; render(true); return; }
  if (d.statsall){ S.statsAll[d.statsall] = !S.statsAll[d.statsall]; render(true); return; }
  if (d.srv){ if (d.srv===S.st.current) return; return act(()=>{ S.st.current = d.srv; }, async ()=>{ await call('use', {id:d.srv}); toast(S.st.state==='on'?'Новые соединения идут через этот сервер':'Сервер выбран'); }); }
  if (d.mode){ if (d.mode===S.st.settings.mode) return; return act(()=>{ S.st.settings.mode = d.mode; if (d.mode!=='manual') S.st.checking = true; }, async ()=>{ await call('setMode', {mode:d.mode}); toast(d.mode==='fastest' ? 'Служба сама выберет самый быстрый сервер' : d.mode==='routes' ? 'Каждая группа программ идёт своим маршрутом, без переподключения' : d.mode==='priority' ? 'Служба выбирает по блокам приоритета' : 'Сервер выбираете вы'); }); }
  if (d.split){ return act(()=>{ S.st.settings.split = d.split; }, ()=>call('split', {mode:d.split, apps:S.st.settings.apps})); }
  if (d.aadd) return addApps([d.aadd]);
  if (d.rmapp) return saveSettings({apps:S.st.settings.apps.filter(a=>a!==d.rmapp)}, 'Убрано без переподключения');
  if (d.sw){
    const v = t.getAttribute('aria-checked') !== 'true';
    if (d.sw==='blkPing'){ S.blk.draft.maxPingMs = v ? 150 : 0; render(); return; }
    if (d.sw==='bypassRu') return act(()=>{ S.st.settings.bypassRu = v; S.st.geo = {...S.st.geo, busy:v && !isSet(S.st.settings.geoUpdatedAt)}; },
      async ()=>{ await call('setBypassRu', {on:v}); toast(v ? 'Российские сайты идут напрямую, без переподключения' : 'Весь трафик снова через VPN'); });
    if (d.sw==='autostart'){ const was = S.autostart; S.autostart = v; render(true); try { await backend.setAutostart(v); } catch(e){ S.autostart = was; toast(String(e?.message??e)); } render(); return; }
    if (d.sw==='proxyOn') return saveSettings({proxyOff:!v}, v ? 'Локальный прокси включён' : 'Локальный прокси выключен');
    if (d.sw==='lanDirect') return saveSettings({lanDirect:v}, v ? 'Локальная сеть идёт мимо VPN, без переподключения' : 'Локальная сеть снова через TUN');
    return saveSettings({[d.sw]: v});
  }
});
// Слова блока: превью и кнопка «Сохранить» обновляются на каждую букву, поле не перерисовывается
document.addEventListener('input', e => {
  if (e.target.id==='pxUser' || e.target.id==='pxPass') e.target.closest('label').classList.toggle('bad', !credOK(e.target.value));
  // запятая или Enter превращают напечатанное в плашку; поле не перерисовывается, фокус остаётся
  if (e.target.id==='blkWords' && S.blk){ const v = e.target.value;
    if (v.includes(',')){ const parts = v.split(','); e.target.value = parts.pop(); addKw(parts, e.target.value); }
    else { S.blk.draft.pend = v; kwRefresh(false); } }
});
// Поиск по запущенным в «Программах через VPN»: меняется только список, поле не перерисовывается
document.addEventListener('input', e => {
  if (e.target.id==='aFind' && $('aProcs')){ S.aFind = e.target.value; $('aProcs').innerHTML = appsChips(S.st.settings); }
});
document.addEventListener('keydown', e => {
  if (e.target.id==='blkWords' && S.blk){
    if (e.key==='Enter' && e.target.value.trim()){ e.preventDefault(); const v = e.target.value; e.target.value = ''; addKw([v]); }
    else if (e.key==='Backspace' && !e.target.value && S.blk.draft.keywords.length){ S.blk.draft.keywords.pop(); kwRefresh(); }
  }
  // Enter в поиске: если найдена одна программа — сразу добавить её
  if (e.key==='Enter' && e.target.id==='aFind'){ const b = $('aProcs').querySelectorAll('[data-aadd]'); if (b.length===1) b[0].click(); }
});
// Слова блока: добавить плашки (без повторов) и обновить плашки, превью и «Сохранить» без перерисовки поля
function addKw(words, pend=''){
  const b = S.blk.draft, have = b.keywords.map(w=>w.toLowerCase());
  for (const w of words.map(x=>(x||'').trim()).filter(Boolean)) if (!have.includes(w.toLowerCase())){ b.keywords.push(w); have.push(w.toLowerCase()); }
  b.pend = pend; kwRefresh();
}
function kwRefresh(chips=true){
  const b = S.blk.draft;
  if (chips && $('blkChips')){ $('blkChips').innerHTML = kwChips(b); $('blkWords').placeholder = b.keywords.length ? 'ещё слово…' : 'Нидерланды'; }
  $('blkPrev').innerHTML = blockPrevHtml(S.st, b); $('blkSave').disabled = !blockValid(b) || !!S.busy;
}
// «Программы через VPN» хранит имена в нижнем регистре, как и раньше при ручном вводе
export function addApps(names){
  const have = S.st.settings.apps, add = names.map(n=>n.toLowerCase()).filter(n=>!have.includes(n));
  if (!add.length) return;
  return saveSettings({apps:[...have, ...add]}, 'Добавлено без переподключения');
}
document.addEventListener('change', e => {
  if (e.target.id==='blkSub'){ S.blk.draft.sub = e.target.value; S.blk.draft.server = ''; render(true); }
  if (e.target.id==='blkWords' && S.blk && e.target.value.trim()){ e.target.value = ''; addKw([S.blk.draft.pend]); }
  if (e.target.id==='subHours') saveSettings({subUpdateHours: +e.target.value});
  if (e.target.id==='pxUser' || e.target.id==='pxPass'){ const k = e.target.id==='pxUser' ? 'proxyUser' : 'proxyPass', v = e.target.value.trim(); if (v !== (S.st.settings[k]||'')) saveSettings({[k]:v}); }
  if (e.target.id==='port'){ const p = +e.target.value; if (p>0 && p<65536 && p!==S.st.settings.proxyPort) saveSettings({proxyPort:p}); else e.target.value = S.st.settings.proxyPort; }
});
document.addEventListener('keydown', e => { if (!$('ov').hidden){ if (e.key==='Escape') closeDlg(); if (e.key==='Enter' && e.target.tagName==='INPUT') dlgSubmit(); return; } if (e.key==='Escape' && S.blk) return actions.blkBack(); if (e.key==='Escape' && S.route){ S.route = null; render(true); return; } if (e.key==='Escape' && (S.src || S.set && S.tab==='settings')) return actions.back(); if (e.key==='Enter' && e.target.id==='appIn') actions.addApp(); if (e.key==='Enter' && e.target.id==='port') e.target.blur(); });

export async function onTab(){
  if (S.tab==='settings'){ loadProcs(); try { S.autostart = !!(await backend.autostart()); } catch {} render(); }
  if (S.tab==='logs') pollLogs();
  if (S.tab==='stats') pollStats();
}
// Статистика не входит в статус: её спрашиваем раз в секунду, только пока экран открыт
export async function pollStats(){
  if (S.statsBusy) return;
  S.statsBusy = true;
  const gen = S.statsGen;
  try { const d = await backend.call('stats'); if (gen===S.statsGen){ d.speed ||= []; d.switches ||= []; d.daily ||= {}; d.periods ||= {}; S.stats = d; } } catch {}
  S.statsBusy = false;
  if (S.tab==='stats') render();
}
export async function pollLogs(){ try { S.logs = await backend.call('logs', {n:800}) || []; S.logsLoaded = true; } catch {} render(); }

// Сразу показать то, что сделает служба после перестановки: активным становится первый блок
// с рабочим сервером, а сервером — самый быстрый в нём. Иначе экран менялся бы в два шага:
// сначала порядок, а через долю секунды, с ответом службы, ещё и активный блок.
function reactivate(st){
  if (st.state!=='on' || st.settings.mode!=='priority') return;
  const first = st.blocks.find(b=>b.working.length); if (!first) return;
  for (const b of st.blocks) if (b.status==='active' && b!==first) b.status = 'ok';
  first.status = 'active';
  if (!first.working.includes(st.current)) st.current = first.working[0];
}
