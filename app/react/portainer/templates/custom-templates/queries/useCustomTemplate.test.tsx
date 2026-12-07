import { http, HttpResponse } from 'msw';
import { waitFor } from '@testing-library/react';
import { renderHook } from '@testing-library/react-hooks';

import { server } from '@/setup-tests/server';
import { withTestQueryProvider } from '@/react/test-utils/withTestQuery';
import { StackType } from '@/react/common/stacks/types';

import { CustomTemplate } from '../types';

import { getCustomTemplate } from './useCustomTemplate';
import { useCustomTemplates } from './useCustomTemplates';

const variables = [
  {
    name: 'image',
    label: 'Image',
    description: 'Image name',
    defaultValue: 'nginx:latest',
  },
];

const baseTemplate: CustomTemplate = {
  Id: 1,
  Title: 'template',
  Description: 'description',
  ProjectPath: '/data/custom_templates/1',
  EntryPoint: 'docker-compose.yml',
  CreatedByUserId: 1,
  Note: '',
  Platform: 1,
  Logo: '',
  Type: StackType.DockerCompose,
  Variables: variables,
  IsComposeFormat: false,
  EdgeTemplate: false,
};

// templates created through the API without Variables are returned with "Variables": null
const nullVariablesTemplate = { ...baseTemplate, Id: 2, Variables: null };

test('getCustomTemplate defaults null Variables to an empty list', async () => {
  server.use(
    http.get('/api/custom_templates/2', () =>
      HttpResponse.json(nullVariablesTemplate)
    )
  );

  const template = await getCustomTemplate(2);

  expect(template.Variables).toEqual([]);
});

test('getCustomTemplate keeps the template Variables when they are set', async () => {
  server.use(
    http.get('/api/custom_templates/1', () => HttpResponse.json(baseTemplate))
  );

  const template = await getCustomTemplate(1);

  expect(template.Variables).toEqual(variables);
});

test('useCustomTemplates defaults null Variables to an empty list', async () => {
  server.use(
    http.get('/api/custom_templates', () =>
      HttpResponse.json([baseTemplate, nullVariablesTemplate])
    )
  );

  const { result } = renderHook(() => useCustomTemplates(), {
    wrapper: withTestQueryProvider(({ children }) => <>{children}</>),
  });

  await waitFor(() => expect(result.current.isSuccess).toBe(true));

  expect(result.current.data?.map((t) => t.Variables)).toEqual([variables, []]);
});
