// Modified by Alertmanager NG to use the common navigation and status tabs.
import { createElement } from 'react';

import { NavLink } from 'react-router-dom';

export function Header({ section }: { section: 'status' | 'config' }) {
  const config = section === 'config';
  const title = config ? 'Configuration' : 'Status';
  return (
    <>
      <title>{`${title} · Alertmanager NG`}</title>
      {createElement('ng-header', { key: section, section, base: '..' })}
      <header className="status-hero">
        <img
          src={`../ng/assets/icons/${config ? 'config' : 'pulse'}.svg`}
          alt=""
          width="104"
          height="104"
        />
        <div>
          <p>Alertmanager NG</p>
          <h1>{title}</h1>
          <p>
            {config
              ? 'Inspect the active routing tree, notification chains and receivers.'
              : 'Check the running version, start time and cluster membership.'}
          </p>
        </div>
      </header>
      <nav className="status-tabs" aria-label="Status">
        <NavLink to="/status">Runtime &amp; build</NavLink>
        <NavLink to="/config">Configuration</NavLink>
      </nav>
    </>
  );
}
