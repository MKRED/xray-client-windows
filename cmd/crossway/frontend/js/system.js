// Служебный экран: установка, обновление из скачанного файла, ход обновления и удаление.
// Это не вкладка: в меню его нет, окно показывает его само, когда нужно, на весь размер
// и без бокового меню. Свои кнопки (data-sys) обрабатываются здесь же.
import {backend} from './backend.js';
import {S} from './state.js';
import {$, esc, ic, sw} from './ui.js';

const STEPS = {
  install: ['Копирую программу в Program Files', 'Регистрирую и запускаю службу', 'Добавляю в «Приложения»', 'Ярлык в «Пуск»'],
  update:  ['Заменяю файл программы', 'Перезапускаю службу и проверяю новую версию', 'Обновляю запись в «Приложениях»', 'Ярлык в «Пуск»'],
  remove:  ['Останавливаю и удаляю службу', 'Убираю ярлыки и автозапуск', 'Убираю из «Приложений»', 'Удаляю файлы программы'],
};
// Самообновление обычного окна: этапы как у службы (cards.js STAGES)
const SELF = ['Скачано и проверено', 'Заменяю файл программы', 'Перезапускаю службу', 'Проверяю, что новая версия работает'];

// Иконка CrossWay «Два пути» (res/appicon.svg)
const LOGO = `<svg class="lg" viewBox="0 0 256 256" aria-hidden="true"><defs><linearGradient id="lgg" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#4be496"/><stop offset="1" stop-color="#22b768"/></linearGradient></defs>
  <rect x="8" y="8" width="240" height="240" rx="56" fill="url(#lgg)"/><path d="M66 66C120 66 136 190 190 190" fill="none" stroke="#0F1115" stroke-width="24" stroke-linecap="round"/>
  <path d="M66 190C120 190 136 66 190 66" fill="none" stroke="#0F1115" stroke-width="24" stroke-linecap="round" opacity=".55"/><circle cx="66" cy="66" r="16" fill="#0F1115"/><circle cx="190" cy="190" r="16" fill="#0F1115"/></svg>`;

export const sys = {desktop:false, purge:false, job:null, p:null, notes:null};

// Показывать ли служебный экран вместо обычного окна
export const systemActive = () => !!S.mode?.mode || selfUpdating();
const selfUpdating = () => !!S.updating || S.st?.update?.state==='installing';

const steps = (names, step, done, err) => `<ul class="chk">${names.map((t,i)=>{
  const n = i+1, st = done && !err ? 'd' : n < step ? 'd' : n === step ? (err ? 'e' : 'p') : 'w';
  return `<li class="${st}"><span>${{d:'✓',p:'●',w:'○',e:'✕'}[st]}</span>${esc(t)}</li>`; }).join('')}</ul>`;

function progressCard(names, p, title){
  const step = p?.step || 1, pct = p?.done && !p.error ? 100 : Math.round((step - 0.5) / names.length * 100);
  return `<div class="card col"><div class="row"><div class="n2 grow">${title}</div><div class="mt">${Math.min(step, names.length)} из ${names.length}</div></div>
    <div class="bar${p?.error?' err':''}"><i style="width:${pct}%"></i></div>${steps(names, step, p?.done, p?.error)}</div>`;
}
const frame = (title, sub, body, foot='') => `<div class="sys"><div class="sysin">
  ${LOGO}<h1>${title}</h1>${sub ? `<div class="sub">${sub}</div>` : ''}
  ${body}<div class="ft">${foot}</div></div></div>`;

export function systemScreen(){
  const m = S.mode || {};
  if (!m.mode) return selfUpdate();
  if (m.mode==='install') return install(m);
  if (m.mode==='update') return updateFile(m);
  return uninstall(m);
}

function install(m){
  const j = sys.job;
  if (j && !sys.p?.error) return frame(sys.p?.done ? 'Установлено' : 'Устанавливаю', 'Версия ' + esc(m.version),
    progressCard(STEPS.install, sys.p, sys.p?.done ? 'Готово' : 'Выполняю'),
    sys.p?.done ? '<button class="btn" data-sys="open">Открыть CrossWay</button>' : '');
  return frame('Установка CrossWay', 'Версия ' + esc(m.version), `
    <div class="mt c">Скопирую программу в Program Files, запущу службу VPN, добавлю ярлык в «Пуск» и строку в «Приложения». Windows попросит права администратора.</div>
    <div class="path">${esc(m.installDir)}</div>
    ${m.legacyDir ? `<div class="card warn mt">Найдена прежняя версия в ${esc(m.legacyDir)}. Её служба заменится этой, настройки и подписки перенесутся сами. Перед установкой закройте её окно: значок в трее → «Выход».</div>` : ''}
    <div class="card list"><div class="it"><div class="grow n2">Ярлык на рабочем столе</div>${sw('desktop', sys.desktop, 'Ярлык на рабочем столе')}</div></div>
    ${sys.p?.error ? `<div class="card err mt">${esc(sys.p.error)}</div>` : ''}`,
    `<button class="btn o" data-sys="close">Закрыть</button><button class="btn" data-sys="setup">${sys.p?.error ? 'Попробовать снова' : 'Установить'}</button>`);
}

