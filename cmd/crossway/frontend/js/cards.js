// Карточки, общие для нескольких экранов: служба не установлена, обновление
import {S} from './state.js';
import {esc, ic} from './ui.js';

export function serviceCard(){
  return `<div class="card warn col"><div class="row">${ic('alert')}<div class="grow"><div class="n2">Служба не отвечает</div>
   <div class="mt">VPN работает в фоновой службе Windows: она держит TUN, даже когда окно закрыто. Если она не появится сама, восстановите её — Windows попросит права администратора.</div></div></div>
   <button class="btn" data-act="install" style="align-self:flex-start" ${S.busy?'disabled':''}>${S.busy==='install'?'Восстанавливаю…':'Восстановить службу'}</button></div>`;
}
export const STAGES = {download:'Скачиваю', verify:'Проверяю контрольную сумму', install:'Заменяю файлы', restart:'Перезапускаю службу'};
export function progressCard(v, stage, pct){
  const det = stage==='download', dl = stage==='download' || stage==='verify';
  const hint = dl ? 'Скачивается в фоне, VPN работает как обычно. Установка начнётся только по вашей кнопке.'
    : 'VPN переподключится через несколько секунд, окно откроется заново само.';
  return `<div class="card"><div class="row"><div class="n2 grow">${dl?'Скачиваю обновление':'Устанавливаю'} v${esc(v)}</div><div class="mt" style="font-variant-numeric:tabular-nums">${STAGES[stage]||'Готовлю'}${det?' '+pct+'%':'…'}</div></div>
    <div class="bar${det?'':' ind'}" role="progressbar" aria-valuemin="0" aria-valuemax="100" ${det?`aria-valuenow="${pct}"`:''}><i style="width:${det?pct:100}%"></i></div>
    ${dl ? `<div class="row" style="margin-top:8px;align-items:flex-end"><div class="mt grow">${hint}</div><button class="btn o" data-act="cancelUpdate">Отменить</button></div>`
      : `<div class="mt" style="margin-top:8px">${hint}</div>`}</div>`;
}
export function updateCard(st){
  const u = st?.update;
  if (S.updating) return progressCard(S.updating, 'restart', 100);
  if (u?.state==='installing' || u?.state==='downloading') return progressCard(u.version, u.stage, u.progress||0);
  if (u?.state!=='ready' || u.dismissed) return '';
  return `<div class="card col"><div class="grow"><div class="n2">Обновление v${esc(u.version)} скачано</div>
    <div class="mt">При установке VPN переподключится на несколько секунд и окно откроется заново. Можно установить сейчас или позже.</div></div>
    ${u.error ? `<div class="mt r">${esc(u.error)}</div>` : ''}
    <div class="row" style="justify-content:flex-end;gap:8px">
     <button class="btn o" data-act="dismissUpdate" ${S.busy?'disabled':''}>Отменить</button>
     <button class="btn" data-act="applyUpdate" ${S.busy?'disabled':''}>Обновить</button></div>
</div>`;
}
