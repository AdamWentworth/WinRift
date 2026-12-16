import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, expect, it } from 'vitest';
import { parseRuneSignature } from '../../lib/staticData';
import { StatShardGrid } from './StatShardDisplay';

afterEach(cleanup);

it('keeps shard positions and shows a selected ID outside the known row', () => {
  const { statPerks } = parseRuneSignature('8000|8200|8005|0-5999-5013');
  expect(statPerks).toEqual([0, 5999, 5013]);
  const { container } = render(<StatShardGrid selectedIds={statPerks} />);
  const rows = container.querySelectorAll<HTMLElement>('.stat-shard-row');
  expect(rows[0].querySelector('.selected')).toBeNull();
  expect(within(rows[1]).getByText('5999').parentElement).toHaveClass('selected');
  expect(within(rows[2]).getByTitle('Tenacity selected')).toBeInTheDocument();
});

it('keeps moved shards visible and falls back to their ID if artwork fails', () => {
  render(<StatShardGrid selectedIds={[5010, 5008, 5011]} />);
  const selected = screen.getByTitle('Move Speed selected');
  fireEvent.error(within(selected).getByAltText('Move Speed'));
  expect(selected).toHaveTextContent('5010');
});
