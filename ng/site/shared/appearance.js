'use strict';
(() => {
  const key = 'alertmanager-ng.appearance';
  const system = matchMedia('(prefers-color-scheme: dark)');
  const root = document.documentElement;
  let mode = 'system';
  function apply(value) {
    mode = ['light', 'dark'].includes(value) ? value : 'system';
    root.dataset.mode = mode;
    root.dataset.theme = mode === 'system' ? (system.matches ? 'dark' : 'light') : mode;
    document.querySelectorAll('[data-appearance]').forEach(control => { control.value = mode; });
    document.querySelectorAll('[data-mode-button]').forEach(button => {
      button.setAttribute('aria-pressed', String(mode === button.dataset.modeButton));
    });
  }
  window.chooseAppearance = value => {
    apply(value);
    try { localStorage.setItem(key, mode); } catch {}
  };
  try { mode = localStorage.getItem(key); } catch {}
  apply(mode);
  // Elm mounts settings on navigation without a page reload.
  const syncPicker = () => apply(mode);
  window.addEventListener('hashchange', () => requestAnimationFrame(syncPicker));
  window.addEventListener('DOMContentLoaded', syncPicker);
  system.addEventListener('change', () => apply(mode));
  window.addEventListener('storage', e => { if (e.key === key || e.key === null) apply(e.newValue); });
  window.addEventListener('pageshow', () => {
    try { apply(localStorage.getItem(key) || mode); } catch { apply(mode); }
  });
  document.addEventListener('change', e => {
    if (e.target.matches('[data-appearance]')) window.chooseAppearance(e.target.value);
  });
  document.addEventListener('click', e => {
    const button = e.target.closest('[data-mode-button]');
    if (button) window.chooseAppearance(button.dataset.modeButton);
  });
})();
