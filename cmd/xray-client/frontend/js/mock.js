// Пример данных для превью без программы. В программе не загружается
import {blockPreview} from './screens/blocks.js';
import {toast} from './ui.js';

// В превью блоки считает окно; в программе это делает служба
export function mockBlocks(m){
  const st = {servers:m.servers, settings:m.settings, blocks:[]};
  const all = [...m.settings.blocks, {id:'any', type:'any'}];
  let active = -1;
  return all.map((b,i)=>{
    let c = b.id==='any' ? m.servers.filter(x=>!x.off) : b.type==='mostStable' ? m.servers.filter(x=>!x.off && x.pingMs>0).sort((a,z)=>a.pingMs-z.pingMs).slice(0,b.topN) : blockPreview(st, b) || [];
    const work = c.filter(x=>x.pingMs>0 && (!b.maxPingMs || x.pingMs<b.maxPingMs)).sort((a,z)=>a.pingMs-z.pingMs);
    if (active<0 && m.state==='on' && c.some(x=>x.id===m.current)) active = i;
    const sub = m.settings.subscriptions.find(x=>x.id===b.sub)?.name || 'подписка не выбрана', ws = (b.keywords||[]).join(', ') || 'слова не заданы';
    const title = {any:'Любой рабочий', allKeywords:'Все подписки · '+ws, subKeywords:sub+' · '+ws, subscription:sub, server:m.servers.find(x=>x.id===b.server)?.name||'сервер не найден', mostStable:'Топ-'+b.topN+' по доступности за 24 ч', manual:'Добавленные по ссылке'}[b.type];
    return {id:b.id, title, servers:c.map(x=>x.id), working:work.map(x=>x.id), status: i===active?'active':!c.length?'empty':work.length?'ok':c.every(x=>x.pingMs)?'noWorking':'notTested'};
  });
}
// Как служба после правки блоков: первый блок с рабочим сервером, в нём самый быстрый
function reselect(m){
  if (m.state!=='on' || m.settings.mode!=='priority') return;
  const b = mockBlocks(m).find(x=>x.working.length);
  if (!b || b.working.includes(m.current)) return;
  const cur = m.servers.find(x=>x.id===m.current), best = m.servers.find(x=>x.id===b.working[0]);
  m.switch = {at:new Date().toISOString(), from:cur?.name, to:best.name, reason:'изменены блоки'}; m.current = best.id;
}
export function makeMock(){
  let n = 0;
  const mk = (source, name, protocol, security, network, ping, off) => ({id:'s'+(++n), source, off, name, protocol, security, network, address:'nl-'+n+'.example.net', port:443,
    sni:security==='none'?'':'www.microsoft.com', fingerprint:'chrome', path:network==='ws'?'/ray':'', flow:security==='reality'?'xtls-rprx-vision':'', secret:'b831…••••', pingMs:ping, up:0, down:0});
  const now = Date.now();
  const m = {state:'on', current:'s2', start:now-5047000,
    update:{state:'idle', checkedAt:new Date(now-3600000).toISOString()},
    settings:{subscriptions:[
      {id:'a1', name:'Мой провайдер', url:'https://sub.example.com/api/sub/****', enabled:true, exclude:['осталось'], updatedAt:new Date(now-7200000).toISOString(), info:{upload:3.1e9, download:38.4e9, total:100e9, expire:Math.floor(now/1000)+12*86400}},
      {id:'b2', name:'Своя панель', url:'https://panel.example.org/sub/****', enabled:true, exclude:[], updatedAt:new Date(now-1500000).toISOString()},
      {id:'c3', name:'Запасная', url:'https://reserve.example.net/s/****', enabled:false, exclude:[], updatedAt:new Date(now-86400000*2).toISOString()},
    ], manual:[{link:'vless://…'}], excluded:['s5'], subUpdateHours:6, tun:true, proxyPort:10808, split:'only', apps:['putty.exe','chrome.exe','telegram.exe'], blockQuic:true, lanDirect:false, verbose:false, autoConnect:true,
    mode:'priority', checkSec:30, bypassRu:true,
    blocks:[{id:'k1', type:'allKeywords', keywords:['Нидерланды','Финляндия'], topN:0, maxPingMs:0},
      {id:'k2', type:'subscription', sub:'b2', keywords:[], maxPingMs:150},
      {id:'k3', type:'mostStable', keywords:[], topN:3, maxPingMs:0}], geoUpdatedAt:new Date(now-86400000).toISOString()},
    switch:{at:new Date(now-1260000).toISOString(), from:'🇩🇪 Германия', to:'🇫🇮 Финляндия', reason:'быстрее на 87 мс'}, geo:{}};
  m.servers = [mk('a1','🇳🇱 Нидерланды','vless','reality','tcp',48), mk('a1','🇫🇮 Финляндия','vless','reality','xhttp',39), mk('a1','🇩🇪 Германия','vless','tls','ws',61),
    mk('a1','ℹ️ Подписка: осталось 12 дней','vless','reality','tcp',0,'word:осталось'), mk('a1','🇵🇱 Польша','vmess','tls','ws',-1,'manual'),
    mk('b2','🇺🇸 США, Нью-Йорк','trojan','tls','grpc',172), mk('b2','🇰🇿 Казахстан','vless','reality','tcp',88),
    mk('c3','🇹🇷 Турция','vless','reality','tcp',0,'sub'), mk('c3','🇦🇪 ОАЭ','vless','reality','tcp',0,'sub'),
    mk('','Мой VPS','vless','reality','tcp',57)];
  const apply = () => m.servers.forEach(x => { const b = m.settings.subscriptions.find(y=>y.id===x.source);
    const w = b?.exclude.find(w=>x.name.toLowerCase().includes(w.toLowerCase()));
    x.off = b && !b.enabled ? 'sub' : m.settings.excluded.includes(x.id) ? 'manual' : w ? 'word:'+w : ''; });
  apply();
  const logs = [
    '2026-11-30 09:12:03.118 INFO  svc  служба запущена version=0.1.0 data=C:\\ProgramData\\XrayClient',
    '2026-11-30 09:12:03.580 INFO  svc  подписка загружена url=https://sub.example.com/*** servers=7 took=462ms',
    '2026-11-30 09:12:04.811 INFO  svc  ядро запущено servers=7 tun=true proxy=10808 split=only apps=putty.exe,chrome.exe,telegram.exe took=1.231s',
    '2026-11-30 09:12:04.811 INFO  svc  текущий сервер server=🇳🇱 Нидерланды',
    '2026-11-30 10:02:11.342 WARN  core [Warning] common/errors: The feature gRPC transport is deprecated',
    '2026-11-30 11:12:05.004 INFO  svc  подписка обновлена без перезапуска added=1 removed=1 kept=6 current=🇳🇱 Нидерланды',
    '2026-11-30 11:20:40.517 INFO  svc  переключение: новые соединения идут через другой сервер, открытые и TUN не тронуты from=🇫🇮 Финляндия to=🇳🇱 Нидерланды',
    '2026-11-30 11:21:02.093 ERROR core [Error] proxy/vmess: failed to dial: i/o timeout',
  ];
  const wait = ms => new Promise(r=>setTimeout(r,ms));
  return {
    async call(method, p){
      await wait(method==='status'?0:300);
      switch(method){
      case 'status': {
        const up = m.state==='on' ? Math.floor((Date.now()-m.start)/1000) : 0;
        const list = m.servers.map(s => m.state==='on' && s.id===m.current ? {...s, up:up*21000, down:up*380000} : {...s});
        return {version:m.version||'0.2.3', update:m.update, state:m.state, uptimeSec:up, current:m.current, servers:list, up:up*21000, down:up*380000, settings:structuredClone(m.settings), elevated:true, checking:!!m.checking, switch:m.state==='on'?m.switch:null, geo:m.geo, blocks:mockBlocks(m), stable:m.servers.filter(x=>!x.off && x.pingMs>0).sort((a,z)=>a.pingMs-z.pingMs).map(x=>x.id)};
      }
      case 'connect': m.state='connecting'; await wait(900); m.state='on'; m.start=Date.now(); return null;
      case 'disconnect': m.state='off'; return null;
      case 'use': m.current = p.id; m.settings.mode = 'manual'; return null;
      case 'saveBlock': { const b = {...p}; if (!b.id) { b.id = 'k'+Date.now(); m.settings.blocks.push(b); } else m.settings.blocks = m.settings.blocks.map(x=>x.id===b.id?b:x); reselect(m); return {id:b.id}; }
      case 'deleteBlock': m.settings.blocks = m.settings.blocks.filter(x=>x.id!==p.id); reselect(m); return null;
      case 'moveBlock': { const a = m.settings.blocks, i = a.findIndex(x=>x.id===p.id), j = i+p.dir; if (j>=0 && j<a.length) [a[i],a[j]] = [a[j],a[i]]; reselect(m); return null; }
      case 'setMode': m.settings.mode = p.mode; if (p.mode==='fastest' && m.state==='on') { m.checking = true; setTimeout(()=>{ m.checking = false; const best = m.servers.filter(x=>!x.off && x.pingMs>0).sort((a,b)=>a.pingMs-b.pingMs)[0];
        if (best && best.id!==m.current) { const cur = m.servers.find(x=>x.id===m.current); if (!(cur?.pingMs>0) || (best.pingMs < cur.pingMs*0.7 && cur.pingMs-best.pingMs>50)) { m.switch = {at:new Date().toISOString(), from:cur?.name, to:best.name, reason:cur?.pingMs>0?'быстрее на '+(cur.pingMs-best.pingMs)+' мс':'не отвечал'}; m.current = best.id; } } }, 1500); } return null;
      case 'setBypassRu': if (p.on && !m.settings.geoUpdatedAt) { m.geo = {busy:true}; await wait(1200); m.geo = {}; m.settings.geoUpdatedAt = new Date().toISOString(); } m.settings.bypassRu = p.on; return null;
      case 'addSubscription': { await wait(500); const id = 'n'+Date.now(); m.settings.subscriptions.push({id, name:p.name||new URL(p.url).hostname, url:p.url, enabled:true, exclude:[], updatedAt:new Date().toISOString()});
        m.servers.push(mk(id,'🇸🇪 Швеция','vless','reality','tcp',0), mk(id,'🇬🇧 Великобритания','trojan','tls','tcp',0)); apply(); return {id}; }
      case 'updateSubscription': { const b = m.settings.subscriptions.find(x=>x.id===p.id); if (p.name) b.name=p.name; if (p.enabled!==undefined) b.enabled=p.enabled; if (p.exclude) b.exclude=p.exclude; apply(); return null; }
      case 'removeSubscription': m.settings.subscriptions = m.settings.subscriptions.filter(x=>x.id!==p.id); m.servers = m.servers.filter(x=>x.source!==p.id); return null;
      case 'addLinks': { const k = p.text.split('\n').filter(l=>/:\/\//.test(l)).length; if (!k) throw new Error('не нашёл ссылок vless://, vmess://, trojan:// или ss://'); for (let i=0;i<k;i++) m.servers.push(mk('','Сервер '+(i+1),'vless','reality','tcp',0)); return {added:k}; }
      case 'updateServer': { if (p.enabled!==undefined) { m.settings.excluded = m.settings.excluded.filter(x=>x!==p.id); if (!p.enabled) m.settings.excluded.push(p.id); }
        if (p.name) m.servers.find(x=>x.id===p.id).name = p.name; apply(); return null; }
      case 'removeServer': m.servers = m.servers.filter(x=>x.id!==p.id); return null;
      case 'serverLink': return 'vless://00000000-0000-0000-0000-000000000000@example.net:443?security=reality#Пример';
      case 'split': m.settings = {...m.settings, split:p.mode, apps:p.apps}; return null;
      case 'ping': await wait(900); m.servers.forEach(s=>{ if(s.pingMs>0 && !s.off) s.pingMs = Math.max(20, s.pingMs + Math.round(Math.random()*20-10)); }); return null;
      case 'refresh': await wait(600); m.settings.subscriptions.forEach(b => { if (!p?.id || b.id===p.id) b.updatedAt = new Date().toISOString(); }); return {Added:0, Removed:0, Kept:7};
      case 'saveSettings': { const restarted = m.state==='on' && (p.tun!==m.settings.tun || p.proxyPort!==m.settings.proxyPort || p.blockQuic!==m.settings.blockQuic || p.verbose!==m.settings.verbose); m.settings = p; return {restarted}; }
      case 'logs': {
        // в превью лог растёт: раз в 4 с приходит строка, иногда предупреждение
        if (Date.now() - (m.logAt||0) > 4000){ m.logAt = Date.now(); const t = new Date(), p2 = n => String(n).padStart(2,'0'), ts = `${t.getFullYear()}-${p2(t.getMonth()+1)}-${p2(t.getDate())} ${p2(t.getHours())}:${p2(t.getMinutes())}:${p2(t.getSeconds())}.${String(t.getMilliseconds()).padStart(3,'0')}`;
          logs.push((m.logN = (m.logN||0)+1) % 5 ? `${ts} INFO  svc  проверка сервера server=🇳🇱 Нидерланды ping=${40+Math.floor(Math.random()*30)}ms` : `${ts} WARN  core [Warning] transport/internet/tcp: connection reset by peer`); }
        return logs.slice(-800);
      }
      case 'checkUpdate': await wait(700); m.update = {...m.update, checkedAt:new Date().toISOString()}; return m.update;
      case 'dismissUpdate': m.update = {...m.update, dismissed:true}; return null;
      case 'applyUpdate': {
        m.update = {...m.update, state:'installing', stage:'install'};
        const t = setInterval(()=>{ const u = m.update;
          if (u.stage==='install') u.stage='restart';
          else { clearInterval(t); m.version = u.version; m.update = {state:'idle', checkedAt:new Date().toISOString()}; } }, 400);
        return null; }
      }
    },
    async installService(){},
    async openLogs(){ toast('В программе откроется папка логов'); },
    async saveLogs(){ await new Promise(r=>setTimeout(r,700)); return 'C:\\Users\\Mikhail\\Downloads\\xray-logs-2026-11-30-1042.zip'; },
    async processes(){ return ['putty.exe','chrome.exe','telegram.exe','discord.exe','steam.exe','code.exe','winscp.exe']; },
    async autostart(){ return true; },
    async setAutostart(){},
    async version(){ return '0.2.3'; },
    async restartWindow(){ toast('Здесь окно перезапустится из новой версии'); },
  };
}
