// Modified by Alertmanager NG for the runtime and build summaries.
import type { ReactNode } from 'react';

export default function InfoPageCard({
  children,
  title,
  icon,
}: {
  children: ReactNode;
  title: string;
  icon: string;
}) {
  return (
    <section className="status-panel">
      <h2>
        <img src={`../ng/assets/icons/${icon}.svg`} width="40" height="40" alt="" />
        {title}
      </h2>
      <table>
        <tbody>{children}</tbody>
      </table>
    </section>
  );
}
