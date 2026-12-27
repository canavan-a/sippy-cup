import React, {useState} from 'react';
import {Pressable, StyleSheet, Text, View} from 'react-native';

import FromLine from '../components/FromLine';
import {Icon} from '../components/Icon';
import {formatNumber, toCallable} from '../format';
import {useSendingLine} from '../lines';
import {nativeCall} from '../nativeCall';
import {phone} from '../phone';
import {useTheme} from '../theme';

const KEYS: [string, string][] = [
  ['1', ''],
  ['2', 'ABC'],
  ['3', 'DEF'],
  ['4', 'GHI'],
  ['5', 'JKL'],
  ['6', 'MNO'],
  ['7', 'PQRS'],
  ['8', 'TUV'],
  ['9', 'WXYZ'],
  ['*', ''],
  ['0', '+'],
  ['#', ''],
];

/** Dial a number. Home's Dial tab: the top and bottom bars are home's. */
export default function KeypadScreen(): React.JSX.Element {
  const t = useTheme();
  const def = useSendingLine();
  const [line, setLine] = useState<string | null>(null);
  const from = line ?? def;
  const [number, setNumber] = useState('');
  const callable = toCallable(number);

  return (
    <View style={styles.root}>
      <View style={styles.from}>
        <FromLine line={from} onChange={setLine} verb="Call from" />
      </View>
      <View style={styles.pad}>
        <Text style={[styles.number, {color: t.text}]} numberOfLines={1} selectable>
          {number ? (callable ? formatNumber(callable) : number) : ' '}
        </Text>
        <View style={styles.keys}>
          {KEYS.map(([k, sub]) => (
            <Pressable
              key={k}
              onPress={() => {
                nativeCall.keyTone(k);
                setNumber(n => (n + k).slice(0, 15));
              }}
              style={({pressed}) => [styles.key, {backgroundColor: pressed ? t.surfaceAlt : t.surface}]}>
              <Text style={[styles.keyText, {color: t.text}]}>{k}</Text>
              {sub ? <Text style={[styles.keySub, {color: t.textMuted}]}>{sub}</Text> : null}
            </Pressable>
          ))}
        </View>
        <View style={styles.actions}>
          <View style={styles.side} />
          <Pressable
            accessibilityRole="button"
            accessibilityLabel="Call"
            disabled={!callable || !from}
            onPress={() => callable && from && phone.dial(callable, from)}
            style={({pressed}) => [styles.call, {backgroundColor: t.success, opacity: !callable ? 0.45 : pressed ? 0.85 : 1}]}>
            <Icon name="phone" size={28} color="#fff" />
          </Pressable>
          <Pressable
            accessibilityLabel="Delete"
            onPress={() => setNumber(n => n.slice(0, -1))}
            onLongPress={() => setNumber('')}
            style={[styles.side, styles.center]}>
            {number ? <Icon name="backspace" size={24} color={t.textMuted} /> : null}
          </Pressable>
        </View>
      </View>
    </View>
  );
}

const styles = StyleSheet.create({
  root: {flex: 1},
  from: {paddingHorizontal: 16, paddingTop: 14},
  pad: {flex: 1, alignItems: 'center', justifyContent: 'center', padding: 16},
  number: {fontSize: 32, fontWeight: '300', marginBottom: 22, minHeight: 42},
  keys: {flexDirection: 'row', flexWrap: 'wrap', width: 270, gap: 14, justifyContent: 'center'},
  key: {width: 74, height: 74, borderRadius: 37, alignItems: 'center', justifyContent: 'center'},
  keyText: {fontSize: 28},
  keySub: {fontSize: 9, fontWeight: '700', letterSpacing: 1.5, marginTop: -2},
  actions: {flexDirection: 'row', alignItems: 'center', gap: 22, marginTop: 24},
  side: {width: 74, height: 74},
  center: {alignItems: 'center', justifyContent: 'center'},
  call: {width: 74, height: 74, borderRadius: 37, alignItems: 'center', justifyContent: 'center'},
});
