import React, {useState} from 'react';
import {StyleSheet, Text, View} from 'react-native';

import FromLine from '../components/FromLine';
import {AppHeader, Button, Field} from '../components/ui';
import {formatNumber, toE164} from '../format';
import {useSendingLine} from '../lines';
import {ThreadRef} from '../store';
import {useTheme} from '../theme';

/** Start a conversation: who to, and from which of our numbers. */
export default function NewTextScreen({onBack, onOpen}: {onBack: () => void; onOpen: (t: ThreadRef) => void}): React.JSX.Element {
  const t = useTheme();
  const def = useSendingLine();
  const [line, setLine] = useState<string | null>(null);
  const from = line ?? def;
  const [number, setNumber] = useState('');
  const e164 = toE164(number);
  const go = () => e164 && from && onOpen({line: from, peer: e164});

  return (
    <View style={styles.root}>
      <AppHeader title="New text" onBack={onBack} />
      <View style={styles.body}>
        <Field label="To" value={number} onChangeText={setNumber} placeholder="518 555 1234" keyboardType="phone-pad" autoFocus onSubmitEditing={go} />
        <FromLine line={from} onChange={setLine} />
        <Text style={[styles.hint, {color: t.textMuted}]}>The conversation stays on this number: replies come back to it.</Text>
        <Button title={e164 ? `Text ${formatNumber(e164)}` : 'Enter a US or Canadian number'} disabled={!e164 || !from} onPress={go} style={styles.go} />
      </View>
    </View>
  );
}

const styles = StyleSheet.create({
  root: {flex: 1},
  body: {padding: 16, gap: 4},
  hint: {fontSize: 12, marginTop: 8},
  go: {marginTop: 20},
});
