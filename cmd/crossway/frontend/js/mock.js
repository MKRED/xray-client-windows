// Пример данных для превью без программы. В программе не загружается
import {blockPreview} from './screens/blocks.js';
import {toast} from './ui.js';

// В превью блоки считает окно; в программе это делает служба
export function mockBlocks(m){
  const st = {servers:m.servers, settings:m.settings, blocks:[]};
  let active = -1;
  return m.settings.blocks.map((b,i)=>{
    let c = b.type==='mostStable' ? m.servers.filter(x=>!x.off && x.pingMs>0).sort((a,z)=>a.pingMs-z.pingMs).slice(0,b.topN) : blockPreview(st, b) || [];
    const work = c.filter(x=>x.pingMs>0 && (!b.maxPingMs || x.pingMs<b.maxPingMs)).sort((a,z)=>a.pingMs-z.pingMs);
    if (active<0 && m.state==='on' && work.some(x=>x.id===m.current)) active = i;
    return {id:b.id, title:blockTitle(m, b), servers:c.map(x=>x.id), working:work.map(x=>x.id), status: i===active?'active':!c.length?'empty':work.length?'ok':c.every(x=>x.pingMs)?'noWorking':'notTested'};
  });
}
function blockTitle(m, b){
  const sub = m.settings.subscriptions.find(x=>x.id===b.sub)?.name || 'подписка не выбрана', ws = (b.keywords||[]).join(', ') || 'слова не заданы';
  return {allKeywords:'Все подписки · '+ws, subKeywords:sub+' · '+ws, subscription:sub, server:m.servers.find(x=>x.id===b.server)?.name||'сервер не найден', mostStable:'Топ-'+b.topN+' по доступности за 24 ч', manual:'Добавленные по ссылке'}[b.type];
}
// Маршруты глазами службы: у каждого первый блок с рабочим сервером, в нём самый быстрый
function mockRoutes(m){
  const st = {servers:m.servers, settings:m.settings}, on = m.state==='on' && m.settings.mode==='routes';
  return m.settings.routes.map(r => {
    let cur = '', active = -1;
    const blocks = r.blocks.map((b, i) => {
      const c = b.type==='mostStable' ? m.servers.filter(x=>!x.off && x.pingMs>0).sort((a,z)=>a.pingMs-z.pingMs).slice(0,b.topN) : blockPreview(st, b) || [];
      const work = c.filter(x=>x.pingMs>0 && (!b.maxPingMs || x.pingMs<b.maxPingMs)).sort((a,z)=>a.pingMs-z.pingMs);
      if (active<0 && work.length){ active = i; cur = work[0].id; }
      return {id:b.id, title:blockTitle(m, b), servers:c.map(x=>x.id), working:work.map(x=>x.id), status:!c.length?'empty':work.length?'ok':c.every(x=>x.pingMs)?'noWorking':'notTested'};
    });
    if (on && active>=0) blocks[active].status = 'active';
    return {id:r.id, current:on?cur:'', fallback:on && !cur, blocks};
  });
}
// Как служба после правки блоков: первый блок с рабочим сервером, в нём самый быстрый
function reselect(m){
  if (m.state!=='on' || m.settings.mode!=='priority') return;
  const b = mockBlocks(m).find(x=>x.working.length);
  if (!b) { m.current = ''; return; }
  if (b.working.includes(m.current)) return;
  const cur = m.servers.find(x=>x.id===m.current), best = m.servers.find(x=>x.id===b.working[0]);
  m.switch = {at:new Date().toISOString(), from:cur?.name, to:best.name, reason:'изменены блоки'}; m.current = best.id;
}
// Статистика для превью: скорость «живёт» по секундам, остальное — правдоподобная история
const p2 = n => String(n).padStart(2,'0');
const dk = d => `${d.getFullYear()}-${p2(d.getMonth()+1)}-${p2(d.getDate())}`;
function mockStats(m){
  const on = m.state==='on', now = Date.now(), sec = Math.floor(now/1000);
  const h = m.hist ||= {};
  if (!h.made && !h.cleared){
    h.made = true;
    h.daily = {}; [3.1, 1.4, 5.8, 2.2, 0.6, 4.3, 1.2].forEach((g, i) => { const d = new Date(now - (6-i)*86400000); h.daily[dk(d)] = [Math.round(g*0.93*2**30), Math.round(g*0.07*2**30)]; });
    for (let i = 7; i < 30; i++){ const d = new Date(now - i*86400000); h.daily[dk(d)] = [Math.round((1+Math.sin(i))*2**30), Math.round(0.1*2**30)]; }
    h.switches = [
      {at:new Date(now-540000).toISOString(), from:'🇳🇱 Нидерланды', to:'🇫🇮 Финляндия', kind:'slow', connections:{total:8, closed:6}, reason:'медленно: 1,8 Мбит/с → 74 Мбит/с'},
      {at:new Date(now-1260000).toISOString(), from:'🇩🇪 Германия', to:'🇳🇱 Нидерланды', kind:'faster', connections:{total:12, closed:12}, reason:'качество 82 против 61'},
      {at:new Date(now-2900000).toISOString(), to:'Проверено 3 · остаёмся на «🇩🇪 Германия»', kind:'network', reason:'похоже, проблема в сети'},
      {at:new Date(now-3300000).toISOString(), from:'🇺🇸 США, Нью-Йорк', to:'🇩🇪 Германия', kind:'freeze', connections:{total:0, closed:0}, reason:'заморозка: данные не идут → 41 Мбит/с'},
      {at:new Date(now-3900000).toISOString(), from:'🇳🇱 Нидерланды', to:'🇩🇪 Германия', kind:'fail', connections:{total:3, closed:3}, reason:'не отвечал'},
      {at:new Date(now-7300000).toISOString(), from:'🇺🇸 США, Нью-Йорк', to:'🇳🇱 Нидерланды', kind:'priority', reason:'Все подписки · Нидерланды, Финляндия выше по приоритету'},
      {at:new Date(now-7400000).toISOString(), to:'🇺🇸 США, Нью-Йорк', kind:'connect', reason:'подключение'},
      {at:new Date(now-86400000*1.3).toISOString(), from:'🇫🇮 Финляндия', to:'Мой VPS', kind:'manual', reason:'выбран вручную'},
      {at:new Date(now-86400000*1.4).toISOString(), from:'🇳🇱 Нидерланды', to:'🇫🇮 Финляндия', kind:'settings', reason:'режим «Быстрый» · самый быстрый'},
      {at:new Date(now-86400000*2.1).toISOString(), to:'🇳🇱 Нидерланды', kind:'connect', reason:'подключение'},
    ];
    h.pings = [...Array(60)].map((_, i) => i===17 || i===41 ? -1 : Math.round(39 + 9*Math.sin(i/4) + (i*7919%11)));
    h.session = [0, 0];
  }
  if (h.cleared && !h.daily){ h.daily = {}; h.switches = []; h.pings = []; h.session = [0,0]; }
  // скорость: волна загрузки и редкие всплески, по одной точке на секунду
  h.speed ||= []; h.sec ||= sec - 60;
  for (let t = Math.max(h.sec + 1, sec - 59); t <= sec; t++){
    const down = on ? Math.round(180000 + 140000*Math.sin(t/7) + (t%23===0 ? 2.4e6 : 0) + (t*2654435761%97)*1500) : 0;
    const up = on ? Math.round(down*0.06 + (t%13)*900) : 0;
    h.speed.push([down, up]); h.session[0] += down; h.session[1] += up;
    const k = dk(new Date(t*1000)), dd = h.daily[k] || [0,0]; h.daily[k] = [dd[0]+down, dd[1]+up];
  }
  h.sec = sec; h.speed = h.speed.slice(-60);
  if (on && !h.cleared && sec - (h.pingAt||0) >= 30){ h.pingAt = sec; h.pings = [...h.pings, Math.round(38 + Math.random()*14)].slice(-60); }
  const cur = m.servers.find(x=>x.id===m.current);
  const empty = !!h.cleared;
  const top = k => empty ? [] : [['s2', 0.58], ['s1', 0.23], ['s6', 0.11], ['s10', 0.08]].map(([id, f]) => { const s = m.servers.find(x=>x.id===id), secs = Math.round(f * (k==='24' ? 19.5 : 71) * 3600);
    return {id, name:s?.name || 'Удалённый сервер', seconds:secs, down:Math.round(secs*41000), up:Math.round(secs*2600)}; });
  const ups = [[100, 39], [99, 48], [97, 61], [91, 88], [72, 172], [0, -1]];
  const servers = k => empty ? [] : ['s2','s1','s3','s7','s6','s10'].map((id, i) => ({id, name:m.servers.find(x=>x.id===id).name, uptime:Math.max(0, ups[i][0] - (k==='168' && i ? 1 : 0)), avgMs:ups[i][1], checks:k==='24' ? 480 : 3100}));
  const per = k => ({top:top(k), totalSec:top(k).reduce((a, x)=>a+x.seconds, 0), servers:servers(k)});
  return {on, speed:h.speed, session:h.session, daily:h.daily, periods:{'24':per('24'), '168':per('168')}, checkSec:m.settings.checkSec,
    ...(m.settings.mode==='routes' ? {pings:on ? mockRoutes(m).map((r, i) => { const rt = m.settings.routes[i], s = m.servers.find(x=>x.id===r.current);
        return {id:r.current, name:s?.name || '', route:rt.name, routeId:rt.id, color:rt.color, fallback:r.current ? undefined : rt.fallback,
          points:s ? h.pings.map(v => v>0 ? Math.max(1, v - 39 + s.pingMs) : v) : []}; }) : []}
      : {ping:cur ? {id:cur.id, name:cur.name, points:h.pings} : null}), switches:h.switches};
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
    ], manual:[{link:'vless://…'}], excluded:['s5'], subUpdateHours:6, tun:true, proxyPort:10808, proxyUser:'mikhail', proxyPass:'k7Vq2pLx', split:'only', apps:['putty.exe','chrome.exe','telegram.exe'], blockQuic:true, lanDirect:false, verbose:false, autoConnect:true, updateViaVpn:false,
    mode:window.XRAY_MODE || 'fastest', priorityFallback:'block', checkSec:30, bypassRu:true,
    metric:'quality', qSpeedMax:50, qPingFull:50, qPingZero:500, speedTestMb:5, autoCheck:true, slowMbps:5, sweep:true, sweepHours:6, sweepLastAt:new Date(now-2.3*3600000).toISOString(),
    blocks:[{id:'k1', type:'allKeywords', keywords:['Нидерланды','Финляндия'], topN:0, maxPingMs:0},
      {id:'k2', type:'subscription', sub:'b2', keywords:[], maxPingMs:150},
      {id:'k3', type:'mostStable', keywords:[], topN:3, maxPingMs:0}],
    routes:[
      {id:'r1', name:'Мессенджеры', color:'#6EA8FE', apps:['Telegram.exe','WhatsApp.exe','Viber.exe','Signal.exe','Skype.exe','Zoom.exe','Slack.exe','Teams.exe','Element.exe'], fallback:'block', blocks:[{id:'rb1', type:'subscription', sub:'a1', keywords:[], maxPingMs:0}]},
      {id:'r2', name:'Discord', color:'#C792EA', apps:['Discord.exe'], fallback:'block', blocks:[{id:'rb2', type:'subKeywords', sub:'b2', keywords:['Казахстан'], maxPingMs:0}, {id:'rb3', type:'subscription', sub:'a1', keywords:[], maxPingMs:0}]},
      {id:'r3', name:'Браузеры', color:'#3DDC84', apps:['chrome.exe','msedge.exe','firefox.exe'], fallback:'direct', blocks:[{id:'rb4', type:'mostStable', keywords:[], topN:3, maxPingMs:0}]},
      {id:'r4', name:'Работа', color:'#F5B971', apps:['putty.exe','WinSCP.exe','C:\\Tools\\Remote\\'], fallback:'block', blocks:[{id:'rb5', type:'manual', keywords:[], maxPingMs:0}, {id:'rb6', type:'allKeywords', keywords:['Нидерланды','Финляндия'], maxPingMs:0}]},
    ], restRoute:'direct', proxyRoute:'r3', geoUpdatedAt:new Date(now-86400000).toISOString()},
    switch:{at:new Date(now-1260000).toISOString(), from:'🇩🇪 Германия', to:'🇫🇮 Финляндия', reason:'быстрее на 87 мс'}, geo:{}};
  m.servers = [mk('a1','🇳🇱 Нидерланды','vless','reality','tcp',48), mk('a1','🇫🇮 Финляндия','vless','reality','xhttp',39), mk('a1','🇩🇪 Германия','vless','tls','ws',61),
    mk('a1','ℹ️ Подписка: осталось 12 дней','vless','reality','tcp',0,'word:осталось'), mk('a1','🇵🇱 Польша','vmess','tls','ws',-1,'manual'),
    mk('b2','🇺🇸 США, Нью-Йорк','trojan','tls','grpc',172), mk('b2','🇰🇿 Казахстан','vless','reality','tcp',88),
    mk('c3','🇹🇷 Турция','vless','reality','tcp',0,'sub'), mk('c3','🇦🇪 ОАЭ','vless','reality','tcp',0,'sub'),
    mk('','Мой VPS','hysteria','tls','hysteria',57)];
  const apply = () => m.servers.forEach(x => { const b = m.settings.subscriptions.find(y=>y.id===x.source);
    const w = b?.exclude.find(w=>x.name.toLowerCase().includes(w.toLowerCase()));
    x.off = b && !b.enabled ? 'sub' : m.settings.excluded.includes(x.id) ? 'manual' : w ? 'word:'+w : ''; });
  apply();
  // «Качество»: настоящая скорость каждого сервера, история замеров и доступность
  const real = {s1:52, s2:74, s3:31, s6:9, s7:23, s10:118};
  const upt = {s1:99, s2:100, s3:97, s6:72, s7:91, s10:100};
  m.speeds = {}; m.pings = {};
  Object.entries(real).forEach(([id, v], k) => {
    const n = 6 + (k*5)%9;
    m.speeds[id] = [...Array(n)].map((_, i) => ({at: now - (n-i)*3.1*3600000 - k*600000, mbps: (i*7+k)%11===3 ? 0 : Math.round(v*(0.75 + 0.5*((i*37+k*11)%10)/10)*10)/10, mb:5}));
  });
  m.speeds.s7.forEach(p => p.at -= 30*3600000); // старый замер — оценка неполная
  m.speeds.s10 = []; // Мой VPS ещё не меряли
  m.servers.forEach((s, k) => { if (s.pingMs) m.pings[s.id] = [...Array(30)].map((_, i) => s.pingMs<0 || (upt[s.id]<95 && (i*7+k)%9===2) ? -1 : Math.round(s.pingMs + 9*Math.sin(i/3+k) + (i*13+k)%7)); });
  const quality = s => {
    const st = m.settings, pts = m.speeds[s.id] || [], last = pts.at(-1), ping = s.pingMs, u = upt[s.id] ?? (ping>0 ? -1 : -1);
    const fresh = last && last.mbps>0 && Date.now()-last.at < 86400000;
    const zero = Math.max(st.qPingZero, st.qPingFull+1);
    const pingPts = ping>0 ? Math.floor(Math.min(1, Math.max(0, (zero-ping)/(zero-st.qPingFull)))*30) : 0;
    const stabPts = Math.floor((u>=0 ? u/100 : ping>0 ? 1 : 0)*20);
    const speedPts = fresh ? Math.floor(Math.min(1, last.mbps/st.qSpeedMax)*50) : 0;
    const okLast = [...pts].reverse().find(p=>p.mbps>0) && last?.mbps>0 ? last : null;
    return {score: ping<0 ? 0 : Math.min(100, speedPts+pingPts+stabPts), complete:!!fresh, mbps:okLast?.mbps||0, at:last?.at||0, sizeMb:last?.mb||0, uptime:u, speedPts, pingPts, stabPts};
  };
  // Тест скорости: каждый сервер ≈ 4 с, скорость нарастает до настоящей
  const tickRun = () => {
    const r = m.run; if (!r) return;
    const per = 4000, t = Date.now() - r.start, i = Math.floor(t/per);
    if (i > r.index){ const id = r.ids[r.index], v = real[id] ?? 40; (m.speeds[id] ||= []).push({at:Date.now(), mbps:Math.round(v*(0.85+Math.random()*0.3)*10)/10, mb:m.settings.speedTestMb});
      m.speeds[id] = m.speeds[id].slice(-30); r.done += r.planned/r.ids.length; r.index = i; }
    if (r.index >= r.ids.length){ if (r.all) m.settings.sweepLastAt = new Date().toISOString(); m.run = null; return; }
    const f = (t % per)/per, v = real[r.ids[r.index]] ?? 40, size = m.settings.speedTestMb*1e6;
    r.current = r.ids[r.index]; r.live = f < 0.15 ? 0 : v*(0.7+0.3*f); r.bytes = Math.round(size*f);
  };
  const logs = [
    '2026-11-30 09:12:03.118 INFO  svc  служба запущена version=0.1.0 data=C:\\ProgramData\\CrossWay',
    '2026-11-30 09:12:03.580 INFO  svc  подписка загружена url=https://sub.example.com/*** servers=7 took=462ms',
    '2026-11-30 09:12:04.811 INFO  svc  ядро запущено servers=7 tun=true proxy=10808 split=only apps=putty.exe,chrome.exe,telegram.exe took=1.231s',
    '2026-11-30 09:12:04.811 INFO  svc  текущий сервер server=🇳🇱 Нидерланды',
    '2026-11-30 10:02:11.342 WARN  core [Warning] common/errors: The feature gRPC transport is deprecated',
    '2026-11-30 11:12:05.004 INFO  svc  подписка обновлена без перезапуска added=1 removed=1 kept=6 current=🇳🇱 Нидерланды',
    '2026-11-30 11:20:40.517 INFO  svc  смена цели from=🇩🇪 Германия to=🇳🇱 Нидерланды reason=качество 82 против 61 mode=fastest switch=42 total=12 closed=0',
    '2026-11-30 11:20:41.033 INFO  svc  соединения закрыты switch=42 total=12 closed=12',
    '2026-11-30 11:21:02.093 ERROR core [Error] proxy/vmess: failed to dial: i/o timeout',
  ];
  reselect(m);
  const wait = ms => new Promise(r=>setTimeout(r,ms));
  return {
    async call(method, p){
      await wait(method==='status'?0:300);
      switch(method){
      case 'status': {
        tickRun();
        const up = m.state==='on' ? Math.floor((Date.now()-m.start)/1000) : 0;
        const list = m.servers.map(s => m.state==='on' && s.id===m.current ? {...s, up:up*21000, down:up*380000} : {...s});
        return {version:m.version||'0.5.0', update:m.update, state:m.state, uptimeSec:up, priorityFallback:m.state==='on' && m.settings.mode==='priority' && !m.current ? m.settings.priorityFallback : '', current:m.current, servers:list.map(s=>({...s, q:quality(s), noSpeed:!!m.settings.subscriptions.find(b=>b.id===s.source)?.noSpeedTest})), speed:m.run?{...m.run}:null,
          auto:m.state==='on'&&m.settings.autoCheck&&m.settings.metric==='quality'?{kind:'ok', text:'Скорость в норме · 63 Мбит/с', at:new Date(Date.now()-40000).toISOString()}:null, up:up*21000, down:up*380000, settings:structuredClone(m.settings), elevated:true, service:{startedAt:new Date(Date.now()-2*3600e3-17*60e3).toISOString(), dataDir:'C:\\ProgramData\\CrossWay'}, checking:!!m.checking, switch:m.state==='on'?m.switch:null, geo:m.geo, blocks:mockBlocks(m), routes:mockRoutes(m), stable:m.servers.filter(x=>!x.off && x.pingMs>0).sort((a,z)=>a.pingMs-z.pingMs).map(x=>x.id)};
      }
      case 'connect': m.state='connecting'; await wait(900); m.state='on'; m.start=Date.now(); reselect(m); return null;
      case 'disconnect': m.state='off'; return null;
      case 'use': m.current = p.id; m.settings.mode = 'manual'; return null;
      case 'saveBlock': { const b = {...p}; if (!b.id) { b.id = 'k'+Date.now(); m.settings.blocks.push(b); } else m.settings.blocks = m.settings.blocks.map(x=>x.id===b.id?b:x); reselect(m); return {id:b.id}; }
      case 'deleteBlock': m.settings.blocks = m.settings.blocks.filter(x=>x.id!==p.id); reselect(m); return null;
      case 'moveBlock': { const a = m.settings.blocks, i = a.findIndex(x=>x.id===p.id), j = i+p.dir; if (j>=0 && j<a.length) [a[i],a[j]] = [a[j],a[i]]; reselect(m); return null; }
      case 'setPriorityFallback': m.settings.priorityFallback = p.fallback; return null;
      case 'setMode': m.settings.mode = p.mode; reselect(m); if (p.mode==='fastest' && m.state==='on') { m.checking = true; setTimeout(()=>{ m.checking = false; const best = m.servers.filter(x=>!x.off && x.pingMs>0).sort((a,b)=>a.pingMs-b.pingMs)[0];
        if (best && best.id!==m.current) { const cur = m.servers.find(x=>x.id===m.current); if (!(cur?.pingMs>0) || (best.pingMs < cur.pingMs*0.7 && cur.pingMs-best.pingMs>50)) { m.switch = {at:new Date().toISOString(), from:cur?.name, to:best.name, reason:cur?.pingMs>0?'быстрее на '+(cur.pingMs-best.pingMs)+' мс':'не отвечал'}; m.current = best.id; } } }, 1500); } return null;
      case 'updateGeo': m.geo = {busy:true}; await wait(1500); m.geo = {}; m.settings.geoUpdatedAt = new Date().toISOString(); return null;
      case 'setBypassRu': if (p.on && !m.settings.geoUpdatedAt) { m.geo = {busy:true}; await wait(1200); m.geo = {}; m.settings.geoUpdatedAt = new Date().toISOString(); } m.settings.bypassRu = p.on; return null;
      case 'addSubscription': { await wait(500); const id = 'n'+Date.now(); m.settings.subscriptions.push({id, name:p.name||new URL(p.url).hostname, url:p.url, enabled:true, exclude:[], updatedAt:new Date().toISOString()});
        m.servers.push(mk(id,'🇸🇪 Швеция','vless','reality','tcp',0), mk(id,'🇬🇧 Великобритания','trojan','tls','tcp',0)); apply(); return {id}; }
      case 'updateSubscription': { const b = m.settings.subscriptions.find(x=>x.id===p.id); if (p.name) b.name=p.name; if (p.url && p.url!==b.url){ b.url=p.url; await wait(700); if (!/sub/.test(p.url)){ b.error='HTTP 404'; apply(); return {error:'«'+b.name+'»: HTTP 404'}; } b.error=''; b.updatedAt=new Date().toISOString(); apply(); return {}; } if (p.enabled!==undefined) b.enabled=p.enabled; if (p.exclude) b.exclude=p.exclude; if (p.noSpeedTest!==undefined) b.noSpeedTest=p.noSpeedTest; apply(); return null; }
      case 'removeSubscription': m.settings.subscriptions = m.settings.subscriptions.filter(x=>x.id!==p.id); m.servers = m.servers.filter(x=>x.source!==p.id); return null;
      case 'addLinks': { const k = p.text.split('\n').filter(l=>/:\/\//.test(l)).length; if (!k) throw new Error('не нашёл ссылок vless://, vmess://, trojan://, ss://, hy2:// или hysteria2://'); for (let i=0;i<k;i++) m.servers.push(mk('','Сервер '+(i+1),'vless','reality','tcp',0)); return {added:k}; }
      case 'updateServer': { if (p.enabled!==undefined) { m.settings.excluded = m.settings.excluded.filter(x=>x!==p.id); if (!p.enabled) m.settings.excluded.push(p.id); }
        if (p.name) m.servers.find(x=>x.id===p.id).name = p.name; apply(); return null; }
      case 'removeServer': m.servers = m.servers.filter(x=>x.id!==p.id); return null;
      case 'serverLink': return 'vless://00000000-0000-0000-0000-000000000000@example.net:443?security=reality#Пример';
      case 'saveRoute': { const r = structuredClone(p), rs = m.settings.routes, i = rs.findIndex(x=>x.id===r.id);
        if (i>=0) rs[i] = r; else rs.push(r);
        rs.forEach(x=>{ if (x.id!==r.id) x.apps = x.apps.filter(a=>!r.apps.some(b=>b.toLowerCase()===a.toLowerCase())); }); return {id:r.id}; }
      case 'deleteRoute': { const s = m.settings; s.routes = s.routes.filter(x=>x.id!==p.id); if (s.restRoute===p.id) s.restRoute = 'direct'; if (s.proxyRoute===p.id) s.proxyRoute = 'direct'; return null; }
      case 'setRestRoutes': if (p.rest) m.settings.restRoute = p.rest; if (p.proxy) m.settings.proxyRoute = p.proxy; return null;
      case 'split': m.settings = {...m.settings, split:p.mode, apps:p.apps}; return null;
      case 'ping': { const on = m.servers.filter(s=>!s.off && (p?.id ? s.id===p.id : p?.sub ? s.source===p.sub : true)); on.forEach(s=>s.checking = true);
        // как служба: серверы отвечают по очереди, у каждого значок, пока нет ответа
        // как служба: ответ сразу, проверка идёт в фоне
        on.forEach((s, i) => wait(300 + i*350 + Math.random()*300).then(()=>{ if (s.pingMs>0) s.pingMs = Math.max(20, s.pingMs + Math.round(Math.random()*20-10)); s.checking = false; }));
        return null; }
      case 'refresh': await wait(600); m.settings.subscriptions.forEach(b => { if (!p?.id || b.id===p.id) b.updatedAt = new Date().toISOString(); }); return {Added:0, Removed:0, Kept:7};
      case 'saveSettings': { m.settings = p; return {restarted:false}; } // TUN, порт, QUIC и лог — на ходу
      case 'logs': {
        // в превью лог растёт: раз в 4 с приходит строка, иногда предупреждение
        if (Date.now() - (m.logAt||0) > 4000){ m.logAt = Date.now(); const t = new Date(), p2 = n => String(n).padStart(2,'0'), ts = `${t.getFullYear()}-${p2(t.getMonth()+1)}-${p2(t.getDate())} ${p2(t.getHours())}:${p2(t.getMinutes())}:${p2(t.getSeconds())}.${String(t.getMilliseconds()).padStart(3,'0')}`;
          logs.push((m.logN = (m.logN||0)+1) % 5 ? `${ts} INFO  svc  проверка сервера server=🇳🇱 Нидерланды ping=${40+Math.floor(Math.random()*30)}ms` : `${ts} WARN  core [Warning] transport/internet/tcp: connection reset by peer`); }
        return logs.slice(-800);
      }
      case 'stats': return mockStats(m);
      case 'qualityHist': return {speeds:structuredClone(m.speeds), pings:structuredClone(m.pings)};
      case 'speedTest': { if (m.state!=='on') throw new Error('сначала подключитесь: скорость меряется через ядро');
        const ids = p.ids?.length ? p.ids : m.servers.filter(x=>!x.off && !m.settings.subscriptions.find(b=>b.id===x.source)?.noSpeedTest).map(x=>x.id);
        m.run = {title:p.title, ids, index:0, current:ids[0], bytes:0, live:0, done:0, planned:ids.length*m.settings.speedTestMb*1e6, start:Date.now(), all:!!p.all}; return null; }
      case 'stopSpeed': m.run = null; return null;
      case 'clearStats': m.hist = {cleared:true}; return null;
      case 'checkUpdate': { await wait(700); clearInterval(m.dl);
        if (m.update.state==='ready' && m.update.version==='0.7.14') return m.update;
        m.update = {state:'downloading', version:'0.7.14', stage:'download', progress:0, checkedAt:new Date().toISOString()};
        m.dl = setInterval(()=>{ const u = m.update; if (u.state!=='downloading') return clearInterval(m.dl);
          if (u.stage==='download' && u.progress<100) m.update = {...u, progress:Math.min(100, u.progress+4)};
          else if (u.stage==='download') m.update = {...u, stage:'verify'};
          else { clearInterval(m.dl); m.update = {...u, state:'ready', stage:'', progress:0}; } }, 500);
        return m.update; }
      case 'cancelUpdate': clearInterval(m.dl); if (m.update.state==='downloading') m.update = {...m.update, state:'cancelled', stage:'', progress:0}; return null;
      case 'dismissUpdate': m.update = {...m.update, dismissed:true}; return null;
      case 'applyUpdate': {
        if (m.update.version!=='0.7.14') return this.call('checkUpdate');
        m.update = {...m.update, state:'installing', stage:'install'};
        const t = setInterval(()=>{ const u = m.update;
          if (u.stage==='install') u.stage='restart';
          else { clearInterval(t); m.version = u.version; m.update = {state:'idle', checkedAt:new Date().toISOString()}; } }, 400);
        return m.update; }
      }
    },
    async installService(){},
    async openLogs(){ toast('В программе откроется папка логов'); },
    openGitHub(){ window.open('https://github.com/MKRED/xray-client-windows', '_blank', 'noopener,noreferrer'); },
    async saveLogs(){ await new Promise(r=>setTimeout(r,700)); return 'C:\\Users\\Mikhail\\Downloads\\xray-logs-2026-11-30-1042.zip'; },
    async processes(){ return ['1cv8.exe','AggregatorHost.exe','AmneziaVPN-service.exe','ApplicationFrameHost.exe','chrome.exe','Code.exe','ctfmon.exe','Discord.exe','dllhost.exe','Docker Desktop.exe','explorer.exe','igfxEM.exe','mongod.exe','msedgewebview2.exe','obs64.exe','OneDrive.Sync.Service.exe','openvpnserv.exe','putty.exe','rundll32.exe','SearchApp.exe','sihost.exe','Spotify.exe','spoolsv.exe','steam.exe','taskhostw.exe','Telegram.exe','vmcompute.exe','WinSCP.exe','wireguard.exe']; },
    async apps(){ return ['1cv8.exe','chrome.exe','Code.exe','Discord.exe','Docker Desktop.exe','msedgewebview2.exe','obs64.exe','putty.exe','Spotify.exe','steam.exe','Telegram.exe','WinSCP.exe','wireguard.exe']; },
    // В превью вместо значков из exe — цветные квадраты с буквой
    async appIcons(names){ const c = ['#2AABEE','#5865F2','#1DB954','#E34F26','#0078D4','#F5B971','#3DDC84','#C792EA'];
      return Object.fromEntries(names.filter(n=>!/^(ctfmon|dllhost|rundll32|sihost|spoolsv|taskhostw|aggregatorhost)/i.test(n)).map((n,i)=>[n.toLowerCase(), 'data:image/svg+xml,' + encodeURIComponent(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="7" fill="${c[i%c.length]}"/><text x="16" y="22" font-family="Segoe UI,Arial" font-size="17" font-weight="700" fill="#fff" text-anchor="middle">${n[0].toUpperCase()}</text></svg>`)])); },
    async autostart(){ return true; },
    async setAutostart(){},
    async version(){ return '0.5.0'; },
    async releaseNotes(){ await new Promise(r=>setTimeout(r,500)); return ['Один exe вместо трёх файлов', 'Программа в «Параметры → Приложения»', 'Новое имя: CrossWay']; },
  };
}
