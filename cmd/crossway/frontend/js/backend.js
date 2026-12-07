// Связь с программой: в Wails — App.Call → служба; в превью — пример данных из mock.js
export const backend = {};

export async function initBackend(){
  try {
    if (!/wails/.test(location.host)) throw 0;
    const {Call} = await import('/wails/runtime.js');
    const fn = (m, ...a) => Call.ByName('main.App.' + m, ...a);
    Object.assign(backend, {
      call: async (method, params) => JSON.parse(await fn('Call', method, params === undefined ? '' : JSON.stringify(params)) || 'null'),
      installService: () => fn('InstallService'),
      openLogs: () => fn('OpenLogs'),
      saveLogs: () => fn('SaveLogs'),
      processes: () => fn('Processes'),
      apps: () => fn('Apps'),
      autostart: () => fn('Autostart'),
      setAutostart: v => fn('SetAutostart', v),
      version: () => fn('Version'),
      restartWindow: () => fn('RestartWindow'),
      mode: () => fn('Mode'),
      setup: desktop => fn('Setup', desktop),
      remove: purge => fn('Remove', purge),
      progress: () => fn('Progress'),
      legacyRunning: () => fn('LegacyRunning'),
      openInstalled: toast => fn('OpenInstalled', toast),
      quit: () => fn('Quit'),
      showFile: p => fn('ShowFile', p),
      releaseNotes: v => fn('ReleaseNotes', v),
    });
  } catch {
    Object.assign(backend, window.XRAY_MOCK || (await import('./mock.js')).makeMock());
  }
}
