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
      openGitHub: () => fn('OpenGitHub'),
      openLogs: () => fn('OpenLogs'),
      saveLogs: () => fn('SaveLogs'),
      processes: () => fn('Processes'),
      apps: () => fn('Apps'),
      appIcons: names => fn('AppIcons', names),
      autostart: () => fn('Autostart'),
      setAutostart: v => fn('SetAutostart', v),
      version: () => fn('Version'),
      releaseNotes: v => fn('ReleaseNotes', v),
    });
  } catch {
    Object.assign(backend, window.XRAY_MOCK || (await import('./mock.js')).makeMock());
  }
}
