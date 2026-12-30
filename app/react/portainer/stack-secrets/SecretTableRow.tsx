import { flexRender, Row, TableOptions } from '@tanstack/react-table';

// Provider and secret editors operate on one resource at a time.
export function singleSelection<T>(options: TableOptions<T>): TableOptions<T> {
  return {
    ...options,
    enableMultiRowSelection: false,
    columns: options.columns.map((column) =>
      column.id === 'select'
        ? { ...column, id: column.id, header: () => null }
        : column
    ),
  };
}

// Preserve column labels when the table collapses into stacked rows.
export function SecretTableRow<T extends object>({ row }: { row: Row<T> }) {
  return (
    <tr>
      {row.getVisibleCells().map((cell) => {
        const { header } = cell.column.columnDef;
        return (
          <td
            key={cell.id}
            data-label={typeof header === 'string' ? header : undefined}
          >
            {flexRender(cell.column.columnDef.cell, cell.getContext())}
          </td>
        );
      })}
    </tr>
  );
}
