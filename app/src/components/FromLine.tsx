// "From: Work (518) 555-0142 ▾": which of our numbers a new text or call
// goes out on. Tap to pick another. Nothing to pick with one line.
import React, {useState} from 'react';
import {Pressable, StyleSheet, Text, View} from 'react-native';

import {formatNumber} from '../format';
import {useStore} from '../store';
import {useTheme} from '../theme';
import {Icon} from './Icon';
import {OfflineDot, Sheet, SheetRow} from './ui';

export default function FromLine({line, onChange, verb = 'From'}: {line: string; onChange: (id: string) => void; verb?: string}): React.JSX.Element | null {
  const t = useTheme();
  const lines = useStore(s => s.lines);
  const [open, setOpen] = useState(false);
  const l = lines.find(x => x.id === line);
  if (!l) return null;
  const many = lines.length > 1;
  return (
    <>
      <Pressable
        disabled={!many}
        onPress={() => setOpen(true)}
        accessibilityRole="button"
        accessibilityLabel={`${verb} ${l.name || formatNumber(l.id)}${many ? ', change' : ''}`}
        style={({pressed}) => [styles.box, {borderColor: t.border, backgroundColor: pressed ? t.surfaceAlt : t.surface}]}>
        <Text style={{color: t.textMuted, fontSize: 13}}>{verb}</Text>
        <Text style={[styles.name, {color: t.text}]} numberOfLines={1}>
          {l.name ? `${l.name} · ` : ''}
          {formatNumber(l.id)}
        </Text>
        <OfflineDot status={l.status} />
        {many ? <Icon name="chevron-down" size={16} color={t.textMuted} /> : null}
      </Pressable>
      <Sheet visible={open} onClose={() => setOpen(false)} title={`${verb} which number?`}>
        {lines.map(x => (
          <SheetRow
            key={x.id}
            label={x.name || formatNumber(x.id)}
            detail={x.name ? formatNumber(x.id) : undefined}
            onPress={() => {
              onChange(x.id);
              setOpen(false);
            }}
            right={
              <View style={styles.right}>
                <OfflineDot status={x.status} />
                {x.id === line ? <Icon name="check" size={18} color={t.primary} /> : <View style={{width: 18}} />}
              </View>
            }
          />
        ))}
      </Sheet>
    </>
  );
}

const styles = StyleSheet.create({
  box: {flexDirection: 'row', alignItems: 'center', gap: 8, borderWidth: 1, borderRadius: 10, paddingVertical: 10, paddingHorizontal: 12, overflow: 'hidden'},
  name: {flex: 1, fontSize: 15, fontWeight: '600'},
  right: {flexDirection: 'row', alignItems: 'center', gap: 10},
});
