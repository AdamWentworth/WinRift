import { useState } from 'react';
import { STAT_PERK_ROWS, statPerkImageUrl, statPerkLabel } from '../../lib/staticData';

type Props = {
  selectedIds: number[];
  className?: string;
};

export function StatShardGrid({ selectedIds, className = '' }: Props) {
  const classes = ['stat-shard-grid', className].filter(Boolean).join(' ');
  return (
    <div className={classes}>
      <span className="stat-shard-grid-title">Stat Shards</span>
      {STAT_PERK_ROWS.map((row, rowIndex) => {
        const selectedId = selectedIds[rowIndex];
        const options: readonly number[] = row.options;
        const visible = selectedId && !options.includes(selectedId) ? [selectedId] : options;
        return (
          <div className="stat-shard-row" key={row.key}>
            <em>{row.label}</em>
            <div>
              {visible.map((option) => (
                <StatShardIcon key={`${row.key}-${option}`} id={option} selected={option === selectedId} />
              ))}
            </div>
          </div>
        );
      })}
    </div>
  );
}

function StatShardIcon({ id, selected }: { id: number; selected?: boolean }) {
  const [failed, setFailed] = useState(false);
  const label = statPerkLabel(id);
  const src = statPerkImageUrl(id);
  return (
    <span className={selected ? 'stat-shard-icon selected' : 'stat-shard-icon'} title={selected ? `${label} selected` : label}>
      {src && !failed ? <img src={src} alt={label} onError={() => setFailed(true)} /> : <strong>{id}</strong>}
    </span>
  );
}
