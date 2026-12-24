// Our numbers ("lines"), as the screens show them.
import {Line} from './api';
import {formatNumber} from './format';
import {settingsStore, useSettings} from './settings';
import {useStore} from './store';

/** "Work", or the number when the line has no name. */
export function lineName(lines: Line[], id: string): string {
  const l = lines.find(x => x.id === id);
  return l?.name || formatNumber(id);
}

export const ALL = 'all';

/**
 * The number picked in the chips: one line's id, or ALL. A pick of a line
 * the server no longer has falls back to ALL.
 */
export function useSelectedLine(): string {
  const {line} = useSettings();
  const lines = useStore(s => s.lines);
  if (line !== ALL && lines.length && !lines.some(l => l.id === line)) return ALL;
  return lines.length > 1 ? line : ALL;
}

export function selectLine(id: string) {
  void settingsStore.update({line: id});
}

/**
 * The line a new text or call goes from: the picked one, else the first.
 */
export function useSendingLine(): string {
  const sel = useSelectedLine();
  const lines = useStore(s => s.lines);
  return sel !== ALL ? sel : lines[0]?.id ?? '';
}
