// Действия по кнопкам data-act
import {backend} from './backend.js';
import {clip, copy, dialog} from './dialog.js';
import {render} from './render.js';
import {S, act, busy, call, refresh, saveSettings} from './state.js';
import {$, plural, toast} from './ui.js';
import {deleteRouteBlock, saveRouteBlock} from './screens/routes.js';
import {kwOf} from './screens/blocks.js';
import {appsChips} from './screens/settings.js';

export const curSub = () => S.st.settings.subscriptions.find(x=>x.id===S.src.sub);
export const curSrv = () => S.st.servers.find(x=>x.id===S.src.srv);
export const actions = {
  async power(){
    const on = S.st.state==='on';
    S.st = on ? {...S.st, state:'off', uptimeSec:0} : {...S.st, state:'connecting', error:''};
    await busy('power', ()=> call(on?'disconnect':'connect'));
  },
  async ping(){
    // значки проверки у серверов сразу, служба убирает их по мере ответов
    // на странице подписки — только её серверы, на странице сервера — только он
    const p = S.src?.srv ? {id:S.src.srv} : S.src?.sub ? {sub:S.src.sub} : {};
    S.st.servers.forEach(s => { if (!s.off && (p.id ? s.id===p.id : p.sub ? s.source===p.sub : true)) s.checking = true; });
    // без busy: остальные кнопки (например «Обновить») не мигают серым, пока служба отвечает
    render(); try { await call('ping', p); } catch {} await refresh();
  },
  async refreshAll(){ await busy('refreshAll', async ()=>{ const d = await call('refresh'); toast(S.st?.state==='on' ? `Подписки обновлены: +${d.Added} −${d.Removed}, без переподключения` : 'Подписки обновлены'); }); },
  async refreshOne(){ await busy('refreshOne', async ()=>{ const d = await call('refresh', {id:S.src.sub}); toast(S.st?.state==='on' ? `Обновлена: +${d.Added} −${d.Removed}, без переподключения` : 'Подписка обновлена'); }); },
  menu(){ S.menu = !S.menu; render(); },
  back(){ if (S.tab==='settings'){ S.set = null; render(true); return; } S.src = S.src?.srv && S.src.from ? {sub:S.src.from} : null; render(); },
  addSub(){ S.menu=false; render(); dialog({title:'Новая подписка', ok:'Добавить', fields:[{ph:'Ссылка https://…', area:true, cls:'url'},{ph:'Название (необязательно)'}]}, async ([url,name]) => { toast('Загружаю подписку…');
    const r = await call('addSubscription', {url:url.replace(/\s+/g,''), name}); toast(r?.error ? 'Добавлена, но не загрузилась: '+r.error : 'Подписка добавлена'); }); },
  addLink(){ S.menu=false; render(); dialog({title:'Добавить сервер', ok:'Добавить', fields:[{ph:'vless://, vmess://, trojan://, ss://, hy2://, hysteria2://', area:true, hint:'Можно несколько ссылок, каждую с новой строки'}]}, async ([text]) => {
    const r = await call('addLinks', {text}); toast(r.added ? 'Добавлено: '+plural(r.added,'сервер','сервера','серверов',1) : 'Эти серверы уже есть'); }); },
  async paste(){ S.menu=false; render(); const t = (await clip()).trim();
    if (!t) return toast('В буфере обмена пусто');
    try {
      if (/^https?:\/\//i.test(t) && !t.includes('\n')) { const r = await call('addSubscription', {url:t}); toast(r?.error ? 'Добавлена, но не загрузилась: '+r.error : 'Подписка добавлена'); }
      else { const r = await call('addLinks', {text:t}); toast(r.added ? 'Добавлено: '+plural(r.added,'сервер','сервера','серверов',1) : 'Эти серверы уже есть'); }
    } catch {}
    refresh(); },
  // Ссылка и название. Новая ссылка видна сразу, серверы по ней качаются тут же; id тот же,
  // поэтому блоки, маршруты и слова остаются при подписке. Не скачалось — старые серверы остаются
  editSub(){ const b = curSub();
    dialog({title:'Изменить подписку', fields:[{ph:'Ссылка https://…', v:b.url, area:true, cls:'url'},{ph:'Название', v:b.name}]}, async ([u,n]) => {
      const url = u.replace(/\s+/g,''), name = n.trim(), changed = url!==b.url;
      b.url = url; if (name) b.name = name;
      if (!changed){ render(true); return call('updateSubscription', {id:b.id, name}); }
      b.error = ''; S.busy = 'refreshOne'; render(true); toast('Загружаю серверы по новой ссылке…');
      try { const r = await call('updateSubscription', {id:b.id, url, name});
        toast(r?.error ? 'Ссылка сохранена, но не загрузилась: '+r.error+'. Пока остаются старые серверы' : 'Ссылка изменена, серверы обновлены'); }
      catch {} finally { if (S.busy==='refreshOne') S.busy = ''; }
      await refresh(); });
    // кнопка сразу говорит, что будет: новая ссылка — сохранить и скачать серверы
    const f = $('df0'), nameField = $('df1'), ok = $('ov').querySelector('[data-dlg="1"]');
    const hint = document.createElement('div');
    hint.className = 'mt';
    hint.id = 'subUrlHint';
    hint.setAttribute('aria-live', 'polite');
    f.setAttribute('aria-describedby', hint.id);
    f.after(hint);
    function validate(){
      const url = f.value.replace(/\s+/g,''), name = nameField.value.trim();
      const changed = url!==b.url, valid = /^https?:\/\//i.test(url) && URL.canParse(url);
      ok.textContent = changed ? 'Сохранить и обновить' : 'Сохранить';
      ok.disabled = !valid || !name || (!changed && name===b.name);
      f.setAttribute('aria-invalid', String(!valid));
      hint.classList.toggle('r', !valid);
      hint.textContent = !valid ? 'Укажите корректную ссылку с https:// или http://'
        : changed ? 'После сохранения серверы скачаются по новой ссылке'
        : 'Блоки и исключения по словам сохранятся';
    }
    f.oninput = nameField.oninput = validate;
    validate();
    f.setSelectionRange(f.value.length, f.value.length); },
  copySub(){ copy(curSub().url, 'Ссылка на подписку скопирована'); },
  addWord(){ const b = curSub(); dialog({title:'Исключать серверы, если в названии есть', ok:'Добавить', fields:[{ph:'Введите слово', hint:'Например: Россия или осталось. Регистр не важен.'}]}, ([w]) => { if (!w.trim()) return; const ex = [...b.exclude, w.trim()]; b.exclude = ex; render(true); return call('updateSubscription', {id:b.id, exclude:ex}); }); },
  delSub(){ const b = curSub(); dialog({title:`Удалить подписку «${b.name}»?`, text:'Её серверы пропадут из списка. Это нельзя отменить.', ok:'Удалить', danger:true}, async () => { S.src = null; S.st.settings.subscriptions = S.st.settings.subscriptions.filter(x=>x.id!==b.id); S.st.servers = S.st.servers.filter(x=>x.source!==b.id); render(true); await call('removeSubscription', {id:b.id}); toast('Подписка удалена'); }); },
  useSrv(){ const auto = S.st.settings.mode!=='manual', id = S.src.srv; return act(()=>{ S.st.current = id; S.st.settings.mode = 'manual'; }, async ()=>{ await call('use', {id}); toast((S.st.state==='on'?'Новые соединения идут через этот сервер':'Сервер выбран') + (auto?'. Режим: вручную':'')); }); },
  renameSrv(){ const p = curSrv(); dialog({title:'Название сервера', fields:[{ph:'Название', v:p.name}]}, ([n]) => { if (!n.trim()) return; p.name = n.trim(); render(true); return call('updateServer', {id:p.id, name:n}); }); },
  async copySrv(){ try { copy(await call('serverLink', {id:S.src.srv}), 'Ссылка на сервер скопирована'); } catch {} },
  delSrv(){ const p = curSrv(); dialog({title:`Удалить сервер «${p.name}»?`, text:'Его можно будет добавить снова по ссылке.', ok:'Удалить', danger:true}, async () => { S.src = null; S.st.servers = S.st.servers.filter(x=>x.id!==p.id); render(true); await call('removeServer', {id:p.id}); toast('Сервер удалён'); }); },
  async install(){ await busy('install', async ()=>{ try { await backend.installService(); toast('Служба восстановлена'); } catch(e){ toast(String(e?.message??e)); } }); },
  allProcs(){ S.allProcs = !S.allProcs; if ($('aProcs')) $('aProcs').innerHTML = appsChips(S.st.settings); },
  async addApp(){ const v = $('appIn').value.trim().toLowerCase(); if(!v) return; const name = v.endsWith('.exe')?v:v+'.exe'; $('appIn').value=''; if (S.st.settings.apps.includes(name)) return; await saveSettings({apps:[...S.st.settings.apps, name]}, 'Добавлено без переподключения'); },
  async copyLogs(){ try { await navigator.clipboard.writeText(S.logs.join('\n')); toast('Лог скопирован'); } catch { toast('Не удалось скопировать'); } },
  pwShow(){ S.pwShow = !S.pwShow; render(true); $('pxPass')?.focus(); },
  copyProxy(){ const s = S.st.settings; copy(`127.0.0.1:${s.proxyPort}`, 'Адрес прокси скопирован'); },
  async updateGeo(){
    S.st.geo = {...S.st.geo, busy:true, error:''}; render();
    try { await call('updateGeo'); toast('Базы обновлены'); }
    catch(e){ toast('Базы не обновились: ' + String(e?.message ?? e)); }
    await refresh();
  },
  async checkUpdate(){ await busy('checkUpdate', async ()=>{ const u = await call('checkUpdate'); toast(u?.state==='ready' ? 'Версия ' + u.version + ' скачана' : u?.state==='downloading' ? 'Найдена версия ' + u.version + ', скачиваю' : 'Установлена последняя версия'); }); },
  async applyUpdate(){
    S.busy = 'applyUpdate'; render();
    try {
      const u = await call('applyUpdate');
      if (u) S.st.update = u;
      if (u?.state==='downloading') toast('Вышла версия ' + u.version + ', скачиваю её');
      if (u?.state==='idle') toast('Обновление больше недоступно');
    }
    catch {}
    S.busy = ''; render();
  },
  async cancelUpdate(){
    // экран меняется сразу, служба останавливает скачивание следом
    S.st.update = {...S.st.update, state:'cancelled', stage:'', progress:0}; render();
    try { await call('cancelUpdate'); toast('Скачивание отменено'); } catch {}
  },
  async dismissUpdate(){
    try { await call('dismissUpdate'); S.st.update = {...S.st.update, dismissed:true}; toast('Установить можно позже: Настройки → «О программе и обновления»'); } catch {}
    render();
  },
  async openGitHub(){ try { await backend.openGitHub(); } catch { toast('Не удалось открыть GitHub в браузере'); } },
  async openLogs(){ try { await backend.openLogs(); } catch(e){ toast(String(e?.message??e)); } },
  async saveLogs(){ S.busy='saveLogs'; render(); try { const p = await backend.saveLogs(); toast('Сохранено в «Загрузки»: ' + String(p).split(/[\\/]/).pop()); } catch(e){ toast(String(e?.message??e)); } S.busy=''; render(); },
  clearStats(){ dialog({title:'Очистить статистику?', text:'Сотрутся трафик, время на серверах, история пинга и переключений. Блок «Самые стабильные» начнёт считать заново.', ok:'Очистить', danger:true}, async () => {
    // сразу пустой экран; ответ опроса, ушедший до очистки, не вернёт старые цифры
    S.statsGen = (S.statsGen||0) + 1;
    const d = S.stats; if (d) S.stats = {...d, speed:[], session:[0,0], daily:{}, switches:[], ping:d.ping && {...d.ping, points:[]}, periods:Object.fromEntries(Object.keys(d.periods).map(k=>[k,{top:[], totalSec:0, servers:[]}]))};
    render(true); await call('clearStats'); toast('Статистика очищена'); }); },
  // Тест скорости: панель прогресса появляется сразу, служба догоняет
  speedAll(){ const st = S.st, ids = st.servers.filter(x=>!x.off && !x.noSpeed).map(x=>x.id); if (!ids.length) return toast('Нет серверов, у которых можно проверить скорость');
    return act(()=>{ st.speed = runOf(st, ids, 'Проверка всех серверов'); }, async ()=>{ await call('speedTest', {title:'Проверка всех серверов', all:true}); }); },
  speedOne(id){ const st = S.st, p = st.servers.find(x=>x.id===id); if (!p) return;
    return act(()=>{ st.speed = runOf(st, [id], 'Проверяю скорость'); }, async ()=>{ await call('speedTest', {ids:[id], title:'Проверяю скорость'}); }); },
  // Скорость серверов подписки, с подтверждением: это трафик (как в Android)
  speedSub(){ const st = S.st, b = curSub(), ids = st.servers.filter(x=>x.source===b.id && !x.off).map(x=>x.id), mb = st.settings.speedTestMb, n = ids.length;
    dialog({title:`Проверить скорость: ${plural(n,'сервер','сервера','серверов',1)}?`, text:`≈ ${n*mb} МБ трафика, примерно ${Math.max(1, Math.round(n*12/60))}–${Math.max(2, Math.round(n*20/60))} мин. Серверы проверяются по одному, VPN и открытые соединения не прерываются.`, ok:'Проверить'},
      () => { st.speed = runOf(st, ids, b.name); render(true); return call('speedTest', {ids, title:b.name}); }); },
  stopSpeed(){ return act(()=>{ S.st.speed = null; }, async ()=>{ await call('stopSpeed'); toast('Проверка остановлена, сделанные замеры сохранены'); }); },
  qReset(){ return saveSettings({qSpeedMax:50, qPingFull:50, qPingZero:500}, 'Шкала качества по умолчанию'); },
  addBlock(){ S.blk = {pick:true}; render(); $('main').scrollTop = 0; },
  blkBack(){ S.blk = null; render(); },
  async saveBlk(){ const b = {...S.blk.draft, keywords:kwOf(S.blk.draft)};
    if (S.blk.route){ const {route, isNew} = S.blk; S.blk = null; return saveRouteBlock(route, b, isNew); }
    S.busy='saveBlk'; render();
    try { await call('saveBlock', b); toast(S.blk.isNew?'Блок добавлен':'Блок сохранён'); S.blk = null; } catch {}
    S.busy=''; await refresh(); },
  delBlk(){ const b = S.blk.draft, route = S.blk.route; dialog({title:'Удалить блок?', text:'Серверы останутся, исчезнет только правило выбора.', ok:'Удалить', danger:true}, async () => { S.blk = null; if (route) return deleteRouteBlock(route, b.id); S.st.settings.blocks = S.st.settings.blocks.filter(x=>x.id!==b.id); S.st.blocks = (S.st.blocks||[]).filter(x=>x.id!==b.id); render(true); await call('deleteBlock', {id:b.id}); toast('Блок удалён'); }); },
};
const runOf = (st, ids, title) => ({title, ids, index:0, current:ids[0], bytes:0, live:0, done:0, planned:ids.length*st.settings.speedTestMb*1e6});
