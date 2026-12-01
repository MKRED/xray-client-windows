// Точка входа окна
import {backend, initBackend} from './backend.js';
import {S, loadQh, refresh} from './state.js';
import {pollLogs, pollStats} from './events.js';
import {toast} from './ui.js';

await initBackend();
backend.version().then(v => { S.uiVersion = v || ''; }).catch(()=>{});
setInterval(()=>{
  if (S.updating && Date.now() - S.updatingAt > 90000) { S.updating = 0; toast('Служба не вернулась после обновления, посмотрите лог'); }
  if (!document.hidden && !S.busy) { refresh(); if (S.tab==='logs') pollLogs(); } }, 1500);
setInterval(()=>{ if (!document.hidden && S.tab==='stats') pollStats(); }, 1000);
// Пока идёт тест скорости — статус чаще, чтобы прогресс и скорость шли плавно
setInterval(()=>{ if (!document.hidden && S.st?.speed && !S.busy && !S.pending) refresh(); }, 500);
// Карточка сервера в «Источниках»: история замеров для графиков
setInterval(()=>{ if (!document.hidden && S.tab==='sources' && S.src?.srv) loadQh(); }, 5000);
refresh();
