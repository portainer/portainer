import { PropsWithChildren, ReactNode } from 'react';

import { Widget } from '@@/Widget';

interface Props {
  title: string;
  icon: ReactNode;
}

export function SecretEditor({
  title,
  icon,
  children,
}: PropsWithChildren<Props>) {
  return (
    <div className="mx-4">
      <Widget>
        <Widget.Title title={title} icon={icon} />
        <Widget.Body>
          <div className="max-w-4xl">{children}</div>
        </Widget.Body>
      </Widget>
    </div>
  );
}
