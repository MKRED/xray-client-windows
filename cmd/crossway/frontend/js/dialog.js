// Диалоги и буфер обмена. Диалог живёт вне #main, чтобы опрос состояния не стирал ввод
import {act} from './state.js';
import {$, esc, toast} from './ui.js';

export let dlgOk = null;
export function dialog({title, fields=[], text='', ok='Сохранить', danger=false}, onOk){
  dlgOk = onOk;
  $('ov').innerHTML = `<div class="dlg" role="dialog" aria-modal="true"><h3>${esc(title)}</h3>${text?`<div class="mt">${esc(text)}</div>`:''}
    ${fields.map((f,i)=>f.area?`<textarea class="f ${f.cls||''}" id="df${i}" placeholder="${esc(f.ph)}" spellcheck="false">${esc(f.v||'')}</textarea>`:`<input class="f" id="df${i}" placeholder="${esc(f.ph)}" value="${esc(f.v||'')}" spellcheck="false">`).join('')}
    ${fields.some(f=>f.hint)?`<div class="mt">${esc(fields.find(f=>f.hint).hint)}</div>`:''}
    <div class="btns"><button class="btn o" data-dlg="0">Отмена</button><button class="btn ${danger?'dd':''}" data-dlg="1">${esc(ok)}</button></div></div>`;
  $('ov').hidden = false;
  $('df0')?.focus();
}
export function closeDlg(){ $('ov').hidden = true; $('ov').innerHTML = ''; dlgOk = null; }
export async function dlgSubmit(){
  if ($('ov').querySelector('[data-dlg="1"]:disabled')) return;
  const vals = [...$('ov').querySelectorAll('.f')].map(x=>x.value);
  const f = dlgOk; closeDlg();
  // Обработчик уже идёт в очереди действий: внутри него нельзя вызывать act или saveSettings
  if (f) await act(null, ()=>f(vals));
}
export async function clip(){
  try { return await navigator.clipboard.readText(); } catch {}
  try { const {Clipboard} = await import('/wails/runtime.js'); return await Clipboard.Text(); } catch {}
  return '';
}
export async function copy(text, msg){
  try { await navigator.clipboard.writeText(text); toast(msg); return; } catch {}
  try { const {Clipboard} = await import('/wails/runtime.js'); await Clipboard.SetText(text); toast(msg); } catch { toast('Не удалось скопировать'); }
}