function notes(){
  if (sys.notes === null) return '<div class="mt c">Загружаю, что нового…</div>';
  if (!sys.notes.length) return '';
  return `<details class="card" open><summary>Что нового в ${esc(S.mode.version)}</summary><ul>${sys.notes.map(n=>`<li>${esc(n)}</li>`).join('')}</ul></details>`;
}

function updateFile(m){
  const j = sys.job;
  if (j && !sys.p?.error) return frame(sys.p?.done ? 'Обновлено' : 'Обновляю до ' + esc(m.version), 'VPN переподключится через несколько секунд',
    progressCard(STEPS.update, sys.p, sys.p?.done ? 'Готово' : 'Выполняю'),
    sys.p?.done ? '<button class="btn" data-sys="open">Открыть CrossWay</button>' : '');
  return frame('Обновление', 'Этот файл новее установленной программы', `
    <div class="vv"><span class="o">${esc(m.installed || '—')}</span>${ic('arrow')}<span class="n">${esc(m.version)}</span></div>
    ${notes()}
    <div class="mt c">VPN переподключится на несколько секунд. Настройки и подписки останутся. Windows попросит права администратора.</div>
    ${sys.p?.error ? `<div class="card err mt">${esc(sys.p.error)}</div>` : ''}`,
    `<button class="btn o" data-sys="skip">Не обновлять</button><button class="btn" data-sys="setup">${sys.p?.error ? 'Попробовать снова' : 'Обновить'}</button>`);
}

function uninstall(m){
  if (sys.job && !sys.p?.error){
    const names = [...STEPS.remove]; if (sys.purge) names[3] = 'Удаляю программу, настройки и логи';
    return frame(sys.p?.done ? 'CrossWay удалён' : 'Удаляю CrossWay', sys.p?.done ? 'Папка программы исчезнет, когда закроете это окно' : '',
      progressCard(names, sys.p, sys.p?.done ? 'Готово' : 'Выполняю'),
      sys.p?.done ? '<button class="btn" data-sys="close">Закрыть</button>' : '');
  }
  return frame('Удалить CrossWay?', 'Версия ' + esc(m.version), `
    <div class="mt c">Служба остановится, и VPN отключится. Удалятся программа из Program Files, ярлыки и строка в «Приложениях».</div>
    <div class="card list"><div class="it"><div class="grow"><div class="n2">Удалить также настройки, подписки и логи</div><div class="mt">${esc(m.dataDir)}</div></div>${sw('purge', sys.purge, 'Удалить также настройки')}</div></div>
    ${sys.p?.error ? `<div class="card err mt">${esc(sys.p.error)}</div>` : ''}`,
    `<button class="btn o" data-sys="close">Отменить</button><button class="btn d" data-sys="remove">${sys.p?.error ? 'Попробовать снова' : 'Удалить'}</button>`);
}

// Ход самообновления в обычном окне: служба меняет файл и перезапускается, окно потом
// открывается заново из новой версии
function selfUpdate(){
  const u = S.st?.update || {}, v = S.updating || u.version;
  const step = S.updating || u.stage==='restart' ? 3 : 2;
  return frame('Обновляю до ' + esc(v), 'VPN переподключится через несколько секунд, окно откроется заново само',
    `<div class="card col"><div class="row"><div class="n2 grow">Выполняю</div><div class="mt">${step} из 4</div></div>
     <div class="bar ind"><i></i></div>${steps(SELF, step, false, '')}</div>`);
}

// Опрос хода работы процесса с правами администратора
async function poll(){
  try { sys.p = await backend.progress(); } catch {}
  draw();
  if (sys.p?.done){
    clearInterval(sys.job); if (sys.p.error) sys.job = null;
    else if (S.mode.mode==='uninstall') sys.job = 'done';
    else sys.job = 'done';
  }
}

export function draw(){
  const ae = document.activeElement?.dataset?.sys || document.activeElement?.dataset?.sw;
  $('main').className = 'tab-sys';
  $('main').innerHTML = systemScreen();
  if (ae) document.querySelector(`[data-sys="${ae}"],[data-sw="${ae}"]`)?.focus();
}

export async function systemClick(t){
  const k = t.dataset.sys, sk = t.dataset.sw;
  if (sk==='desktop' || sk==='purge'){ sys[sk] = !sys[sk]; draw(); return true; }
  if (!k) return false;
  if (k==='close') { backend.quit(); return true; }
  if (k==='skip') { backend.openInstalled(false); return true; }
  if (k==='open') { backend.openInstalled(true); return true; }
  if (k==='setup' || k==='remove'){
    if (k==='setup' && S.mode.legacyDir && await backend.legacyRunning().catch(()=>false)){
      sys.p = {done:true, error:'Окно прежней версии ещё открыто. Закройте его: значок Xray VPN в трее → «Выход», и нажмите «Установить» снова.'}; draw(); return true; }
    sys.p = {step:1, total:4}; sys.job = 'starting'; draw();
    try { await (k==='setup' ? backend.setup(sys.desktop) : backend.remove(sys.purge)); }
    catch(e){ sys.p = {done:true, error:String(e?.message ?? e)}; sys.job = null; draw(); return true; }
    sys.job = setInterval(poll, 300);
  }
  return true;
}

export async function startSystem(){
  document.querySelector('.app').classList.add('sysmode');
  draw();
  if (S.mode.mode==='update'){ try { sys.notes = await backend.releaseNotes(S.mode.version) || []; } catch { sys.notes = []; } draw(); }
}
