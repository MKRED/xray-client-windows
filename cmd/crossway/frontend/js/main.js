// Точка входа окна
import {backend, initBackend} from './backend.js';
import {S, errText, loadQh, refresh, winLog} from './state.js';
import {pollLogs, pollStats} from './events.js';
import {render} from './render.js';
import {toast, toastAct} from './ui.js';
import {startSystem, systemClick} from './system.js';

await initBackend();
try { S.mode = await backend.mode() || {}; } catch { S.mode = {}; }
if (S.mode.mode) {
  // Служебный экран (установка, обновление из файла, удаление): без опроса службы
  document.addEventListener('click', e => { const t = e.target.closest('[data-sys],[data-sw]'); if (t) { e.stopPropagation(); systemClick(t); } }, true);
  startSystem();
} else {
  // Ошибки скриптов окна — в лог службы
  window.addEventListener('error', e => winLog('ошибка окна: ' + errText(e.error || e.message)));
  window.addEventListener('unhandledrejection', e => winLog('ошибка окна: ' + errText(e.reason)));
  // Пункт «Обновление скачано» в трее открывает Настройки → «О программе и обновления»
  window.openAbout = () => { S.tab = 'settings'; S.set = 'about'; render(true); };
  backend.version().then(v => { S.uiVersion = v || ''; }).catch(()=>{});
  setInterval(()=>{
    if (S.updating && Date.now() - S.updatingAt > 90000) { S.updating = 0; toast('Служба не вернулась после обновления, посмотрите лог'); }
    if (!document.hidden && (!S.busy || Date.now() - S.busyAt > 120000)) { refresh(); if (S.tab==='logs') pollLogs(); } }, 1500);
  setInterval(()=>{ if (!document.hidden && S.tab==='stats') pollStats(); }, 1000);
  // Пока идёт тест скорости — статус чаще, чтобы прогресс и скорость шли плавно
  setInterval(()=>{ if (!document.hidden && S.st?.speed && !S.busy && !S.pending) refresh(); }, 500);
  // Карточка сервера в «Источниках»: история замеров для графиков
  setInterval(()=>{ if (!document.hidden && S.tab==='sources' && S.src?.srv) loadQh(); }, 5000);
  refresh();
  // Сразу после установки или переезда с версии до 0.7: что можно удалить
  if (S.mode.oldDir) toastAct(`CrossWay теперь в Program Files. Старую папку ${S.mode.oldDir} можно удалить.`, 'Показать', () => backend.showFile(S.mode.oldDir));
  else if (S.mode.fromCopy) toastAct('Готово. Скачанный файл больше не нужен.', 'Показать', () => backend.showFile(S.mode.fromCopy));
}
