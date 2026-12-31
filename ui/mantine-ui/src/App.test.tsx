// Modified by Alertmanager NG to exercise the shared header and cross-UI routes.
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import App, { operationalURL } from './App';

vi.mock('./pages/Status.page', () => ({ StatusPage: () => <p>Runtime details</p> }));
vi.mock('./pages/Config.page', () => ({ ConfigPage: () => <p>Active YAML</p> }));

afterEach(() => {
  window.location.hash = '';
  delete document.documentElement.dataset.theme;
});

describe('App routing', () => {
  it.each([
    ['/ui/', '/#/alerts'],
    ['/ui/#/alerts', '/#/alerts'],
    ['/am/ui/#/silences', '/am/#/silences'],
    ['/a/b/ui/#/silences/abc/edit?filter=x%2Fy', '/a/b/#/silences/abc/edit?filter=x%2Fy'],
    [
      '/a/b/ui/?view=1#/alerts?filter=a%3D%22b%22&filter=c%2Bd',
      '/a/b/?view=1#/alerts?filter=a%3D%22b%22&filter=c%2Bd',
    ],
    ['/am/ui/#//other.test', '/am/#/alerts'],
  ])('keeps the route prefix and filters when opening %s', (source, expected) => {
    const origin = 'https://example.test';
    expect(operationalURL(new URL(source, origin))).toBe(origin + expected);
  });

  it('switches between live views while keeping one shared header', async () => {
    window.location.hash = '#/status';
    const user = userEvent.setup();
    const { container } = render(<App />);
    expect(screen.getByText('Runtime details')).toBeInTheDocument();
    expect(document.title).toBe('Status · Alertmanager NG');
    expect(container.querySelector('ng-header')).toHaveAttribute('section', 'status');
    expect(container.querySelector('ng-header')).toHaveAttribute('base', '..');
    expect(screen.getByRole('link', { name: 'Runtime & build' })).toHaveAttribute(
      'aria-current',
      'page'
    );
    await user.click(screen.getByRole('link', { name: 'Configuration' }));
    expect(await screen.findByText('Active YAML')).toBeInTheDocument();
    expect(container.querySelectorAll('ng-header')).toHaveLength(1);
    expect(container.querySelector('ng-header')).toHaveAttribute('section', 'config');
    expect(screen.getByRole('link', { name: 'Configuration' })).toHaveAttribute(
      'aria-current',
      'page'
    );
  });

  it('mirrors the shared theme when it changes', async () => {
    window.location.hash = '#/config';
    document.documentElement.dataset.theme = 'dark';
    render(<App />);
    expect(document.documentElement).toHaveAttribute('data-mantine-color-scheme', 'dark');
    document.documentElement.dataset.theme = 'light';
    await waitFor(() =>
      expect(document.documentElement).toHaveAttribute('data-mantine-color-scheme', 'light')
    );
  });
});
