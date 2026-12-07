// Состояние окна и связь со службой: опрос статуса, действия человека по очереди
import {backend} from './backend.js';
import {render} from './render.js';
import {newer, toast} from './ui.js';

export const S = {tab:window.XRAY_TAB || 'home', set:window.XRAY_SET || null, src:null, menu:false, st:null, noService:false, busy:'', lvl:'all', logs:[], logsLoaded:false, autostart:false, procs:[], uiVersion:'', updating:0, stats:null, statsPeriod:'24', statsAll:{}, qh:null};
// Идущие вызовы службы (кроме опроса статуса) — чтобы при зависании записать в лог, какой ждёт
const inflight = new Map(); let callN = 0;
export async function call(method, params){
  const n = ++callN, start = Date.now();
  if (method!=='status') inflight.set(n, {method, start});
  try { const r = await backend.call(method, params); S.noService = false; return r; }
  catch(e){ const m = String(e?.message ?? e); if (/служба не запущена/.test(m)) { if (!S.updating) { S.noService = true; render(); } } else toast(m); throw e; }
  finally {
    inflight.delete(n);
    const d = Date.now() - start;
    if (d > 5000 && !['connect','refresh','ping','updateGeo','exportLogs','checkUpdate','addSubscription'].includes(method)) winLog(`вызов ${method} шёл ${Math.round(d/1000)} с`);
  }
}
const waiting = () => [...inflight.values()].map(x=>`${x.method} ${Math.round((Date.now()-x.start)/1000)} с`).join(', ') || 'нет';
export async function refresh(){
  try {
    unstick();
    const gen = S.gen;
    const st = await call('status');
    // пока идёт действие человека или ответ устарел — не затирать то, что он уже видит
    if (gen !== S.gen || S.pending) return;
    S.freshAt = Date.now();
    // Go отдаёт пустые списки как null
    st.servers ||= []; st.settings ||= {}; st.settings.apps ||= []; st.settings.subscriptions ||= []; st.settings.excluded ||= [];
    st.settings.subscriptions.forEach(b => b.exclude ||= []);
    st.update ||= {state:'idle'};
    const wasRun = S.st?.speed;
    S.st = st;
    // тест скорости закончился — история замеров для «Качества» уже новая
    if (wasRun && !st.speed) loadQh();
    // служба уже новой версии (человек сам нажал «Обновить») — окно перезапускается из нового файла
    if (newer(st.version, S.uiVersion)) { if (!S.relaunching) { S.relaunching = true; S.updating = 0; backend.restartWindow?.().catch(()=>{}); } }
    // служба ушла на перезапуск: дальше ждём её новую версию
    else if (st.update.state==='installing' && st.update.stage==='restart' && !S.updating) { S.updating = st.update.version; S.updatingAt = Date.now(); }
  } catch {}
  render();
}
// act — действие человека: сначала сразу показываем результат (apply меняет S.st),
// потом отправляем в службу. Действия уходят в службу строго по очереди, в порядке
// нажатий. Статус перечитывается, когда очередь опустела; при ошибке он вернёт как было.
export async function act(apply, fn){
  S.gen = (S.gen||0) + 1; S.pending = (S.pending||0) + 1; S.pendingAt = Date.now();
  try {
    try { apply?.(); } catch (e) { winLog('действие: ' + errText(e)); }
    try { render(true); } catch (e) { winLog('отрисовка: ' + errText(e)); }
    // Действие, которое почему-то не завершилось за 30 с, не держит очередь: следующие идут дальше
    const run = (S.queue || Promise.resolve()).then(async ()=>{ let t;
      try { await Promise.race([fn(), new Promise(r=>{ t = setTimeout(()=>{ winLog('действие не завершилось за 30 с, очередь идёт дальше; ждут вызовы: ' + waiting()); r(); }, 30000); })]); }
      catch {} finally { clearTimeout(t); } });
    S.queue = run;
    await run;
  } finally {
    // счётчик уменьшается всегда, иначе статус от службы больше не показывался бы
    S.pending = Math.max(0, S.pending - 1);
  }
  if (S.pending === 0) await refresh();
}
// Страховка: если действие или ответ службы где-то потерялись, окно не должно навсегда
// остаться со старым состоянием (было: «Подключение…» при работающем VPN). Через минуту
// ожидание снимается, а в лог службы уходит, что именно застряло.
const STUCK = 60000;
function unstick(){
  const now = Date.now();
  if (S.pending && now - (S.pendingAt||now) > STUCK){ winLog(`окно ждало действие ${Math.round((now-S.pendingAt)/1000)} с, ожидание снято (pending=${S.pending}); ждут вызовы: ${waiting()}`); S.pending = 0; S.queue = null; }
  if (S.busy && now - (S.busyAt||now) > 2*STUCK){ winLog(`кнопка «${S.busy}» ждала ответа ${Math.round((now-S.busyAt)/1000)} с, ожидание снято; ждут вызовы: ${waiting()}`); S.busy = ''; }
}
export const errText = e => String(e?.stack || e?.message || e).slice(0, 1500);
// Ошибки окна — в лог службы, чтобы их было видно во вкладке «Логи». Не чаще раза в 5 с.
let lastLog = 0, logCount = 0;
export function winLog(msg){
  // не больше 10 записей за 10 с, чтобы ошибка в цикле не засыпала лог
  const now = Date.now(); if (now - lastLog > 10000){ lastLog = now; logCount = 0; } if (++logCount > 10) return;
  try { backend.call('windowLog', {msg:String(msg).slice(0, 2000)}).catch(()=>{}); } catch {}
}
// Настройки: если прошлое сохранение ещё ждёт очереди, новое не встаёт следом, а заменяет
// его содержимое. Пять быстрых нажатий на TUN — не больше двух перезапусков ядра,
// и в службе остаётся то, что видно на экране.
export function saveSettings(patch, msg){
  const n = {...S.st.settings, ...patch};
  S.nextSettings = n; S.nextMsg = msg;
  if (S.settingsQueued){ S.gen = (S.gen||0) + 1; S.st.settings = n; render(true); return; }
  S.settingsQueued = true;
  return act(()=>{ S.st.settings = n; }, async ()=>{
    S.settingsQueued = false;
    const m = S.nextSettings, msg2 = S.nextMsg, r = await call('saveSettings', m);
    toast(r?.restarted ? 'Сохранено, ядро перезапущено' : (msg2 || 'Сохранено'));
  });
}
// Серверы, которые не используются, — как считает служба (для мгновенного отклика)
export function markOff(st){
  const subs = Object.fromEntries(st.settings.subscriptions.map(b=>[b.id,b]));
  st.servers.forEach(x=>{ const b = subs[x.source], word = x.off?.startsWith('word:') ? x.off : '';
    x.off = b && !b.enabled ? 'sub' : st.settings.excluded.includes(x.id) ? 'manual' : word; });
}
export async function busy(name, fn){ S.gen=(S.gen||0)+1; S.busy=name; S.busyAt=Date.now(); try { render(); await fn(); } catch {} finally { if (S.busy===name) S.busy=''; } await refresh(); }
// История замеров для карточки сервера в «Источниках» (не входит в статус, спрашиваем отдельно)
export async function loadQh(){
  try { const h = await backend.call('qualityHist'); if (h){ h.speeds ||= {}; h.pings ||= {}; S.qh = h; } } catch {}
  if (S.tab==='sources' && S.src?.srv) render();
}
