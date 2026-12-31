// Общие мелочи: иконки, экранирование, форматирование, всплывашка


export const P = {
  eye:['M10 12a2 2 0 1 0 4 0a2 2 0 0 0 -4 0','M21 12c-2.4 4 -5.4 6 -9 6c-3.6 0 -6.6 -2 -9 -6c2.4 -4 5.4 -6 9 -6c3.6 0 6.6 2 9 6'],
  eyeOff:['M10 12a2 2 0 1 0 4 0a2 2 0 0 0 -4 0','M21 12c-2.4 4 -5.4 6 -9 6c-3.6 0 -6.6 -2 -9 -6c2.4 -4 5.4 -6 9 -6c3.6 0 6.6 2 9 6','M3 3l18 18'],
  power:['M12 3v9','M6.3 7.3a8 8 0 1 0 11.4 0'],
  servers:['M5 4h14a2 2 0 0 1 2 2v2a2 2 0 0 1 -2 2h-14a2 2 0 0 1 -2 -2v-2a2 2 0 0 1 2 -2z','M5 14h14a2 2 0 0 1 2 2v2a2 2 0 0 1 -2 2h-14a2 2 0 0 1 -2 -2v-2a2 2 0 0 1 2 -2z'],
  link:['M10 13a5 5 0 0 0 7.5 0.5l3 -3a5 5 0 0 0 -7 -7l-1.7 1.7','M14 11a5 5 0 0 0 -7.5 -0.5l-3 3a5 5 0 0 0 7 7l1.7 -1.7'],
  lines:['M4 6h16','M4 12h16','M4 18h10'],
  settings:['M4 6h10','M18 6h2','M4 18h4','M12 18h8','M4 12h2','M10 12h10','M14 6a2 2 0 1 0 4 0a2 2 0 1 0 -4 0','M8 18a2 2 0 1 0 4 0a2 2 0 1 0 -4 0','M6 12a2 2 0 1 0 4 0a2 2 0 1 0 -4 0'],
  refresh:['M21 12a9 9 0 1 1 -2.6 -6.4','M21 3v6h-6'],
  chevron:['M9 6l6 6l-6 6'],
  arrow:['M5 12h14','M13 6l6 6l-6 6'],
  x:['M6 6l12 12','M18 6l-12 12'],
  plus:['M12 5v14','M5 12h14'],
  back:['M15 6l-6 6l6 6'],
  pencil:['M4 20h4l10.5 -10.5a2.8 2.8 0 0 0 -4 -4l-10.5 10.5v4','M13.5 6.5l4 4'],
  copy:['M8 8m0 2a2 2 0 0 1 2 -2h8a2 2 0 0 1 2 2v8a2 2 0 0 1 -2 2h-8a2 2 0 0 1 -2 -2z','M16 8v-2a2 2 0 0 0 -2 -2h-8a2 2 0 0 0 -2 2v8a2 2 0 0 0 2 2h2'],
  up:['M6 15l6 -6l6 6'],
  down:['M6 9l6 6l6 -6'],
  check:['M5 12l5 5l9 -10'],
  chart:['M4 20v-8','M10 20v-14','M16 20v-5','M22 20v-11','M2 20h20'],
  gauge:['M12 13m-2 0a2 2 0 1 0 4 0a2 2 0 1 0 -4 0','M13.4 11.6l3.1 -3.1','M5.6 19a9 9 0 1 1 12.8 0'],
  bolt:['M13 3l-8 11h7l-1 7l8 -11h-7z'],
  info:['M12 12m-9 0a9 9 0 1 0 18 0a9 9 0 1 0 -18 0','M12 8h.01','M11 12h1v4h1'],
  home:['M5 12l-2 0l9 -9l9 9l-2 0','M5 12v7a2 2 0 0 0 2 2h10a2 2 0 0 0 2 -2v-7','M9 21v-6a2 2 0 0 1 2 -2h2a2 2 0 0 1 2 2v6'],
  shield:['M12 3a12 12 0 0 0 8.5 3a12 12 0 0 1 -8.5 15a12 12 0 0 1 -8.5 -15a12 12 0 0 0 8.5 -3'],
  apps:['M4 4h6v6h-6z','M14 4h6v6h-6z','M4 14h6v6h-6z','M14 14h6v6h-6z'],
  plug:['M9.8 6l8.2 8.2l-2 2.1a5.8 5.8 0 1 1 -8.3 -8.3l2.1 -2z','M4 20l3.5 -3.5','M15 4l-3.5 3.5','M20 9l-3.5 3.5'],
  tray:['M4 6a2 2 0 0 1 2 -2h12a2 2 0 0 1 2 2v12a2 2 0 0 1 -2 2h-12a2 2 0 0 1 -2 -2z','M4 13h3l3 3h4l3 -3h3'],
  alert:['M12 9v4','M12 17h.01','M10.3 3.9l-8.1 14a2 2 0 0 0 1.7 3h16.2a2 2 0 0 0 1.7 -3l-8.1 -14a2 2 0 0 0 -3.4 0z'],
};
export const ic = n => `<svg class="ic" viewBox="0 0 24 24">${P[n].map(d=>`<path d="${d}"/>`).join('')}</svg>`;
export const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
export const $ = id => document.getElementById(id);
export const tabs = [['home','Главная','power'],['servers','Режим','servers'],['sources','Источники','link'],['stats','Статистика','chart'],['logs','Логи','lines'],['settings','Настройки','settings']];
export const splitNames = {all:'Все программы', only:'Только выбранные', except:'Кроме выбранных'};
let toastT;
export function toast(msg){ const t=$('toast'); t.textContent=msg; t.classList.remove('act'); t.classList.add('show'); clearTimeout(toastT); toastT=setTimeout(()=>t.classList.remove('show'),3500); }
// Всплывашка с кнопкой (например, «Показать» файл), висит дольше
export function toastAct(msg, label, fn, ms=12000){
  const t=$('toast'); t.textContent=msg;
  const b=document.createElement('button'); b.className='lnk'; b.textContent=label;
  b.onclick=()=>{ t.classList.remove('show'); fn(); };
  t.append(b); t.classList.add('show','act'); clearTimeout(toastT); toastT=setTimeout(()=>t.classList.remove('show'),ms);
}
// 1.2.3 новее 1.2.2; сборки разработчика (0.0.0-…) не сравниваются
export const semver = v => /^\d+\.\d+\.\d+$/.test(v||'') ? v.split('.').map(Number) : null;
export const newer = (a,b) => { const x=semver(a), y=semver(b); if(!x||!y) return false; for(let i=0;i<3;i++) if(x[i]!==y[i]) return x[i]>y[i]; return false; };
export const pc = p => p<0?'r':p===0?'mu':p<150?'g':'y';
export const pt = p => p<0?'недоступен':p===0?'—':p+' мс';
export const uptime = s => [s/3600,s%3600/60,s%60].map(x=>String(Math.floor(x)).padStart(2,'0')).join(':');
export function ago(iso){
  if (!iso || iso.startsWith('0001')) return 'ещё не загружалась';
  const m = Math.round((Date.now()-new Date(iso))/60000);
  return m<1?'только что':m<60?m+' мин назад':Math.round(m/60)+' ч назад';
}
export const modeNames = {fastest:'Быстрый', priority:'Приоритет', manual:'Вручную', routes:'Маршруты'};
export const blockTypes = {
  subKeywords:['Серверы подписки по словам','Из одной подписки — только серверы, в названии которых есть нужные слова'],
  subscription:['Вся подписка','Все включённые серверы подписки'],
  server:['Конкретный сервер','Один выбранный сервер из выбранной подписки'],
  allKeywords:['По словам во всех подписках','Например, все «Нидерланды» от любых провайдеров'],
  mostStable:['Самые стабильные','Топ-N по доступности за 24 ч из статистики проверок'],
  manual:['Мои серверы','Добавленные по ссылке, без подписки'],
};
export const blockStatus = {active:['АКТИВЕН','g'], ok:['ГОТОВ',''], noWorking:['НЕТ РАБОЧИХ','r'], notTested:['НЕ ПРОВЕРЕН',''], empty:['НЕТ СЕРВЕРОВ','y']};
export function size(b){ if(b<1024) return b+' Б'; const u=['КБ','МБ','ГБ','ТБ']; let i=-1; do{b/=1024;i++}while(b>=1024&&i<3); return b.toFixed(b<10?1:0)+' '+u[i]; }
export const proto = s => s.jsonNodes ? `JSON / ${s.protocol.toUpperCase()} / ${s.network.toUpperCase()}` : [({vless:'VLESS',vmess:'VMess',trojan:'Trojan',shadowsocks:'Shadowsocks',hysteria:'Hysteria 2'})[s.protocol]||s.protocol, s.security==='reality'?'Reality':s.security==='tls'?'TLS':'', s.protocol==='hysteria'?'QUIC':s.network].filter(Boolean).join(' · ');
export const sw = (k,v,label) => `<button class="sw" role="switch" data-sw="${k}" aria-checked="${!!v}" aria-label="${esc(label)}"></button>`;
export const tile = (v, l, c='', suf='') => `<div class="tile"><b class="${c}">${esc(v)}<small>${esc(suf)}</small></b><span>${esc(l)}</span></div>`;
export const plural = (n, one, few, many, withN) => { const w = n%10===1&&n%100!==11?one:n%10>=2&&n%10<=4&&(n%100<12||n%100>14)?few:many; return withN ? n+' '+w : w; };
export const letter = n => (String(n).match(/[\p{L}\p{N}]/u)||['?'])[0].toUpperCase();
export const mono = (name, on, dot, big) => `<span class="mono ${on?'':'off'} ${big?'big':''}">${esc(letter(name))}${dot?'<i></i>':''}</span>`;
export const badge = p => `<span class="mono pr">${esc(({vless:'VL',vmess:'VM',trojan:'TR',shadowsocks:'SS',hysteria:'H2'})[p.protocol]||'?')}</span>`;
export const isSet = iso => !!iso && !iso.startsWith('0001');
export const hm = iso => new Date(iso).toLocaleString('ru-RU', new Date(iso).toDateString()===new Date().toDateString() ? {hour:'2-digit',minute:'2-digit'} : {day:'numeric',month:'short',hour:'2-digit',minute:'2-digit'});
export const loaded = iso => iso && !iso.startsWith('0001');
export const updated = iso => loaded(iso) ? 'обновлена '+hm(iso) : 'не загружена';
export const maskUrl = u => { try { const x = new URL(u); return x.host + (x.pathname.length>1 ? '/…' : ''); } catch { return '…'; } };
export function daysLeft(exp){ if (!exp) return ''; const d = Math.ceil((exp*1000-Date.now())/86400000); return d<0 ? ' · срок истёк' : ' · '+plural(d,'остался','осталось','осталось')+' '+plural(d,'день','дня','дней',1); }
export const offText = p => p.off==='sub' ? 'подписка выключена' : p.off==='manual' ? 'выключен вручную' : p.off?.startsWith('word:') ? `скрыт словом «${esc(p.off.slice(5))}»` : '';
export const back = t => `<div class="hd"><button class="ib" data-act="back" aria-label="Назад">${ic('back')}</button><h1>${t}</h1></div>`;

