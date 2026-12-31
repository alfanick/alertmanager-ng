// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0
(() => {
  const links = [
    ['alerts', 'Alerts', '#/alerts'],
    ['silences', 'Silences', '#/silences'],
    ['delivery', 'Delivery', 'ng/delivery'],
    ['status', 'Status', 'ui/#/status'],
    ['settings', 'Settings', '#/settings'],
  ];

  // Each UI is served relative to the operator's route prefix. Use ordinary
  // same-tab links so a change of application loads the right document.
  customElements.define('ng-header', class extends HTMLElement {
    static observedAttributes = ['base', 'section'];

    attributeChangedCallback() {
      if (this.isConnected) this.connectedCallback();
    }

    connectedCallback() {
      const base = this.getAttribute('base') === '..' ? '../' : './';
      const section = this.getAttribute('section');
      const current = section === 'config' ? 'status' : section;
      const nav = links.map(([id, title, path]) =>
        `<a target="_self" href="${base}${path}"${id === current ? ' aria-current="page"' : ''}>${title}</a>`
      ).join('');
      this.innerHTML = `<header>
        <a target="_self" class="ng-brand" href="${base}#/alerts">
          <img width="34" height="34" alt="" src="${base}ng/assets/icons/bell.svg">Alertmanager NG
        </a>
        ${section === 'ack' ? '' : `<nav aria-label="Alertmanager">${nav}</nav>`}
        <select data-appearance aria-label="Appearance">
          <option value="system">System</option>
          <option value="light">Light</option>
          <option value="dark">Dark</option>
        </select>
        ${section === 'ack' ? '' : '<a class="ng-docs" href="https://prometheus.io/docs/alerting/alertmanager/" target="_blank" rel="noopener noreferrer">Docs ↗</a>'}
      </header>
        <svg width="0" height="0" aria-hidden="true" class="ng-chart-filter">
          <defs><filter id="ng-lines" color-interpolation-filters="sRGB">
            <feColorMatrix type="saturate" values="1.3"/>
            <feMorphology operator="erode" radius="0.78"/>
            <feGaussianBlur stdDeviation="0.36"/>
            <feComponentTransfer>
              <feFuncR type="linear" slope="2.8" intercept="-1.735"/>
              <feFuncG type="linear" slope="2.8" intercept="-1.735"/>
              <feFuncB type="linear" slope="2.8" intercept="-1.735"/>
            </feComponentTransfer>
          </filter></defs>
        </svg>`;
      this.querySelector('select').value = document.documentElement.dataset.mode || 'system';
    }
  });
})();
