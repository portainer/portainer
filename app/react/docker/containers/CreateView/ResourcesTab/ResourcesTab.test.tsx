import { render, screen } from '@testing-library/react';

import { withTestRouter } from '@/react/test-utils/withRouter';
import { withTestQueryProvider } from '@/react/test-utils/withTestQuery';

import { ResourcesTab } from './ResourcesTab';
import { getDefaultViewModel } from './toViewModel';

vi.mock('@/react/hooks/useEnvironmentId', () => ({
  useEnvironmentId: () => 1,
}));

describe('ResourcesTab', () => {
  it('shows the GPU fieldset only when device mapping is allowed', async () => {
    const TestComponent = withTestRouter(
      withTestQueryProvider(ResourcesTabWithDefaults),
      { route: 'root', stateConfig: [{ name: 'root', url: '/' }] }
    );
    const { rerender } = render(<TestComponent isDevicesFieldVisible />);

    expect(await screen.findByText('Enable GPU')).toBeVisible();

    rerender(<TestComponent isDevicesFieldVisible={false} />);

    expect(screen.queryByText('Enable GPU')).not.toBeInTheDocument();
  });
});

function ResourcesTabWithDefaults({
  isDevicesFieldVisible,
}: {
  isDevicesFieldVisible: boolean;
}) {
  return (
    <ResourcesTab
      values={getDefaultViewModel()}
      setFieldValue={() => {}}
      allowPrivilegedMode
      isInitFieldVisible
      isDevicesFieldVisible={isDevicesFieldVisible}
      isSysctlFieldVisible
      isSecurityOptFieldVisible
    />
  );
}