// ---- «Качество», как QualityUi.kt ----
export const isQ = st => st?.settings?.metric==='quality';
export const mbps = v => v>=10 ? Math.floor(v)+' Мбит/с' : (v||0).toFixed(1).replace('.', ',')+' Мбит/с';
export const qLabel = q => (q.complete ? '' : '≈') + q.score;
// цвет: полная оценка — по баллам, неполная — серая рамка, недоступен — тёмный
export const qCls = q => !q ? 'na' : q.score<=0 ? 'na' : !q.complete ? 'part' : q.score>=80 ? 'hi' : q.score>=50 ? 'mid' : 'lo';
export const qWord = q => !q.complete ? 'Неполная оценка' : q.score>=80 ? 'Отличное качество' : q.score>=50 ? 'Среднее качество' : q.score>0 ? 'Низкое качество' : 'Недоступен';
export const qPill = (s, big) => `<span class="qp ${qCls(s.pingMs<0?null:s.q)}${big?' big':''}" title="Качество ${s.q.score} из 100${s.q.complete?'':' (без свежего замера скорости — максимум 50)'}">${s.pingMs<0?'0':qLabel(s.q)}</span>`;
// метрика сервера справа в строке: пилюля качества или пинг
export const metric = (st, s, big) => s.checking ? `<span class="spin chk" title="Проверяю пинг"></span>` : isQ(st) ? qPill(s, big) : `<span class="ping ${pc(s.pingMs)}"${big?' style="font-size:var(--t20)"':''}>${pt(s.pingMs)}</span>`;
export const qSub = s => (s.q?.mbps ? mbps(s.q.mbps) : 'скорость не измерялась') + ' · ' + pt(s.pingMs);
export function agoMs(ms){
  const m = Math.floor((Date.now()-ms)/60000);
  return m<1 ? 'только что' : m<60 ? m+' мин назад' : m<1440 ? Math.floor(m/60)+' ч назад' : Math.floor(m/1440)+' дн. назад';
}
