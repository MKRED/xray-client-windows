// Точка входа окна
import {backend, initBackend} from './backend.js';
import {S, errText, loadQh, refresh, winLog} from './state.js';
import {onTab, pollLogs, pollStats} from './events.js';
import {render} from './render.js';
import {toast} from './ui.js';

await initBackend();
// Ошибки скриптов окна — в лог службы
window.addEventListener('error', e => winLog('ошибка окна: ' + errText(e.error || e.message)));
window.addEventListener('unhandledrejection', e => winLog('ошибка окна: ' + errText(e.reason)));
// Пункт «Обновление скачано» в трее открывает Настройки → «О программе и обновления»
window.openAbout = () => { S.tab = 'settings'; S.set = 'about'; render(true); };
backend.version().then(v => { S.uiVersion = v || ''; }).catch(()=>{});
setInterval(()=>{
  // установщик не закрыл окно за 3 минуты — значит, обновление не прошло
  if (S.updating && Date.now() - S.updatingAt > 180000) { S.updating = 0; toast('Обновление не установилось, подробности в логе'); }
  if (!document.hidden && (!S.busy || Date.now() - S.busyAt > 120000)) { refresh(); if (S.tab==='logs') pollLogs(); } }, 1500);
setInterval(()=>{ if (!document.hidden && S.tab==='stats') pollStats(); }, 1000);
// Пока идёт тест скорости — статус чаще, чтобы прогресс и скорость шли плавно
setInterval(()=>{ if (!document.hidden && S.st?.speed && !S.busy && !S.pending) refresh(); }, 500);
// Карточка сервера в «Источниках»: история замеров для графиков
setInterval(()=>{ if (!document.hidden && S.tab==='sources' && S.src?.srv) loadQh(); }, 5000);
refresh();
if (S.tab!=='home') onTab(); // окно открыто сразу на другом экране (превью, «О программе» из трея)
