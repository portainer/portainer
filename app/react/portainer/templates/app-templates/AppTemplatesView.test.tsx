import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';

import { server } from '@/setup-tests/server';
import { withTestRouter } from '@/react/test-utils/withRouter';
import { withTestQueryProvider } from '@/react/test-utils/withTestQuery';
import { withUserProvider } from '@/react/test-utils/withUserProvider';

import { AppTemplatesView } from './AppTemplatesView';
import { TemplateType } from './types';
import { TemplateViewModel } from './view-model';

vi.mock('@/react/hooks/useEnvironmentId', () => ({
  useEnvironmentId: () => 1,
}));

vi.mock('./DeployFormWidget/DeployFormWidget', () => ({
  DeployForm: ({
    template,
    unselect,
  }: {
    template: TemplateViewModel;
    unselect: () => void;
  }) => (
    <div data-cy="deploy-form">
      <span>Deploying {template.Title}</span>
      <button type="button" onClick={unselect}>
        Unselect
      </button>
    </div>
  ),
}));

const mockTemplates = [
  {
    id: 1,
    type: TemplateType.Container,
    title: 'Nginx',
    description: 'High performance web server',
    categories: ['webserver'],
    platform: 'linux',
    image: 'nginx:latest',
  },
  {
    id: 2,
    type: TemplateType.Container,
    title: 'Redis',
    description: 'In-memory data structure store',
    categories: ['database'],
    platform: 'linux',
    image: 'redis:latest',
  },
];

function setupHandlers() {
  server.use(
    http.get('/api/templates', () =>
      HttpResponse.json({ version: '3', templates: mockTemplates })
    ),
    http.get('/api/endpoints/1/registries', () => HttpResponse.json([])),
    http.get('/api/endpoints/1/docker/info', () =>
      HttpResponse.json({ Swarm: { NodeID: '', ControlAvailable: false } })
    ),
    http.get('/api/endpoints/1/docker/version', () =>
      HttpResponse.json({ ApiVersion: '1.44' })
    ),
    http.get('/api/endpoints/1', () =>
      HttpResponse.json({ Id: 1, Name: 'local', Type: 1 })
    )
  );
}

function renderComponent() {
  const Wrapped = withTestQueryProvider(
    withUserProvider(
      withTestRouter(AppTemplatesView, {
        route: 'templates',
        stateConfig: [{ name: 'templates', url: '/templates?template' }],
      })
    )
  );

  return render(<Wrapped />);
}

describe('AppTemplatesView', () => {
  it('scrolls to top when selecting and switching templates, and does not scroll when unselecting', async () => {
    setupHandlers();
    const scrollToSpy = vi
      .spyOn(window, 'scrollTo')
      .mockImplementation(() => {});
    const user = userEvent.setup();

    renderComponent();

    const nginxItem = await screen.findByLabelText('Nginx');
    await user.click(nginxItem);

    await waitFor(() => {
      expect(screen.getByText('Deploying Nginx')).toBeVisible();
    });
    expect(scrollToSpy).toHaveBeenCalledTimes(1);
    expect(scrollToSpy).toHaveBeenCalledWith({ top: 0, behavior: 'smooth' });

    const redisItem = screen.getByLabelText('Redis');
    await user.click(redisItem);

    await waitFor(() => {
      expect(screen.getByText('Deploying Redis')).toBeVisible();
    });
    expect(scrollToSpy).toHaveBeenCalledTimes(2);
    expect(scrollToSpy).toHaveBeenLastCalledWith({
      top: 0,
      behavior: 'smooth',
    });

    await user.click(redisItem);
    expect(scrollToSpy).toHaveBeenCalledTimes(3);

    await user.click(screen.getByRole('button', { name: 'Unselect' }));
    await waitFor(() => {
      expect(screen.queryByTestId('deploy-form')).not.toBeInTheDocument();
    });
    expect(scrollToSpy).toHaveBeenCalledTimes(3);
  });
});
