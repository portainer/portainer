import { render, screen, waitFor } from '@testing-library/react';
import { http, HttpResponse } from 'msw';

import { withTestQueryProvider } from '@/react/test-utils/withTestQuery';
import { withTestRouter } from '@/react/test-utils/withRouter';
import { withUserProvider } from '@/react/test-utils/withUserProvider';
import { server } from '@/setup-tests/server';
import { suppressConsoleLogs } from '@/setup-tests/suppress-console';

import { SourcesSummary } from '../queries/useSourcesSummary';

import { ListView } from './ListView';

const EMPTY_SUMMARY: SourcesSummary = {
  healthy: 0,
  error: 0,
  syncing: 0,
  paused: 0,
  unknown: 0,
};

function renderComponent(getSummary: () => Response | Promise<Response>) {
  server.use(
    http.get('/api/gitops/sources/summary', getSummary),
    http.get('/api/gitops/sources', () =>
      HttpResponse.json([], {
        headers: { 'x-total-count': '0', 'x-total-available': '0' },
      })
    )
  );

  const Wrapped = withUserProvider(
    withTestQueryProvider(
      withTestRouter(() => null, {
        route: 'sources',
        stateConfig: [
          { name: 'sources', url: '/sources', component: ListView },
          { name: 'sources.new', url: '/new' },
        ],
      })
    )
  );

  return render(<Wrapped />);
}

describe('Sources ListView', () => {
  it('shows the loading placeholder, then a zero total when no sources exist', async () => {
    let releaseSummary: (() => void) | undefined;
    const summaryReleased = new Promise<void>((resolve) => {
      releaseSummary = resolve;
    });
    renderComponent(async () => {
      await summaryReleased;
      return HttpResponse.json(EMPTY_SUMMARY);
    });

    expect(
      await screen.findByTestId('status-summary-bar-total-loading')
    ).toBeInTheDocument();
    expect(
      screen.getByTestId('status-summary-bar-total')
    ).not.toHaveTextContent('0');

    releaseSummary?.();

    await waitFor(() =>
      expect(screen.getByTestId('status-summary-bar-total')).toHaveTextContent(
        '0'
      )
    );
    expect(
      screen.queryByTestId('status-summary-bar-total-loading')
    ).not.toBeInTheDocument();
  });

  it('shows the status summary bar when sources exist', async () => {
    renderComponent(() => HttpResponse.json({ ...EMPTY_SUMMARY, healthy: 2 }));

    expect(await screen.findByTestId('status-summary-bar')).toBeVisible();
  });

  it('shows no zero total when the summary fails to load', async () => {
    const restoreConsole = suppressConsoleLogs();
    renderComponent(() =>
      HttpResponse.json({ message: 'summary failed' }, { status: 500 })
    );

    expect(await screen.findByText('No sources found')).toBeVisible();
    await waitFor(() =>
      expect(
        screen.queryByTestId('status-summary-bar-total')
      ).not.toBeInTheDocument()
    );
    expect(screen.queryByTestId('status-summary-bar')).not.toBeInTheDocument();

    restoreConsole();
  });
});
