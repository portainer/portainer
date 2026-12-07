import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {
  flexRender,
  getCoreRowModel,
  useReactTable,
} from '@tanstack/react-table';

import { createMockEnvironment } from '@/react-tools/test-mocks';

import { StatusType } from '../../types';

import { columns } from './columns';
import { EdgeStackEnvironment } from './types';

const LONG_ERROR =
  'failed to wait for status: context deadline exceeded: ImagePullBackOff: Back-off pulling image "nginx:1.29-missing": not found';

afterEach(() => vi.restoreAllMocks());

describe('Edge Stack environments columns', () => {
  it('clamps a long error to two lines and shows the rest on Show more', async () => {
    // jsdom has no layout, so report the error text as overflowing
    vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockReturnValue(120);
    vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(40);
    const user = userEvent.setup();
    renderErrorCell(LONG_ERROR);

    const error = screen.getByText(LONG_ERROR);
    expect(error).toHaveClass('line-clamp-[2]');

    await user.click(screen.getByRole('button', { name: 'Show more' }));

    expect(error).not.toHaveClass('line-clamp-[2]');
    expect(screen.getByRole('button', { name: 'Show less' })).toHaveAttribute(
      'aria-expanded',
      'true'
    );
  });

  it('shows a short error without Show more', () => {
    renderErrorCell('not found');

    expect(screen.getByText('not found')).toBeVisible();
    expect(
      screen.queryByRole('button', { name: 'Show more' })
    ).not.toBeInTheDocument();
  });
});

function renderErrorCell(error: string) {
  const environment: EdgeStackEnvironment = {
    ...createMockEnvironment(),
    TargetFileVersion: '1',
    GitConfigURL: '',
    TargetCommitHash: '',
    StackStatus: {
      EndpointID: 1,
      Status: [{ Type: StatusType.Error, Error: error, Time: 0 }],
    },
  };

  return render(<CellsTable environment={environment} />);
}

function CellsTable({ environment }: { environment: EdgeStackEnvironment }) {
  const table = useReactTable({
    data: [environment],
    columns: columns.filter((c) => c.id === 'error'),
    getCoreRowModel: getCoreRowModel(),
  });

  return (
    <table>
      <tbody>
        {table.getRowModel().rows.map((row) => (
          <tr key={row.id}>
            {row.getVisibleCells().map((cell) => (
              <td key={cell.id}>
                {flexRender(cell.column.columnDef.cell, cell.getContext())}
              </td>
            ))}
          </tr>
        ))}
      </tbody>
    </table>
  );
}
