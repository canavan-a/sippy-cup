// The number picker in the top bar: the picked line's label and number
// ("Work · (518) 555-0142 ▾"), or "All numbers". Tap for a menu of every
// line with its status and unread count. With one line it's just a label.
import React, {useState} from 'react';
import {Pressable, StyleSheet, Text, View} from 'react-native';

import {formatNumber} from '../format';
import {ALL, selectLine, useSelectedLine} from '../lines';
import {useStore} from '../store';
import {useTheme} from '../theme';
import {Icon} from './Icon';
import {OfflineDot, Sheet, SheetRow} from './ui';

export default function LineSelect(): React.JSX.Element | null {
  const t = useTheme();
  const lines = useStore(s => s.lines);
  const threads = useStore(s => s.threads);
  const connected = useStore(s => s.connected);
  const selected = useSelectedLine();
  const [open, setOpen] = useState(false);
  if (!lines.length) return null;

  const many = lines.length > 1;
  const unread = (id: string) => threads.reduce((n, th) => n + (id === ALL || th.line === id ? th.unread : 0), 0);
  // With one line there's nothing to pick between: show that line, not "All numbers".
  const cur = many ? lines.find(l => l.id === selected) : lines[0];
  // Unread on the numbers not in view: a dot on the picker says "look elsewhere".
  const elsewhere = selected !== ALL && unread(ALL) > unread(selected);

  // The number is the headline; its name (or "All numbers") a small label over it.
  const number = cur ? formatNumber(cur.id) : 'All numbers';
  const label = cur ? cur.name : many ? `${lines.length} numbers` : '';
  // Offline marker: this line, or (All) any line.
  const worst = cur ? cur.status : lines.find(l => l.status !== 'registered')?.status ?? 'registered';

  const Count = ({n, on}: {n: number; on?: boolean}) =>
    n ? (
      <View style={[styles.count, {backgroundColor: on ? t.primary : t.surfaceAlt}]}>
        <Text style={[styles.countText, {color: on ? t.primaryText : t.text}]}>{n > 99 ? '99+' : n}</Text>
      </View>
    ) : null;

  return (
    <>
      <Pressable
        disabled={!many}
        onPress={() => setOpen(true)}
        accessibilityRole="button"
        accessibilityLabel={`Number: ${label ? label + ', ' : ''}${number}${many ? ', change' : ''}`}
        style={({pressed}) => [styles.box, pressed && {backgroundColor: t.surfaceAlt}]}>
        <View style={styles.text}>
          {label ? (
            <Text style={[styles.sub, {color: t.textMuted}]} numberOfLines={1}>
              {label}
            </Text>
          ) : null}
          <View style={styles.top}>
            <OfflineDot status={worst} connected={connected} />
            <Text style={[styles.number, {color: t.text}]} numberOfLines={1}>
              {number}
            </Text>
            {many ? <Icon name="chevron-down" size={18} color={t.textMuted} /> : null}
            {elsewhere ? <View style={[styles.elsewhere, {backgroundColor: t.primary}]} /> : null}
          </View>
        </View>
      </Pressable>
      <Sheet visible={open} onClose={() => setOpen(false)} title="Show which number?">
        <SheetRow
          label="All numbers"
          detail={`${lines.length} numbers together`}
          onPress={() => {
            selectLine(ALL);
            setOpen(false);
          }}
          right={
            <View style={styles.right}>
              <Count n={unread(ALL)} />
              {selected === ALL ? <Icon name="check" size={18} color={t.primary} /> : <View style={styles.checkSpace} />}
            </View>
          }
        />
        {lines.map(l => (
          <SheetRow
            key={l.id}
            label={l.name || formatNumber(l.id)}
            detail={l.name ? formatNumber(l.id) : undefined}
            onPress={() => {
              selectLine(l.id);
              setOpen(false);
            }}
            right={
              <View style={styles.right}>
                <Count n={unread(l.id)} />
                <OfflineDot status={l.status} connected={connected} />
                {selected === l.id ? <Icon name="check" size={18} color={t.primary} /> : <View style={styles.checkSpace} />}
              </View>
            }
          />
        ))}
      </Sheet>
    </>
  );
}

const styles = StyleSheet.create({
  box: {borderRadius: 10, paddingVertical: 3, paddingHorizontal: 10, minWidth: 0, flexShrink: 1},
  text: {minWidth: 0, flexShrink: 1, alignItems: 'center'},
  top: {flexDirection: 'row', alignItems: 'center', gap: 6},
  number: {fontSize: 18, fontWeight: '800', letterSpacing: 0.2, flexShrink: 1, fontVariant: ['tabular-nums']},
  sub: {fontSize: 11, fontWeight: '600', letterSpacing: 0.6, textTransform: 'uppercase'},
  elsewhere: {width: 8, height: 8, borderRadius: 4, marginLeft: -4, marginTop: -10},
  right: {flexDirection: 'row', alignItems: 'center', gap: 10},
  checkSpace: {width: 18},
  count: {minWidth: 20, height: 20, borderRadius: 10, paddingHorizontal: 6, alignItems: 'center', justifyContent: 'center'},
  countText: {fontSize: 11, fontWeight: '800'},
});
