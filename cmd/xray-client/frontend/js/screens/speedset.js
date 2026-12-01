// Настройки «Качества»: оценка серверов, тест скорости, автопроверка, плановая проверка.
// Живут в «Настройках»; замеры и тест — на карточках сервера и подписки в «Источниках».
import {agoMs, isQ, sw} from '../ui.js';

const seg = (key, vals, cur, fmt) => `<div class="seg qs">${vals.map(v=>`<button data-qset="${key}:${v}" aria-pressed="${cur===v}">${fmt(v)}</button>`).join('')}</div>`;
const step = (key, label, v, unit, d, lo, hi) => `<div class="stp"><span class="grow">${label}</span><button class="ib2" data-qset="${key}:${v-d}" ${v-d<lo?'disabled':''} aria-label="Меньше">−</button><b>${v} ${unit}</b><button class="ib2" data-qset="${key}:${v+d}" ${v+d>hi?'disabled':''} aria-label="Больше">+</button></div>`;

// «Оценка серверов»: метрика и шкала качества
export function metricPage(st){
  const s = st.settings, q = isQ(st);
  const isDef = s.qSpeedMax===50 && s.qPingFull===50 && s.qPingZero===500;
  return `<div class="card list">
   <div class="it col"><div class="seg"><button data-metric="latency" aria-pressed="${!q}">Задержка</button><button data-metric="quality" aria-pressed="${q}">Качество</button></div>
    <div class="mt">${q ? 'Оценка 0–100: скорость 50 баллов, пинг 30, стабильность 20. Без замера скорости за сутки оценка неполная («≈», максимум 50). Служба переходит на другой сервер, если он лучше на 10 баллов.'
      : 'Только пинг, без расхода трафика. Тест скорости можно запустить вручную на карточке сервера или подписки в «Источниках».'}</div></div>
  ${q ? `<div class="it col"><div class="row"><div class="grow"><div class="n2">Шкала качества</div><div class="mt">С какой скорости и пинга сервер получает полный балл</div></div><button class="lnk" data-act="qReset" ${isDef?'disabled':''}>Сбросить</button></div>
    ${step('qSpeedMax','Скорость — полный балл от', s.qSpeedMax, 'Мбит/с', 10, 10, 500)}
    ${step('qPingFull','Пинг — полный балл до', s.qPingFull, 'мс', 10, 10, Math.min(300, s.qPingZero-50))}
    ${step('qPingZero','Пинг — ноль баллов от', s.qPingZero, 'мс', 50, s.qPingFull+50, 2000)}</div>` : ''}
  </div>`;
}

// «Тест и автопроверка скорости»: пакет, автопроверка, плановая проверка
export function speedPage(st){
  const s = st.settings;
  const q = isQ(st), n = st.servers.filter(x=>!x.off && !x.noSpeed).length;
  const last = s.sweepLastAt && !s.sweepLastAt.startsWith('0001') ? new Date(s.sweepLastAt).getTime() : 0;
  const next = last + s.sweepHours*3600000;
  const sweepLine = !q ? 'Работает только в режиме «Качество»' : !s.sweep ? 'Выключено'
    : (last ? 'Последняя ' + agoMs(last) + ' · ' : '') + (next > Date.now() ? 'следующая ≈ ' + new Date(next).toLocaleTimeString('ru-RU',{hour:'2-digit',minute:'2-digit'}) : 'при первом простое')
      + ` · ≈ ${n*s.speedTestMb} МБ за раз`;
  return `<div class="card list"><div class="it col"><div class="row"><div class="grow"><div class="n2">Пакет теста скорости</div><div class="mt">Больше пакет — точнее замер и больше трафика</div></div></div>${seg('speedTestMb', [1,5,10,25], s.speedTestMb, v=>v+' МБ')}</div>
  <div class="it col"><div class="row"><div class="grow"><div class="n2">Автопроверка скорости</div><div class="mt">${q ? 'Если текущий сервер медленный или «завис» (отвечает на пинг, но данные не идут), служба сразу ищет замену и переключает новые соединения. Открытые, в том числе PuTTY, остаются' : 'Работает только в режиме «Качество»'}</div></div>${q ? sw('autoCheck', s.autoCheck, 'Автопроверка') : '<button class="sw" disabled aria-checked="false" aria-label="Автопроверка"></button>'}</div>
    ${q && s.autoCheck ? `<div class="mt">Считать медленным, если ниже</div>${seg('slowMbps', [1,2,5,10], s.slowMbps, v=>v+' Мбит/с')}
    <ol class="how"><li>Идёт загрузка и скорость хорошая — ничего не делаем</li><li>Трафика нет — лёгкая проверка 150 КБ раз в 30 с (≈ 430 МБ в сутки)</li><li class="w">Медленно или «заморозка» — сервер, недавно замеренный быстрее порога, берём без тестов, иначе меряем до 6 кандидатов</li><li class="w">Первый быстрее порога — переключаемся. Никто не дотянул — берём лучшего, если он в 1,5 раза быстрее текущего</li></ol>
    <div class="mt dim">Замер свежий 10 минут — повторно не меряем · в «Приоритете» замена ищется в том же блоке · подписки с запретом теста не проверяются · в режиме «Вручную» не работает. Переключения видны в «Статистике».</div>` : ''}</div>
  <div class="it col"><div class="row"><div class="grow"><div class="n2">Плановая проверка всех серверов</div><div class="mt">${sweepLine}</div></div>${q ? sw('sweep', s.sweep, 'Плановая проверка') : '<button class="sw" disabled aria-checked="false" aria-label="Плановая проверка"></button>'}</div>
    ${q && s.sweep ? `<div class="mt">Чтобы оценка всех серверов была полной. Только при простое: начали качать — проверка уступает и продолжится позже</div>${seg('sweepHours', [3,6,9,12], s.sweepHours, v=>'раз в '+v+' ч')}<div class="row"><button class="btn o s" data-act="speedAll" ${st.state!=='on'||st.speed?'disabled':''}>${st.speed?'Идёт проверка: '+(st.speed.index+1)+' из '+st.speed.ids.length:'Проверить сейчас'}</button><span class="mt">${st.state==='on'?'все серверы, ≈ '+n*s.speedTestMb+' МБ':'сначала подключитесь'}</span></div>` : ''}</div></div>`;
}

// Строка в списке разделов
export function metricSub(st){
  const s = st.settings;
  return isQ(st) ? `Качество · ${s.qSpeedMax} Мбит/с · ${s.qPingFull}–${s.qPingZero} мс` : 'Задержка · только пинг';
}
export function speedSub(st){
  const s = st.settings, q = isQ(st);
  return `Пакет ${s.speedTestMb} МБ · ` + (!q ? 'автопроверка в режиме «Качество»' : s.autoCheck ? 'автопроверка вкл' : 'автопроверка выкл') + (q && s.sweep ? ` · обход раз в ${s.sweepHours} ч` : '');
}
