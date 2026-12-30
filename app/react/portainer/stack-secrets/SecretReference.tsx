import { Check, Copy } from 'lucide-react';

import { Button } from '@@/buttons';
import { useCopy } from '@@/buttons/CopyButton/useCopy';

export function SecretReference({ reference }: { reference: string }) {
  const { handleCopy, copiedSuccessfully } = useCopy(reference);
  return (
    <div className="flex min-w-[9rem] items-center gap-1">
      <span className="min-w-0 [overflow-wrap:anywhere]">{reference}</span>
      <Button
        icon={copiedSuccessfully ? Check : Copy}
        color="link"
        size="xsmall"
        className="shrink-0"
        aria-label={`Copy reference ${reference}`}
        title={copiedSuccessfully ? 'Copied' : 'Copy reference'}
        onClick={handleCopy}
        data-cy="secret-copy-reference"
      />
    </div>
  );
}
